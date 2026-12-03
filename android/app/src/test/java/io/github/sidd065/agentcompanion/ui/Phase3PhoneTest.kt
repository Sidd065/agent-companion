package io.github.sidd065.agentcompanion.ui

import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.chat.ChatScreen
import io.github.sidd065.agentcompanion.ui.chat.HeldSends
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * The phone when its computer is unreachable for a while: the real chat screen against a real daemon that the
 * tests stop and start again.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class Phase3PhoneTest : PhoneScreenTestBase() {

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

    private fun exists(text: String, substring: Boolean = false) =
        composeRule.onAllNodesWithText(text, substring = substring).fetchSemanticsNodes().isNotEmpty()

    /** Opens a thread, then makes the computer unreachable and waits until the app has noticed. */
    private fun chatWithTheComputerGone(conn: HostConnection, title: String): String {
        val id = daemon.startThread(conn, title, "First message, while everything is fine.")
        composeRule.setContent { Harness { ChatScreen(sessionId = id, prefill = "") } }
        waitFor("the conversation") { exists("First message, while everything is fine.") }
        daemon.goAway()
        waitFor("the app to notice that the computer is gone", 40_000) { conn.rpc.state.value !is ConnState.Connected }
        waitFor("the banner") { exists("onnecting to dev-box", substring = true) }
        return id
    }

    private fun bringBack(conn: HostConnection) {
        daemon.comeBack()
        conn.rpc.reconnectNow() // the app retries by itself; this only spares the test the rest of the wait
    }

    @Test
    fun aMessageSentWithoutAConnection_isHeld_andGoesOutWhenTheComputerIsBack() {
        val conn = connect()
        try {
            val id = chatWithTheComputerGone(conn, "Held thread")
            composeRule.onNode(hasSetTextAction()).performTextInput("Written without a connection")
            composeRule.onNodeWithContentDescription("Send").performClick()

            waitFor("the note that the message is held") { composeRule.onAllNodesWithTag("held-send").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithText("No connection to dev-box. Your message is held and will be sent when it is back.").assertExists()
            // It did not vanish from the box, and nothing was reported as failed.
            composeRule.onNode(hasSetTextAction()).assertExists()
            assertTrue(exists("Written without a connection"))
            assertTrue(!exists("Send failed", substring = true))
            saveShot("p3-01-phone-held-message.png")

            bringBack(conn)
            waitFor("the held message to be delivered and answered", 60_000) { exists("FakeACP reply to: Written without a connection") }
            waitFor("the note to go away") { composeRule.onAllNodesWithTag("held-send").fetchSemanticsNodes().isEmpty() }
            assertTrue("no held message is left for this thread", HeldSends.held.value[HeldSends.key(conn.config.id, id)] == null)
            // The box is empty again: the text now appears once, as the sent message.
            assertEquals(1, composeRule.onAllNodesWithText("Written without a connection").fetchSemanticsNodes().size)
        } finally {
            conn.close()
        }
    }

    /**
     * Agents run inside the daemon on the computer, so restarting it (an upgrade does) ends the turn a thread is
     * in. The phone was not connected while that happened. When it is again, it asks the computer what it missed
     * and is told which thread was cut off; the thread itself says what it lost.
     */
    @Test
    fun aRestartThatCutAThreadOff_reachesThePhoneAsANotification_andIsExplainedInTheThread() {
        // A phone that has had notifications from this computer before: it remembers the last number it saw.
        val lastSeen = java.util.concurrent.atomic.AtomicLong(57)
        val conn = daemon.connect(app, lastSeen)
        val got = java.util.concurrent.CopyOnWriteArrayList<io.github.sidd065.agentcompanion.core.AgentNotification>()
        val collecting = kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.Dispatchers.Default)
        try {
            collecting.launch { conn.notifications.collect { got.add(it) } }
            val id = daemon.startThreadAtWork(conn, "Deploy watch", "Watching the deploy [slow:120000]")
            // The agent has the message and has started on it.
            val store = conn.store(id).also { it.attach() }
            waitFor("the agent to start on the message") { store.items.any { it.kind == "user" && it.state == "delivered" } }

            daemon.goAway()
            waitFor("the app to notice that the computer is gone", 40_000) { conn.rpc.state.value !is ConnState.Connected }
            bringBack(conn)
            waitFor("the connection", 60_000) { conn.rpc.state.value is ConnState.Connected }

            waitFor("the notification about the interrupted thread", 30_000) { got.any { it.kind == "halted" && it.sessionId == id } }
            val n = got.first { it.kind == "halted" && it.sessionId == id }
            assertEquals("Interrupted by a restart · Deploy watch", n.title)
            assertTrue(n.body, n.body.contains("the turn in progress") && n.body.contains("Nothing was started again"))
            assertEquals("told once", 1, got.count { it.kind == "halted" })
            // "Halted or errored" is the switch that governs it in the phone's notification settings.
            assertTrue(app.graph.prefs.value.allowsNotificationKind(n.kind))
            assertTrue("the phone remembers how far it has read", lastSeen.get() >= n.seq && n.seq > 57)

            // The list of threads marks it too, for someone who missed the notification.
            kotlinx.coroutines.runBlocking { conn.refreshSessions(force = true) }
            val row = conn.session(id)!!
            assertTrue("marked as interrupted", row.interrupted && row.needsYou && row.attentionMark == "interrupted")

            composeRule.setContent { Harness { ChatScreen(sessionId = id, prefill = "") } }
            waitFor("the note in the thread") { exists("agentc restarted at", substring = true) }
            assertTrue("the header says so as well", exists("interrupted", substring = true))
            assertTrue(exists("work here: the turn in progress. None of it has been started again.", substring = true))
            assertTrue("the stop itself is not shown as a crash of the agent", !exists("process exited", substring = true))
            assertTrue("the message the agent was working on is not called undelivered", !exists("Not delivered"))
            saveShot("p3-02-phone-restart-notice.png")
        } finally {
            collecting.cancel()
            conn.close()
        }
    }

    @Test
    fun dontSend_givesTheHeldMessageUp_andKeepsTheText() {
        val conn = connect()
        try {
            chatWithTheComputerGone(conn, "Cancelled thread")
            composeRule.onNode(hasSetTextAction()).performTextInput("I changed my mind")
            composeRule.onNodeWithContentDescription("Send").performClick()
            waitFor("the note that the message is held") { composeRule.onAllNodesWithTag("held-send").fetchSemanticsNodes().isNotEmpty() }

            composeRule.onNodeWithText("Don't send").performClick()
            waitFor("the note to go away") { composeRule.onAllNodesWithTag("held-send").fetchSemanticsNodes().isEmpty() }
            assertTrue("the text is still in the box", exists("I changed my mind"))

            bringBack(conn)
            waitFor("the connection", 60_000) { conn.rpc.state.value is ConnState.Connected }
            Thread.sleep(1500)
            composeRule.waitForIdle()
            assertTrue("nothing was sent", !exists("FakeACP reply to: I changed my mind"))
            assertEquals(1, composeRule.onAllNodesWithText("I changed my mind").fetchSemanticsNodes().size)
        } finally {
            conn.close()
        }
    }
}
