package io.github.sidd065.agentcompanion.ui

import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollToIndex
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.sessions.SessionsScreen
import io.github.sidd065.agentcompanion.ui.terminal.TerminalsScreen
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * The lists of sessions and of terminals with two computers that do not answer at the same time.
 *
 * One computer ("old-box") has only sessions from three days ago, the other ("new-box") has today's. The app
 * shows what it has as soon as one computer answers. When old-box answers first, its sessions fill the screen;
 * new-box's sessions, which belong above them, arrive a moment later. The same with terminals: old-box's were
 * opened first, new-box's after them.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class SessionListAcrossHostsTest : PhoneScreenTestBase() {

    companion object {
        private lateinit var oldBox: TestDaemon
        private lateinit var newBox: TestDaemon
        const val OLD = 12 // more than a screen of them
        const val NEW = 4
        const val OLD_TERMS = 12
        const val NEW_TERMS = 3

        @JvmStatic
        @BeforeClass
        fun startDaemons() {
            oldBox = TestDaemon.start()
            newBox = TestDaemon.start()
            // Threads on both, then old-box's are made three days old.
            fun seed(d: TestDaemon, threads: String, n: Int, terminals: String, terms: Int) = runBlocking {
                val c = d.newConnection()
                c.start()
                withTimeout(10_000) { c.rpc.state.first { it is ConnState.Connected } }
                for (i in 1..n) d.startThread(c, "$threads $i", "hello")
                for (i in 1..terms) d.startShell(c, "$terminals $i")
                c.close()
            }
            seed(oldBox, "Older work", OLD, "Old term", OLD_TERMS)
            Thread.sleep(1_500) // a terminal's age is kept in whole seconds: new-box's are to be clearly newer
            seed(newBox, "Fresh work", NEW, "New term", NEW_TERMS)
            // (Terminals live in tmux and outlive the daemon's restart.)
            oldBox.ageThreads(days = 3)
        }

        @JvmStatic
        @AfterClass
        fun stopDaemons() {
            runCatching { oldBox.stop() }
            runCatching { newBox.stop() }
        }
    }

    override val daemon: TestDaemon get() = oldBox

    private val opened = ArrayList<HostConnection>()

    @After
    fun closeConnections() {
        opened.forEach { runCatching { it.close() } }
        runBlocking { app.graph.prefs.update { it.copy(groupBy = "date") } }
    }

    /**
     * The two computers as the app has them right after it starts: it tries both at once, old-box answers,
     * new-box does not yet (its daemon is not running; its terminals and what it knows are kept).
     * Returns the connections to old-box and to new-box.
     */
    private fun oldBoxAnswersFirst(): Pair<HostConnection, HostConnection> {
        newBox.goAway()
        val a = oldBox.newConnection("old-box").also { opened += it }
        val b = newBox.newConnection("new-box").also { opened += it }
        runBlocking {
            a.start()
            b.start()
            withTimeout(10_000) { a.rpc.state.first { it is ConnState.Connected } }
            a.refreshSessions(force = true)
            a.refreshTerms()
        }
        oldBox.installAll(app, listOf(a, b))
        return a to b
    }

    /** new-box is reachable again and the app has what it knows. */
    private fun newBoxAnswers(b: HostConnection) {
        newBox.comeBack()
        b.rpc.reconnectNow() // the app retries by itself; this only spares the test the rest of the wait
        runBlocking {
            withTimeout(20_000) { b.rpc.state.first { it is ConnState.Connected } }
            b.refreshSessions(force = true)
            b.refreshTerms()
        }
        waitFor("the app to have new-box's sessions and terminals") { b.sessions.value.size == NEW && b.terms.value.size == NEW_TERMS }
        settle()
    }

    private fun shown(text: String) =
        composeRule.onAllNodesWithText(text).fetchSemanticsNodes().isNotEmpty()

    /** The list of sessions with old-box's sessions on it; new-box has not answered yet. */
    private fun oldBoxFirst(): HostConnection {
        val (_, b) = oldBoxAnswersFirst()
        composeRule.setContent { Harness { SessionsScreen() } }
        waitFor("old-box's sessions") { shown("Older work $OLD") }
        assertFalse("new-box cannot have answered yet; on screen: ${textsOnScreen()}", shown("Fresh work $NEW"))
        return b
    }

    @Test
    fun theSecondComputersNewerSessions_areWhatTheListShows_notTheFirstComputersOldOnes() {
        val b = oldBoxFirst()
        // Three days ago is not today: the two computers' sessions are under different headings.
        assertTrue("old-box's sessions should be under an older heading; on screen: ${textsOnScreen()}", shown("This week"))
        assertFalse(shown("Today"))

        newBoxAnswers(b)

        // Newest first, from the top: nobody should have to scroll up to find today's sessions.
        waitFor("today's sessions at the top of the list", 5_000) { shown("Today") && shown("Fresh work $NEW") }
        composeRule.onNodeWithText("Today").assertIsDisplayed()
        composeRule.onNodeWithText("Fresh work $NEW").assertIsDisplayed()
        composeRule.onNodeWithText("Fresh work 1").assertIsDisplayed()
        saveShot("sessions-two-hosts-newest-on-top.png")
    }

    @Test
    fun withoutGroups_theNewerSessionsAreAlsoOnTop() {
        runBlocking { app.graph.prefs.update { it.copy(groupBy = "none") } }
        val b = oldBoxFirst()
        newBoxAnswers(b)
        waitFor("the newest session at the top of the list", 5_000) { shown("Fresh work $NEW") }
        composeRule.onNodeWithText("Fresh work $NEW").assertIsDisplayed()
    }

    @Test
    fun terminals_theSecondComputersNewerOnes_areWhatTheListShows() {
        val (_, b) = oldBoxAnswersFirst()
        composeRule.setContent { Harness { TerminalsScreen() } }
        // Any of them: they were made within a second or two, a terminal's age is kept in whole seconds, and
        // which of several of the same age comes first is not said. (Waiting for the last one made failed
        // when that one happened to be below the screen.)
        waitFor("old-box's terminals") { composeRule.onAllNodesWithText("Old term", substring = true).fetchSemanticsNodes().isNotEmpty() }
        assertFalse("new-box cannot have answered yet; on screen: ${textsOnScreen()}", shown("New term $NEW_TERMS"))

        newBoxAnswers(b)

        waitFor("the newest terminal at the top of the list", 5_000) { shown("New term $NEW_TERMS") }
        composeRule.onNodeWithText("New term $NEW_TERMS").assertIsDisplayed()
        composeRule.onNodeWithText("New term 1").assertIsDisplayed()
    }

    @Test
    fun someoneReadingFurtherDown_keepsTheirPlace_whenTheSecondComputerAnswers() {
        val b = oldBoxFirst()
        // Scrolled down to the oldest of old-box's sessions.
        // (The row of filter chips above the list scrolls too, sideways: the list is the one that scrolls up and down.)
        composeRule.onNode(hasScrollToIndexAction() and SemanticsMatcher.keyIsDefined(SemanticsProperties.VerticalScrollAxisRange))
            .performScrollToIndex(OLD)
        waitFor("the oldest session") { shown("Older work 1") }
        assertFalse("the top of the list should be out of view now; on screen: ${textsOnScreen()}", shown("Older work $OLD"))

        newBoxAnswers(b)

        // What was being read is still there; the list did not jump to the top.
        composeRule.onNodeWithText("Older work 1").assertIsDisplayed()
        assertFalse("the list jumped to the new sessions; on screen: ${textsOnScreen()}", shown("Fresh work $NEW"))
    }
}
