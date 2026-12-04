package io.github.sidd065.agentcompanion.ui.desktop

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Canvas
import android.graphics.Matrix
import android.graphics.SurfaceTexture
import android.text.InputType
import android.view.HapticFeedbackConstants
import android.view.InputDevice
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.PointerIcon
import android.view.Surface
import android.view.TextureView
import android.view.ViewConfiguration
import android.view.inputmethod.BaseInputConnection
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputConnection
import android.view.inputmethod.InputMethodManager
import android.widget.FrameLayout
import io.github.sidd065.agentcompanion.desktop.DesktopSession
import io.github.sidd065.agentcompanion.desktop.Keysym
import io.github.sidd065.agentcompanion.desktop.RfbClient
import kotlin.math.abs
import kotlin.math.hypot
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

/** What a finger on the picture is. */
enum class TouchMode {
    /** The finger is on the remote screen: a tap clicks where it lands, a drag scrolls what is under it. */
    Touch,

    /** The picture is a laptop's touchpad: the finger moves the pointer from wherever it is. */
    Trackpad,
}

/**
 * The picture of a remote desktop and everything that is done to it with fingers, a pen, a mouse, a real
 * keyboard or the one on the screen.
 *
 * Fingers, in both modes: one tap is a click, two taps a double click, a long press or a tap with two fingers
 * the right button, a tap with three the middle one, a tap followed at once by a drag holds the left button
 * down (to select, to move a window). Two fingers apart or together zoom the picture.
 *
 *  - [TouchMode.Touch]: a drag with one finger scrolls what is under it; with two fingers it moves the
 *    zoomed picture.
 *  - [TouchMode.Trackpad]: a drag with one finger moves the pointer; with two fingers it scrolls. The zoomed
 *    picture follows the pointer.
 *
 * A mouse is the remote mouse, with all its buttons and its wheel. A pen is a mouse whose left button is its
 * tip. A keyboard's keys go to the desktop as what they type.
 */
@SuppressLint("ViewConstructor", "ClickableViewAccessibility")
class DesktopView(context: Context, val renderer: DesktopRenderer) : FrameLayout(context) {
    var session: DesktopSession? = null
    var touchMode = TouchMode.Touch

    /** Keys to hold around the next key that is typed (Ctrl, Alt… from the bar of keys), and word that they were used. */
    var latched: () -> List<Int> = { emptyList() }
    var onLatchUsed: () -> Unit = {}

    /** Called once the view has a size: with the size a screen made to measure should have. */
    var onLaidOut: ((width: Int, height: Int) -> Unit)? = null

    /** Called when a keyboard's own Back key was pressed: the screen that shows the desktop closes it. */
    var onBack: (() -> Unit)? = null

    /** Called when the picture was zoomed in or back out to whole. */
    var onZoom: ((zoomed: Boolean) -> Unit)? = null

    /** How much of the view's bottom is covered (the keyboard, the bar of keys), in pixels. */
    var coveredBottom = 0
        set(v) {
            if (field == v) return
            field = v
            if (fitted) fit() else {
                clampView()
                applyTransform()
            }
            if (v > 0) keepVisible(pointerX, pointerY)
        }

    private val texture = TextureView(context)
    private val matrix = Matrix()
    private val textureMatrix = Matrix()
    private var scale = 1f
    private var tx = 0f
    private var ty = 0f
    private var fitted = true
    private var laidOut = false
    private var surface: Surface? = null

    /** The pointer as this view knows it, in the remote screen's pixels. */
    private var pointerX = 0f
    private var pointerY = 0f
    private var mouseInUse = false

    private val slop = ViewConfiguration.get(context).scaledTouchSlop.toFloat()
    private val density = resources.displayMetrics.density

    init {
        setBackgroundColor(0xFF000000.toInt())
        setWillNotDraw(false)
        isFocusable = true
        isFocusableInTouchMode = true
        keepScreenOn = true
        defaultFocusHighlightEnabled = false
        addView(texture, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        texture.isOpaque = false
        texture.surfaceTextureListener = object : TextureView.SurfaceTextureListener {
            override fun onSurfaceTextureAvailable(st: SurfaceTexture, width: Int, height: Int) {
                surface = Surface(st).also { renderer.setSurface(it) }
            }

            override fun onSurfaceTextureSizeChanged(st: SurfaceTexture, width: Int, height: Int) {}

            override fun onSurfaceTextureDestroyed(st: SurfaceTexture): Boolean {
                renderer.setSurface(null)
                surface?.release()
                surface = null
                return true
            }

            override fun onSurfaceTextureUpdated(st: SurfaceTexture) {}
        }
        renderer.onChanged = { postInvalidateOnAnimation() }
        renderer.onGeometry = { post { geometryChanged() } }
    }

    // ---- where the picture is ----

    private val visibleHeight: Int get() = max(1, height - coveredBottom)

    /**
     * The scale at which the whole screen fits the view. The keyboard does not count: when it comes up the
     * picture keeps its size (what is being typed into stays readable) and moves so that the place of the
     * pointer stays in view.
     */
    private fun fitScale(): Float {
        val w = renderer.width
        val h = renderer.height
        if (w <= 0 || h <= 0 || width <= 0 || height <= 0) return 1f
        return min(width / w.toFloat(), height / h.toFloat())
    }

    private fun clampView() {
        val w = renderer.width * scale
        val h = renderer.height * scale
        tx = if (w <= width) (width - w) / 2f else tx.coerceIn(width - w, 0f)
        ty = if (h <= visibleHeight) (visibleHeight - h) / 2f else ty.coerceIn(visibleHeight - h, 0f)
    }

    private fun applyTransform() {
        matrix.reset()
        matrix.setScale(scale, scale)
        matrix.postTranslate(tx, ty)
        // The video is stretched over the whole view by its own rules; this brings it to where the picture belongs.
        textureMatrix.reset()
        if (width > 0 && height > 0 && renderer.width > 0) {
            textureMatrix.setScale(renderer.width * scale / width, renderer.height * scale / height)
            textureMatrix.postTranslate(tx, ty)
        }
        texture.setTransform(textureMatrix)
        invalidate()
    }

    /** Shows the whole screen, as large as it fits. */
    fun fit() {
        val was = fitted
        fitted = true
        scale = fitScale()
        clampView()
        applyTransform()
        if (!was) onZoom?.invoke(false)
    }

    private fun zoomBy(factor: Float, focusX: Float, focusY: Float) {
        val lo = fitScale()
        val hi = max(lo * 6f, 3f)
        val next = (scale * factor).coerceIn(lo, hi)
        if (next == scale) return
        val k = next / scale
        tx = focusX - (focusX - tx) * k
        ty = focusY - (focusY - ty) * k
        scale = next
        val was = fitted
        fitted = next <= lo * 1.001f
        clampView()
        applyTransform()
        if (was != fitted) onZoom?.invoke(!fitted)
    }

    private fun panBy(dx: Float, dy: Float) {
        tx += dx
        ty += dy
        clampView()
        applyTransform()
    }

    /** Moves the zoomed picture so that a place on the remote screen is in view. */
    private fun keepVisible(rx: Float, ry: Float) {
        if (fitted && coveredBottom == 0) return
        val margin = 48f * density
        val vx = tx + rx * scale
        val vy = ty + ry * scale
        var dx = 0f
        var dy = 0f
        if (vx < margin) dx = margin - vx else if (vx > width - margin) dx = width - margin - vx
        if (vy < margin) dy = margin - vy else if (vy > visibleHeight - margin) dy = visibleHeight - margin - vy
        if (dx != 0f || dy != 0f) panBy(dx, dy)
    }

    private fun geometryChanged() {
        if (pointerX == 0f && pointerY == 0f) {
            pointerX = renderer.width / 2f
            pointerY = renderer.height / 2f
        }
        if (fitted) fit() else {
            clampView()
            applyTransform()
        }
    }

    private fun remoteX(x: Float): Float = ((x - tx) / scale).coerceIn(0f, max(0f, renderer.width - 1f))
    private fun remoteY(y: Float): Float = ((y - ty) / scale).coerceIn(0f, max(0f, renderer.height - 1f))

    /**
     * The size a remote screen made to measure should have for this view: the view's own shape, in the
     * device's density-independent units (so that text has the size it has on a monitor), and never smaller
     * than a desktop can be worked on.
     */
    fun wantedSize(): Pair<Int, Int> {
        val w = width / density
        val h = height / density
        if (w <= 0 || h <= 0) return 1280 to 800
        val f = maxOf(1f, 640f / w, 480f / h)
        return ((w * f).roundToInt() and 1.inv()) to ((h * f).roundToInt() and 1.inv())
    }

    private val resizeRemote = Runnable {
        // Not for the keyboard coming up: that covers the picture, it does not change the screen's shape.
        if (coveredBottom == 0) {
            val (w, h) = wantedSize()
            session?.resize(w, h)
        }
    }

    /** Whether a remote screen made to measure follows this view when it changes its shape (the device is turned). */
    var followSize = true

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        if (w <= 0 || h <= 0) return
        if (!laidOut) {
            laidOut = true
            val (ww, wh) = wantedSize()
            onLaidOut?.invoke(ww, wh)
        } else if (followSize) {
            removeCallbacks(resizeRemote)
            postDelayed(resizeRemote, 500)
        }
        if (fitted) fit() else {
            clampView()
            applyTransform()
        }
    }

    override fun dispatchDraw(canvas: Canvas) {
        super.dispatchDraw(canvas)
        renderer.draw(canvas, matrix)
        // The pointer, where the desktop leaves drawing it to its viewer and no mouse of the device's shows it.
        val c = renderer.cursor
        if (c != null && !mouseInUse) {
            canvas.drawBitmap(c, tx + pointerX * scale - renderer.cursorHotX, ty + pointerY * scale - renderer.cursorHotY, null)
        }
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        post {
            requestFocus()
            // The keyboard on the screen comes when it is asked for. (A view that text can be typed into has
            // the focus here, and Android may take that as a reason to bring the keyboard up by itself.)
            hideKeyboard()
        }
    }

    override fun onDetachedFromWindow() {
        removeCallbacks(longPress)
        removeCallbacks(resizeRemote)
        super.onDetachedFromWindow()
    }

    // ---- the pointer ----

    private fun pointerTo(rx: Float, ry: Float) {
        pointerX = rx.coerceIn(0f, max(0f, renderer.width - 1f))
        pointerY = ry.coerceIn(0f, max(0f, renderer.height - 1f))
        session?.pointerTo(pointerX.roundToInt(), pointerY.roundToInt())
        if (renderer.cursor != null) invalidate()
    }

    // ---- fingers ----

    private enum class Gesture { None, Pending, Scroll, Move, Drag, Pressed, Two, TwoScroll, TwoZoom, Over }

    private var gesture = Gesture.None
    private var downX = 0f
    private var downY = 0f
    private var lastX = 0f
    private var lastY = 0f
    private var lastTime = 0L
    private var downTime = 0L
    private var fingers = 0
    private var afterTap = false
    private var lastTapTime = 0L
    private var lastTapX = 0f
    private var lastTapY = 0f
    private var lastTapRemoteX = 0f
    private var lastTapRemoteY = 0f
    private var startSpan = 0f
    private var lastSpan = 0f
    private var lastCx = 0f
    private var lastCy = 0f
    private var startCx = 0f
    private var startCy = 0f
    private var twoMoved = false

    private val longPress = Runnable {
        if (gesture != Gesture.Pending) return@Runnable
        gesture = Gesture.Pressed
        performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
        if (touchMode == TouchMode.Touch) pointerTo(remoteX(downX), remoteY(downY))
        session?.click(RfbClient.BUTTON_RIGHT)
    }

    private fun span(e: MotionEvent): Float = hypot(e.getX(0) - e.getX(1), e.getY(0) - e.getY(1))
    private fun centreX(e: MotionEvent): Float = (e.getX(0) + e.getX(1)) / 2f
    private fun centreY(e: MotionEvent): Float = (e.getY(0) + e.getY(1)) / 2f

    override fun onTouchEvent(e: MotionEvent): Boolean {
        when (e.getToolType(0)) {
            MotionEvent.TOOL_TYPE_MOUSE -> return mouse(e)
            MotionEvent.TOOL_TYPE_STYLUS, MotionEvent.TOOL_TYPE_ERASER -> return pen(e)
        }
        if (e.isFromSource(InputDevice.SOURCE_MOUSE)) return mouse(e)
        mouseInUse = false
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                if (!isFocused) requestFocus()
                downX = e.x
                downY = e.y
                lastX = e.x
                lastY = e.y
                lastTime = e.eventTime
                downTime = e.eventTime
                fingers = 1
                afterTap = e.eventTime - lastTapTime < DOUBLE_TAP_MS && hypot(e.x - lastTapX, e.y - lastTapY) < 40f * density
                gesture = Gesture.Pending
                removeCallbacks(longPress)
                postDelayed(longPress, LONG_PRESS_MS)
            }
            MotionEvent.ACTION_POINTER_DOWN -> {
                removeCallbacks(longPress)
                fingers = max(fingers, e.pointerCount)
                if (gesture == Gesture.Drag) session?.button(RfbClient.BUTTON_LEFT, false)
                if (gesture == Gesture.Pressed || gesture == Gesture.Over) {
                    gesture = Gesture.Over
                } else if (e.pointerCount == 2) {
                    gesture = Gesture.Two
                    startSpan = max(1f, span(e))
                    lastSpan = startSpan
                    startCx = centreX(e)
                    startCy = centreY(e)
                    lastCx = startCx
                    lastCy = startCy
                    twoMoved = false
                }
            }
            MotionEvent.ACTION_MOVE -> move(e)
            MotionEvent.ACTION_POINTER_UP -> {
                // What is left of a gesture with several fingers is not a new one.
                if (gesture == Gesture.TwoScroll || gesture == Gesture.TwoZoom || (gesture == Gesture.Two && twoMoved)) gesture = Gesture.Over
            }
            MotionEvent.ACTION_UP -> {
                removeCallbacks(longPress)
                when (gesture) {
                    Gesture.Pending -> tap(e)
                    Gesture.Drag -> session?.button(RfbClient.BUTTON_LEFT, false)
                    Gesture.Two -> if (!twoMoved && e.eventTime - downTime < MULTI_TAP_MS) {
                        if (touchMode == TouchMode.Touch) pointerTo(remoteX(downX), remoteY(downY))
                        session?.click(if (fingers >= 3) RfbClient.BUTTON_MIDDLE else RfbClient.BUTTON_RIGHT)
                    }
                    else -> {}
                }
                gesture = Gesture.None
            }
            MotionEvent.ACTION_CANCEL -> {
                removeCallbacks(longPress)
                if (gesture == Gesture.Drag) session?.button(RfbClient.BUTTON_LEFT, false)
                gesture = Gesture.None
            }
        }
        return true
    }

    private fun tap(e: MotionEvent) {
        if (touchMode == TouchMode.Touch) {
            // The second tap of two lands where the first did: a finger is not that exact, a double click must be.
            if (afterTap) pointerTo(lastTapRemoteX, lastTapRemoteY) else pointerTo(remoteX(downX), remoteY(downY))
        }
        session?.click(RfbClient.BUTTON_LEFT)
        lastTapTime = e.eventTime
        lastTapX = downX
        lastTapY = downY
        lastTapRemoteX = pointerX
        lastTapRemoteY = pointerY
    }

    private fun move(e: MotionEvent) {
        val dt = max(1L, e.eventTime - lastTime)
        when (gesture) {
            Gesture.Pending -> {
                if (hypot(e.x - downX, e.y - downY) <= slop) return
                removeCallbacks(longPress)
                if (afterTap) {
                    // A tap and then a drag: the left button is held down for it.
                    if (touchMode == TouchMode.Touch) pointerTo(lastTapRemoteX, lastTapRemoteY)
                    session?.button(RfbClient.BUTTON_LEFT, true)
                    gesture = Gesture.Drag
                } else if (touchMode == TouchMode.Touch) {
                    pointerTo(remoteX(downX), remoteY(downY))
                    gesture = Gesture.Scroll
                } else {
                    gesture = Gesture.Move
                }
                lastX = e.x
                lastY = e.y
                lastTime = e.eventTime
            }
            Gesture.Scroll -> {
                // What is under the finger follows the finger.
                session?.scroll(-(e.x - lastX) / scale, -(e.y - lastY) / scale)
            }
            Gesture.Move, Gesture.Drag -> {
                if (touchMode == TouchMode.Touch) {
                    pointerTo(remoteX(e.x), remoteY(e.y))
                } else {
                    val dx = e.x - lastX
                    val dy = e.y - lastY
                    // Slow is exact, fast is far: as on a laptop.
                    val speed = hypot(dx, dy) / dt / density
                    val gain = (1f + min(2f, speed * 0.9f)) / scale
                    pointerTo(pointerX + dx * gain, pointerY + dy * gain)
                    keepVisible(pointerX, pointerY)
                }
            }
            Gesture.Two, Gesture.TwoScroll, Gesture.TwoZoom -> if (e.pointerCount >= 2) two(e)
            else -> {}
        }
        lastX = e.x
        lastY = e.y
        lastTime = e.eventTime
    }

    private fun two(e: MotionEvent) {
        val s = max(1f, span(e))
        val cx = centreX(e)
        val cy = centreY(e)
        if (touchMode == TouchMode.Touch) {
            // Two fingers hold the picture itself: it goes where they go and grows as they part.
            if (!twoMoved && (hypot(cx - startCx, cy - startCy) > slop || abs(s / startSpan - 1f) > 0.06f)) twoMoved = true
            if (twoMoved) {
                zoomBy(s / lastSpan, cx, cy)
                panBy(cx - lastCx, cy - lastCy)
            }
        } else {
            if (gesture == Gesture.Two) {
                if (abs(s / startSpan - 1f) > 0.14f) {
                    gesture = Gesture.TwoZoom
                    twoMoved = true
                } else if (hypot(cx - startCx, cy - startCy) > slop) {
                    gesture = Gesture.TwoScroll
                    twoMoved = true
                }
            }
            if (gesture == Gesture.TwoZoom) {
                zoomBy(s / lastSpan, cx, cy)
                keepVisible(pointerX, pointerY)
            } else if (gesture == Gesture.TwoScroll) {
                session?.scroll(-(cx - lastCx) / scale, -(cy - lastCy) / scale)
            }
        }
        lastSpan = s
        lastCx = cx
        lastCy = cy
    }

    // ---- a mouse, a pen ----

    private fun buttonsOf(state: Int): Int {
        var m = 0
        if (state and MotionEvent.BUTTON_PRIMARY != 0) m = m or RfbClient.BUTTON_LEFT
        if (state and MotionEvent.BUTTON_SECONDARY != 0) m = m or RfbClient.BUTTON_RIGHT
        if (state and MotionEvent.BUTTON_TERTIARY != 0) m = m or RfbClient.BUTTON_MIDDLE
        if (state and MotionEvent.BUTTON_BACK != 0) m = m or RfbClient.BUTTON_BACK
        if (state and MotionEvent.BUTTON_FORWARD != 0) m = m or RfbClient.BUTTON_FORWARD
        return m
    }

    private var wheelX = 0f
    private var wheelY = 0f

    private fun mouse(e: MotionEvent): Boolean {
        if (!mouseInUse) {
            mouseInUse = true
            invalidate()
        }
        // (Android says "the pointer has left" before every click, at the place of the click: only leaving at
        // the edge is leaving.)
        mouseInside = e.actionMasked != MotionEvent.ACTION_HOVER_EXIT || (e.x >= 1f && e.y >= 1f && e.x <= width - 1f && e.y <= height - 1f)
        if (e.actionMasked == MotionEvent.ACTION_DOWN && !isFocused) requestFocus()
        pointerTo(remoteX(e.x), remoteY(e.y))
        session?.buttons(buttonsOf(e.buttonState))
        if (e.actionMasked == MotionEvent.ACTION_SCROLL) {
            // Whole clicks of a wheel as clicks; the parts of clicks a touchpad sends are added up.
            wheelX += e.getAxisValue(MotionEvent.AXIS_HSCROLL)
            wheelY -= e.getAxisValue(MotionEvent.AXIS_VSCROLL)
            val sx = wheelX.toInt()
            val sy = wheelY.toInt()
            wheelX -= sx
            wheelY -= sy
            if (sx != 0 || sy != 0) session?.wheel(sx, sy)
        }
        return true
    }

    private fun pen(e: MotionEvent): Boolean {
        mouseInUse = false
        if (e.actionMasked == MotionEvent.ACTION_DOWN && !isFocused) requestFocus()
        pointerTo(remoteX(e.x), remoteY(e.y))
        val side = e.buttonState and (MotionEvent.BUTTON_STYLUS_PRIMARY or MotionEvent.BUTTON_SECONDARY) != 0
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN -> session?.buttons(if (side) RfbClient.BUTTON_RIGHT else RfbClient.BUTTON_LEFT)
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> session?.buttons(0)
        }
        return true
    }

    override fun onGenericMotionEvent(e: MotionEvent): Boolean {
        if (e.isFromSource(InputDevice.SOURCE_MOUSE) || e.isFromSource(InputDevice.SOURCE_TOUCHPAD)) return mouse(e)
        return super.onGenericMotionEvent(e)
    }

    override fun onHoverEvent(e: MotionEvent): Boolean {
        when (e.getToolType(0)) {
            MotionEvent.TOOL_TYPE_MOUSE -> return mouse(e)
            MotionEvent.TOOL_TYPE_STYLUS, MotionEvent.TOOL_TYPE_ERASER -> {
                if (e.actionMasked == MotionEvent.ACTION_HOVER_MOVE) pointerTo(remoteX(e.x), remoteY(e.y))
                return true
            }
        }
        return super.onHoverEvent(e)
    }

    private var iconFor: android.graphics.Bitmap? = null
    private var icon: PointerIcon? = null

    override fun onResolvePointerIcon(event: MotionEvent, pointerIndex: Int): PointerIcon {
        // The desktop's own pointer is the pointer: in the picture, or as the shape the desktop sent.
        val c = renderer.cursor ?: return PointerIcon.getSystemIcon(context, PointerIcon.TYPE_NULL)
        if (iconFor !== c) {
            iconFor = c
            icon = runCatching { PointerIcon.create(c, renderer.cursorHotX.toFloat().coerceIn(0f, c.width - 1f), renderer.cursorHotY.toFloat().coerceIn(0f, c.height - 1f)) }
                .getOrElse { PointerIcon.getSystemIcon(context, PointerIcon.TYPE_ARROW) }
        }
        return icon ?: PointerIcon.getSystemIcon(context, PointerIcon.TYPE_ARROW)
    }

    // ---- keys ----

    /**
     * When the mouse's Back button was last pressed. Android goes "back" for that button whatever the app does
     * with the key (where apps are told of Back before it happens, as this one is): whoever handles Back for
     * this screen asks [wasMouseBack] first.
     */
    private var mouseBackAt = -1_000_000L

    /** The mouse's pointer is over this view. */
    private var mouseInside = false

    /**
     * Whether the Back that is being handled right now is the mouse's side button; if so, the desktop has
     * been (or is now) told that the button was pressed.
     *
     * Android 16 shows the app the key before it goes back, so there it is known for certain. Android 13 to 15
     * go back without a word. There, a Back that happens while a mouse is the thing in use and its pointer is
     * over the picture is taken to be that mouse's button: to leave with the mouse, the pointer has to go to
     * the arrow in the bar, or to Android's own Back button, which are not over the picture.
     */
    fun wasMouseBack(): Boolean = wasMouseBack(guess = android.os.Build.VERSION.SDK_INT in 33..35)

    /** [guess]: the Back at hand came without a word of where from, so the mouse's whereabouts decide. */
    private fun wasMouseBack(guess: Boolean): Boolean {
        if (android.os.SystemClock.uptimeMillis() - mouseBackAt < 700) return true
        if (guess && mouseInUse && mouseInside) {
            session?.click(RfbClient.BUTTON_BACK)
            return true
        }
        return false
    }

    /** A key event is being handed over by the keyboard on the screen (not by Android or a real keyboard). */
    private var fromScreenKeyboard = false

    /** The key that went down for each key code, so that what goes up is what went down whatever Shift did meanwhile. */
    private val keysDown = HashMap<Int, Int>()
    private val latchedDown = ArrayList<Int>()

    /**
     * A mouse's two side buttons. Android does not report them as buttons: it turns them into its own Back
     * and Forward keys, and Back would close the desktop. They are the remote mouse's side buttons.
     */
    private fun sideButton(e: KeyEvent): Int = when {
        !e.isFromSource(InputDevice.SOURCE_MOUSE) -> 0
        e.keyCode == KeyEvent.KEYCODE_BACK -> RfbClient.BUTTON_BACK
        e.keyCode == KeyEvent.KEYCODE_FORWARD -> RfbClient.BUTTON_FORWARD
        else -> 0
    }

    private fun key(e: KeyEvent, down: Boolean): Boolean {
        val s = session ?: return false
        val side = sideButton(e)
        if (side != 0) {
            if (down && e.keyCode == KeyEvent.KEYCODE_BACK) mouseBackAt = android.os.SystemClock.uptimeMillis()
            if (e.repeatCount == 0) s.button(side, down)
            return true
        }
        // Back as a key: from a keyboard that has such a key (Android, where it hands the keyboard's shortcuts
        // to the app, hands this one over too and does nothing itself), or passed on by the keyboard app, which
        // on some devices is asked first and does not say where the Back came from. It closes the desktop, as
        // Back does, unless it is the mouse's side button again.
        if (e.keyCode == KeyEvent.KEYCODE_BACK) {
            if (!down && e.flags and KeyEvent.FLAG_CANCELED == 0 && !wasMouseBack(guess = fromScreenKeyboard)) onBack?.invoke()
            return true
        }
        // What the keyboard app passes on is a key that was typed, whole: some pass on a real keyboard's key
        // going down and keep its going up to themselves, and the key would stay down on the desktop.
        if (fromScreenKeyboard) {
            if (down) {
                val sym = Keysym.ofKeyEvent(e)
                if (sym == 0) return false
                val held = if (Keysym.isModifier(e.keyCode)) emptyList() else latched()
                s.combo(held + sym)
                if (held.isNotEmpty()) onLatchUsed()
            }
            return true
        }
        // A Menu key that no keyboard sent: Android makes one up when Ctrl+Esc is pressed (its own shortcut,
        // which it keeps). The desktop did not ask for a menu.
        if (e.keyCode == KeyEvent.KEYCODE_MENU && e.deviceId == android.view.KeyCharacterMap.VIRTUAL_KEYBOARD && e.source and InputDevice.SOURCE_KEYBOARD == InputDevice.SOURCE_KEYBOARD && !fromScreenKeyboard) return true
        if (down) {
            val sym = Keysym.ofKeyEvent(e)
            if (sym == 0) return false
            if (!keysDown.containsKey(e.keyCode) && !Keysym.isModifier(e.keyCode)) {
                val held = latched()
                if (held.isNotEmpty()) {
                    held.forEach { s.key(it, true) }
                    latchedDown += held
                }
            }
            keysDown[e.keyCode] = sym
            s.key(sym, true)
            return true
        }
        val sym = keysDown.remove(e.keyCode) ?: return Keysym.ofKeyEvent(e) != 0
        // Android took the combination for itself (the Windows key with H is its "home") and says so by
        // cancelling the key. All the desktop saw is the Windows key going down; let go of on its own, that
        // opens the desktop's overview. Another key in between (Shift, which does nothing) tells the desktop
        // that it was not a tap.
        if (e.flags and KeyEvent.FLAG_CANCELED != 0 && (sym == Keysym.SuperL || sym == Keysym.SuperR)) s.tapKey(Keysym.ShiftL)
        s.key(sym, false)
        if (latchedDown.isNotEmpty() && !Keysym.isModifier(e.keyCode)) {
            latchedDown.asReversed().forEach { s.key(it, false) }
            latchedDown.clear()
            onLatchUsed()
        }
        return true
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent): Boolean = key(event, true) || super.onKeyDown(keyCode, event)

    override fun onKeyUp(keyCode: Int, event: KeyEvent): Boolean = key(event, false) || super.onKeyUp(keyCode, event)

    /** Keys the system would otherwise use up for moving its own focus (Tab, the arrows) are the desktop's. */
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val ours = Keysym.ofKeyEvent(event) != 0 || keysDown.containsKey(event.keyCode) || sideButton(event) != 0 ||
            (event.keyCode == KeyEvent.KEYCODE_BACK && (event.isFromSource(InputDevice.SOURCE_KEYBOARD) || fromScreenKeyboard) && onBack != null)
        if (session != null && ours) {
            return when (event.action) {
                KeyEvent.ACTION_DOWN -> key(event, true)
                KeyEvent.ACTION_UP -> key(event, false)
                else -> super.dispatchKeyEvent(event)
            }
        }
        return super.dispatchKeyEvent(event)
    }

    /** Lets go of every key that is down: when the view loses the keyboard, a key's release may never arrive. */
    fun releaseKeys() {
        val s = session
        keysDown.values.forEach { s?.key(it, false) }
        keysDown.clear()
        latchedDown.asReversed().forEach { s?.key(it, false) }
        latchedDown.clear()
    }

    override fun onWindowFocusChanged(hasWindowFocus: Boolean) {
        super.onWindowFocusChanged(hasWindowFocus)
        if (!hasWindowFocus) releaseKeys()
    }

    // ---- the keyboard on the screen ----

    fun showKeyboard() {
        requestFocus()
        context.getSystemService(InputMethodManager::class.java)?.showSoftInput(this, 0)
    }

    fun hideKeyboard() {
        context.getSystemService(InputMethodManager::class.java)?.hideSoftInputFromWindow(windowToken, 0)
    }

    /** Text from the keyboard on the screen (or pasted by it). */
    private fun typed(text: String) {
        if (text.isEmpty()) return
        val held = latched()
        session?.type(text, held)
        if (held.isNotEmpty()) onLatchUsed()
    }

    override fun onCheckIsTextEditor(): Boolean = true

    override fun onCreateInputConnection(outAttrs: EditorInfo): InputConnection {
        // A field for a password that is shown: the one kind for which keyboards neither guess words nor keep
        // what is typed back until a word is done. Every character arrives as it is typed.
        outAttrs.inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
        outAttrs.imeOptions = EditorInfo.IME_FLAG_NO_FULLSCREEN or EditorInfo.IME_FLAG_NO_EXTRACT_UI or EditorInfo.IME_ACTION_NONE
        return object : BaseInputConnection(this, false) {
            // Keyboards that keep a word back anyway (some do, for languages that need it): what they show as
            // "being written" is typed at once, and corrected with Backspace when they change their mind.
            private var composing = ""

            private fun replaceComposing(next: String) {
                val common = composing.commonPrefixWith(next).length
                repeat(composing.codePointCount(common, composing.length)) { session?.tapKey(Keysym.BackSpace) }
                typed(next.substring(common))
                composing = next
            }

            override fun commitText(text: CharSequence?, newCursorPosition: Int): Boolean {
                replaceComposing(text?.toString().orEmpty())
                composing = ""
                return true
            }

            override fun setComposingText(text: CharSequence?, newCursorPosition: Int): Boolean {
                replaceComposing(text?.toString().orEmpty())
                return true
            }

            override fun finishComposingText(): Boolean {
                composing = ""
                return true
            }

            override fun deleteSurroundingText(beforeLength: Int, afterLength: Int): Boolean {
                repeat(beforeLength) { session?.tapKey(Keysym.BackSpace) }
                repeat(afterLength) { session?.tapKey(Keysym.Delete) }
                return true
            }

            override fun sendKeyEvent(event: KeyEvent): Boolean {
                fromScreenKeyboard = true
                try {
                    this@DesktopView.dispatchKeyEvent(event)
                } finally {
                    fromScreenKeyboard = false
                }
                return true
            }
        }
    }

    companion object {
        const val LONG_PRESS_MS = 480L
        const val DOUBLE_TAP_MS = 320L
        const val MULTI_TAP_MS = 400L
    }
}
