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
import androidx.compose.ui.test.performTextInput
import io.github.sidd065.agentcompanion.graph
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
            settle()
            assertEquals(RELEASE, nextOpenedLink())
        } finally {
            conn.close()
        }
    }

    /**
     * The daemon of the release before keeps no unsent messages and no notes for the user's other devices.
     * With it, what is written stays on the phone, as it always did: nothing is sent that would land in a
     * place of the daemon's that nobody reads, and the notes say that they are on this device.
     */
    @Test
    fun whatIsWrittenStaysOnThePhone_whenTheDaemonKeepsNoneOfItForOtherDevices() {
        val conn = connect()
        try {
            assertFalse("this daemon says nothing of keeping drafts", conn.hasCapability(io.github.sidd065.agentcompanion.core.CAP_DRAFTS_SYNC))
            val id = daemon.startThread(conn, "Thread on an old daemon", "Hello there")
            val host = conn.config.id
            composeRule.setContent { Harness { ChatScreen(sessionId = id, prefill = "") } }
            waitFor("the conversation") { composeRule.onAllNodesWithText("FakeACP reply to: Hello there", substring = true).fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNode(androidx.compose.ui.test.hasSetTextAction()).performTextInput("Written on the phone")
            composeRule.runOnUiThread { app.graph.synced.setNote(host, id, "- [ ] a note on the phone") }
            // Long past the moment at which it would have been sent.
            repeat(20) {
                org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(150))
                settle()
            }
            runBlocking { conn.refreshSessions(force = true) }
            assertTrue("the daemon was sent the unsent message: ${conn.session(id)?.draft}", conn.session(id)?.draft.isNullOrEmpty())
            assertEquals("and it is still in the box", "Written on the phone", io.github.sidd065.agentcompanion.ui.chat.Drafts.peek(host, id)?.value?.text)
            assertEquals("- [ ] a note on the phone", app.graph.synced.note(host, id)?.text)
            assertFalse(app.graph.synced.notesAreShared(host))
            waitFor("the note above the box") { composeRule.onAllNodesWithText("Next: a note on the phone", substring = true).fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithText("Next: a note on the phone", substring = true).performClick()
            waitFor("the notes to say where they are") { composeRule.onAllNodesWithText("Stored privately on this device", substring = true).fetchSemanticsNodes().isNotEmpty() }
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
