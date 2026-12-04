package io.github.sidd065.agentcompanion.ui.desktop

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Matrix
import android.graphics.Paint
import android.media.MediaCodec
import android.media.MediaCodecList
import android.media.MediaFormat
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.util.Log
import android.view.Surface
import io.github.sidd065.agentcompanion.desktop.DesktopDisplay
import io.github.sidd065.agentcompanion.desktop.VideoCodec
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

/**
 * Where the pictures of a remote desktop are kept and decoded on the device.
 *
 * Pictures come in one of two ways, and a desktop may change from one to the other:
 *
 *  - as video (H.264 or VP8), which the device's own decoder turns into pictures on a surface that the view
 *    hands over ([setSurface]): nothing of it passes through this app's memory;
 *  - as rectangles of pixels or JPEG, which are put together here in a bitmap that the view draws ([draw]).
 */
class DesktopRenderer : DesktopDisplay {
    private val lock = Any()

    @Volatile var width = 0
        private set
    @Volatile var height = 0
        private set

    /** The pictures come as video, shown on the surface. Otherwise they are in the bitmap. */
    @Volatile var videoShown = false
        private set

    /** Something of the desktop has been shown yet. */
    @Volatile var hasPicture = false
        private set

    /** The pointer's shape where the viewer is to draw it, and where in it the pointer's tip is. */
    @Volatile var cursor: Bitmap? = null
        private set
    @Volatile var cursorHotX = 0
        private set
    @Volatile var cursorHotY = 0
        private set

    /** Called (on any thread) when there is something new to draw. */
    @Volatile var onChanged: (() -> Unit)? = null

    /** Called (on any thread) when the size of the screen, the kind of picture or the pointer's shape changed. */
    @Volatile var onGeometry: (() -> Unit)? = null

    /** Called (on any thread) when video arrives and cannot be shown yet: whoever can should ask for it afresh. */
    @Volatile var onNeedRefresh: (() -> Unit)? = null

    private var bitmap: Bitmap? = null
    private var canvas: Canvas? = null
    private val fillPaint = Paint()
    private val drawPaint = Paint(Paint.FILTER_BITMAP_FLAG)
    private var copyBuf = IntArray(0)

    private var surface: Surface? = null
    private var decoder: VideoDecoder? = null
    private var waitingForKey = false
    private var starved = false // video arrived while there was no surface to show it on
    private var askedRefreshAt = 0L

    /** Video frames shown since the connection began: for tests and the curious. */
    @Volatile var videoFrames = 0
        private set

    override fun videoCodecs(): List<VideoCodec> = supportedVideo

    /** The surface video is shown on, or null when it is gone (the app is not on screen). */
    fun setSurface(s: Surface?) {
        val ask: Boolean
        synchronized(lock) {
            if (surface === s) return
            decoder?.release()
            decoder = null
            surface = s
            waitingForKey = true
            ask = s != null && (videoShown || starved)
            starved = false
        }
        // A video only starts at a picture that needs none before it: ask for one.
        if (ask) onNeedRefresh?.invoke()
    }

    override fun resize(width: Int, height: Int) {
        synchronized(lock) {
            if (width == this.width && height == this.height && (bitmap != null || videoShown)) return
            this.width = width
            this.height = height
            bitmap?.recycle()
            bitmap = null
            canvas = null
        }
        onGeometry?.invoke()
    }

    private fun software(): Bitmap? {
        var b = bitmap
        if (b == null && width > 0 && height > 0) {
            b = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
            b.eraseColor(0xFF000000.toInt())
            bitmap = b
            canvas = Canvas(b)
        }
        if (videoShown) {
            videoShown = false
            decoder?.release()
            decoder = null
            onGeometry?.invoke()
        }
        hasPicture = true
        return b
    }

    override fun pixels(x: Int, y: Int, w: Int, h: Int, pixels: IntArray) {
        synchronized(lock) { software()?.setPixels(pixels, 0, w, x, y, w, h) }
    }

    override fun fill(x: Int, y: Int, w: Int, h: Int, color: Int) {
        synchronized(lock) {
            software() ?: return
            fillPaint.color = color
            canvas?.drawRect(x.toFloat(), y.toFloat(), (x + w).toFloat(), (y + h).toFloat(), fillPaint)
        }
    }

    override fun copy(srcX: Int, srcY: Int, x: Int, y: Int, w: Int, h: Int) {
        synchronized(lock) {
            val b = software() ?: return
            if (srcX + w > b.width || srcY + h > b.height || x + w > b.width || y + h > b.height) return
            if (copyBuf.size < w * h) copyBuf = IntArray(w * h)
            b.getPixels(copyBuf, 0, w, srcX, srcY, w, h)
            b.setPixels(copyBuf, 0, w, x, y, w, h)
        }
    }

    override fun jpeg(x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int) {
        val tile = BitmapFactory.decodeByteArray(data, offset, length) ?: return
        synchronized(lock) {
            software() ?: return
            // (A tile at the edge of a screen with an odd size is one pixel larger than its place: only its place is drawn.)
            canvas?.save()
            canvas?.clipRect(x, y, x + w, y + h)
            canvas?.drawBitmap(tile, x.toFloat(), y.toFloat(), null)
            canvas?.restore()
        }
        tile.recycle()
    }

    override fun video(codec: VideoCodec, x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int, reset: Boolean): Boolean {
        val geometry: Boolean
        val d: VideoDecoder
        synchronized(lock) {
            val s = surface
            if (s == null || !s.isValid) {
                // Nowhere to show it. When there is, a fresh start is asked for.
                waitingForKey = true
                starved = true
                return true
            }
            var cur = decoder
            if (reset || cur == null || cur.codec != codec || cur.width != w || cur.height != h) {
                if (!reset) {
                    // In the middle of a video, with nothing to continue from.
                    askRefresh()
                    return true
                }
                cur?.release()
                cur = try {
                    VideoDecoder(codec, w, h, s) { videoFrames++; onChanged?.invoke() }
                } catch (e: Exception) {
                    Log.w("Desktop", "no ${codec.mime} decoder: $e")
                    decoder = null
                    return false
                }
                decoder = cur
                waitingForKey = false
            } else if (waitingForKey) {
                askRefresh()
                return true
            }
            geometry = !videoShown
            videoShown = true
            hasPicture = true
            d = cur
        }
        if (geometry) onGeometry?.invoke()
        if (!d.decode(data, offset, length)) {
            // Taken away meanwhile (the surface went): not the decoder's fault.
            if (d.isReleased) return true
            synchronized(lock) {
                if (decoder === d) {
                    d.release()
                    decoder = null
                }
            }
            // A decoder that was working and stopped is started again; one that never made a picture is given up on.
            if (d.framesOut == 0) return false
            askRefresh()
        }
        return true
    }

    private fun askRefresh() {
        val now = System.currentTimeMillis()
        if (now - askedRefreshAt < 1500) return
        askedRefreshAt = now
        onNeedRefresh?.invoke()
    }

    override fun cursor(w: Int, h: Int, hotX: Int, hotY: Int, pixels: IntArray?) {
        cursor = if (w > 0 && h > 0 && pixels != null) Bitmap.createBitmap(pixels, w, h, Bitmap.Config.ARGB_8888) else null
        cursorHotX = hotX
        cursorHotY = hotY
        onGeometry?.invoke()
    }

    override fun present() {
        onChanged?.invoke()
    }

    override fun disconnected() {
        synchronized(lock) {
            decoder?.release()
            decoder = null
            waitingForKey = true
        }
    }

    /** Lets go of everything. */
    fun release() {
        synchronized(lock) {
            decoder?.release()
            decoder = null
            surface = null
            bitmap?.recycle()
            bitmap = null
            canvas = null
        }
    }

    /** Draws the bitmap (when the pictures are not video) with [matrix] taking the remote screen to the view. */
    fun draw(target: Canvas, matrix: Matrix) {
        if (videoShown) return
        synchronized(lock) {
            val b = bitmap ?: return
            target.drawBitmap(b, matrix, drawPaint)
        }
    }

    /** The colour of a place on the remote screen as the bitmap has it, for tests. */
    fun pixelAt(x: Int, y: Int): Int = synchronized(lock) {
        val b = bitmap ?: return 0
        if (x < 0 || y < 0 || x >= b.width || y >= b.height) 0 else b.getPixel(x, y)
    }

    companion object {
        /** The video this device has decoders for. */
        val supportedVideo: List<VideoCodec> by lazy {
            runCatching {
                val list = MediaCodecList(MediaCodecList.REGULAR_CODECS)
                VideoCodec.entries.filter { c ->
                    list.findDecoderForFormat(MediaFormat.createVideoFormat(c.mime, 1280, 720)) != null
                }
            }.getOrDefault(emptyList())
        }
    }
}

/** One video decoder of the device, showing its pictures on a surface as soon as they are decoded. */
internal class VideoDecoder(val codec: VideoCodec, val width: Int, val height: Int, surface: Surface, private val onFrame: () -> Unit) {
    private val mc: MediaCodec = MediaCodec.createDecoderByType(codec.mime)
    private val free = LinkedBlockingQueue<Int>()
    private val thread = HandlerThread("desktop-video").apply { start() }
    @Volatile private var failed = false
    @Volatile private var released = false
    val isReleased: Boolean get() = released
    @Volatile var framesOut = 0
        private set

    init {
        try {
            val format = MediaFormat.createVideoFormat(codec.mime, width, height)
            format.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, maxOf(1 shl 20, width * height))
            // Show each picture when it is decoded: this is a screen somebody is working on, not a film.
            if (Build.VERSION.SDK_INT >= 30) format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
            format.setInteger(MediaFormat.KEY_PRIORITY, 0)
            mc.setCallback(object : MediaCodec.Callback() {
                override fun onInputBufferAvailable(c: MediaCodec, index: Int) {
                    free.offer(index)
                }

                override fun onOutputBufferAvailable(c: MediaCodec, index: Int, info: MediaCodec.BufferInfo) {
                    if (released) return
                    val picture = info.flags and (MediaCodec.BUFFER_FLAG_END_OF_STREAM or MediaCodec.BUFFER_FLAG_CODEC_CONFIG) == 0
                    runCatching { c.releaseOutputBuffer(index, picture) }
                    if (picture) {
                        framesOut++
                        onFrame()
                    }
                }

                override fun onError(c: MediaCodec, e: MediaCodec.CodecException) {
                    Log.w("Desktop", "decoder: $e")
                    failed = true
                }

                override fun onOutputFormatChanged(c: MediaCodec, format: MediaFormat) {}
            }, Handler(thread.looper))
            mc.configure(format, surface, null, 0)
            mc.start()
        } catch (e: Exception) {
            release()
            throw e
        }
    }

    /**
     * Hands one picture to the decoder. Waits while the decoder has no room: the pictures that follow then
     * wait too, which is what tells the other end to send fewer. False when the decoder does not work.
     */
    fun decode(data: ByteArray, offset: Int, length: Int): Boolean {
        if (failed || released) return false
        val index = try {
            free.poll(2, TimeUnit.SECONDS)
        } catch (e: InterruptedException) {
            Thread.currentThread().interrupt()
            return true
        } ?: return false
        return try {
            val buf = mc.getInputBuffer(index) ?: return false
            if (length > buf.capacity()) return false
            buf.clear()
            buf.put(data, offset, length)
            mc.queueInputBuffer(index, 0, length, System.nanoTime() / 1000, 0)
            true
        } catch (e: Exception) {
            Log.w("Desktop", "decode: $e")
            false
        }
    }

    fun release() {
        if (released) return
        released = true
        runCatching { mc.stop() }
        runCatching { mc.release() }
        thread.quitSafely()
    }
}
