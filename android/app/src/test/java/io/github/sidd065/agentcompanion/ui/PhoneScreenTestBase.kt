package io.github.sidd065.agentcompanion.ui

import android.content.ClipboardManager
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.os.SystemClock
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.view.inspector.WindowInspector
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.navigation.NavHostController
import androidx.navigation.NavType
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import androidx.navigation.navArgument
import androidx.test.core.app.ApplicationProvider
import io.github.sidd065.agentcompanion.App
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.terminal.TerminalTextScreen
import io.github.sidd065.agentcompanion.ui.theme.AppTheme
import kotlinx.coroutines.test.StandardTestDispatcher
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.robolectric.Shadows.shadowOf
import java.io.File
import java.io.FileOutputStream

/**
 * What a test of the phone's real screens needs: a screen-sized activity, the app's theme and navigation around
 * the screen under test, a daemon to talk to, and ways to look at the result (texts, pictures, the clipboard,
 * what was opened in the browser).
 */
abstract class PhoneScreenTestBase {

    /**
     * The screens' coroutines run on the test's thread, one after the other, as they run on the main thread of
     * a phone. By default an answer from the daemon carries on right on the network thread it arrived on and
     * writes the screen's state from there, which no phone does: a sheet that was being put together at that
     * very moment could miss the change for good. (Seen with the folder picker in the first test of a run, when
     * everything is slow: the folders were listed and "Use this folder" stayed disabled.)
     */
    private val screenDispatcher = StandardTestDispatcher()

    @get:Rule
    val composeRule = createAndroidComposeRule<ComponentActivity>(effectContext = screenDispatcher)

    /**
     * Lets the screens' coroutines do whatever is ready for them (an effect that was just started, an answer
     * from the daemon) and waits for the screen to come to rest. Use it wherever a test would wait for idle:
     * with the coroutines on the test's own thread, nothing of theirs happens unless the test says so.
     */
    protected fun settle() {
        repeat(3) {
            screenDispatcher.scheduler.runCurrent()
            composeRule.waitForIdle()
        }
    }

    /**
     * Scrolls the column a node stands in until the node is in view, and says whether it got there.
     *
     * Not performScrollTo: that asks for a scroll, looks again and asks again until the node has arrived, and
     * the scroll it asks for is a coroutine of the screen's, which here only runs when the test lets it (see
     * [settle]). For a node that really is out of view it never comes back.
     */
    protected fun scrollIntoView(tag: String): Boolean {
        repeat(8) {
            val node = composeRule.onNodeWithTag(tag).fetchSemanticsNode()
            val scroller = generateSequence(node.parent) { it.parent }.firstOrNull { SemanticsActions.ScrollBy in it.config } ?: return true
            val view = scroller.boundsInRoot
            val top = node.positionInRoot.y
            val bottom = top + node.size.height
            val dy = when {
                bottom > view.bottom + 1f -> minOf(bottom - view.bottom, top - view.top)
                top < view.top - 1f -> top - view.top
                else -> return true
            }
            composeRule.runOnUiThread { scroller.config[SemanticsActions.ScrollBy].action?.invoke(0f, dy) }
            settle()
        }
        return false
    }

    internal abstract val daemon: TestDaemon

    protected val app: App get() = ApplicationProvider.getApplicationContext()

    protected fun connect(): HostConnection = daemon.connect(app)

    companion object {
        /** Printed whole by a program, so the terminal wraps it over four rows. */
        const val SIGN_IN = "https://accounts.example.com/o/oauth2/auth?client_id=1234567890-abcdefghij.apps.example.com&redirect_uri=urn%3Aietf%3Awg%3Aoauth%3A2.0%3Aoob&scope=profile+email&state=XyZ_0123456789"
        /** Wrapped by the program itself behind an indent and marked as a hyperlink, as Claude Code does. */
        const val RELEASE = "https://github.com/Sidd065/agent-companion/releases/tag/v0.6.6"
        const val DOCS = "https://example.com/docs"

        /** What the test terminal shows, 46 columns wide. */
        val terminalProgram = """
            #!/bin/sh
            printf 'Sign in at:\n'
            printf '%s\n' '$SIGN_IN'
            printf 'Release notes:\n'
            printf '  \033]8;id=a1;$RELEASE\033\\https://github.com/Sidd065/agent-companion/r\033]8;;\033\\\n'
            printf '  \033]8;id=a1;$RELEASE\033\\eleases/tag/v0.6.6\033]8;;\033\\\n'
            printf 'Docs: $DOCS (see section 2).\n'
            printf 'READY\n'
            exec sleep 600
        """.trimIndent() + "\n"

        private val outDir: File
            get() = File(System.getenv("VISUAL_ANDROID_OUT") ?: "/tmp/visual-android").apply { mkdirs() }
    }

    @Composable
    protected fun Themed(nav: NavHostController, content: @Composable () -> Unit) {
        val snack = remember { SnackbarHostState() }
        AppTheme(theme = "dark", dynamic = false, textScale = 1f) {
            CompositionLocalProvider(LocalNav provides nav, LocalSnack provides snack) {
                HostScope(daemon.config.id) { Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) { content() } }
            }
        }
    }

    /** The screen under test plus the two places it can lead to. */
    @Composable
    protected fun Harness(onThreadOpened: (String) -> Unit = {}, content: @Composable () -> Unit) {
        val nav = rememberNavController()
        val hArg = navArgument("h") { type = NavType.StringType; defaultValue = "" }
        NavHost(nav, startDestination = "root") {
            composable("root") { Themed(nav) { content() } }
            composable(
                ROUTE_TERM_TEXT,
                arguments = listOf(navArgument("tid") { type = NavType.StringType }, navArgument("sp") { type = NavType.IntType; defaultValue = 12 }, hArg),
            ) { Themed(nav) { TerminalTextScreen(termId = it.arguments?.getString("tid").orEmpty(), fontSp = it.arguments?.getInt("sp") ?: 12) } }
            composable(ROUTE_DESKTOP, arguments = listOf(hArg)) { Themed(nav) { Text("opened the desktop", Modifier.testTag("opened-desktop")) } }
            composable(
                ROUTE_CHAT,
                arguments = listOf(navArgument("sid") { type = NavType.StringType }, navArgument("prefill") { type = NavType.StringType; defaultValue = "" }, hArg),
            ) {
                val sid = it.arguments?.getString("sid").orEmpty()
                LaunchedEffect(sid) { onThreadOpened(sid) }
                Themed(nav) { Text("opened thread $sid", Modifier.testTag("opened-thread")) }
            }
        }
    }

    /**
     * A picture of everything on the screen: the activity and, above it, any sheet, menu or dialog. Those live
     * in windows of their own, which a capture of the activity's content does not include.
     */
    protected fun saveShot(name: String): Bitmap {
        settle()
        Thread.sleep(700) // sheets, menus and dialogs slide or fade in
        settle()
        val windows = composeRule.runOnUiThread<List<View>> { WindowInspector.getGlobalWindowViews().filter { it.width > 0 && it.height > 0 } }
        val base = windows.first()
        val bmp = Bitmap.createBitmap(base.width, base.height, Bitmap.Config.ARGB_8888)
        composeRule.runOnUiThread {
            // A surface for video cannot be drawn into a picture like this one (and has nothing on it here:
            // there is no video decoder in these tests). It sits out.
            val surfaces = ArrayList<View>()
            fun collect(v: View) {
                if (v is android.view.TextureView && v.visibility == View.VISIBLE) surfaces += v
                if (v is ViewGroup) for (i in 0 until v.childCount) collect(v.getChildAt(i))
            }
            windows.forEach { collect(it) }
            surfaces.forEach { it.visibility = View.INVISIBLE }
            val canvas = Canvas(bmp)
            for (v in windows) {
                val lp = v.layoutParams as? WindowManager.LayoutParams
                if (lp != null && lp.flags and WindowManager.LayoutParams.FLAG_DIM_BEHIND != 0) {
                    canvas.drawColor(android.graphics.Color.argb((lp.dimAmount * 255).toInt().coerceIn(0, 255), 0, 0, 0))
                }
                val at = IntArray(2)
                v.getLocationOnScreen(at)
                canvas.save()
                canvas.translate(at[0].toFloat(), at[1].toFloat())
                v.draw(canvas)
                canvas.restore()
            }
            surfaces.forEach { it.visibility = View.VISIBLE }
        }
        FileOutputStream(File(outDir, name)).use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
        return bmp
    }

    /** The texts on screen, for a failure message that says what was there instead. */
    protected fun textsOnScreen(): String = runCatching {
        composeRule.onAllNodes(hasText("", substring = true)).fetchSemanticsNodes()
            .flatMap { n -> n.config.getOrNull(SemanticsProperties.Text)?.map { it.text } ?: emptyList() }
            .joinToString(" | ").take(1200)
    }.getOrElse { "unreadable: ${it.message}" }

    /**
     * Waits for [cond]. Work the app queues for its main thread (an answer from the daemon resuming a coroutine,
     * a navigation) only runs when the test lets it, so every round starts by doing that.
     */
    protected fun waitFor(what: String, timeoutMs: Long = 20_000, passTime: Boolean = false, cond: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (true) {
            settle()
            if (cond()) return
            if (System.currentTimeMillis() > deadline) {
                runCatching { saveShot("FAILED-" + what.replace(Regex("[^A-Za-z0-9]+"), "-") + ".png") }
                throw AssertionError("gave up waiting for: $what\non screen: ${textsOnScreen()}")
            }
            Thread.sleep(40)
            // A timer a screen runs for itself ("try again in a second") counts on the test's own clock, which
            // only moves when told to. [passTime] lets it move with the time really spent waiting.
            if (passTime) composeRule.mainClock.advanceTimeBy(40)
        }
    }

    protected fun clipboard(): String =
        app.getSystemService(ClipboardManager::class.java).primaryClip?.getItemAt(0)?.text?.toString().orEmpty()

    protected fun nextOpenedLink(): String? {
        val i = shadowOf(app).nextStartedActivity ?: return null
        assertEquals(Intent.ACTION_VIEW, i.action)
        return i.dataString
    }

    /** The text view of the select-text page, once it shows the terminal's text. */
    protected fun findTerminalText(v: View = composeRule.activity.window.decorView): TextView? {
        if (v is TextView && v.isTextSelectable && v.text.isNotEmpty()) return v
        if (v is ViewGroup) for (i in 0 until v.childCount) findTerminalText(v.getChildAt(i))?.let { return it }
        return null
    }

    /** The first view of [type] on the screen. */
    protected fun <T : View> findView(type: Class<T>, v: View = composeRule.activity.window.decorView): T? {
        if (type.isInstance(v)) return type.cast(v)
        if (v is ViewGroup) for (i in 0 until v.childCount) findView(type, v.getChildAt(i))?.let { return it }
        return null
    }

    protected fun tap(tv: TextView, x: Float, y: Float) = composeRule.runOnUiThread {
        val t = SystemClock.uptimeMillis()
        tv.dispatchTouchEvent(MotionEvent.obtain(t, t, MotionEvent.ACTION_DOWN, x, y, 0))
        tv.dispatchTouchEvent(MotionEvent.obtain(t, t + 40, MotionEvent.ACTION_UP, x, y, 0))
    }

    /** Where the character at [offset] is drawn, in the text view's own coordinates. */
    protected fun pointOf(tv: TextView, offset: Int): Pair<Float, Float> {
        val l = tv.layout
        val line = l.getLineForOffset(offset)
        return (l.getPrimaryHorizontal(offset) + tv.totalPaddingLeft + 2f) to ((l.getLineTop(line) + l.getLineBottom(line)) / 2f + tv.totalPaddingTop)
    }
}
