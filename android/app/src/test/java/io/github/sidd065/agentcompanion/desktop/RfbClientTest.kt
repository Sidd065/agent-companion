package io.github.sidd065.agentcompanion.desktop

import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.util.zip.Deflater
import java.util.zip.Inflater

/**
 * The remote desktop protocol as this app speaks it, against a server that is a script: the bytes a VNC
 * server sends, written out here by hand, and what the client makes of them and answers.
 */
class RfbClientTest {

    /** Builds what a server sends. */
    private class Bytes {
        val out = ByteArrayOutputStream()
        fun u8(v: Int) = apply { out.write(v) }
        fun u16(v: Int) = apply { out.write(v shr 8); out.write(v) }
        fun s32(v: Int) = apply { out.write(v shr 24); out.write(v shr 16); out.write(v shr 8); out.write(v) }
        fun raw(b: ByteArray) = apply { out.write(b) }
        fun text(s: String) = raw(s.toByteArray(Charsets.ISO_8859_1))
        fun done(): ByteArray = out.toByteArray()
    }

    private class Shown(val w: Int, val h: Int) {
        val px = IntArray(w * h)
    }

    private class Video(val codec: VideoCodec, val w: Int, val h: Int, val data: ByteArray, val reset: Boolean)
    private class Pointer(val w: Int, val h: Int, val hotX: Int, val hotY: Int, val pixels: IntArray?)

    /** A screen that keeps what it is told. */
    private class Screen : RfbSink {
        @Volatile var shown: Shown? = null
        @Volatile var name = ""
        val sizes = ArrayList<Pair<Int, Int>>()
        val jpegs = ArrayList<Pair<String, ByteArray>>()
        val videos = ArrayList<Video>()
        val pointers = ArrayList<Pointer>()
        val clips = ArrayList<String>()
        @Volatile var updates = 0
        @Volatile var bells = 0
        @Volatile var closed = false
        @Volatile var error: String? = null

        override fun onInit(width: Int, height: Int, name: String) {
            shown = Shown(width, height)
            this.name = name
        }

        override fun onResize(width: Int, height: Int) {
            synchronized(this) { sizes += width to height }
            shown = Shown(width, height)
        }

        override fun onPixels(x: Int, y: Int, w: Int, h: Int, pixels: IntArray) {
            val s = shown!!
            for (row in 0 until h) System.arraycopy(pixels, row * w, s.px, (y + row) * s.w + x, w)
        }

        override fun onFill(x: Int, y: Int, w: Int, h: Int, color: Int) {
            val s = shown!!
            for (row in 0 until h) java.util.Arrays.fill(s.px, (y + row) * s.w + x, (y + row) * s.w + x + w, color)
        }

        override fun onCopy(srcX: Int, srcY: Int, x: Int, y: Int, w: Int, h: Int) {
            val s = shown!!
            val tmp = IntArray(w * h)
            for (row in 0 until h) System.arraycopy(s.px, (srcY + row) * s.w + srcX, tmp, row * w, w)
            for (row in 0 until h) System.arraycopy(tmp, row * w, s.px, (y + row) * s.w + x, w)
        }

        override fun onJpeg(x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int) {
            synchronized(this) { jpegs += "$x,$y ${w}x$h" to data.copyOfRange(offset, offset + length) }
        }

        override fun onVideo(codec: VideoCodec, x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int, reset: Boolean) {
            synchronized(this) { videos += Video(codec, w, h, data.copyOfRange(offset, offset + length), reset) }
        }

        override fun onCursor(w: Int, h: Int, hotX: Int, hotY: Int, pixels: IntArray?) {
            synchronized(this) { pointers += Pointer(w, h, hotX, hotY, pixels?.copyOf()) }
        }

        override fun onUpdateEnd() {
            updates++
        }

        override fun onClipboard(text: String) {
            synchronized(this) { clips += text }
        }

        override fun onBell() {
            bells++
        }

        override fun onClosed(error: String?) {
            this.error = error
            closed = true
        }

        fun at(x: Int, y: Int): Int = shown!!.let { it.px[y * it.w + x] } and 0xffffff
    }

    private val sent = ByteArrayOutputStream()
    private val screen = Screen()
    private var client: RfbClient? = null

    @After
    fun tearDown() {
        client?.close()
    }

    private fun sentBytes(): ByteArray = synchronized(sent) { sent.toByteArray() }

    private fun waitFor(what: String, cond: () -> Boolean) {
        val deadline = System.currentTimeMillis() + 5000
        while (!cond()) {
            if (System.currentTimeMillis() > deadline) throw AssertionError("gave up waiting for $what; error=${screen.error}, updates=${screen.updates}")
            Thread.sleep(5)
        }
    }

    /** A client connected to a server that says it has a screen of this size. */
    private fun connect(w: Int = 64, h: Int = 48, name: String = "Test", options: RfbOptions = RfbOptions()): RfbClient {
        val c = RfbClient(send = { b -> synchronized(sent) { sent.write(b) }; true }, sink = screen, options = options)
        client = c
        c.start()
        c.feed(Bytes().text("RFB 003.008\n").u8(1).u8(1).s32(0).u16(w).u16(h)
            .raw(byteArrayOf(32, 24, 0, 1, 0, -1, 0, -1, 0, -1, 16, 8, 0, 0, 0, 0)).s32(name.length).text(name).done())
        waitFor("the start") { screen.shown != null && sentBytes().size >= 12 + 1 + 1 + 20 }
        // Everything the client says at the start: let it arrive before a test looks at what follows.
        waitFor("the first request") { messages().any { it[0].toInt() == 3 } }
        return c
    }

    /** What the client sent after the greeting (version, way of signing in, "shared"), cut into messages. */
    private fun messages(): List<ByteArray> {
        val b = sentBytes()
        val out = ArrayList<ByteArray>()
        var i = 14
        while (i < b.size) {
            val len = when (b[i].toInt() and 0xff) {
                0 -> 20
                2 -> 4 + 4 * ((b[i + 2].toInt() and 0xff shl 8) or (b[i + 3].toInt() and 0xff))
                3 -> 10
                4 -> 8
                5 -> if (b[i + 1].toInt() and 0x80 != 0 && extMouse) 7 else 6
                6 -> {
                    val n = (b[i + 4].toInt() and 0xff shl 24) or (b[i + 5].toInt() and 0xff shl 16) or (b[i + 6].toInt() and 0xff shl 8) or (b[i + 7].toInt() and 0xff)
                    8 + if (n < 0) -n else n
                }
                150 -> 10
                248 -> 9 + (b[i + 8].toInt() and 0xff)
                251 -> 8 + 16 * (b[i + 6].toInt() and 0xff)
                else -> throw AssertionError("the client sent a message this test does not know: ${b[i].toInt() and 0xff} at $i")
            }
            if (i + len > b.size) break // still being written
            out += b.copyOfRange(i, i + len)
            i += len
        }
        return out
    }

    private var extMouse = false

    private fun update(vararg rects: ByteArray): ByteArray = Bytes().u8(0).u8(0).u16(rects.size).also { b -> rects.forEach { b.raw(it) } }.done()

    private fun rect(x: Int, y: Int, w: Int, h: Int, enc: Int, data: ByteArray = ByteArray(0)): ByteArray =
        Bytes().u16(x).u16(y).u16(w).u16(h).s32(enc).raw(data).done()

    private fun show(vararg rects: ByteArray) {
        val before = screen.updates
        client!!.feed(update(*rects))
        waitFor("the update") { screen.updates > before || screen.closed }
        assertNull("the client gave up: ${screen.error}", screen.error)
    }

    private fun bgrx(vararg rgb: Int): ByteArray = ByteArray(rgb.size * 4).also { b ->
        rgb.forEachIndexed { i, c ->
            b[i * 4] = c.toByte(); b[i * 4 + 1] = (c shr 8).toByte(); b[i * 4 + 2] = (c shr 16).toByte(); b[i * 4 + 3] = 0
        }
    }

    private fun rgb(vararg rgb: Int): ByteArray = ByteArray(rgb.size * 3).also { b ->
        rgb.forEachIndexed { i, c -> b[i * 3] = (c shr 16).toByte(); b[i * 3 + 1] = (c shr 8).toByte(); b[i * 3 + 2] = c.toByte() }
    }

    private fun bgr(vararg rgb: Int): ByteArray = ByteArray(rgb.size * 3).also { b ->
        rgb.forEachIndexed { i, c -> b[i * 3] = c.toByte(); b[i * 3 + 1] = (c shr 8).toByte(); b[i * 3 + 2] = (c shr 16).toByte() }
    }

    /** A zlib stream that goes on from message to message, as a server's does. */
    private class Zlib {
        private val d = Deflater()
        fun pack(data: ByteArray): ByteArray {
            d.setInput(data)
            val out = ByteArrayOutputStream()
            val buf = ByteArray(4096)
            while (true) {
                val n = d.deflate(buf, 0, buf.size, Deflater.SYNC_FLUSH)
                if (n == 0) break
                out.write(buf, 0, n)
            }
            return out.toByteArray()
        }
    }

    private fun compact(n: Int): ByteArray = when {
        n < 0x80 -> byteArrayOf(n.toByte())
        n < 0x4000 -> byteArrayOf((n and 0x7f or 0x80).toByte(), (n shr 7).toByte())
        else -> byteArrayOf((n and 0x7f or 0x80).toByte(), (n shr 7 and 0x7f or 0x80).toByte(), (n shr 14).toByte())
    }

    // ---- the start ----

    @Test
    fun theStart_asksForPicturesAsThisAppCanShowThem() {
        connect(name = "GNOME desktop")
        assertEquals("GNOME desktop", screen.name)
        val b = sentBytes()
        assertEquals("RFB 003.008\n", String(b, 0, 12, Charsets.ISO_8859_1))
        assertEquals("no way of signing in, and others may look too", listOf(1, 1), listOf(b[12].toInt(), b[13].toInt()))
        val m = messages()
        // Pixels: 32 bits, little-endian, red in the third byte.
        assertArrayEquals(byteArrayOf(0, 0, 0, 0, 32, 24, 0, 1, 0, -1, 0, -1, 0, -1, 16, 8, 0, 0, 0, 0), m[0])
        val encodings = (0 until (m[1].size - 4) / 4).map { i ->
            (m[1][4 + i * 4].toInt() and 0xff shl 24) or (m[1][5 + i * 4].toInt() and 0xff shl 16) or (m[1][6 + i * 4].toInt() and 0xff shl 8) or (m[1][7 + i * 4].toInt() and 0xff)
        }
        assertEquals("video first, then tiles, then the plain kinds", listOf(50, 0x56503820, 7, 16, 1, 0), encodings.take(6))
        for (pseudo in listOf(-223, -224, -239, -308, -312, -313, -316, -1063131698)) assertTrue("asks for $pseudo", pseudo in encodings)
        assertArrayEquals("the whole screen, not only what changed", byteArrayOf(3, 0, 0, 0, 0, 0, 0, 64, 0, 48), m[2])
    }

    private fun encodingsOf(m: ByteArray): List<Int> = (0 until (m.size - 4) / 4).map { i ->
        (m[4 + i * 4].toInt() and 0xff shl 24) or (m[5 + i * 4].toInt() and 0xff shl 16) or (m[6 + i * 4].toInt() and 0xff shl 8) or (m[7 + i * 4].toInt() and 0xff)
    }

    @Test
    fun aBetterOrALighterPicture_isAskedOfAVncServerInItsOwnWay() {
        val c = connect(options = RfbOptions(jpegQuality = 9))
        fun lists() = messages().filter { it[0].toInt() == 2 }.map { encodingsOf(it) }
        assertTrue("the best picture at the start", -32 + 9 in lists().single())
        c.setJpegQuality(4)
        waitFor("the new wish") { lists().size == 2 }
        val again = lists().last()
        assertTrue("a lighter picture: $again", -32 + 4 in again && -32 + 9 !in again)
        assertEquals("and everything else as before", lists().first().filter { it != -32 + 9 }, again.filter { it != -32 + 4 })
        // The same wish twice is said once.
        c.setJpegQuality(4)
        c.key(0x61, true)
        waitFor("the key") { messages().any { it[0].toInt() == 4 } }
        assertEquals(2, lists().size)
    }

    @Test
    fun aDeviceWithoutVideo_doesNotAskForIt() {
        connect(options = RfbOptions(video = emptyList()))
        val m = messages()[1]
        assertEquals(7, (m[4].toInt() and 0xff shl 24) or (m[5].toInt() and 0xff shl 16) or (m[6].toInt() and 0xff shl 8) or (m[7].toInt() and 0xff))
    }

    @Test
    fun aServerThatWantsAPassword_isExplained() {
        val c = RfbClient(send = { true }, sink = screen)
        client = c
        c.start()
        c.feed(Bytes().text("RFB 003.008\n").u8(1).u8(2).done())
        waitFor("the end") { screen.closed }
        assertTrue(screen.error, screen.error!!.contains("password"))
    }

    @Test
    fun aServerThatRefuses_saysWhy() {
        val c = RfbClient(send = { true }, sink = screen)
        client = c
        c.start()
        c.feed(Bytes().text("RFB 003.008\n").u8(0).s32(9).text("Too many!").done())
        waitFor("the end") { screen.closed }
        assertEquals("The desktop refused the connection: Too many!", screen.error)
    }

    @Test
    fun aConnectionThatEnds_isSaidToHaveEnded_andOneThatIsClosedSaysNothing() {
        val c = connect()
        c.feed(byteArrayOf(0, 0, 0, 1, 0, 0)) // an update that stops in the middle
        Thread.sleep(50)
        c.close()
        waitFor("the end") { screen.closed }
        assertNull(screen.error)
    }

    @Test
    fun whatIsNotUnderstood_endsTheConnectionWithWords() {
        val c = connect()
        c.feed(update(rect(0, 0, 4, 4, 5))) // Hextile, which was not asked for
        waitFor("the end") { screen.closed }
        assertTrue(screen.error, screen.error!!.contains("did not ask for"))
    }

    // ---- pictures ----

    @Test
    fun rawPixels_andCopiesOfThem() {
        connect()
        show(rect(2, 3, 2, 2, 0, bgrx(0xff0000, 0x00ff00, 0x0000ff, 0x123456)))
        assertEquals(0xff0000, screen.at(2, 3))
        assertEquals(0x00ff00, screen.at(3, 3))
        assertEquals(0x0000ff, screen.at(2, 4))
        assertEquals(0x123456, screen.at(3, 4))
        assertEquals(0, screen.at(4, 4))
        show(rect(10, 10, 2, 2, 1, Bytes().u16(2).u16(3).done()))
        assertEquals(0xff0000, screen.at(10, 10))
        assertEquals(0x123456, screen.at(11, 11))
        // Without continuous updates, the next picture is asked for after each one: only what changed.
        val asks = messages().filter { it[0].toInt() == 3 }
        assertEquals(3, asks.size)
        assertEquals(1, asks.last()[1].toInt())
    }

    @Test
    fun aWholeScreenOfRawPixels_arrivesInPieces() {
        val w = 640
        val h = 500
        connect(w, h)
        val px = IntArray(w * h) { i -> (i % w) shl 8 or (i / w and 0xff) }
        show(rect(0, 0, w, h, 0, bgrx(*px)))
        for ((x, y) in listOf(0 to 0, 639 to 0, 0 to 499, 639 to 499, 320 to 409, 5 to 410)) {
            assertEquals("at $x,$y", px[y * w + x], screen.at(x, y))
        }
    }

    @Test
    fun tight_oneColour_fewPixels_andPixelsThroughZlib() {
        connect()
        // One colour.
        show(rect(0, 0, 8, 8, 7, Bytes().u8(0x80).raw(rgb(0x336699)).done()))
        assertEquals(0x336699, screen.at(7, 7))
        // So few pixels that they are sent as they are (less than 12 bytes).
        show(rect(0, 0, 3, 1, 7, Bytes().u8(0x00).raw(rgb(0x010203, 0x040506, 0x070809)).done()))
        assertEquals(0x040506, screen.at(1, 0))
        // More: through the zlib stream, which carries on from one rectangle to the next.
        val z = Zlib()
        val a = IntArray(16) { 0x100000 + it }
        val packedA = z.pack(rgb(*a))
        show(rect(4, 4, 4, 4, 7, Bytes().u8(0x00).raw(compact(packedA.size)).raw(packedA).done()))
        assertEquals(0x100000, screen.at(4, 4))
        assertEquals(0x10000f, screen.at(7, 7))
        val b = IntArray(16) { 0x200000 + it }
        val packedB = z.pack(rgb(*b))
        show(rect(8, 8, 4, 4, 7, Bytes().u8(0x00).raw(compact(packedB.size)).raw(packedB).done()))
        assertEquals(0x200005, screen.at(9, 9))
        // A stream that the server starts afresh (bit 0 of the first byte), and another of the four streams.
        val fresh = Zlib().pack(rgb(*IntArray(16) { 0x300000 + it }))
        show(rect(8, 8, 4, 4, 7, Bytes().u8(0x01).raw(compact(fresh.size)).raw(fresh).done()))
        assertEquals(0x300000, screen.at(8, 8))
        val third = Zlib().pack(rgb(*IntArray(16) { 0x400000 + it }))
        show(rect(8, 8, 4, 4, 7, Bytes().u8(0x20).raw(compact(third.size)).raw(third).done()))
        assertEquals(0x40000f, screen.at(11, 11))
    }

    @Test
    fun tight_withAPalette_ofTwoColoursAndOfMore() {
        connect()
        // Two colours: one bit a pixel, each row starting a new byte. 10 wide, 2 high.
        val bits = byteArrayOf(0b10100000.toByte(), 0b01000000, 0b00000000, 0b11000000.toByte())
        show(rect(0, 0, 10, 2, 7, Bytes().u8(0x40).u8(1).u8(1).raw(rgb(0x111111, 0xeeeeee)).raw(bits).done()))
        assertEquals(0xeeeeee, screen.at(0, 0))
        assertEquals(0x111111, screen.at(1, 0))
        assertEquals(0xeeeeee, screen.at(2, 0))
        assertEquals(0xeeeeee, screen.at(9, 0))
        assertEquals(0x111111, screen.at(0, 1))
        assertEquals(0xeeeeee, screen.at(8, 1))
        // Four colours: a byte a pixel, through zlib when there are 12 or more.
        val idx = ByteArray(16) { (it % 4).toByte() }
        val packed = Zlib().pack(idx)
        show(rect(0, 4, 4, 4, 7, Bytes().u8(0x50).u8(1).u8(3).raw(rgb(0xaa0000, 0x00bb00, 0x0000cc, 0xdddddd)).raw(compact(packed.size)).raw(packed).done()))
        assertEquals(0xaa0000, screen.at(0, 4))
        assertEquals(0xdddddd, screen.at(3, 7))
    }

    @Test
    fun tight_asDifferencesFromTheNeighbours() {
        connect()
        // A gradient: every pixel is what its neighbours predict (left + above - above-left), so all the
        // differences after the first row and column are zero.
        val w = 5
        val h = 4
        val want = IntArray(w * h) { i -> val x = i % w; val y = i / w; (10 * x + 7 * y shl 16) or (3 * x + 5 * y shl 8) or (x + y) }
        val diff = ByteArrayOutputStream()
        for (y in 0 until h) for (x in 0 until w) for (c in 0 until 3) {
            fun ch(px: Int, py: Int) = if (px < 0 || py < 0) 0 else want[py * w + px] shr (16 - 8 * c) and 0xff
            val predicted = (ch(x - 1, y) + ch(x, y - 1) - ch(x - 1, y - 1)).coerceIn(0, 255)
            diff.write(ch(x, y) - predicted and 0xff)
        }
        val packed = Zlib().pack(diff.toByteArray())
        show(rect(1, 1, w, h, 7, Bytes().u8(0x40).u8(2).raw(compact(packed.size)).raw(packed).done()))
        for (y in 0 until h) for (x in 0 until w) assertEquals("at $x,$y", want[y * w + x], screen.at(1 + x, 1 + y))
    }

    @Test
    fun tight_jpeg_isHandedOnAsItIs() {
        connect()
        val jpeg = ByteArray(300) { it.toByte() }
        show(rect(16, 16, 32, 32, 7, Bytes().u8(0x90).raw(compact(jpeg.size)).raw(jpeg).done()))
        assertEquals("16,16 32x32", screen.jpegs.single().first)
        assertArrayEquals(jpeg, screen.jpegs.single().second)
    }

    @Test
    fun zrle_inEveryKindOfTile() {
        connect(200, 80)
        val z = Zlib()
        fun zrle(x: Int, y: Int, w: Int, h: Int, tiles: ByteArray) = z.pack(tiles).let { rect(x, y, w, h, 16, Bytes().s32(it.size).raw(it).done()) }
        // Raw pixels, 2x2.
        show(zrle(0, 0, 2, 2, Bytes().u8(0).raw(bgr(0x0a0b0c, 0x1a1b1c, 0x2a2b2c, 0x3a3b3c)).done()))
        assertEquals(0x0a0b0c, screen.at(0, 0))
        assertEquals(0x3a3b3c, screen.at(1, 1))
        // One colour; a rectangle of two tiles (the second 6 wide).
        show(zrle(0, 8, 70, 4, Bytes().u8(1).raw(bgr(0x445566)).u8(1).raw(bgr(0x778899)).done()))
        assertEquals(0x445566, screen.at(63, 11))
        assertEquals(0x778899, screen.at(64, 8))
        assertEquals(0x778899, screen.at(69, 11))
        // A palette of two: one bit a pixel. 9 wide, 2 high: two bytes a row.
        show(zrle(100, 0, 9, 2, Bytes().u8(2).raw(bgr(0x000001, 0x000002)).raw(byteArrayOf(0b01000000, 0b10000000.toByte(), 0b11111111.toByte(), 0)).done()))
        assertEquals(1, screen.at(100, 0))
        assertEquals(2, screen.at(101, 0))
        assertEquals(2, screen.at(108, 0))
        assertEquals(2, screen.at(107, 1))
        assertEquals(1, screen.at(108, 1))
        // A palette of four: two bits a pixel. 3 wide, 1 high.
        show(zrle(120, 0, 3, 1, Bytes().u8(4).raw(bgr(0x10, 0x20, 0x30, 0x40)).raw(byteArrayOf(0b00_11_10_00)).done()))
        assertEquals(listOf(0x10, 0x40, 0x30), listOf(screen.at(120, 0), screen.at(121, 0), screen.at(122, 0)))
        // A palette of five: four bits a pixel.
        show(zrle(130, 0, 3, 1, Bytes().u8(5).raw(bgr(1, 2, 3, 4, 5)).raw(byteArrayOf(0x40, 0x20)).done()))
        assertEquals(listOf(5, 1, 3), listOf(screen.at(130, 0), screen.at(131, 0), screen.at(132, 0)))
        // Runs of a colour: 300 of one (255 + 44, plus the one a run always has), then 100 of another. 40x10.
        show(zrle(140, 0, 40, 10, Bytes().u8(128).raw(bgr(0xabcdef)).u8(255).u8(44).raw(bgr(0x123456)).u8(99).done()))
        assertEquals(0xabcdef, screen.at(140, 0))
        assertEquals(0xabcdef, screen.at(140 + 19, 7))
        assertEquals(0x123456, screen.at(140 + 20, 7))
        assertEquals(0x123456, screen.at(179, 9))
        // Runs with a palette: single pixels and runs. 4x2.
        show(zrle(0, 40, 4, 2, Bytes().u8(130).raw(bgr(0x0000aa, 0x0000bb)).u8(0).u8(1).u8(0x80).u8(2).u8(0x81).u8(2).done()))
        assertEquals(listOf(0xaa, 0xbb, 0xaa, 0xaa, 0xaa, 0xbb, 0xbb, 0xbb), (0 until 8).map { screen.at(it % 4, 40 + it / 4) })
    }

    @Test
    fun video_isHandedOnWithItsFreshStarts() {
        connect(320, 200)
        val first = byteArrayOf(0, 0, 0, 1, 0x67, 1, 2, 3)
        show(rect(0, 0, 320, 200, 50, Bytes().s32(first.size).s32(1).raw(first).done()))
        val next = byteArrayOf(0, 0, 0, 1, 0x41, 9)
        show(rect(0, 0, 320, 200, 50, Bytes().s32(next.size).s32(0).raw(next).done()))
        show(rect(0, 0, 320, 200, 0x56503820, Bytes().s32(3).s32(1).raw(byteArrayOf(7, 8, 9)).done()))
        assertEquals(3, screen.videos.size)
        assertEquals(listOf(VideoCodec.H264, VideoCodec.H264, VideoCodec.VP8), screen.videos.map { it.codec })
        assertEquals(listOf(true, false, true), screen.videos.map { it.reset })
        assertArrayEquals(first, screen.videos[0].data)
        assertArrayEquals(next, screen.videos[1].data)
        assertEquals(320 to 200, screen.videos[2].w to screen.videos[2].h)
    }

    @Test
    fun thePointer_itsShape_orThatThePicturesShowIt() {
        connect()
        // 9 wide, 2 high: the colours, then which of them are there at all (one bit each, a row a byte and a bit).
        val colours = bgrx(*IntArray(18) { 0x010101 * (it + 1) })
        val mask = byteArrayOf(0b10000000.toByte(), 0b10000000.toByte(), 0b00000001, 0)
        show(rect(3, 1, 9, 2, -239, Bytes().raw(colours).raw(mask).done()))
        val p = screen.pointers.single()
        assertEquals(listOf(9, 2, 3, 1), listOf(p.w, p.h, p.hotX, p.hotY))
        assertEquals(0xFF010101.toInt(), p.pixels!![0])
        assertEquals(0, p.pixels[1])
        assertEquals(0xFF090909.toInt(), p.pixels[8])
        assertEquals(0, p.pixels[9])
        assertEquals(0xFF111111.toInt(), p.pixels[16])
        // An empty shape: the pointer is in the pictures.
        show(rect(0, 0, 0, 0, -239))
        assertEquals(0, screen.pointers.last().w)
        assertNull(screen.pointers.last().pixels)
    }

    @Test
    fun theScreenChangesItsSize_byItself_onRequest_andNotWhenRefused() {
        val c = connect()
        assertFalse(c.canResize)
        c.requestSize(800, 600)
        assertTrue("a server that never said it can is not asked", messages().none { it[0].toInt() and 0xff == 251 })
        val one = Bytes().u8(1).u8(0).u16(0).s32(0).u16(0).u16(0).u16(100).u16(80).s32(0).done()
        show(rect(0, 0, 100, 80, -308, one))
        assertTrue(c.canResize)
        assertEquals(listOf(100 to 80), screen.sizes)
        assertEquals(100 to 80, c.width to c.height)
        c.requestSize(800, 600)
        waitFor("the request") { messages().any { it[0].toInt() and 0xff == 251 } }
        val ask = messages().first { it[0].toInt() and 0xff == 251 }
        assertArrayEquals(byteArrayOf(251.toByte(), 0, 3, 32, 2, 88, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 32, 2, 88, 0, 0, 0, 0), ask)
        // Refused (our request, status 1): nothing changed.
        show(rect(1, 1, 100, 80, -308, one))
        assertEquals(listOf(100 to 80), screen.sizes)
        // The plain announcement works too.
        show(rect(0, 0, 50, 40, -223))
        assertEquals(listOf(100 to 80, 50 to 40), screen.sizes)
    }

    // ---- how fast ----

    @Test
    fun aFence_isAnsweredWithWhatItSaid_andUpdatesComeUnaskedOnceTheServerOffers() {
        val c = connect()
        show(rect(0, 0, 1, 1, 0, bgrx(1)))
        assertEquals("asked for the next picture", 2, messages().count { it[0].toInt() == 3 })
        // "I can send without being asked": the client says yes, for the whole screen.
        c.feed(byteArrayOf(150.toByte()))
        waitFor("the answer") { messages().any { it[0].toInt() and 0xff == 150 } }
        assertArrayEquals(byteArrayOf(150.toByte(), 1, 0, 0, 0, 0, 0, 64, 0, 48), messages().first { it[0].toInt() and 0xff == 150 })
        show(rect(0, 0, 1, 1, 0, bgrx(2)))
        show(rect(0, 0, 1, 1, 0, bgrx(3)))
        assertEquals("no more asking", 2, messages().count { it[0].toInt() == 3 })
        // A fence that asks: answered with the same words, without the asking.
        c.feed(Bytes().u8(248).u8(0).u16(0).s32((1 shl 31) or 1).u8(4).raw(byteArrayOf(0, 0, 0, 42)).done())
        waitFor("the fence's answer") { messages().any { it[0].toInt() and 0xff == 248 } }
        assertArrayEquals(byteArrayOf(248.toByte(), 0, 0, 0, 0, 0, 0, 1, 4, 0, 0, 0, 42), messages().first { it[0].toInt() and 0xff == 248 })
        // An answer to a fence of our own (we send none) is taken in silence.
        c.feed(Bytes().u8(248).u8(0).u16(0).s32(0).u8(1).u8(9).done())
        show(rect(0, 0, 1, 1, 0, bgrx(4)))
        assertEquals(1, messages().count { it[0].toInt() and 0xff == 248 })
        // A new size is one more "yes" for the new screen.
        show(rect(0, 0, 30, 20, -223))
        assertArrayEquals(byteArrayOf(150.toByte(), 1, 0, 0, 0, 0, 0, 30, 0, 20), messages().last { it[0].toInt() and 0xff == 150 })
    }

    // ---- what the user does ----

    @Test
    fun pointerKeysAndWheel_asTheProtocolWritesThem() {
        val c = connect(1000, 800)
        c.pointer(300, 200, 0)
        c.pointer(300, 200, RfbClient.BUTTON_LEFT)
        c.pointer(5000, -4, RfbClient.BUTTON_RIGHT)
        c.key(0xff0d, true)
        c.key(0xff0d, false)
        c.key(0x010020b9, true)
        c.wheel(0, 2)
        c.wheel(-1, 0)
        waitFor("everything") { messages().count { it[0].toInt() == 5 } >= 9 }
        val m = messages().drop(3)
        assertArrayEquals(byteArrayOf(5, 0, 1, 44, 0, 200.toByte()), m[0])
        assertArrayEquals(byteArrayOf(5, 1, 1, 44, 0, 200.toByte()), m[1])
        assertArrayEquals("kept on the screen", byteArrayOf(5, 4, 3, 231.toByte(), 0, 0), m[2])
        assertArrayEquals(byteArrayOf(4, 1, 0, 0, 0, 0, 0xff.toByte(), 0x0d), m[3])
        assertArrayEquals(byteArrayOf(4, 0, 0, 0, 0, 0, 0xff.toByte(), 0x0d), m[4])
        assertArrayEquals(byteArrayOf(4, 1, 0, 0, 1, 0, 0x20, 0xb9.toByte()), m[5])
        // The wheel: its buttons clicked where the pointer is, the held button staying down.
        assertEquals(listOf(4 or 16, 4, 4 or 16, 4, 4 or 32, 4), m.subList(6, 12).map { it[1].toInt() })
        assertTrue(m.subList(6, 12).all { it[2] == 3.toByte() && it[3] == 231.toByte() && it[5] == 0.toByte() })
    }

    @Test
    fun theExtraMouseButtons_onlyWhereTheServerKnowsThem() {
        val c = connect()
        c.pointer(1, 1, RfbClient.BUTTON_BACK)
        waitFor("the pointer") { messages().any { it[0].toInt() == 5 } }
        assertArrayEquals("not known: not sent", byteArrayOf(5, 0, 0, 1, 0, 1), messages().last())
        show(rect(0, 0, 0, 0, -316))
        assertTrue(c.extraButtons)
        extMouse = true
        c.pointer(1, 1, RfbClient.BUTTON_BACK or RfbClient.BUTTON_LEFT)
        c.pointer(1, 1, RfbClient.BUTTON_FORWARD)
        waitFor("the pointer") { messages().count { it[0].toInt() == 5 } >= 3 }
        val p = messages().filter { it[0].toInt() == 5 }
        assertArrayEquals(byteArrayOf(5, 0x81.toByte(), 0, 1, 0, 1, 1), p[1])
        assertArrayEquals(byteArrayOf(5, 0x80.toByte(), 0, 1, 0, 1, 2), p[2])
    }

    // ---- the clipboard ----

    private fun inflate(b: ByteArray, off: Int): ByteArray {
        val inf = Inflater()
        inf.setInput(b, off, b.size - off)
        val out = ByteArrayOutputStream()
        val buf = ByteArray(1024)
        while (!inf.finished()) {
            val n = inf.inflate(buf)
            if (n == 0 && inf.needsInput()) break
            out.write(buf, 0, n)
        }
        return out.toByteArray()
    }

    private fun clipMessage(flags: Int, data: ByteArray = ByteArray(0)): ByteArray = Bytes().u8(3).u8(0).u16(0).s32(-(4 + data.size)).s32(flags).raw(data).done()

    private fun provided(text: String): ByteArray {
        val t = text.toByteArray(Charsets.UTF_8) + 0
        val d = Deflater()
        d.setInput(Bytes().s32(t.size).raw(t).done())
        d.finish()
        val out = ByteArrayOutputStream()
        val buf = ByteArray(1024)
        while (!d.finished()) out.write(buf, 0, d.deflate(buf))
        return out.toByteArray()
    }

    @Test
    fun theClipboard_theOldWay() {
        val c = connect()
        c.feed(Bytes().u8(3).u8(0).u16(0).s32(7).text("café\r\nx").done())
        waitFor("the text") { screen.clips.isNotEmpty() }
        assertEquals("café\nx", screen.clips.single())
        c.setClipboard("naïve ₹")
        waitFor("our text") { messages().any { it[0].toInt() == 6 } }
        assertArrayEquals("Latin-1 is all the old way knows", Bytes().u8(6).u8(0).u16(0).s32(7).text("naïve ?").done(), messages().last { it[0].toInt() == 6 })
    }

    @Test
    fun theClipboard_theNewWay_inAnyScript() {
        val c = connect()
        val caps = (1 shl 24) or (1 shl 25) or (1 shl 26) or (1 shl 27) or (1 shl 28) or 1
        c.feed(clipMessage(caps, Bytes().s32(0).done()))
        waitFor("what this side can do") { messages().any { it[0].toInt() == 6 } }
        val ours = messages().first { it[0].toInt() == 6 }
        assertEquals("text, asked for and given", caps, (ours[8].toInt() and 0xff shl 24) or (ours[9].toInt() and 0xff shl 16) or (ours[10].toInt() and 0xff shl 8) or (ours[11].toInt() and 0xff))
        // Something was copied over there: ask for it, get it.
        c.feed(clipMessage((1 shl 27) or 1))
        waitFor("the asking") { messages().count { it[0].toInt() == 6 } >= 2 }
        assertArrayEquals(Bytes().u8(6).u8(0).u16(0).s32(-4).s32((1 shl 25) or 1).done(), messages().last { it[0].toInt() == 6 })
        c.feed(clipMessage((1 shl 28) or 1, provided("copied there — नमस्ते\r\nsecond line")))
        waitFor("the text") { screen.clips.isNotEmpty() }
        assertEquals("copied there — नमस्ते\nsecond line", screen.clips.single())
        // From here to there: given at once, whole.
        c.setClipboard("from here ₹ ñ\nnext")
        waitFor("our text") { messages().count { it[0].toInt() == 6 } >= 3 }
        val give = messages().last { it[0].toInt() == 6 }
        assertEquals((1 shl 28) or 1, (give[8].toInt() and 0xff shl 24) or (give[9].toInt() and 0xff shl 16) or (give[10].toInt() and 0xff shl 8) or (give[11].toInt() and 0xff))
        val raw = inflate(give, 12)
        val want = "from here ₹ ñ\r\nnext".toByteArray(Charsets.UTF_8) + 0
        assertEquals(want.size, (raw[0].toInt() and 0xff shl 24) or (raw[1].toInt() and 0xff shl 16) or (raw[2].toInt() and 0xff shl 8) or (raw[3].toInt() and 0xff))
        assertArrayEquals(want, raw.copyOfRange(4, raw.size))
        // The server may also ask what there is, and ask for it.
        c.feed(clipMessage(1 shl 26))
        waitFor("the answer to a peek") { messages().count { it[0].toInt() == 6 } >= 4 }
        assertArrayEquals(Bytes().u8(6).u8(0).u16(0).s32(-4).s32((1 shl 27) or 1).done(), messages().last { it[0].toInt() == 6 })
        c.feed(clipMessage((1 shl 25) or 1))
        waitFor("the text again") { messages().count { it[0].toInt() == 6 } >= 5 }
        assertArrayEquals(want, inflate(messages().last { it[0].toInt() == 6 }, 12).let { it.copyOfRange(4, it.size) })
    }

    @Test
    fun aServerThatOnlyAnnounces_isToldThereIsTextAndAsksForIt() {
        val c = connect()
        // Text, asking and announcing, but no giving unasked.
        c.feed(clipMessage((1 shl 24) or (1 shl 25) or (1 shl 27) or 1, Bytes().s32(0).done()))
        waitFor("what this side can do") { messages().any { it[0].toInt() == 6 } }
        c.setClipboard("hello")
        waitFor("the announcement") { messages().count { it[0].toInt() == 6 } >= 2 }
        assertArrayEquals(Bytes().u8(6).u8(0).u16(0).s32(-4).s32((1 shl 27) or 1).done(), messages().last { it[0].toInt() == 6 })
        c.feed(clipMessage((1 shl 25) or 1))
        waitFor("the text") { messages().count { it[0].toInt() == 6 } >= 3 }
        assertNotNull(inflate(messages().last { it[0].toInt() == 6 }, 12))
    }

    @Test
    fun aBell_andColoursNobodyAskedFor_doNoHarm() {
        val c = connect()
        c.feed(byteArrayOf(2))
        c.feed(Bytes().u8(1).u8(0).u16(0).u16(2).raw(ByteArray(12)).done())
        show(rect(0, 0, 1, 1, 0, bgrx(0x0000ff)))
        assertEquals(1, screen.bells)
        assertEquals(0xff, screen.at(0, 0))
    }
}
