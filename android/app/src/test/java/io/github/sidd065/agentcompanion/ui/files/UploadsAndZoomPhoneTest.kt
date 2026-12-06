package io.github.sidd065.agentcompanion.ui.files

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.net.Uri
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.click
import androidx.compose.ui.test.doubleClick
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performTouchInput
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.ui.PhoneScreenTestBase
import io.github.sidd065.agentcompanion.ui.TestDaemon
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

/**
 * Files between the phone and a computer, as someone sees them: an upload says how far it has got, and a
 * picture zoomed into is shown at the size it has.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class UploadsAndZoomPhoneTest : PhoneScreenTestBase() {

    companion object {
        private lateinit var shared: TestDaemon

        @JvmStatic
        @BeforeClass
        fun startDaemon() { shared = TestDaemon.start() }

        @JvmStatic
        @AfterClass
        fun stopDaemon() { shared.stop() }
    }

    override val daemon: TestDaemon get() = shared

    @After
    fun forgetTransfers() = FileTransfer.resetForTests()

    private fun until(what: String, timeoutMs: Long, cond: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (!cond()) {
            if (System.currentTimeMillis() > deadline) throw AssertionError("gave up waiting for: $what")
            Thread.sleep(20)
        }
    }

    private fun phoneFile(name: String, bytes: Int): File =
        File(app.cacheDir, name).apply { writeBytes(ByteArray(bytes) { (it % 251).toByte() }) }

    private fun exists(text: String) = composeRule.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()

    @Test
    fun anUpload_saysHowFarItHasGot_andWhatArrived() {
        val conn = connect()
        try {
            val f = phoneFile("big.bin", 6 shl 20)
            val dir = File(daemon.work, "up-${System.nanoTime()}").apply { mkdirs() }
            val seen = mutableListOf<UploadTask>()
            val watch = CoroutineScope(Dispatchers.Default).launch {
                FileTransfer.uploads.collect { l -> l.firstOrNull()?.let { synchronized(seen) { seen += it } } }
            }
            FileTransfer.startUploads(app, conn, listOf(Uri.fromFile(f)), dir.absolutePath)
            until("the upload to arrive", 60_000) { FileTransfer.uploads.value.firstOrNull()?.status == UploadStatus.Done }
            watch.cancel()
            assertArrayEquals("what arrived is what was sent", f.readBytes(), File(dir, "big.bin").readBytes())
            val along = synchronized(seen) { seen.filter { it.status == UploadStatus.Running && it.doneBytes in 1 until it.totalBytes } }
            assertTrue("how far it had got was said along the way: ${seen.map { it.doneBytes }}", along.size >= 3)
            assertEquals(6L shl 20, seen.last().totalBytes)

            // What the Files tab shows of it.
            composeRule.setContent {
                Harness {
                    val ups by FileTransfer.uploads.collectAsState()
                    ups.groupBy { it.batch }.values.lastOrNull()?.let { UploadStatusBanner(it, onCancel = {}, onDismiss = {}) }
                }
            }
            waitFor("word that it arrived") { exists("Uploaded big.bin") }
        } finally {
            conn.close()
        }
    }

    @Test
    fun anUpload_goesOn_whenTheConnectionDropsUnderIt() {
        // Switching apps: the phone may cut the app's network, and on its return the app finds the connection
        // dead and makes a new one. The upload waits for it and goes on where it was.
        val conn = connect()
        try {
            val f = phoneFile("through.bin", 40 shl 20)
            val dir = File(daemon.work, "drop-${System.nanoTime()}").apply { mkdirs() }
            FileTransfer.startUploads(app, conn, listOf(Uri.fromFile(f)), dir.absolutePath)
            until("the upload to be under way", 30_000) { (FileTransfer.uploads.value.firstOrNull()?.doneBytes ?: 0L) > 0L }
            daemon.pause()
            try {
                conn.rpc.resume() // back in front: the connection is checked, gets no answer, and is given up
                until("the connection to be given up", 15_000) { conn.rpc.state.value !is ConnState.Connected }
                Thread.sleep(1_000)
                assertEquals(UploadStatus.Running, FileTransfer.uploads.value.first().status)
            } finally {
                daemon.unpause()
            }
            until("the upload to end", 120_000) { FileTransfer.uploads.value.firstOrNull()?.finished == true }
            val t = FileTransfer.uploads.value.first()
            assertEquals("it arrived (${t.error})", UploadStatus.Done, t.status)
            assertArrayEquals("what arrived is what was sent", f.readBytes(), File(dir, "through.bin").readBytes())
            assertTrue("no part is left behind: ${dir.list()?.toList()}", dir.list()!!.none { it.contains(".upload-") })
        } finally {
            runCatching { daemon.unpause() }
            conn.close()
        }
    }

    @Test
    fun anUploadUnderWay_isShownWithItsSizeSpeedAndPlace_andCanBeStopped() {
        // The banner while a batch is under way.
        val now = System.currentTimeMillis()
        val batch = listOf(
            UploadTask(1, 9, "h", "/srv/in", "one.pdf", totalBytes = 1L shl 20, doneBytes = 1L shl 20, status = UploadStatus.Done),
            UploadTask(2, 9, "h", "/srv/in", "two.mov", totalBytes = 10L shl 20, doneBytes = 5L shl 19, status = UploadStatus.Running, startedAt = now - 1_000),
            UploadTask(3, 9, "h", "/srv/in", "three.zip", status = UploadStatus.Queued),
        )
        var cancelled = false
        composeRule.setContent { Harness { UploadStatusBanner(batch, onCancel = { cancelled = true }, onDismiss = {}) } }
        waitFor("the banner") { exists("Uploading two.mov · 25%") }
        assertTrue(textsOnScreen(), exists("2.5 MB of 10.0 MB") && exists("MB/s") && exists("file 2 of 3"))
        assertTrue(composeRule.onAllNodesWithTag("upload-progress").fetchSemanticsNodes().isNotEmpty())
        saveShot("upload-banner.png")
        composeRule.onNodeWithTag("upload-cancel").assertExistsAndClick()
        assertTrue(cancelled)

        // Stopped for real: nothing is left on the computer, not even part of it.
        val conn = connect()
        try {
            val f = phoneFile("huge.bin", 40 shl 20)
            val dir = File(daemon.work, "stop-${System.nanoTime()}").apply { mkdirs() }
            val id = FileTransfer.startUploads(app, conn, listOf(Uri.fromFile(f)), dir.absolutePath)
            until("the upload to be under way", 30_000) { (FileTransfer.uploads.value.firstOrNull()?.doneBytes ?: 0L) > 0L }
            FileTransfer.cancelUploads(id)
            until("the upload to be stopped", 10_000) { FileTransfer.uploads.value.firstOrNull()?.status == UploadStatus.Cancelled }
            until("the computer to have let go of the part it had", 10_000) { dir.listFiles().isNullOrEmpty() }
            assertFalse(File(dir, "huge.bin").exists())
        } finally {
            conn.close()
        }
    }

    private fun androidx.compose.ui.test.SemanticsNodeInteraction.assertExistsAndClick() {
        assertExists()
        performTouchInput { click() }
        settle()
    }

    @Test
    fun aPictureZoomedInto_isShownAtTheSizeItHas() {
        connect()
        // A picture larger than the phone's screen: 2400 x 1600, with a grid in it.
        val bmp = Bitmap.createBitmap(2400, 1600, Bitmap.Config.ARGB_8888)
        Canvas(bmp).apply {
            drawColor(Color.WHITE)
            val p = Paint().apply { color = Color.BLACK }
            for (x in 0 until 2400 step 40) drawRect(x.toFloat(), 0f, x + 2f, 1600f, p)
        }
        val file = File(daemon.work, "big-picture.png")
        file.outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }

        composeRule.setContent { Harness { FileScreen(path = file.absolutePath, startEditing = false) } }
        fun shown() = composeRule.onAllNodesWithTag("zoomable-image").fetchSemanticsNodes().firstOrNull()
            ?.config?.getOrNull(SemanticsProperties.StateDescription).orEmpty()
        waitFor("the picture", timeoutMs = 30_000) { shown().isNotEmpty() }
        val first = shown()
        assertTrue("at first at about the size of the screen, not $first", first.substringBefore('x').toInt() < 2400)

        composeRule.onNodeWithTag("zoomable-image").performTouchInput { doubleClick() }
        waitFor("the picture at the size it has", timeoutMs = 30_000) { shown() == "2400x1600" }
        saveShot("zoomed-picture.png")
    }
}
