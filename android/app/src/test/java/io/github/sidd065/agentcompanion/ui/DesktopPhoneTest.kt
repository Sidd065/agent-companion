package io.github.sidd065.agentcompanion.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.os.Looper
import android.os.SystemClock
import android.view.InputDevice
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.inputmethod.EditorInfo
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.desktop.DesktopScreen
import io.github.sidd065.agentcompanion.ui.desktop.DesktopView
import io.github.sidd065.agentcompanion.ui.manage.ManageScreen
import io.github.sidd065.agentcompanion.ui.terminal.TerminalsScreen
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.time.Duration
import kotlin.math.abs
import kotlin.math.min

/**
 * What both desktop tests need: the screen under test, what the daemon's test screen was told (it writes that
 * down, see daemon/internal/desktop/fake.go), and fingers, a mouse and a keyboard to do things with.
 *
 * The test screen is 1280x720: red, green, blue and yellow quarters, a white square at the pointer.
 */
abstract class DesktopTestBase : PhoneScreenTestBase() {
    protected var conn: HostConnection? = null

    @After
    fun closeConnection() {
        runCatching { conn?.close() }
    }

    protected fun shown(text: String) = composeRule.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()
    protected fun tagged(tag: String) = composeRule.onAllNodesWithTag(tag).fetchSemanticsNodes().isNotEmpty()

    protected fun phase(): String =
        composeRule.onAllNodesWithTag("desktop-screen").fetchSemanticsNodes().firstOrNull()?.config?.getOrNull(SemanticsProperties.StateDescription).orEmpty()

    protected fun view(): DesktopView = findView(DesktopView::class.java) ?: error("the picture is not on the screen")

    protected fun events(kind: String? = null): List<JsonObject> =
        daemon.desktopEvents().filter { kind == null || it["kind"]?.jsonPrimitive?.content == kind }

    protected fun JsonObject.num(k: String): Double = this[k]?.jsonPrimitive?.doubleOrNull ?: 0.0
    protected fun JsonObject.int(k: String): Int = this[k]?.jsonPrimitive?.intOrNull ?: 0
    protected fun JsonObject.flag(k: String): Boolean = this[k]?.jsonPrimitive?.booleanOrNull ?: false

    /** Keys the test screen was told, as "sym↓" and "sym↑" in hexadecimal. */
    protected fun keys(from: Int = 0): List<String> =
        events("key").drop(from).map { (it["keysym"]?.jsonPrimitive?.longOrNull ?: 0).toString(16) + if (it.flag("down")) "↓" else "↑" }

    protected fun open() {
        conn = daemon.connect(app)
        composeRule.setContent { Harness { DesktopScreen() } }
    }

    protected fun near(argb: Int, r: Int, g: Int, b: Int, tolerance: Int = 30): Boolean =
        abs((argb shr 16 and 0xff) - r) <= tolerance && abs((argb shr 8 and 0xff) - g) <= tolerance && abs((argb and 0xff) - b) <= tolerance

    /**
     * The test screen's four quarters, each looked at in two places: the screen draws a square where its
     * pointer is, and the pointer is wherever the test before left it while the screen is still the same one
     * (the daemon keeps a screen for a moment after its viewer has gone).
     */
    private val quarters = listOf(
        Triple(listOf(100 to 100, 480 to 250), "red", Triple(200, 30, 30)),
        Triple(listOf(1180 to 100, 800 to 250), "green", Triple(30, 170, 30)),
        Triple(listOf(100 to 620, 480 to 470), "blue", Triple(30, 60, 220)),
        Triple(listOf(1180 to 620, 800 to 470), "yellow", Triple(230, 220, 40)),
    )

    protected fun waitForPicture() {
        try {
            waitFor("the picture of the desktop", timeoutMs = 30_000) {
                phase() == "Live" && findView(DesktopView::class.java)?.renderer?.let { r ->
                    quarters.all { (places, _, c) -> places.any { (x, y) -> near(r.pixelAt(x, y), c.first, c.second, c.third) } }
                } == true
            }
        } catch (e: AssertionError) {
            // What was there instead, and how big the picture is.
            val r = findView(DesktopView::class.java)?.renderer
            val seen = r?.let { quarters.joinToString("; ") { (places, name, _) -> name + " " + places.joinToString(" ") { (x, y) -> "%06x".format(it.pixelAt(x, y) and 0xffffff) } } }
            throw AssertionError("${e.message}\nphase ${phase()}, picture ${r?.width}x${r?.height}, in the quarters: $seen")
        }
    }

    /** Where a place of the remote screen is in the view, while the whole screen is shown. */
    protected fun onView(rx: Float, ry: Float): Pair<Float, Float> {
        val v = view()
        val scale = min(v.width / 1280f, v.height / 720f)
        return (v.width - 1280 * scale) / 2f + rx * scale to (v.height - 720 * scale) / 2f + ry * scale
    }

    protected fun passTime(ms: Long) {
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(ms))
    }

    private var downAt = 0L

    /** One finger: "down", "move", "up" at a place in the view. */
    protected fun finger(action: Int, x: Float, y: Float) = composeRule.runOnUiThread {
        val now = SystemClock.uptimeMillis()
        if (action == MotionEvent.ACTION_DOWN) downAt = now
        val e = MotionEvent.obtain(downAt, now, action, x, y, 0)
        e.source = InputDevice.SOURCE_TOUCHSCREEN
        view().dispatchTouchEvent(e)
        e.recycle()
    }

    protected fun tapAt(rx: Float, ry: Float) {
        val (x, y) = onView(rx, ry)
        finger(MotionEvent.ACTION_DOWN, x, y)
        passTime(40)
        finger(MotionEvent.ACTION_UP, x, y)
    }

    /** Several fingers at once: the places of all of them, for an action that names which one went down or up. */
    protected fun fingers(action: Int, vararg at: Pair<Float, Float>) = composeRule.runOnUiThread {
        val now = SystemClock.uptimeMillis()
        if (action == MotionEvent.ACTION_DOWN) downAt = now
        val props = Array(at.size) { i -> MotionEvent.PointerProperties().apply { id = i; toolType = MotionEvent.TOOL_TYPE_FINGER } }
        val coords = Array(at.size) { i -> MotionEvent.PointerCoords().apply { x = at[i].first; y = at[i].second; pressure = 1f; size = 1f } }
        val e = MotionEvent.obtain(downAt, now, action, at.size, props, coords, 0, 0, 1f, 1f, 0, 0, InputDevice.SOURCE_TOUCHSCREEN, 0)
        view().dispatchTouchEvent(e)
        e.recycle()
    }

    protected fun secondFinger(down: Boolean): Int =
        (if (down) MotionEvent.ACTION_POINTER_DOWN else MotionEvent.ACTION_POINTER_UP) or (1 shl MotionEvent.ACTION_POINTER_INDEX_SHIFT)

    /** A mouse: an action at a place in the view, with the buttons that are down and what its wheel did. */
    protected fun mouse(action: Int, x: Float, y: Float, buttons: Int = 0, wheel: Float = 0f) = composeRule.runOnUiThread {
        val now = SystemClock.uptimeMillis()
        val props = arrayOf(MotionEvent.PointerProperties().apply { id = 0; toolType = MotionEvent.TOOL_TYPE_MOUSE })
        val coords = arrayOf(MotionEvent.PointerCoords().apply { this.x = x; this.y = y; setAxisValue(MotionEvent.AXIS_VSCROLL, wheel) })
        val e = MotionEvent.obtain(now, now, action, 1, props, coords, 0, buttons, 1f, 1f, 0, 0, InputDevice.SOURCE_MOUSE, 0)
        when (action) {
            MotionEvent.ACTION_DOWN, MotionEvent.ACTION_MOVE, MotionEvent.ACTION_UP -> view().dispatchTouchEvent(e)
            else -> view().dispatchGenericMotionEvent(e)
        }
        e.recycle()
    }

    protected fun key(code: Int, down: Boolean, meta: Int = 0) = composeRule.runOnUiThread {
        val now = SystemClock.uptimeMillis()
        view().dispatchKeyEvent(KeyEvent(now, now, if (down) KeyEvent.ACTION_DOWN else KeyEvent.ACTION_UP, code, 0, meta, 0, 0, 0, InputDevice.SOURCE_KEYBOARD))
    }

    protected fun press(code: Int, meta: Int = 0) {
        key(code, true, meta)
        key(code, false, meta)
    }
}

/**
 * The remote desktop on the phone's real screen, against a real daemon whose desktop is its test screen.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class DesktopPhoneTest : DesktopTestBase() {

    companion object {
        private lateinit var box: TestDaemon

        @JvmStatic
        @BeforeClass
        fun startDaemon() {
            box = TestDaemon.start()
        }

        @JvmStatic
        @AfterClass
        fun stopDaemon() {
            runCatching { box.stop() }
        }
    }

    override val daemon: TestDaemon get() = box

    @Test
    fun theDesktopIsShown_andSaysWhatItIs() {
        open()
        waitForPicture()
        waitFor("what is shown to be named") { shown("1280×720") && shown("JPEG") }
        assertTrue(textsOnScreen(), shown("dev-box"))
        saveShot("desktop-phone.png")
    }

    @Test
    fun aTapClicksWhereItLands_aLongPressIsTheRightButton_andASecondTapLandsOnTheFirst() {
        open()
        waitForPicture()
        val before = events("button").size
        tapAt(300f, 200f)
        waitFor("the click") { events("button").size >= before + 2 }
        val click = events("button").drop(before)
        assertEquals(listOf(1 to true, 1 to false), click.map { it.int("button") to it.flag("down") })
        assertTrue("clicked at ${click[0]}", abs(click[0].num("x") - 300) <= 1.5 && abs(click[0].num("y") - 200) <= 1.5)

        // The second tap of a double click: a little off, as fingers are, and yet on the same spot.
        passTime(120)
        val (x, y) = onView(300f, 200f)
        finger(MotionEvent.ACTION_DOWN, x + 14f, y - 9f)
        passTime(40)
        finger(MotionEvent.ACTION_UP, x + 14f, y - 9f)
        waitFor("the second click") { events("button").size >= before + 4 }
        val second = events("button").drop(before + 2)
        assertEquals(click[0].num("x"), second[0].num("x"), 0.01)
        assertEquals(click[0].num("y"), second[0].num("y"), 0.01)

        // Held still: the right button, where the finger is.
        passTime(600)
        val (lx, ly) = onView(900f, 500f)
        finger(MotionEvent.ACTION_DOWN, lx, ly)
        passTime(600)
        waitFor("the right click") { events("button").size >= before + 6 }
        finger(MotionEvent.ACTION_UP, lx, ly)
        passTime(100)
        val right = events("button").drop(before + 4)
        assertEquals(listOf(3 to true, 3 to false), right.map { it.int("button") to it.flag("down") })
        assertTrue("right-clicked at ${right[0]}", abs(right[0].num("x") - 900) <= 1.5 && abs(right[0].num("y") - 500) <= 1.5)
        assertEquals("letting go after a long press clicks nothing more", before + 6, events("button").size)
    }

    @Test
    fun aDragScrollsWhatIsUnderTheFinger_andATapThenADragHoldsTheButtonDown() {
        open()
        waitForPicture()
        val scrolls = events("scroll").size
        val buttons = events("button").size
        val (x, y) = onView(640f, 400f)
        finger(MotionEvent.ACTION_DOWN, x, y)
        passTime(20)
        for (i in 1..6) {
            finger(MotionEvent.ACTION_MOVE, x, y - 40f * i)
            passTime(16)
        }
        finger(MotionEvent.ACTION_UP, x, y - 240f)
        waitFor("the scrolling") { events("scroll").size > scrolls }
        val moved = events("scroll").drop(scrolls)
        // The finger went up: what is under it goes up with it, which is scrolling down.
        assertTrue("scrolled $moved", moved.all { it.num("y") > 0 && it.num("x") == 0.0 })
        val scale = view().width / 1280f
        assertEquals("as far as the finger went", 200.0 / scale, moved.sumOf { it.num("y") }, 60.0)
        assertEquals("no click", buttons, events("button").size)
        // The pointer went to where the finger came down, so that the scrolling is of what is there.
        val at = events("move").last()
        assertTrue("pointer at $at", abs(at.num("x") - 640) <= 1.5 && abs(at.num("y") - 400) <= 1.5)

        // A tap, and at once a drag: the left button is down from the tap's place to wherever the finger lets go.
        passTime(700)
        tapAt(200f, 300f)
        passTime(80)
        val (dx, dy) = onView(200f, 300f)
        finger(MotionEvent.ACTION_DOWN, dx, dy)
        passTime(20)
        val (ex, ey) = onView(500f, 450f)
        for (i in 1..5) {
            finger(MotionEvent.ACTION_MOVE, dx + (ex - dx) * i / 5f, dy + (ey - dy) * i / 5f)
            passTime(16)
        }
        finger(MotionEvent.ACTION_UP, ex, ey)
        waitFor("the drag") { events("button").size >= buttons + 4 }
        val drag = events("button").drop(buttons + 2)
        assertEquals(listOf(1 to true, 1 to false), drag.map { it.int("button") to it.flag("down") })
        assertTrue("held down from ${drag[0]}", abs(drag[0].num("x") - 200) <= 1.5 && abs(drag[0].num("y") - 300) <= 1.5)
        assertTrue("let go at ${drag[1]}", abs(drag[1].num("x") - 500) <= 2 && abs(drag[1].num("y") - 450) <= 2)
    }

    @Test
    fun twoFingersZoomThePicture_andTouchNothingOnTheDesktop() {
        open()
        waitForPicture()
        val all = events().size
        val v = view()
        val cx = v.width / 2f
        val cy = v.height / 2f
        fingers(MotionEvent.ACTION_DOWN, cx - 100f to cy)
        fingers(secondFinger(true), cx - 100f to cy, cx + 100f to cy)
        for (i in 1..8) {
            passTime(16)
            fingers(MotionEvent.ACTION_MOVE, cx - 100f - 25f * i to cy, cx + 100f + 25f * i to cy)
        }
        fingers(secondFinger(false), cx - 300f to cy, cx + 300f to cy)
        fingers(MotionEvent.ACTION_UP, cx - 300f to cy)
        passTime(100)
        settle()
        assertEquals("the desktop heard nothing of it", all, events().size)
        // Zoomed: the middle of the picture is still the middle, the corners are out of view.
        val first = events("button").size
        tapAt(640f, 360f)
        waitFor("a click") { events("button").size >= first + 2 }
        val middle = events("button").last()
        assertTrue("the middle is where it was: $middle", abs(middle.num("x") - 640) <= 3 && abs(middle.num("y") - 360) <= 3)
        val buttons = events("button").size
        passTime(700)
        // What was the place of 300,200 while the whole screen was shown is another place now.
        tapAt(300f, 200f)
        waitFor("a click") { events("button").size >= buttons + 2 }
        val elsewhere = events("button").last()
        assertTrue("zoomed about three times: $elsewhere", elsewhere.num("x") in 500.0..560.0 && elsewhere.num("y") in 290.0..320.0)

        // The menu offers the whole screen again.
        composeRule.onNodeWithTag("desktop-more-btn").performClick()
        waitFor("the menu") { shown("Show the whole screen") }
        composeRule.onNodeWithText("Show the whole screen").performClick()
        settle()
        passTime(700)
        val then = events("button").size
        tapAt(300f, 200f)
        waitFor("a click") { events("button").size >= then + 2 }
        val back = events("button").last()
        assertTrue("whole again: $back", abs(back.num("x") - 300) <= 1.5 && abs(back.num("y") - 200) <= 1.5)
    }

    @Test
    fun asATouchpad_theFingerMovesThePointer_aTapClicksWhereItIs_andTwoFingersScroll() {
        open()
        waitForPicture()
        composeRule.onNodeWithTag("desktop-mode-btn").performClick()
        waitFor("the touchpad") { composeRule.onNodeWithTag("desktop-mode-btn").fetchSemanticsNode().config.getOrNull(SemanticsProperties.StateDescription) == "trackpad" }
        try {
            val moves = events("move").size
            val buttons = events("button").size
            val v = view()
            // Anywhere on the picture: it is the movement that counts, not the place.
            val x = v.width * 0.8f
            val y = v.height * 0.8f
            finger(MotionEvent.ACTION_DOWN, x, y)
            passTime(20)
            for (i in 1..10) {
                finger(MotionEvent.ACTION_MOVE, x - 12f * i, y - 6f * i)
                passTime(16)
            }
            finger(MotionEvent.ACTION_UP, x - 120f, y - 60f)
            waitFor("the pointer to move") { events("move").size > moves }
            val path = events("move").drop(moves)
            // From the middle of the screen, where the pointer starts, to the left and up; and it did not jump to the finger.
            assertTrue("started near the middle: ${path.first()}", abs(path.first().num("x") - 640) < 60 && abs(path.first().num("y") - 360) < 60)
            assertTrue("went left and up: ${path.last()}", path.last().num("x") < 560 && path.last().num("y") < 330)
            assertTrue("in small steps", path.zipWithNext().all { (a, b) -> abs(a.num("x") - b.num("x")) < 80 })
            assertEquals("moving is not clicking", buttons, events("button").size)
            val at = path.last()

            passTime(700)
            // A tap somewhere else entirely clicks where the pointer is.
            finger(MotionEvent.ACTION_DOWN, 100f, 100f)
            passTime(40)
            finger(MotionEvent.ACTION_UP, 100f, 100f)
            waitFor("the click") { events("button").size >= buttons + 2 }
            val click = events("button").drop(buttons)
            assertEquals(at.num("x"), click[0].num("x"), 0.6)
            assertEquals(at.num("y"), click[0].num("y"), 0.6)

            // Two fingers moving together scroll.
            passTime(700)
            val scrolls = events("scroll").size
            val cx = v.width / 2f
            val cy = v.height / 2f
            fingers(MotionEvent.ACTION_DOWN, cx - 60f to cy)
            fingers(secondFinger(true), cx - 60f to cy, cx + 60f to cy)
            for (i in 1..6) {
                passTime(16)
                fingers(MotionEvent.ACTION_MOVE, cx - 60f to cy - 30f * i, cx + 60f to cy - 30f * i)
            }
            fingers(secondFinger(false), cx - 60f to cy - 180f, cx + 60f to cy - 180f)
            fingers(MotionEvent.ACTION_UP, cx - 60f to cy - 180f)
            waitFor("the scrolling") { events("scroll").size > scrolls }
            assertTrue(events("scroll").drop(scrolls).all { it.num("y") > 0 })

            // Two fingers tapping: the right button.
            passTime(700)
            val then = events("button").size
            fingers(MotionEvent.ACTION_DOWN, cx - 60f to cy)
            fingers(secondFinger(true), cx - 60f to cy, cx + 60f to cy)
            passTime(60)
            fingers(secondFinger(false), cx - 60f to cy, cx + 60f to cy)
            fingers(MotionEvent.ACTION_UP, cx - 60f to cy)
            waitFor("the right click") { events("button").size >= then + 2 }
            assertEquals(listOf(3 to true, 3 to false), events("button").drop(then).map { it.int("button") to it.flag("down") })
        } finally {
            runBlocking { app.graph.prefs.update { it.copy(desktopTouchMode = "touch") } }
        }
    }

    @Test
    fun aMouseIsTheMouse_withItsButtonsAndItsWheel() {
        open()
        waitForPicture()
        val moves = events("move").size
        val buttons = events("button").size
        val steps = events("steps").size
        val (x, y) = onView(400f, 250f)
        mouse(MotionEvent.ACTION_HOVER_MOVE, x, y)
        waitFor("the pointer") { events("move").size > moves }
        val at = events("move").last()
        assertTrue("the pointer is where the mouse is: $at", abs(at.num("x") - 400) <= 1.5 && abs(at.num("y") - 250) <= 1.5)
        // Left button: down, dragged, up.
        mouse(MotionEvent.ACTION_DOWN, x, y, buttons = MotionEvent.BUTTON_PRIMARY)
        val (x2, y2) = onView(700f, 300f)
        mouse(MotionEvent.ACTION_MOVE, x2, y2, buttons = MotionEvent.BUTTON_PRIMARY)
        mouse(MotionEvent.ACTION_UP, x2, y2)
        // Right, middle, and the two at the side.
        for (b in listOf(MotionEvent.BUTTON_SECONDARY, MotionEvent.BUTTON_TERTIARY, MotionEvent.BUTTON_BACK, MotionEvent.BUTTON_FORWARD)) {
            mouse(MotionEvent.ACTION_BUTTON_PRESS, x2, y2, buttons = b)
            mouse(MotionEvent.ACTION_BUTTON_RELEASE, x2, y2)
        }
        // The wheel: two clicks away from the hand (up), one towards it.
        mouse(MotionEvent.ACTION_SCROLL, x2, y2, wheel = 2f)
        mouse(MotionEvent.ACTION_SCROLL, x2, y2, wheel = -1f)
        waitFor("everything the mouse did") { events("button").size >= buttons + 10 && events("steps").size >= steps + 3 }
        val pressed = events("button").drop(buttons)
        assertEquals(
            listOf(1 to true, 1 to false, 3 to true, 3 to false, 2 to true, 2 to false, 8 to true, 8 to false, 9 to true, 9 to false),
            pressed.map { it.int("button") to it.flag("down") },
        )
        assertTrue("dragged to ${pressed[1]}", abs(pressed[1].num("x") - 700) <= 1.5 && abs(pressed[1].num("y") - 300) <= 1.5)
        assertEquals(listOf(-1.0, -1.0, 1.0), events("steps").drop(steps).map { it.num("y") })
    }

    @Test
    fun aRealKeyboardTypesWhatItsKeysSay_andTheOneOnTheScreenAnything() {
        open()
        waitForPicture()
        var from = events("key").size
        // A letter, the same with Shift held, Return, an arrow, a function key.
        press(KeyEvent.KEYCODE_A)
        key(KeyEvent.KEYCODE_SHIFT_LEFT, true, KeyEvent.META_SHIFT_ON or KeyEvent.META_SHIFT_LEFT_ON)
        press(KeyEvent.KEYCODE_A, KeyEvent.META_SHIFT_ON or KeyEvent.META_SHIFT_LEFT_ON)
        key(KeyEvent.KEYCODE_SHIFT_LEFT, false)
        press(KeyEvent.KEYCODE_ENTER)
        press(KeyEvent.KEYCODE_DPAD_LEFT)
        press(KeyEvent.KEYCODE_F5)
        press(KeyEvent.KEYCODE_TAB)
        waitFor("the keys") { events("key").size >= from + 14 }
        assertEquals(
            listOf("61↓", "61↑", "ffe1↓", "41↓", "41↑", "ffe1↑", "ff0d↓", "ff0d↑", "ff51↓", "ff51↑", "ffc2↓", "ffc2↑", "ff09↓", "ff09↑"),
            keys(from),
        )
        // Ctrl+C is Ctrl held and a plain c, whatever the device makes of the two together.
        from = events("key").size
        key(KeyEvent.KEYCODE_CTRL_LEFT, true, KeyEvent.META_CTRL_ON or KeyEvent.META_CTRL_LEFT_ON)
        press(KeyEvent.KEYCODE_C, KeyEvent.META_CTRL_ON or KeyEvent.META_CTRL_LEFT_ON)
        key(KeyEvent.KEYCODE_CTRL_LEFT, false)
        waitFor("Ctrl+C") { events("key").size >= from + 4 }
        assertEquals(listOf("ffe3↓", "63↓", "63↑", "ffe3↑"), keys(from))
        // A key that is let go of after Shift is: what goes up is what went down.
        from = events("key").size
        key(KeyEvent.KEYCODE_SHIFT_LEFT, true, KeyEvent.META_SHIFT_ON)
        key(KeyEvent.KEYCODE_B, true, KeyEvent.META_SHIFT_ON)
        key(KeyEvent.KEYCODE_SHIFT_LEFT, false)
        key(KeyEvent.KEYCODE_B, false)
        waitFor("the keys") { events("key").size >= from + 4 }
        assertEquals(listOf("ffe1↓", "42↓", "ffe1↑", "42↑"), keys(from))
        // The phone's own keys stay the phone's.
        from = events("key").size
        composeRule.runOnUiThread {
            val now = SystemClock.uptimeMillis()
            assertFalse(view().dispatchKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_VOLUME_UP, 0)))
        }

        // The keyboard on the screen: whatever it commits is typed, in any script.
        val input = composeRule.runOnUiThread<android.view.inputmethod.InputConnection> { view().onCreateInputConnection(EditorInfo())!! }
        composeRule.runOnUiThread { input.commitText("Né ₹", 1) }
        waitFor("the text") { events("key").size >= from + 8 }
        assertEquals(listOf("4e↓", "4e↑", "e9↓", "e9↑", "20↓", "20↑", "10020b9↓", "10020b9↑"), keys(from))
        // A keyboard that shows a word while it is written and changes its mind: typed, corrected, typed.
        from = events("key").size
        composeRule.runOnUiThread {
            input.setComposingText("te", 1)
            input.setComposingText("tea", 1)
            input.setComposingText("ten", 1)
            input.commitText("tent", 1)
            input.deleteSurroundingText(2, 0)
        }
        waitFor("the corrections") { events("key").size >= from + 16 }
        assertEquals(
            listOf("74↓", "74↑", "65↓", "65↑", "61↓", "61↑", "ff08↓", "ff08↑", "6e↓", "6e↑", "74↓", "74↑", "ff08↓", "ff08↑", "ff08↓", "ff08↑"),
            keys(from),
        )
    }

    /** A key event as Android hands it over: from a device, with flags. */
    private fun rawKey(code: Int, down: Boolean, source: Int = InputDevice.SOURCE_KEYBOARD, device: Int = 7, flags: Int = 0): Boolean =
        composeRule.runOnUiThread<Boolean> {
            val now = SystemClock.uptimeMillis()
            view().dispatchKeyEvent(KeyEvent(now, now, if (down) KeyEvent.ACTION_DOWN else KeyEvent.ACTION_UP, code, 0, 0, device, 0, flags, source))
        }

    /**
     * What a real keyboard and mouse do on a real phone, found with virtual USB devices (scripts/phone/hid.py):
     * Android reports a mouse's side buttons as its own Back and Forward keys, makes up a Menu key for
     * Ctrl+Esc, and takes the Windows key with H for itself after the app has already seen the key go down.
     */
    @Test
    fun whatAndroidMakesOfARealMouseAndKeyboard_isPutRightForTheDesktop() {
        open()
        waitForPicture()
        val (x, y) = onView(500f, 300f)
        mouse(MotionEvent.ACTION_HOVER_MOVE, x, y)
        val buttons = events("button").size
        // The mouse's side buttons arrive as keys. They are buttons, and the desktop stays open.
        assertTrue(rawKey(KeyEvent.KEYCODE_BACK, true, source = InputDevice.SOURCE_MOUSE))
        assertTrue("the Back that Android makes of it is not a reason to leave", view().wasMouseBack())
        assertTrue(rawKey(KeyEvent.KEYCODE_BACK, false, source = InputDevice.SOURCE_MOUSE, flags = KeyEvent.FLAG_CANCELED))
        assertTrue(rawKey(KeyEvent.KEYCODE_FORWARD, true, source = InputDevice.SOURCE_MOUSE))
        assertTrue(rawKey(KeyEvent.KEYCODE_FORWARD, false, source = InputDevice.SOURCE_MOUSE))
        waitFor("the side buttons") { events("button").size >= buttons + 4 }
        assertEquals(listOf(8 to true, 8 to false, 9 to true, 9 to false), events("button").drop(buttons).map { it.int("button") to it.flag("down") })

        // A keyboard's own Back key closes the desktop (Android leaves that to the app where it hands the app
        // the keyboard's shortcuts); one that Android cancelled does not.
        var closed = 0
        composeRule.runOnUiThread { view().onBack = { closed++ } }
        passTime(900) // the side button's Back is a moment ago, not now
        rawKey(KeyEvent.KEYCODE_BACK, true)
        rawKey(KeyEvent.KEYCODE_BACK, false, flags = KeyEvent.FLAG_CANCELED)
        assertEquals(0, closed)
        rawKey(KeyEvent.KEYCODE_BACK, true)
        rawKey(KeyEvent.KEYCODE_BACK, false)
        assertEquals(1, closed)

        var from = events("key").size
        // Ctrl+Esc is Android's own: the app sees Ctrl, and then a Menu key that no keyboard sent.
        rawKey(KeyEvent.KEYCODE_CTRL_LEFT, true)
        rawKey(KeyEvent.KEYCODE_CTRL_LEFT, false, flags = KeyEvent.FLAG_CANCELED)
        assertTrue("swallowed, not passed on", rawKey(KeyEvent.KEYCODE_MENU, true, device = android.view.KeyCharacterMap.VIRTUAL_KEYBOARD))
        rawKey(KeyEvent.KEYCODE_MENU, false, device = android.view.KeyCharacterMap.VIRTUAL_KEYBOARD)
        // A keyboard's real Menu key is one.
        rawKey(KeyEvent.KEYCODE_MENU, true)
        rawKey(KeyEvent.KEYCODE_MENU, false)
        waitFor("the keys") { events("key").size >= from + 4 }
        assertEquals(listOf("ffe3↓", "ffe3↑", "ff67↓", "ff67↑"), keys(from))

        // The Windows key with H is Android's "home": the app saw the Windows key go down and is told that
        // it does not count. Let go of on its own it would open the desktop's overview; Shift in between
        // says that it was not a tap.
        from = events("key").size
        rawKey(KeyEvent.KEYCODE_META_LEFT, true)
        rawKey(KeyEvent.KEYCODE_META_LEFT, false, flags = KeyEvent.FLAG_CANCELED)
        waitFor("the keys") { events("key").size >= from + 4 }
        assertEquals(listOf("ffeb↓", "ffe1↓", "ffe1↑", "ffeb↑"), keys(from))
        // On its own, and let go of as usual, it is the Windows key.
        from = events("key").size
        rawKey(KeyEvent.KEYCODE_META_LEFT, true)
        rawKey(KeyEvent.KEYCODE_META_LEFT, false)
        waitFor("the keys") { events("key").size >= from + 2 }
        assertEquals(listOf("ffeb↓", "ffeb↑"), keys(from))

        // A tablet's keyboard app is asked first about a real keyboard's keys. It passed on a key going down
        // and kept its going up to itself: the key must not stay down on the desktop.
        from = events("key").size
        val input = composeRule.runOnUiThread<android.view.inputmethod.InputConnection> { view().onCreateInputConnection(EditorInfo())!! }
        composeRule.runOnUiThread {
            val now = SystemClock.uptimeMillis()
            input.sendKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_A, 0, 0, 7, 0, KeyEvent.FLAG_FROM_SYSTEM, InputDevice.SOURCE_KEYBOARD))
        }
        // (The going up arrives the ordinary way, or never: nothing more is sent for it.)
        rawKey(KeyEvent.KEYCODE_A, false)
        waitFor("the key, whole") { events("key").size >= from + 2 }
        passTime(200)
        assertEquals(listOf("61↓", "61↑"), keys(from))

        // The same app passes Back on as a key that does not say where it is from. With the mouse over the
        // picture it is the mouse's side button; otherwise it closes the desktop.
        val before = events("button").size
        val closedBefore = closed
        mouse(MotionEvent.ACTION_HOVER_MOVE, x, y)
        composeRule.runOnUiThread {
            val now = SystemClock.uptimeMillis()
            input.sendKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_BACK, 0, 0, -1, 0, KeyEvent.FLAG_SOFT_KEYBOARD, 0))
            input.sendKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_UP, KeyEvent.KEYCODE_BACK, 0, 0, -1, 0, KeyEvent.FLAG_SOFT_KEYBOARD, 0))
        }
        waitFor("the side button") { events("button").size >= before + 2 }
        assertEquals(listOf(8 to true, 8 to false), events("button").drop(before).map { it.int("button") to it.flag("down") })
        assertEquals("the desktop stayed", closedBefore, closed)
        // A finger was the last thing used: Back is Back.
        tapAt(100f, 100f)
        composeRule.runOnUiThread {
            val now = SystemClock.uptimeMillis()
            input.sendKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_BACK, 0, 0, -1, 0, KeyEvent.FLAG_SOFT_KEYBOARD, 0))
            input.sendKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_UP, KeyEvent.KEYCODE_BACK, 0, 0, -1, 0, KeyEvent.FLAG_SOFT_KEYBOARD, 0))
        }
        assertEquals(closedBefore + 1, closed)
    }

    @Test
    fun keyCombinationsThePhoneCannotType_arePressedFromTheList() {
        open()
        waitForPicture()
        val from = events("key").size
        composeRule.onNodeWithTag("desktop-keys-btn").performClick()
        waitFor("the list of combinations") { tagged("desktop-combo-ctrl-alt-del") }
        saveShot("desktop-phone-keys.png")
        composeRule.onNodeWithTag("desktop-combo-ctrl-alt-del").performClick()
        waitFor("the keys") { events("key").size >= from + 6 }
        assertEquals(listOf("ffe3↓", "ffe9↓", "ffff↓", "ffff↑", "ffe9↑", "ffe3↑"), keys(from))
    }

    @Test
    fun whatIsCopiedThereIsOnThePhone_andThePhonesClipboardIsPastedThere() {
        open()
        waitForPicture()
        // F12 makes the test screen copy something.
        press(KeyEvent.KEYCODE_F12)
        waitFor("the desktop's text on the phone") { clipboard().startsWith("copied on the test screen") }
        assertTrue(clipboard(), clipboard().endsWith("— ünïcödé ✓"))

        app.getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText("t", "from the phone — ₹ नमस्ते"))
        val from = events("key").size
        composeRule.onNodeWithTag("desktop-more-btn").performClick()
        waitFor("the menu") { shown("Paste this device's clipboard") }
        composeRule.onNodeWithText("Paste this device's clipboard").performClick()
        waitFor("the paste") { events("clipboard").any { it["text"]?.jsonPrimitive?.content == "from the phone — ₹ नमस्ते" } && events("key").size >= from + 4 }
        assertEquals(listOf("ffe3↓", "76↓", "76↑", "ffe3↑"), keys(from))
        // The text was there before the keys were: in the order of things, not by luck.
        val all = events()
        assertTrue(all.indexOfLast { it["kind"]?.jsonPrimitive?.content == "clipboard" } < all.indexOfLast { it["kind"]?.jsonPrimitive?.content == "key" } - 3)
    }

    @Test
    fun whenTheComputerGoesAway_thePictureStaysAndComesBackToLife() {
        open()
        waitForPicture()
        box.goAway()
        waitFor("word that the connection is lost", timeoutMs = 30_000, passTime = true) { phase() == "Lost" && shown("Reconnecting") }
        box.comeBack()
        waitFor("the desktop to be live again", timeoutMs = 60_000, passTime = true) { phase() == "Live" }
        val buttons = events("button").size
        tapAt(300f, 200f)
        waitFor("a click on the desktop that came back") { events("button").size >= buttons + 2 }
    }

    @Test
    fun theDesktopIsInTheListOfTerminals_andOnTheHostsPage() {
        conn = box.connect(app)
        composeRule.setContent { Harness { TerminalsScreen() } }
        waitFor("the desktop in the list") { tagged("desktop-row-${box.config.id}") }
        assertTrue(textsOnScreen(), shown("Test screen") && shown("see and use its screen"))
        saveShot("desktop-phone-list.png")
        composeRule.onNodeWithTag("desktop-row-${box.config.id}").performClick()
        waitFor("the desktop to open") { tagged("opened-desktop") }
    }

    @Test
    fun theHostsPageSaysWhatDesktopThereIs_andOpensIt() {
        conn = box.connect(app)
        composeRule.setContent { Harness { ManageScreen() } }
        waitFor("the desktop's block") { tagged("host-desktop-open") }
        assertTrue(textsOnScreen(), shown("see its screen and use it from this device"))
        scrollIntoView("host-desktop-open")
        composeRule.onNodeWithTag("host-desktop-open").performClick()
        waitFor("the desktop to open") { tagged("opened-desktop") }
    }
}

/** A computer whose screen is locked: the phone says so, unlocks it when asked, and the computer locks it again. */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class DesktopLockedPhoneTest : DesktopTestBase() {

    companion object {
        private lateinit var box: TestDaemon

        @JvmStatic
        @BeforeClass
        fun startDaemon() {
            box = TestDaemon.start(extraEnv = mapOf("AGENTC_DESKTOP_FAKE_LOCKED" to "1"))
        }

        @JvmStatic
        @AfterClass
        fun stopDaemon() {
            runCatching { box.stop() }
        }
    }

    override val daemon: TestDaemon get() = box

    private fun locks(): String = events().mapNotNull { it["kind"]?.jsonPrimitive?.content }.filter { it == "lock" || it == "unlock" }.joinToString(" ")

    @Test
    fun aLockedScreen_isUnlockedFromThePhone_andLockedAgainWhenThePhoneLeaves() {
        conn = box.connect(app)
        val showing = androidx.compose.runtime.mutableStateOf("desktop")
        composeRule.setContent {
            Harness {
                when (showing.value) {
                    "desktop" -> DesktopScreen()
                    "list" -> TerminalsScreen()
                }
            }
        }
        waitFor("word that the screen is locked") { phase() == "Locked" && tagged("desktop-unlock-btn") }
        assertTrue(textsOnScreen(), shown("The screen is locked.") && shown("It is locked again when you leave."))
        assertEquals("", locks())
        saveShot("desktop-phone-locked.png")

        composeRule.onNodeWithTag("desktop-unlock-btn").performClick()
        waitForPicture()
        assertEquals("unlock", locks())

        // Leaving: the computer puts the lock back by itself.
        composeRule.runOnUiThread { showing.value = "" }
        waitFor("the lock to be back", timeoutMs = 20_000, passTime = true) { locks() == "unlock lock" }

        // And the list of terminals says that it is locked.
        composeRule.runOnUiThread { showing.value = "list" }
        waitFor("the list to say so") { shown("the screen is locked") }
    }
}

/**
 * A computer whose desktop comes from a VNC server of its own (a Raspberry Pi's wayvnc, a Mac's screen sharing):
 * the daemon passes the protocol on, and the app talks to that server as the VNC client it is. Here the server
 * is the daemon's stand-in for one (AGENTC_DESKTOP_FAKE_VNC), with the test screen on it.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class DesktopVncPhoneTest : DesktopTestBase() {

    companion object {
        private lateinit var box: TestDaemon

        @JvmStatic
        @BeforeClass
        fun startDaemon() {
            box = TestDaemon.start(extraEnv = mapOf("AGENTC_DESKTOP_FAKE_VNC" to "1"))
        }

        @JvmStatic
        @AfterClass
        fun stopDaemon() {
            runCatching { box.stop() }
        }
    }

    override val daemon: TestDaemon get() = box

    @Test
    fun aDesktopFromAVncServer_isShownAndUsed_andItsPictureIsSetTheVncWay() {
        open()
        waitForPicture()
        // What is shown says that it comes through a VNC server, and makes up no figures it does not have.
        waitFor("what is shown to be named") { shown("vnc") && shown("1280×720") }
        assertFalse(textsOnScreen(), shown(" fps") || shown(" ms"))
        saveShot("desktop-phone-vnc.png")

        // A tap is a click where it lands; what is typed arrives.
        tapAt(400f, 300f)
        waitFor("the click on the VNC server's screen") {
            events("button").any { it.flag("down") && it.int("button") == 1 && abs(it.num("x") - 400) < 3 && abs(it.num("y") - 300) < 3 }
        }
        press(KeyEvent.KEYCODE_A)
        waitFor("the key at the VNC server") { events("key").any { it.int("keysym") == 'a'.code && it.flag("down") } }

        // How good a picture: the server is asked in the protocol's own figures (one more is written down:
        // 8 for the 7 of Balanced, 5 for the 4 of Data saver).
        waitFor("the wish for a balanced picture") { events("quality").any { it.int("level") == 8 } }
        composeRule.onNodeWithTag("desktop-more-btn").performClick()
        composeRule.onNodeWithTag("desktop-quality-low").performClick()
        waitFor("the wish for a light picture") { events("quality").lastOrNull()?.int("level") == 5 }
        waitForPicture()
    }
}
