package io.github.sidd065.agentcompanion.desktop

import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.util.zip.Deflater
import java.util.zip.Inflater

/**
 * The remote desktop protocol (RFB, the protocol of VNC) from the viewer's side.
 *
 * What it talks to is the daemon: either the daemon's own RFB server (GNOME, the test screen), which sends
 * video or JPEG tiles, or a VNC server on the computer that the daemon hands the connection to (wayvnc on a
 * Raspberry Pi), which sends the classic encodings. So this is a whole VNC client, without the parts that
 * the daemon has already dealt with (signing in).
 *
 * Nothing here knows about Android: bytes come in through [feed], bytes leave through the function it was
 * made with, and pictures go to an [RfbSink]. The bytes are read on a thread of the client's own, so the
 * code that decodes a rectangle can ask for the next bytes and wait for them.
 */

/** The kinds of video a server may send. */
enum class VideoCodec(val mime: String) { H264("video/avc"), VP8("video/x-vnd.on2.vp8") }

/** Where what the server sends ends up. Everything is called on the client's reading thread, in order. */
interface RfbSink {
    /** The connection stands: the screen has this size and name. */
    fun onInit(width: Int, height: Int, name: String)

    /** The screen has another size now. What was on it is void. */
    fun onResize(width: Int, height: Int)

    /** Pixels of a rectangle, row by row, each 0xFFRRGGBB. [pixels] may be longer than w*h and is reused by the caller. */
    fun onPixels(x: Int, y: Int, w: Int, h: Int, pixels: IntArray)

    fun onFill(x: Int, y: Int, w: Int, h: Int, color: Int)

    fun onCopy(srcX: Int, srcY: Int, x: Int, y: Int, w: Int, h: Int)

    /** A JPEG picture for a rectangle. */
    fun onJpeg(x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int)

    /**
     * One picture of a video for a rectangle. With [reset] the decoder starts afresh with it (it then begins
     * with everything a decoder needs). May block while the decoder is busy: that is how the server learns
     * that pictures arrive faster than they can be shown.
     */
    fun onVideo(codec: VideoCodec, x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int, reset: Boolean)

    /**
     * The shape of the pointer, to be drawn by the viewer: [pixels] are 0xAARRGGBB. With a width of 0 no
     * pointer is to be drawn here (the pictures show it).
     */
    fun onCursor(w: Int, h: Int, hotX: Int, hotY: Int, pixels: IntArray?)

    /** Everything of one update has arrived: time to show it. */
    fun onUpdateEnd()

    /** Text was copied on the desktop. */
    fun onClipboard(text: String)

    fun onBell() {}

    /** The end. [error] is null when the connection was closed on purpose. */
    fun onClosed(error: String?)
}

/** What the viewer can do and wants. */
data class RfbOptions(
    /** Video the device can decode, the preferred kind first. */
    val video: List<VideoCodec> = listOf(VideoCodec.H264, VideoCodec.VP8),
    /** JPEG quality asked of servers that have such a setting (0 worst to 9 best). */
    val jpegQuality: Int = 7,
    /** Whether others may look at the same screen (they may: this is nobody's exclusive session). */
    val shared: Boolean = true,
)

/** Bytes that arrive in pieces, read in the sizes the protocol asks for. */
internal class ByteQueue(private val softLimit: Int = 24 shl 20) {
    private val lock = Object()
    private val chunks = ArrayDeque<ByteArray>()
    private var head = 0
    private var queued = 0L
    private var closed = false

    /** Adds bytes. Waits while a lot is queued: whoever delivers is then slowed down, as a full socket would. */
    fun put(b: ByteArray) {
        if (b.isEmpty()) return
        synchronized(lock) {
            while (!closed && queued > softLimit) lock.wait(200)
            if (closed) return
            chunks.addLast(b)
            queued += b.size
            lock.notifyAll()
        }
    }

    fun close() = synchronized(lock) {
        closed = true
        lock.notifyAll()
    }

    fun read(dst: ByteArray, offset: Int, n: Int) {
        var off = offset
        var left = n
        synchronized(lock) {
            while (left > 0) {
                while (chunks.isEmpty()) {
                    if (closed) throw EOFException()
                    lock.wait()
                }
                val c = chunks.first()
                val take = minOf(left, c.size - head)
                System.arraycopy(c, head, dst, off, take)
                head += take
                off += take
                left -= take
                queued -= take
                if (head == c.size) {
                    chunks.removeFirst()
                    head = 0
                }
            }
            lock.notifyAll()
        }
    }

    private val small = ByteArray(8)

    fun u8(): Int {
        read(small, 0, 1)
        return small[0].toInt() and 0xff
    }

    fun u16(): Int {
        read(small, 0, 2)
        return (small[0].toInt() and 0xff shl 8) or (small[1].toInt() and 0xff)
    }

    fun s32(): Int {
        read(small, 0, 4)
        return (small[0].toInt() and 0xff shl 24) or (small[1].toInt() and 0xff shl 16) or (small[2].toInt() and 0xff shl 8) or (small[3].toInt() and 0xff)
    }

    fun bytes(n: Int): ByteArray {
        val b = ByteArray(n)
        read(b, 0, n)
        return b
    }

    fun skip(n: Int) {
        var left = n
        val scratch = ByteArray(minOf(n, 4096))
        while (left > 0) {
            val take = minOf(left, scratch.size)
            read(scratch, 0, take)
            left -= take
        }
    }
}

class RfbException(message: String) : Exception(message)

class RfbClient(
    /** Sends bytes to the server. Returns false when the connection is gone. */
    private val send: (ByteArray) -> Boolean,
    private val sink: RfbSink,
    private val options: RfbOptions = RfbOptions(),
) {
    private val input = ByteQueue()
    private var thread: Thread? = null
    @Volatile private var closed = false

    @Volatile var width = 0
        private set
    @Volatile var height = 0
        private set
    @Volatile var name = ""
        private set

    /** The server takes requests for another size of screen. */
    @Volatile var canResize = false
        private set

    /** The server knows the two extra buttons of a mouse (back, forward). */
    @Volatile var extraButtons = false
        private set

    private val sendLock = Any()
    @Volatile private var continuous = false
    @Volatile private var serverClipboard = 0 // what the server's extended clipboard can do, 0: it has none
    @Volatile private var plainClipboard = true
    private var ownClipboard: String? = null
    private var lastX = 0
    private var lastY = 0
    private var lastMask = 0

    // Decoding state that lasts as long as the connection.
    private val tightStreams = arrayOfNulls<Inflater>(4)
    private var zrleStream: Inflater? = null
    private var pixels = IntArray(0)
    private var scratch = ByteArray(0)
    private var inflated = ByteArray(0)

    /** Bytes from the server, in the order they came. */
    fun feed(bytes: ByteArray) = input.put(bytes)

    fun start() {
        if (thread != null) return
        thread = Thread({
            var error: String? = null
            try {
                handshake()
                while (!closed) message()
            } catch (e: EOFException) {
                if (!closed) error = "The connection to the desktop ended."
            } catch (e: RfbException) {
                error = e.message
            } catch (e: InterruptedException) {
                // closed
            } catch (e: Exception) {
                error = "The desktop sent something this app does not understand (${e.javaClass.simpleName}: ${e.message})."
            }
            val was = closed
            closed = true
            input.close()
            tightStreams.forEach { it?.end() }
            zrleStream?.end()
            sink.onClosed(if (was) null else error)
        }, "rfb-reader").apply { isDaemon = true; start() }
    }

    fun close() {
        closed = true
        input.close()
        thread?.interrupt()
    }

    private fun write(b: ByteArray) {
        if (closed) return
        synchronized(sendLock) { send(b) }
    }

    // ---- the start ----

    private fun handshake() {
        val version = String(input.bytes(12), Charsets.ISO_8859_1)
        if (!version.startsWith("RFB ")) throw RfbException("This is not a remote desktop server.")
        val minor = version.substring(8, 11).toIntOrNull() ?: 3
        // 3.8 where the server knows it; some say 3.7 or 3.3 (or 4.x, which is 3.8 with another name).
        val speak = if (version.startsWith("RFB 003.") && minor < 7) 3 else if (version.startsWith("RFB 003.") && minor == 7) 7 else 8
        write("RFB 003.00$speak\n".toByteArray(Charsets.ISO_8859_1))
        if (speak == 3) {
            when (val type = input.s32()) {
                1 -> {}
                0 -> throw RfbException(reason())
                else -> throw RfbException("The desktop asks for a way of signing in that this app does not know ($type).")
            }
        } else {
            val n = input.u8()
            if (n == 0) throw RfbException(reason())
            val types = input.bytes(n)
            if (types.none { it.toInt() == 1 }) {
                throw RfbException("The desktop asks for a password of its own. The daemon should have signed in; tell it the password in the computer's agentc settings.")
            }
            write(byteArrayOf(1))
            if (speak == 8 && input.s32() != 0) throw RfbException(reason())
        }
        write(byteArrayOf(if (options.shared) 1 else 0))
        val w = input.u16()
        val h = input.u16()
        input.skip(16) // the server's own pixel format: ours is asked for below
        val nameLen = input.s32()
        if (nameLen < 0 || nameLen > 4096) throw RfbException("The desktop's name is not one.")
        name = String(input.bytes(nameLen), Charsets.UTF_8)
        width = w
        height = h
        sink.onInit(w, h, name)

        // Pixels as Android has them: 32 bits, red in the third byte.
        write(byteArrayOf(0, 0, 0, 0, 32, 24, 0, 1, 0, 255.toByte(), 0, 255.toByte(), 0, 255.toByte(), 16, 8, 0, 0, 0, 0))
        synchronized(encodingsLock) {
            sendEncodings()
            greeted = true
        }
        requestUpdate(false)
    }

    private val encodingsLock = Any()
    private var greeted = false
    private var jpegQuality = options.jpegQuality.coerceIn(0, 9)

    /** Tells the server what this viewer can show and how good a picture it would like. */
    private fun sendEncodings() {
        val encodings = ArrayList<Int>()
        for (v in options.video) encodings += if (v == VideoCodec.H264) ENC_H264 else ENC_VP8
        encodings += listOf(ENC_TIGHT, ENC_ZRLE, ENC_COPYRECT, ENC_RAW)
        encodings += listOf(
            PSEUDO_JPEG_QUALITY_0 + jpegQuality, PSEUDO_COMPRESS_0 + 2,
            PSEUDO_DESKTOP_SIZE, PSEUDO_LAST_RECT, PSEUDO_CURSOR, PSEUDO_EXT_DESKTOP_SIZE, PSEUDO_FENCE, PSEUDO_CONTINUOUS,
            PSEUDO_EXT_MOUSE, PSEUDO_EXT_CLIPBOARD,
        )
        val b = Out().u8(2).u8(0).u16(encodings.size)
        encodings.forEach { b.s32(it) }
        write(b.done())
    }

    /**
     * Asks for a better or a lighter picture (0 worst to 9 best) of a server that has such a setting: a
     * computer's own VNC server. (The daemon's own pictures are set in words of its own.)
     */
    fun setJpegQuality(level: Int) = synchronized(encodingsLock) {
        val l = level.coerceIn(0, 9)
        if (l == jpegQuality) return@synchronized
        jpegQuality = l
        if (greeted && !closed) sendEncodings()
    }

    private fun reason(): String {
        val n = input.s32()
        if (n <= 0 || n > 4096) return "The desktop refused the connection."
        return "The desktop refused the connection: " + String(input.bytes(n), Charsets.UTF_8)
    }

    private fun requestUpdate(incremental: Boolean) {
        write(Out().u8(3).u8(if (incremental) 1 else 0).u16(0).u16(0).u16(width).u16(height).done())
    }

    /** Asks for the whole picture again. */
    fun refresh() = requestUpdate(false)

    // ---- what the server says ----

    private fun message() {
        when (val type = input.u8()) {
            0 -> update()
            1 -> { // colours of a palette: not for the pixel format asked for
                input.skip(3)
                input.skip(6 * input.u16())
            }
            2 -> sink.onBell()
            3 -> cutText()
            150 -> { // "I can send updates without being asked each time"
                if (!continuous) {
                    continuous = true
                    write(Out().u8(150).u8(1).u16(0).u16(0).u16(width).u16(height).done())
                }
            }
            248 -> fence()
            else -> throw RfbException("The desktop sent a message this app does not know ($type).")
        }
    }

    private fun fence() {
        input.skip(3)
        val flags = input.s32()
        val payload = input.bytes(input.u8())
        if (flags and FENCE_REQUEST == 0) return
        // Everything before this was read and handed on, in order: saying so is all "block before" asks for.
        write(Out().u8(248).u8(0).u16(0).s32(flags and (FENCE_BLOCK_BEFORE or FENCE_BLOCK_AFTER)).u8(payload.size).bytes(payload).done())
    }

    private fun update() {
        input.skip(1)
        val n = input.u16()
        var i = 0
        while (i < n || n == 0xffff) {
            val x = input.u16()
            val y = input.u16()
            val w = input.u16()
            val h = input.u16()
            val enc = input.s32()
            if (enc == PSEUDO_LAST_RECT) break
            when (enc) {
                ENC_RAW -> raw(x, y, w, h)
                ENC_COPYRECT -> {
                    val sx = input.u16()
                    val sy = input.u16()
                    sink.onCopy(sx, sy, x, y, w, h)
                }
                ENC_ZRLE -> zrle(x, y, w, h)
                ENC_TIGHT -> tight(x, y, w, h)
                ENC_H264 -> video(VideoCodec.H264, x, y, w, h)
                ENC_VP8 -> video(VideoCodec.VP8, x, y, w, h)
                PSEUDO_CURSOR -> cursor(x, y, w, h)
                PSEUDO_DESKTOP_SIZE -> resized(w, h)
                PSEUDO_EXT_DESKTOP_SIZE -> {
                    val screens = input.u8()
                    input.skip(3 + 16 * screens)
                    canResize = true
                    // x says who caused it, y whether a request of ours was refused (then nothing changed).
                    if (!(x == 1 && y != 0)) resized(w, h)
                }
                PSEUDO_EXT_MOUSE -> extraButtons = true
                else -> throw RfbException("The desktop sent a kind of picture this app did not ask for ($enc).")
            }
            i++
        }
        sink.onUpdateEnd()
        if (!continuous) requestUpdate(true)
    }

    private fun resized(w: Int, h: Int) {
        if (w == width && h == height) return
        width = w
        height = h
        sink.onResize(w, h)
        if (continuous) write(Out().u8(150).u8(1).u16(0).u16(0).u16(w).u16(h).done())
    }

    private fun ensurePixels(n: Int): IntArray {
        if (pixels.size < n) pixels = IntArray(n)
        return pixels
    }

    private fun ensureScratch(n: Int): ByteArray {
        if (scratch.size < n) scratch = ByteArray(n)
        return scratch
    }

    private fun checkRect(x: Int, y: Int, w: Int, h: Int) {
        if (x + w > width || y + h > height) throw RfbException("The desktop sent a picture for a place outside its screen.")
    }

    private fun raw(x: Int, y: Int, w: Int, h: Int) {
        checkRect(x, y, w, h)
        // Row by row in pieces: a whole screen of raw pixels is large.
        val rows = maxOf(1, minOf(h, (1 shl 18) / maxOf(1, w)))
        val buf = ensureScratch(rows * w * 4)
        val px = ensurePixels(rows * w)
        var done = 0
        while (done < h) {
            val take = minOf(rows, h - done)
            input.read(buf, 0, take * w * 4)
            var o = 0
            for (i in 0 until take * w) {
                px[i] = OPAQUE or (buf[o + 2].toInt() and 0xff shl 16) or (buf[o + 1].toInt() and 0xff shl 8) or (buf[o].toInt() and 0xff)
                o += 4
            }
            sink.onPixels(x, y + done, w, take, px)
            done += take
        }
    }

    private fun video(codec: VideoCodec, x: Int, y: Int, w: Int, h: Int) {
        val length = input.s32()
        val flags = input.s32()
        if (length < 0 || length > 32 shl 20) throw RfbException("The desktop sent a video picture of an impossible size.")
        val data = input.bytes(length)
        if (length > 0 || flags and 3 != 0) sink.onVideo(codec, x, y, w, h, data, 0, length, flags and 3 != 0)
    }

    private fun cursor(hotX: Int, hotY: Int, w: Int, h: Int) {
        if (w == 0 || h == 0) {
            sink.onCursor(0, 0, 0, 0, null)
            return
        }
        if (w > 512 || h > 512) throw RfbException("The desktop sent a pointer of an impossible size.")
        val colours = input.bytes(w * h * 4)
        val rowBytes = (w + 7) / 8
        val mask = input.bytes(rowBytes * h)
        val px = IntArray(w * h)
        for (row in 0 until h) for (col in 0 until w) {
            val i = row * w + col
            val on = mask[row * rowBytes + col / 8].toInt() shr (7 - col % 8) and 1 != 0
            px[i] = if (!on) 0 else OPAQUE or (colours[i * 4 + 2].toInt() and 0xff shl 16) or (colours[i * 4 + 1].toInt() and 0xff shl 8) or (colours[i * 4].toInt() and 0xff)
        }
        sink.onCursor(w, h, hotX, hotY, px)
    }

    // ---- Tight ----

    private fun compactLength(): Int {
        var n = input.u8()
        if (n and 0x80 == 0) return n
        n = n and 0x7f
        val b = input.u8()
        n = n or (b and 0x7f shl 7)
        if (b and 0x80 == 0) return n
        return n or (input.u8() shl 14)
    }

    /** n bytes of a Tight rectangle: as they are when there are few, through one of the four zlib streams otherwise. */
    private fun tightData(stream: Int, n: Int): ByteArray {
        if (inflated.size < n) inflated = ByteArray(n)
        if (n < 12) {
            input.read(inflated, 0, n)
            return inflated
        }
        val len = compactLength()
        val z = ensureScratch(len)
        input.read(z, 0, len)
        val inf = tightStreams[stream] ?: Inflater().also { tightStreams[stream] = it }
        inf.setInput(z, 0, len)
        var got = 0
        while (got < n) {
            val r = inf.inflate(inflated, got, n - got)
            if (r == 0 && (inf.needsInput() || inf.finished() || inf.needsDictionary())) break
            got += r
        }
        if (got < n) throw RfbException("The desktop sent a picture that is cut short.")
        return inflated
    }

    private fun tight(x: Int, y: Int, w: Int, h: Int) {
        checkRect(x, y, w, h)
        var ctl = input.u8()
        for (i in 0 until 4) {
            if (ctl shr i and 1 != 0) {
                tightStreams[i]?.end()
                tightStreams[i] = null
            }
        }
        ctl = ctl shr 4
        when {
            ctl == 8 -> { // one colour
                val c = input.bytes(3)
                sink.onFill(x, y, w, h, rgb(c, 0))
            }
            ctl == 9 -> { // JPEG
                val len = compactLength()
                val data = ensureScratch(len)
                input.read(data, 0, len)
                sink.onJpeg(x, y, w, h, data, 0, len)
            }
            ctl and 8 != 0 -> throw RfbException("The desktop sent a kind of Tight picture this app does not know ($ctl).")
            else -> {
                val stream = ctl and 3
                val filter = if (ctl and 4 != 0) input.u8() else 0
                val px = ensurePixels(w * h)
                when (filter) {
                    0 -> {
                        val d = tightData(stream, w * h * 3)
                        var o = 0
                        for (i in 0 until w * h) {
                            px[i] = rgb(d, o)
                            o += 3
                        }
                    }
                    1 -> {
                        val colours = input.u8() + 1
                        val pal = input.bytes(colours * 3)
                        val palette = IntArray(colours) { rgb(pal, it * 3) }
                        if (colours <= 2) {
                            val rowBytes = (w + 7) / 8
                            val d = tightData(stream, rowBytes * h)
                            for (row in 0 until h) for (col in 0 until w) {
                                val bit = d[row * rowBytes + col / 8].toInt() shr (7 - col % 8) and 1
                                px[row * w + col] = palette[minOf(bit, colours - 1)]
                            }
                        } else {
                            val d = tightData(stream, w * h)
                            for (i in 0 until w * h) px[i] = palette[minOf(d[i].toInt() and 0xff, colours - 1)]
                        }
                    }
                    2 -> { // each pixel as its difference from what its neighbours predict
                        val d = tightData(stream, w * h * 3)
                        val prev = IntArray(w * 3)
                        val cur = IntArray(w * 3)
                        var o = 0
                        for (row in 0 until h) {
                            for (col in 0 until w) for (c in 0 until 3) {
                                val left = if (col > 0) cur[(col - 1) * 3 + c] else 0
                                val up = prev[col * 3 + c]
                                val upLeft = if (col > 0) prev[(col - 1) * 3 + c] else 0
                                val predicted = (left + up - upLeft).coerceIn(0, 255)
                                cur[col * 3 + c] = (d[o].toInt() and 0xff) + predicted and 0xff
                                o++
                            }
                            for (col in 0 until w) px[row * w + col] = OPAQUE or (cur[col * 3] shl 16) or (cur[col * 3 + 1] shl 8) or cur[col * 3 + 2]
                            System.arraycopy(cur, 0, prev, 0, w * 3)
                        }
                    }
                    else -> throw RfbException("The desktop sent a Tight picture with a filter this app does not know ($filter).")
                }
                sink.onPixels(x, y, w, h, px)
            }
        }
    }

    private fun rgb(b: ByteArray, o: Int): Int = OPAQUE or (b[o].toInt() and 0xff shl 16) or (b[o + 1].toInt() and 0xff shl 8) or (b[o + 2].toInt() and 0xff)

    // ---- ZRLE ----

    private fun zrle(x: Int, y: Int, w: Int, h: Int) {
        checkRect(x, y, w, h)
        val len = input.s32()
        if (len < 0 || len > 64 shl 20) throw RfbException("The desktop sent a picture of an impossible size.")
        val z = ensureScratch(len)
        input.read(z, 0, len)
        val inf = zrleStream ?: Inflater().also { zrleStream = it }
        inf.setInput(z, 0, len)
        val one = ByteArray(1)
        fun need(dst: ByteArray, n: Int) {
            var got = 0
            while (got < n) {
                val r = inf.inflate(dst, got, n - got)
                if (r == 0 && (inf.needsInput() || inf.finished() || inf.needsDictionary())) throw RfbException("The desktop sent a picture that is cut short.")
                got += r
            }
        }
        fun byte(): Int {
            need(one, 1)
            return one[0].toInt() and 0xff
        }
        val three = ByteArray(3)
        // A pixel in three bytes: blue, green, red.
        fun pixel(): Int {
            need(three, 3)
            return OPAQUE or (three[2].toInt() and 0xff shl 16) or (three[1].toInt() and 0xff shl 8) or (three[0].toInt() and 0xff)
        }
        fun runLength(): Int {
            var n = 1
            while (true) {
                val b = byte()
                n += b
                if (b != 255) return n
            }
        }
        val px = ensurePixels(64 * 64)
        val palette = IntArray(128)
        var ty = 0
        while (ty < h) {
            val th = minOf(64, h - ty)
            var tx = 0
            while (tx < w) {
                val tw = minOf(64, w - tx)
                val n = tw * th
                val sub = byte()
                when {
                    sub == 0 -> {
                        if (inflated.size < n * 3) inflated = ByteArray(n * 3)
                        need(inflated, n * 3)
                        var o = 0
                        for (i in 0 until n) {
                            px[i] = OPAQUE or (inflated[o + 2].toInt() and 0xff shl 16) or (inflated[o + 1].toInt() and 0xff shl 8) or (inflated[o].toInt() and 0xff)
                            o += 3
                        }
                        sink.onPixels(x + tx, y + ty, tw, th, px)
                    }
                    sub == 1 -> sink.onFill(x + tx, y + ty, tw, th, pixel())
                    sub in 2..16 -> {
                        for (i in 0 until sub) palette[i] = pixel()
                        val bits = if (sub == 2) 1 else if (sub <= 4) 2 else 4
                        val rowBytes = (tw * bits + 7) / 8
                        if (inflated.size < rowBytes * th) inflated = ByteArray(rowBytes * th)
                        need(inflated, rowBytes * th)
                        for (row in 0 until th) for (col in 0 until tw) {
                            val bit = col * bits
                            val idx = inflated[row * rowBytes + bit / 8].toInt() and 0xff shr (8 - bits - bit % 8) and ((1 shl bits) - 1)
                            px[row * tw + col] = palette[minOf(idx, sub - 1)]
                        }
                        sink.onPixels(x + tx, y + ty, tw, th, px)
                    }
                    sub == 128 -> {
                        var i = 0
                        while (i < n) {
                            val c = pixel()
                            val run = runLength()
                            if (i + run > n) throw RfbException("The desktop sent a picture that does not fit its place.")
                            java.util.Arrays.fill(px, i, i + run, c)
                            i += run
                        }
                        sink.onPixels(x + tx, y + ty, tw, th, px)
                    }
                    sub >= 130 -> {
                        val size = sub - 128
                        for (i in 0 until size) palette[i] = pixel()
                        var i = 0
                        while (i < n) {
                            val b = byte()
                            val c = palette[minOf(b and 0x7f, size - 1)]
                            val run = if (b and 0x80 != 0) runLength() else 1
                            if (i + run > n) throw RfbException("The desktop sent a picture that does not fit its place.")
                            java.util.Arrays.fill(px, i, i + run, c)
                            i += run
                        }
                        sink.onPixels(x + tx, y + ty, tw, th, px)
                    }
                    else -> throw RfbException("The desktop sent a kind of ZRLE tile this app does not know ($sub).")
                }
                tx += 64
            }
            ty += 64
        }
    }

    // ---- the clipboard ----

    private fun cutText() {
        input.skip(3)
        val n = input.s32()
        if (n >= 0) {
            if (n > 8 shl 20) throw RfbException("The desktop sent a clipboard of an impossible size.")
            val text = String(input.bytes(n), Charsets.ISO_8859_1)
            sink.onClipboard(text.replace("\r\n", "\n"))
            return
        }
        if (n < -(8 shl 20)) throw RfbException("The desktop sent a clipboard of an impossible size.")
        val body = input.bytes(-n)
        if (body.size < 4) return
        val flags = (body[0].toInt() and 0xff shl 24) or (body[1].toInt() and 0xff shl 16) or (body[2].toInt() and 0xff shl 8) or (body[3].toInt() and 0xff)
        when {
            flags and CLIP_CAPS != 0 -> {
                serverClipboard = flags
                plainClipboard = false
                // What this side takes and gives: text, whole.
                write(Out().u8(6).u8(0).u16(0).s32(-8).s32(CLIP_CAPS or CLIP_REQUEST or CLIP_PEEK or CLIP_NOTIFY or CLIP_PROVIDE or CLIP_TEXT).s32(0).done())
            }
            flags and CLIP_NOTIFY != 0 -> {
                // Something was copied over there. Fetch it if it is text.
                if (flags and CLIP_TEXT != 0) write(Out().u8(6).u8(0).u16(0).s32(-4).s32(CLIP_REQUEST or CLIP_TEXT).done())
            }
            flags and CLIP_PEEK != 0 -> {
                val has = synchronized(sendLock) { ownClipboard != null }
                write(Out().u8(6).u8(0).u16(0).s32(-4).s32(CLIP_NOTIFY or if (has) CLIP_TEXT else 0).done())
            }
            flags and CLIP_REQUEST != 0 -> {
                if (flags and CLIP_TEXT != 0) synchronized(sendLock) { ownClipboard }?.let { provide(it) }
            }
            flags and CLIP_PROVIDE != 0 -> {
                if (flags and CLIP_TEXT == 0) return
                val inf = Inflater()
                try {
                    inf.setInput(body, 4, body.size - 4)
                    val out = ByteArrayOutputStream()
                    val buf = ByteArray(8192)
                    while (!inf.finished() && out.size() < 16 shl 20) {
                        val r = inf.inflate(buf)
                        if (r == 0 && (inf.needsInput() || inf.needsDictionary())) break
                        out.write(buf, 0, r)
                    }
                    val raw = out.toByteArray()
                    if (raw.size < 4) return
                    val len = minOf((raw[0].toInt() and 0xff shl 24) or (raw[1].toInt() and 0xff shl 16) or (raw[2].toInt() and 0xff shl 8) or (raw[3].toInt() and 0xff), raw.size - 4)
                    if (len < 0) return
                    val text = String(raw, 4, len, Charsets.UTF_8).trimEnd('\u0000').replace("\r\n", "\n")
                    sink.onClipboard(text)
                } finally {
                    inf.end()
                }
            }
        }
    }

    private fun provide(text: String) {
        val t = text.replace("\r\n", "\n").replace("\n", "\r\n").toByteArray(Charsets.UTF_8) + 0
        val plain = Out().s32(t.size).bytes(t).done()
        val def = Deflater()
        def.setInput(plain)
        def.finish()
        val z = ByteArrayOutputStream()
        val buf = ByteArray(8192)
        while (!def.finished()) z.write(buf, 0, def.deflate(buf))
        def.end()
        write(Out().u8(6).u8(0).u16(0).s32(-(4 + z.size())).s32(CLIP_PROVIDE or CLIP_TEXT).bytes(z.toByteArray()).done())
    }

    /**
     * Puts text on the desktop's clipboard. It is there when this returns, in the order of what is sent: a
     * key pressed right after pastes it.
     */
    fun setClipboard(text: String) {
        synchronized(sendLock) { ownClipboard = text }
        if (serverClipboard != 0 && serverClipboard and CLIP_PROVIDE != 0) {
            provide(text)
        } else if (serverClipboard != 0) {
            write(Out().u8(6).u8(0).u16(0).s32(-4).s32(CLIP_NOTIFY or CLIP_TEXT).done())
        } else {
            // The old way knows Latin-1 only.
            val t = ByteArray(text.length) { i -> if (text[i].code > 255) '?'.code.toByte() else text[i].code.toByte() }
            write(Out().u8(6).u8(0).u16(0).s32(t.size).bytes(t).done())
        }
    }

    // ---- what the viewer does ----

    /** Moves the pointer; [buttons] has bit 0 for the left button, 1 middle, 2 right, 7 back, 8 forward. */
    fun pointer(x: Int, y: Int, buttons: Int) {
        val px = x.coerceIn(0, maxOf(0, width - 1))
        val py = y.coerceIn(0, maxOf(0, height - 1))
        lastX = px
        lastY = py
        lastMask = buttons
        val low = buttons and 0x7f
        val high = buttons shr 7 and 3
        if (extraButtons && high != 0) {
            write(Out().u8(5).u8(low or 0x80).u16(px).u16(py).u8(high).done())
        } else {
            write(Out().u8(5).u8(low).u16(px).u16(py).done())
        }
    }

    /** Clicks of the wheel at the place the pointer is: down and right are positive. */
    fun wheel(dx: Int, dy: Int) {
        fun click(bit: Int, times: Int) = repeat(minOf(times, 20)) {
            write(Out().u8(5).u8(lastMask and 0x7f or (1 shl bit)).u16(lastX).u16(lastY).done())
            write(Out().u8(5).u8(lastMask and 0x7f).u16(lastX).u16(lastY).done())
        }
        if (dy < 0) click(3, -dy) else if (dy > 0) click(4, dy)
        if (dx < 0) click(5, -dx) else if (dx > 0) click(6, dx)
    }

    fun key(keysym: Int, down: Boolean) {
        if (keysym == 0) return
        write(Out().u8(4).u8(if (down) 1 else 0).u16(0).s32(keysym).done())
    }

    /** Asks the desktop to make its screen this size. Only where [canResize]. */
    fun requestSize(w: Int, h: Int) {
        if (!canResize) return
        write(Out().u8(251).u8(0).u16(w).u16(h).u8(1).u8(0).s32(0).u16(0).u16(0).u16(w).u16(h).s32(0).done())
    }

    /** Bytes of a message, big-endian. */
    private class Out {
        private val b = ByteArrayOutputStream(32)
        fun u8(v: Int): Out { b.write(v); return this }
        fun u16(v: Int): Out { b.write(v shr 8); b.write(v); return this }
        fun s32(v: Int): Out { b.write(v shr 24); b.write(v shr 16); b.write(v shr 8); b.write(v); return this }
        fun bytes(v: ByteArray): Out { b.write(v, 0, v.size); return this }
        fun done(): ByteArray = b.toByteArray()
    }

    companion object {
        const val ENC_RAW = 0
        const val ENC_COPYRECT = 1
        const val ENC_TIGHT = 7
        const val ENC_ZRLE = 16
        const val ENC_H264 = 50
        /** The daemon's own: "VP8 " as a number. Its rectangles look like the H.264 ones. */
        const val ENC_VP8 = 0x56503820

        const val PSEUDO_JPEG_QUALITY_0 = -32
        const val PSEUDO_COMPRESS_0 = -256
        const val PSEUDO_DESKTOP_SIZE = -223
        const val PSEUDO_LAST_RECT = -224
        const val PSEUDO_CURSOR = -239
        const val PSEUDO_EXT_DESKTOP_SIZE = -308
        const val PSEUDO_FENCE = -312
        const val PSEUDO_CONTINUOUS = -313
        const val PSEUDO_EXT_MOUSE = -316
        const val PSEUDO_EXT_CLIPBOARD = -1063131698 // 0xc0a1e5ce

        private const val FENCE_BLOCK_BEFORE = 1
        private const val FENCE_BLOCK_AFTER = 2
        private const val FENCE_REQUEST = 1 shl 31

        private const val CLIP_TEXT = 1
        private const val CLIP_CAPS = 1 shl 24
        private const val CLIP_REQUEST = 1 shl 25
        private const val CLIP_PEEK = 1 shl 26
        private const val CLIP_NOTIFY = 1 shl 27
        private const val CLIP_PROVIDE = 1 shl 28

        private const val OPAQUE = 0xFF000000.toInt()

        /** Mouse buttons as [pointer] takes them. */
        const val BUTTON_LEFT = 1
        const val BUTTON_MIDDLE = 2
        const val BUTTON_RIGHT = 4
        const val BUTTON_BACK = 1 shl 7
        const val BUTTON_FORWARD = 1 shl 8
    }
}
