package io.github.sidd065.agentcompanion.desktop

import io.github.sidd065.agentcompanion.core.AppJson
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.SecureSocket
import io.github.sidd065.agentcompanion.net.decode
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

/** What a computer says about its graphical desktop (the daemon's desktop.info). */
@Serializable
data class DesktopInfo(
    val available: Boolean = false,
    val kind: String = "",
    val name: String = "",
    val locked: Boolean = false,
    val canUnlock: Boolean = false,
    val video: String = "",
    val resizable: Boolean = false,
    val ownScreen: Boolean = false,
    val viewers: Int = 0,
    val problem: String = "",
    val hint: String = "",
)

/** The capability a daemon announces when it knows about desktops at all. */
const val CAP_DESKTOP = "desktop"

enum class DesktopPhase {
    /** Asking the computer what it has. */
    Asking,
    /** It has no desktop to show (none, switched off, something missing). */
    Unavailable,
    /** Its screen is locked. */
    Locked,
    Connecting,
    /** Pictures arrive. */
    Live,
    /** The connection broke; it is being made again. */
    Lost,
    /** The desktop ended it (the session ended, the screen was locked at the computer). */
    Ended,
}

data class DesktopStats(val fps: Double, val kbps: Int, val rttMs: Int)

data class ScreenSize(val width: Int, val height: Int)

/** The picture qualities a daemon knows, with what to call them. */
val DESKTOP_QUALITIES = listOf("high" to "Sharp", "balanced" to "Balanced", "low" to "Data saver")

/** The same choice in the figure a VNC server understands (0 worst to 9 best). */
fun desktopJpegQuality(quality: String): Int = when (quality) {
    "high" -> 9
    "low" -> 4
    else -> 7
}

/** Where the pictures of a desktop go. Called on the session's reading thread, in order. */
interface DesktopDisplay {
    fun resize(width: Int, height: Int)
    fun pixels(x: Int, y: Int, w: Int, h: Int, pixels: IntArray)
    fun fill(x: Int, y: Int, w: Int, h: Int, color: Int)
    fun copy(srcX: Int, srcY: Int, x: Int, y: Int, w: Int, h: Int)
    fun jpeg(x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int)

    /** Returns false when the picture could not be decoded: the session then asks for pictures without video. */
    fun video(codec: VideoCodec, x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int, reset: Boolean): Boolean

    /** The pointer's shape, or a width of 0 when the pictures show the pointer. */
    fun cursor(w: Int, h: Int, hotX: Int, hotY: Int, pixels: IntArray?)

    /** An update is complete. */
    fun present()

    /** The connection is over: whatever decodes can be let go of. The last picture may stay. */
    fun disconnected()

    /** The kinds of video this display can decode, the preferred first. */
    fun videoCodecs(): List<VideoCodec>
}

/**
 * One look at one computer's desktop: asks what there is, connects, keeps the connection (and makes it again
 * when it breaks), and passes on what the user does. The screen that shows it reads the flows.
 */
class DesktopSession(
    private val conn: HostConnection,
    private val display: DesktopDisplay,
    quality: String = "balanced",
    /** Called on some thread when text was copied on the desktop. */
    private val onClipboard: (String) -> Unit = {},
) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    private val _phase = MutableStateFlow(DesktopPhase.Asking)
    val phase: StateFlow<DesktopPhase> = _phase
    private val _info = MutableStateFlow<DesktopInfo?>(null)
    val info: StateFlow<DesktopInfo?> = _info
    private val _message = MutableStateFlow("")
    val message: StateFlow<String> = _message
    private val _hint = MutableStateFlow("")
    val hint: StateFlow<String> = _hint
    private val _screen = MutableStateFlow<ScreenSize?>(null)
    val screen: StateFlow<ScreenSize?> = _screen
    private val _encoder = MutableStateFlow("")
    val encoder: StateFlow<String> = _encoder
    private val _stats = MutableStateFlow<DesktopStats?>(null)
    val stats: StateFlow<DesktopStats?> = _stats
    private val _quality = MutableStateFlow(quality)
    val quality: StateFlow<String> = _quality
    private val _unlocking = MutableStateFlow(false)
    val unlocking: StateFlow<Boolean> = _unlocking

    /** The desktop takes the size its viewer asks for (as far as is known). */
    val resizable: Boolean get() = rfb?.canResize == true

    @Volatile private var socket: SecureSocket? = null
    @Volatile private var rfb: RfbClient? = null
    @Volatile private var smoothScroll = false
    @Volatile private var wantW = 0
    @Volatile private var wantH = 0
    @Volatile private var closed = false
    @Volatile private var paused = false
    @Volatile private var noVideo = false
    /** The lock screen was taken away from here; coming back to the app takes it away again without asking. */
    @Volatile private var unlockedHere = false
    @Volatile private var returning = false
    private var attempt: Job? = null
    private var tries = 0
    private var generation = 0
    private var wheelX = 0f
    private var wheelY = 0f
    private var buttons = 0
    private var pointerX = 0
    private var pointerY = 0

    private val hostName: String get() = conn.config.label

    /** Begins. [width] and [height] are what the screen should measure where it can be made to measure. */
    fun start(width: Int, height: Int) {
        wantW = width
        wantH = height
        // A screen that could not be shown and can be now is shown without being asked again.
        scope.launch {
            conn.desktop.collect { news ->
                if (news == null || closed) return@collect
                val now = _phase.value
                if (news.available && (now == DesktopPhase.Locked || now == DesktopPhase.Unavailable)) {
                    retryNow()
                } else if (!news.available && news.locked && (now == DesktopPhase.Ended || now == DesktopPhase.Unavailable)) {
                    _info.value = news
                    _phase.value = DesktopPhase.Locked
                    _message.value = news.problem.ifBlank { "The screen of $hostName is locked." }
                    _hint.value = ""
                }
            }
        }
        connect(0)
    }

    /** Tries again now, whatever it was waiting for. */
    fun retryNow() {
        tries = 0
        connect(0)
    }

    /**
     * The app is no longer on the screen: nobody looks, so nothing is sent. The computer lets go of the screen
     * a moment later (and locks it again if it was unlocked from here).
     */
    fun pause() {
        if (closed || paused) return
        paused = true
        synchronized(this) {
            attempt?.cancel()
            generation++
        }
        scope.launch {
            drop()
            display.disconnected()
        }
    }

    /** The app is back. */
    fun resume() {
        if (closed || !paused) return
        paused = false
        returning = true
        retryNow()
    }

    private fun connect(afterMs: Long) {
        if (closed || paused) return
        val mine = synchronized(this) {
            attempt?.cancel()
            ++generation
        }
        attempt = scope.launch {
            if (afterMs > 0) delay(afterMs)
            drop()
            // The pictures need the computer; wait for it rather than fail against a closed door.
            if (conn.rpc.state.value !is ConnState.Connected) {
                _phase.value = DesktopPhase.Lost
                _message.value = "No connection to $hostName."
                conn.rpc.state.first { it is ConnState.Connected }
            }
            if (_phase.value != DesktopPhase.Lost) _phase.value = DesktopPhase.Asking
            val about = try {
                conn.rpc.call("desktop.info", timeoutMs = 20_000).decode(DesktopInfo.serializer())
            } catch (e: Exception) {
                if (!current(mine)) return@launch
                _phase.value = DesktopPhase.Lost
                _message.value = "Could not ask $hostName about its desktop: ${e.message}"
                again(mine)
                return@launch
            }
            if (!current(mine)) return@launch
            _info.value = about
            val back = returning
            returning = false
            if (!about.available && about.locked && about.canUnlock && back && unlockedHere) {
                // Locked again while the app was away, as it should be. Its user is back.
                val ok = runCatching { conn.rpc.call("desktop.unlock", timeoutMs = 30_000) }.isSuccess
                if (!current(mine)) return@launch
                if (ok) {
                    connect(0)
                    return@launch
                }
            }
            if (!about.available) {
                _phase.value = if (about.locked) DesktopPhase.Locked else DesktopPhase.Unavailable
                _message.value = about.problem.ifBlank { if (about.locked) "The screen of $hostName is locked." else "$hostName has no desktop to show." }
                _hint.value = about.hint
                return@launch
            }
            if (_phase.value != DesktopPhase.Lost) _phase.value = DesktopPhase.Connecting
            open(mine)
        }
    }

    private fun current(gen: Int) = !closed && synchronized(this) { generation == gen }

    private fun again(gen: Int) {
        if (!current(gen)) return
        val wait = minOf(15_000L, 500L shl tries.coerceAtMost(5))
        tries++
        connect(wait)
    }

    private fun open(gen: Int) {
        // (Set and read on different threads: the reading thread, the connection's, the screen's.)
        val ended = java.util.concurrent.atomic.AtomicBoolean(false)
        val live = java.util.concurrent.atomic.AtomicBoolean(false)
        val failure = java.util.concurrent.atomic.AtomicReference<String?>(null)
        val hello = buildJsonObject { put("purpose", "desktop") }
        socket = conn.openSocket(hello, object : SecureSocket.Listener {
            override fun onOpen(socket: SecureSocket, reply: JsonObject) {
                if (!current(gen)) {
                    socket.close()
                    return
                }
                socket.sendText(buildJsonObject { put("type", "start"); put("width", wantW); put("height", wantH); put("quality", _quality.value) }.toString())
                val client = RfbClient(
                    send = { socket.sendBinary(it) },
                    sink = object : RfbSink {
                        override fun onInit(width: Int, height: Int, name: String) {
                            display.resize(width, height)
                            _screen.value = ScreenSize(width, height)
                        }

                        override fun onResize(width: Int, height: Int) {
                            display.resize(width, height)
                            _screen.value = ScreenSize(width, height)
                        }

                        override fun onPixels(x: Int, y: Int, w: Int, h: Int, pixels: IntArray) = display.pixels(x, y, w, h, pixels)
                        override fun onFill(x: Int, y: Int, w: Int, h: Int, color: Int) = display.fill(x, y, w, h, color)
                        override fun onCopy(srcX: Int, srcY: Int, x: Int, y: Int, w: Int, h: Int) = display.copy(srcX, srcY, x, y, w, h)
                        override fun onJpeg(x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int) = display.jpeg(x, y, w, h, data, offset, length)

                        override fun onVideo(codec: VideoCodec, x: Int, y: Int, w: Int, h: Int, data: ByteArray, offset: Int, length: Int, reset: Boolean) {
                            if (noVideo) return
                            if (!display.video(codec, x, y, w, h, data, offset, length, reset)) {
                                // This device cannot show the video after all: once more, with pictures it can show.
                                noVideo = true
                                if (current(gen)) connect(0)
                            }
                        }

                        override fun onCursor(w: Int, h: Int, hotX: Int, hotY: Int, pixels: IntArray?) = display.cursor(w, h, hotX, hotY, pixels)

                        override fun onUpdateEnd() {
                            display.present()
                            if (current(gen) && live.compareAndSet(false, true)) {
                                tries = 0
                                _phase.value = DesktopPhase.Live
                                _message.value = ""
                                _hint.value = ""
                            }
                        }

                        override fun onClipboard(text: String) {
                            if (current(gen)) onClipboard.invoke(text)
                        }

                        override fun onClosed(error: String?) {
                            if (error != null && current(gen) && !ended.get()) {
                                failure.set(error)
                                socket.close()
                            }
                        }
                    },
                    options = RfbOptions(video = if (noVideo) emptyList() else display.videoCodecs(), jpegQuality = desktopJpegQuality(_quality.value)),
                )
                rfb = client
                client.start()
            }

            override fun onBinary(bytes: ByteArray) {
                rfb?.feed(bytes)
            }

            override fun onText(text: String) {
                if (!current(gen)) return
                val m = runCatching { AppJson.parseToJsonElement(text).jsonObject }.getOrNull() ?: return
                fun str(k: String) = m[k]?.jsonPrimitive?.content.orEmpty()
                when (str("type")) {
                    "ready" -> smoothScroll = m["smoothScroll"]?.jsonPrimitive?.booleanOrNull == true
                    "encoder" -> _encoder.value = str("name")
                    "stats" -> _stats.value = DesktopStats(
                        fps = m["fps"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
                        kbps = m["kbps"]?.jsonPrimitive?.intOrNull ?: 0,
                        rttMs = m["rttMs"]?.jsonPrimitive?.intOrNull ?: 0,
                    )
                    "error", "ended" -> {
                        ended.set(true)
                        val locked = m["locked"]?.jsonPrimitive?.booleanOrNull == true
                        _phase.value = if (locked) DesktopPhase.Locked else DesktopPhase.Ended
                        _message.value = str("message")
                        _hint.value = if (str("type") == "error") str("hint") else ""
                        if (locked) _info.value = (_info.value ?: DesktopInfo()).copy(available = false, locked = true, canUnlock = _info.value?.canUnlock ?: true)
                    }
                }
            }

            override fun onClosed(error: String?) {
                if (!current(gen)) return
                rfb?.close()
                display.disconnected()
                if (ended.get()) return
                _phase.value = DesktopPhase.Lost
                _stats.value = null
                _message.value = failure.get()
                    ?: if (live.get()) "The connection to the desktop of $hostName was lost."
                    else "Could not reach the desktop of $hostName" + (error?.let { ": $it" } ?: ".")
                again(gen)
            }
        })
    }

    private fun drop() {
        rfb?.close()
        rfb = null
        socket?.close()
        socket = null
        smoothScroll = false
        buttons = 0
        _stats.value = null
    }

    /** Asks the computer to take its lock screen away, and looks again. It locks again when the viewer has left. */
    fun unlock(onError: (String) -> Unit) {
        if (_unlocking.value) return
        _unlocking.value = true
        scope.launch {
            try {
                conn.rpc.call("desktop.unlock", timeoutMs = 30_000)
                unlockedHere = true
                retryNow()
            } catch (e: Exception) {
                onError("Could not unlock the screen: ${e.message}")
            } finally {
                _unlocking.value = false
            }
        }
    }

    /** The end of the look. */
    fun close() {
        closed = true
        scope.launch(Dispatchers.Default) {
            drop()
            display.disconnected()
        }.invokeOnCompletion { scope.cancel() }
    }

    // ---- what the user does ----

    /** Moves the pointer to a place on the remote screen, with the buttons as they are. */
    fun pointerTo(x: Int, y: Int) {
        pointerX = x
        pointerY = y
        rfb?.pointer(x, y, buttons)
    }

    /** Presses or lets go of mouse buttons (the RfbClient.BUTTON_ values) where the pointer is. */
    fun button(mask: Int, down: Boolean) {
        buttons = if (down) buttons or mask else buttons and mask.inv()
        rfb?.pointer(pointerX, pointerY, buttons)
    }

    /** The buttons as a whole, for a mouse that reports them that way. */
    fun buttons(mask: Int) {
        if (mask == buttons) return
        buttons = mask
        rfb?.pointer(pointerX, pointerY, buttons)
    }

    fun click(mask: Int) {
        button(mask, true)
        button(mask, false)
    }

    /**
     * Scrolls where the pointer is, by a distance in the remote screen's pixels (down and right positive).
     * Where the desktop takes a finger's scrolling, it gets that; elsewhere the distance becomes clicks of
     * the wheel.
     */
    fun scroll(dx: Float, dy: Float) {
        if (dx == 0f && dy == 0f) return
        if (smoothScroll) {
            socket?.sendText("""{"type":"scroll","dx":$dx,"dy":$dy}""")
            return
        }
        wheelX += dx
        wheelY += dy
        val stepsX = (wheelX / WHEEL_STEP).toInt()
        val stepsY = (wheelY / WHEEL_STEP).toInt()
        wheelX -= stepsX * WHEEL_STEP
        wheelY -= stepsY * WHEEL_STEP
        if (stepsX != 0 || stepsY != 0) rfb?.wheel(stepsX, stepsY)
    }

    /** Whole clicks of a mouse's wheel. */
    fun wheel(dx: Int, dy: Int) {
        rfb?.wheel(dx, dy)
    }

    fun key(keysym: Int, down: Boolean) {
        rfb?.key(keysym, down)
    }

    /** Presses and lets go of one key. */
    fun tapKey(keysym: Int) {
        key(keysym, true)
        key(keysym, false)
    }

    /** Presses keys in order and lets go of them in reverse: a combination. */
    fun combo(keys: List<Int>) {
        keys.forEach { key(it, true) }
        keys.asReversed().forEach { key(it, false) }
    }

    /** Types text, with [held] keys (Ctrl, Alt…) down around every character. */
    fun type(text: String, held: List<Int> = emptyList()) {
        var i = 0
        while (i < text.length) {
            val cp = text.codePointAt(i)
            i += Character.charCount(cp)
            val sym = Keysym.ofChar(cp)
            if (sym == 0) continue
            held.forEach { key(it, true) }
            tapKey(sym)
            held.asReversed().forEach { key(it, false) }
        }
    }

    /** Puts text on the desktop's clipboard and pastes it there (Ctrl+V). */
    fun paste(text: String) {
        if (text.isEmpty()) return
        rfb?.setClipboard(text)
        combo(listOf(Keysym.ControlL, 'v'.code))
    }

    /** Tells the desktop what this device's clipboard holds, without pasting. */
    fun offerClipboard(text: String) {
        rfb?.setClipboard(text)
    }

    fun setQuality(name: String) {
        _quality.value = name
        // In the daemon's words, for the pictures it makes itself; and in the protocol's, for a computer's own
        // VNC server (each hears only its own).
        socket?.sendText(buildJsonObject { put("type", "quality"); put("quality", name) }.toString())
        rfb?.setJpegQuality(desktopJpegQuality(name))
    }

    /** Asks for the screen in another size (where it is made to measure), and for a start in it next time. */
    fun resize(width: Int, height: Int) {
        wantW = width
        wantH = height
        rfb?.requestSize(width, height)
    }

    /** Asks for the whole picture again. */
    fun refresh() {
        socket?.sendText("""{"type":"refresh"}""")
    }

    companion object {
        /** A click of the wheel, in pixels of scrolling. */
        const val WHEEL_STEP = 48f
    }
}
