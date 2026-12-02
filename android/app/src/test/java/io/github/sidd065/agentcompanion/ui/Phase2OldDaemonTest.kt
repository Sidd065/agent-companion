package io.github.sidd065.agentcompanion.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import io.github.sidd065.agentcompanion.core.TermLinks
import io.github.sidd065.agentcompanion.ui.chat.ChatScreen
import io.github.sidd065.agentcompanion.ui.terminal.TerminalLinksSheet
import io.github.sidd065.agentcompanion.ui.terminal.TerminalTextScreen
import kotlinx.coroutines.runBlocking
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Before
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

/**
 * This app against the daemon of the release before it. A phone is usually updated before the computers are,
 * so the new screens have to work with a daemon that knows nothing about them: it returns the terminal's rows
 * as shown, without the size, the rejoined lines or the hyperlinks.
 *
 * Runs only when AGENTC_OLD_DAEMON_BIN names that daemon's binary, for example
 * `AGENTC_OLD_DAEMON_BIN=~/release-v0.6.6/agentc-linux-amd64 ./gradlew testDebugUnitTest --tests '*Phase2OldDaemonTest*'`.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class Phase2OldDaemonTest : PhoneScreenTestBase() {

    companion object {
        private var shared: TestDaemon? = null

        @JvmStatic
        @BeforeClass
        fun startOldDaemon() {
            val bin = System.getenv("AGENTC_OLD_DAEMON_BIN")?.takeIf { it.isNotBlank() }?.let { File(it.replaceFirst("~", System.getProperty("user.home")!!)) }
            if (bin != null && bin.canExecute()) shared = TestDaemon.start(bin)
        }

        @JvmStatic
        @AfterClass
        fun stopDaemon() { shared?.stop() }
    }

    override val daemon: TestDaemon get() = shared!!

    /** Without the old daemon every test here is skipped (an assumption in the class set-up skips only the first). */
    @Before
    fun needsTheOldDaemon() {
        assumeTrue("AGENTC_OLD_DAEMON_BIN does not name the previous release's daemon", shared != null)
    }

    @Test
    fun linksAreStillFoundWhole_butMarkedAsPiecedTogether() {
        val conn = connect()
        try {
            println("OLD DAEMON: ${daemon.version}")
            val term = daemon.startTerminal(conn, terminalProgram)
            val screen = runBlocking { conn.captureTerm(term.id) }
            assertFalse("this daemon does not rejoin lines or keep hyperlinks", screen.joined || screen.escapes)
            assertEquals("the width comes from the terminal list instead", 46, screen.width)
            val links = TermLinks.newestFirst(TermLinks.parse(screen).links)
            assertEquals(listOf(DOCS, RELEASE, SIGN_IN), links.map { it.url })
            assertEquals("the two wrapped links are rebuilt from their rows", listOf(true, false, false), links.map { it.exact })

            composeRule.setContent { Harness { Box(Modifier.fillMaxSize()) { TerminalLinksSheet(conn, term.id, onDismiss = {}, onSelectText = {}) } } }
            waitFor("three links in the sheet") { composeRule.onAllNodesWithTag("term-link").fetchSemanticsNodes().size == 3 }
            composeRule.onNodeWithText(SIGN_IN).assertExists()
            assertEquals("and the list says so", 2, composeRule.onAllNodesWithText("Put together from", substring = true).fetchSemanticsNodes().size)
            saveShot("p2-old-daemon-links-sheet.png")
            composeRule.onAllNodesWithTag("term-link")[1].performClick()
            composeRule.waitForIdle()
            assertEquals(RELEASE, nextOpenedLink())
        } finally {
            conn.close()
        }
    }

    @Test
    fun theWidthThisPhoneSetItself_isUsedWhenTheTerminalListIsBehind() {
        val conn = connect()
        try {
            // Started 120 columns wide, then resized to 46 as when the phone attaches: for a few seconds the
            // terminal list still says 120.
            val term = daemon.startTerminal(conn, terminalProgram, cols = 46)
            val stale = runBlocking { conn.captureTerm(term.id) }.copy(width = 120)
            assertEquals("with the stale width nothing looks wrapped, so the link comes out cut short",
                SIGN_IN.take(46), TermLinks.newestFirst(TermLinks.parse(stale).links).last().url)
            val known = runBlocking { conn.captureTerm(term.id, knownWidth = 46) }
            assertEquals(46, known.width)
            assertEquals(listOf(DOCS, RELEASE, SIGN_IN), TermLinks.newestFirst(TermLinks.parse(known).links).map { it.url })
        } finally {
            conn.close()
        }
    }

    @Test
    fun selectTextPage_showsTheRowsAsTheTerminalDoes_andItsLinksOpenWhole() {
        val conn = connect()
        try {
            val term = daemon.startTerminal(conn, terminalProgram)
            composeRule.setContent { Harness { TerminalTextScreen(term.id, fontSp = 12) } }
            waitFor("the terminal text") { findTerminalText() != null }
            val tv = findTerminalText()!!
            val text = tv.text.toString()
            assertTrue("rows as shown: the sign-in link is split", text.contains(SIGN_IN.take(46) + "\n" + SIGN_IN.substring(46, 92)))
            val (x, y) = pointOf(tv, text.indexOf(SIGN_IN.substring(46, 92)) + 6)
            tap(tv, x, y)
            assertEquals("a tap on any row of it still opens the whole address", SIGN_IN, nextOpenedLink())
            composeRule.onNodeWithContentDescription("Copy all").assertExists()
        } finally {
            conn.close()
        }
    }

    @Test
    fun handOff_worksWithoutTheNewLaunchSettings() {
        val conn = connect()
        try {
            val source = daemon.startThread(conn, "Old daemon work", "Remember the code word HERON-7.")
            val opened = ArrayList<String>()
            composeRule.setContent { Harness(onThreadOpened = { opened.add(it) }) { ChatScreen(sessionId = source, prefill = "") } }
            waitFor("the conversation") { composeRule.onAllNodesWithText("Remember the code word HERON-7.").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithContentDescription("More").performClick()
            waitFor("the menu") { composeRule.onAllNodesWithText("Hand off to another agent…").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithText("Hand off to another agent…").performClick()
            waitFor("the hand-off sheet") { composeRule.onAllNodesWithTag("handoff-go").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithTag("handoff-go").performClick()
            waitFor("the new thread to open", 60_000) { opened.isNotEmpty() }
            runBlocking { conn.refreshSessions(force = true) }
            assertEquals("Old daemon work (fakeacp)", conn.session(opened.single())?.title)
        } finally {
            conn.close()
        }
    }
}
