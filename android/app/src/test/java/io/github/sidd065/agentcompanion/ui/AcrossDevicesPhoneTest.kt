package io.github.sidd065.agentcompanion.ui

import android.os.Looper
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import io.github.sidd065.agentcompanion.graph
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.chat.ChatScreen
import io.github.sidd065.agentcompanion.ui.chat.Drafts
import io.github.sidd065.agentcompanion.ui.sessions.SessionsScreen
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.put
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

/**
 * What a user writes for themselves in a thread is on all their devices: the phone's side of it, with the real
 * screens against a real daemon. "Another device" is something else that talks to the same computer (here it
 * speaks through this app's own connection, under another name: the app tells its own text from another's by
 * the text, not by the name).
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class AcrossDevicesPhoneTest : PhoneScreenTestBase() {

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

    private fun exists(text: String) = composeRule.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()
    /** (Also a tag on a piece of a row: a row is one thing to press, and its pieces are found only when asked for.) */
    private fun tagged(tag: String) = composeRule.onAllNodesWithTag(tag, useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty()

    /** Waits while time passes for the app too: it sends what was typed a moment after the last keystroke. */
    private fun waitWhileTimePasses(what: String, cond: () -> Boolean) = waitFor(what) {
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(120))
        cond()
    }

    private fun elsewhere(conn: HostConnection, method: String, id: String, field: String, text: String) = runBlocking {
        conn.rpc.call(method, params { put("id", id); put(field, text); put("origin", "laptop-1") })
    }

    @Test
    fun aMessageBegunOnAnotherDevice_isAtTheTopOfTheList_isFinishedHere_andSentFromHere() {
        val conn = connect()
        try {
            val alpha = daemon.startThread(conn, "Alpha thread", "Hello alpha")
            val bravo = daemon.startThread(conn, "Bravo thread", "Hello bravo")
            val host = conn.config.id

            // The list of threads, and the thread itself: one at a time, as on a phone.
            val showing = androidx.compose.runtime.mutableStateOf("list")
            composeRule.setContent {
                Harness {
                    when (showing.value) {
                        "list" -> SessionsScreen()
                        "chat" -> ChatScreen(sessionId = alpha, prefill = "")
                    }
                }
            }
            waitFor("the list of threads") { exists("Alpha thread") && exists("Bravo thread") }
            assertFalse("nothing is unsent yet", tagged("unsent-header"))

            // Begun on the laptop: the thread is first here, under "Unsent", with the beginning of the message.
            elsewhere(conn, "session.draft.set", alpha, "draft", "Begun on the laptop")
            waitWhileTimePasses("the thread with the unsent message at the top") { tagged("unsent-row-$alpha") && tagged("session-draft-$alpha") }
            assertTrue(textsOnScreen(), exists("Draft: Begun on the laptop"))
            val top = composeRule.onNodeWithTag("unsent-row-$alpha").fetchSemanticsNode().positionInRoot.y
            val other = composeRule.onNodeWithText("Bravo thread").fetchSemanticsNode().positionInRoot.y
            assertTrue("the thread with the unsent message ($top) is above the other ($other)", top < other)
            assertFalse("and is listed once", composeRule.onAllNodesWithText("Alpha thread").fetchSemanticsNodes().size > 1)
            saveShot("sync-01-phone-unsent-at-the-top.png")

            // Opened: the message is in the box. Written on: the computer has it, for the laptop.
            composeRule.runOnUiThread { showing.value = "chat" }
            waitWhileTimePasses("the message in the box") { exists("Begun on the laptop") && Drafts.peek(host, alpha)?.value?.text == "Begun on the laptop" }
            composeRule.onNode(hasSetTextAction()).performTextInput(", finished on the phone")
            waitWhileTimePasses("the computer to have what was added here") { conn.session(alpha)?.draft == "Begun on the laptop, finished on the phone" }
            assertEquals("and to know that it was this app's doing", app.graph.synced.origin, conn.session(alpha)?.draftBy)
            saveShot("sync-02-phone-finished-here.png")

            // Changed on the laptop meanwhile (nothing is being typed here): the box follows.
            elsewhere(conn, "session.draft.set", alpha, "draft", "Begun on the laptop, finished on the phone. Or was it?")
            waitWhileTimePasses("the laptop's change in the box") { Drafts.peek(host, alpha)?.value?.text == "Begun on the laptop, finished on the phone. Or was it?" }

            // Sent from here: a message of the thread, and unsent nowhere.
            composeRule.onNodeWithContentDescription("Send").performClick()
            waitWhileTimePasses("the answer") { exists("FakeACP reply to: Begun on the laptop, finished on the phone. Or was it?") }
            waitWhileTimePasses("the computer to hold no unsent message") { conn.session(alpha)?.draft.isNullOrEmpty() }
            assertEquals("", Drafts.peek(host, alpha)?.value?.text)
            composeRule.runOnUiThread { showing.value = "list" }
            waitFor("the list of threads") { exists("Alpha thread") && exists("Bravo thread") }
            assertFalse(textsOnScreen(), tagged("unsent-header"))
            assertTrue(bravo.isNotEmpty())
        } finally {
            conn.close()
        }
    }

    @Test
    fun notesWrittenOnAnotherDevice_areReadHere_andWhatIsTickedOffAndAddedHereIsThere() {
        val conn = connect()
        try {
            val id = daemon.startThread(conn, "Thread with notes", "Hello notes")
            elsewhere(conn, "session.note.set", id, "note", "- [ ] ask about the tests\n- [ ] ship it")

            composeRule.setContent { Harness { ChatScreen(sessionId = id, prefill = "") } }
            // The strip above the box shows what is next on the list.
            waitWhileTimePasses("the next thing on the laptop's list") { exists("Next: ask about the tests") }
            // Ticked off here: ticked off on the computer, for the laptop.
            composeRule.onNodeWithContentDescription("Mark next note item done").performClick()
            waitWhileTimePasses("the tick on the computer") { conn.session(id)?.note == "- [x] ask about the tests\n- [ ] ship it" }
            waitFor("the next thing after it") { exists("Next: ship it") }

            // The notes themselves say where they are kept, and take what is written here.
            composeRule.onNodeWithText("Next: ship it").performClick()
            waitFor("the notes") { tagged("notes-field") && exists("On all your devices, kept by") }
            saveShot("sync-03-phone-notes.png")
            composeRule.onNodeWithTag("notes-field").performTextInput("- [ ] added on the phone\n")
            waitWhileTimePasses("the computer to have what was added here") { conn.session(id)?.note?.contains("added on the phone") == true }
            assertTrue(conn.session(id)?.note, conn.session(id)?.note?.contains("- [x] ask about the tests") == true)

            // Changed on the laptop while the notes are open here and nothing is being typed: they follow.
            elsewhere(conn, "session.note.set", id, "note", "- [x] ask about the tests\n- [x] ship it\n- [ ] celebrate")
            waitWhileTimePasses("the laptop's change in the notes") { exists("celebrate") }
            assertEquals("- [x] ask about the tests\n- [x] ship it\n- [ ] celebrate", app.graph.synced.note(conn.config.id, id)?.text)
        } finally {
            conn.close()
        }
    }
}
