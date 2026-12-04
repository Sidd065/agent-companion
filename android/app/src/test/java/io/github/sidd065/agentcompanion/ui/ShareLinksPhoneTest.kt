package io.github.sidd065.agentcompanion.ui

import android.content.ClipboardManager
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTouchInput
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.chat.ChatScreen
import io.github.sidd065.agentcompanion.ui.chat.ShareSheet
import io.github.sidd065.agentcompanion.ui.chat.shareAccessLabel
import io.github.sidd065.agentcompanion.ui.chat.shareLifeLabel
import io.github.sidd065.agentcompanion.ui.chat.shareOpenedLabel
import io.github.sidd065.agentcompanion.ui.chat.shareViewersLabel
import io.github.sidd065.agentcompanion.ui.chat.sharedMarker
import io.github.sidd065.agentcompanion.ui.manage.ManageScreen
import io.github.sidd065.agentcompanion.ui.sessions.SessionsScreen
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File
import java.util.Calendar

/**
 * Share links, from the owner's side, on the phone's real screens against a real daemon.
 *
 * A link shows a session in a browser to someone who is not paired. The page such a guest sees is the laptop
 * app's to test; here the guest is a connection made the way the page makes it (TestDaemon.guest).
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class ShareLinksPhoneTest : PhoneScreenTestBase() {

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

    private var conn: HostConnection? = null
    private val guests = ArrayList<TestDaemon.Guest>()

    @After
    fun closeAll() {
        guests.forEach { runCatching { it.close() } }
        // No link is left for the next test to trip over.
        conn?.let { c -> runCatching { runBlocking { c.shareList(null).forEach { c.shareRevoke(it.id) } } } }
        runCatching { conn?.close() }
    }

    private fun shown(text: String) = composeRule.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()
    private fun tagged(tag: String) = composeRule.onAllNodesWithTag(tag).fetchSemanticsNodes().isNotEmpty()

    @Test
    fun aSessionIsShared_fromItsMenuInTheList_andTheLinkCanBeEndedThere() {
        val c = box.connect(app).also { conn = it }
        val id = box.startThread(c, "Trip plan", "Where shall we go?")
        runBlocking { c.refreshSessions(force = true) }
        composeRule.setContent { Harness { SessionsScreen() } }
        waitFor("the session") { shown("Trip plan") }

        composeRule.onNodeWithText("Trip plan").performTouchInput { longClick() }
        waitFor("the session's menu") { shown("Share…") }
        composeRule.onNodeWithText("Share…").performClick()
        waitFor("the share sheet") { tagged("share-sheet") }
        // As it opens: nobody else can see the session.
        assertTrue(scrollIntoView("share-none"))
        composeRule.onNodeWithTag("share-none").assertIsDisplayed()

        // A link to read what was said, good for a week, unless asked otherwise.
        assertTrue(scrollIntoView("share-label"))
        composeRule.onNodeWithTag("share-label").performTextInput("Riya")
        assertTrue(scrollIntoView("share-make"))
        composeRule.onNodeWithTag("share-make").performClick()
        waitFor("the link") { tagged("share-made-url") }
        // What was made is in view without looking for it.
        composeRule.onNodeWithTag("share-made").assertIsDisplayed()
        val link = runBlocking { c.shareList(id) }.single()
        assertEquals("Riya", link.label)
        assertEquals("", link.prompt)
        assertEquals("messages", link.show)
        val week = 7 * 86_400_000L
        assertTrue("good for a week: ${link.expiresAt - link.createdAt}", link.expiresAt - link.createdAt in (week - 5000)..week)
        assertTrue(link.url, Regex(".*/s/[A-Za-z0-9_-]+#[A-Za-z0-9_-]{43}").matches(link.url))
        assertEquals(link.url, clipboard())
        // Further down, the session's links: the new one, with what became of it. The sheet scrolls to it.
        assertTrue("the link's row cannot be scrolled to", scrollIntoView("share-link-${link.id}"))
        composeRule.onNodeWithTag("share-link-${link.id}").assertIsDisplayed()
        assertTrue("on screen: ${textsOnScreen()}", shown("To read · what was said") && shown("Never opened"))
        saveShot("share-sheet.png")

        // Someone opens it: the sheet says so.
        guests += box.guest(link.url)
        waitFor("word that it is open", 30_000, passTime = true) { shown("Open in 1 browser now") }
        assertTrue(shown("Opened once"))

        // Ended: whoever has it open is cut off, and nobody else can see the session again.
        assertTrue(scrollIntoView("share-revoke-${link.id}"))
        composeRule.onNodeWithTag("share-revoke-${link.id}").performClick()
        waitFor("the list of links to be empty") { tagged("share-none") }
        assertTrue(runBlocking { c.shareList(id) }.isEmpty())
        waitFor("the guest to be told") { guests.single().seen.any { "share.ended" in it } }
    }

    @Test
    fun whatAGuestWrites_waitsInTheChat_untilTheOwnerSendsItOnOrDiscardsIt() {
        val c = box.connect(app).also { conn = it }
        val id = box.startThread(c, "Working together", "hello")
        val link = runBlocking { c.shareCreate(id, "Sam", "ask", "messages", 3600) }
        val guest = box.guest(link.url).also { guests += it }

        composeRule.setContent { Harness { ChatScreen(sessionId = id, prefill = "") } }
        waitFor("the conversation") { shown("hello") }

        // The guest writes. It is not said yet: it waits above the message box, with who it is from.
        assertTrue(guest.call("share.prompt", "text" to "Could you also book the train?").contains("\"state\":\"waiting\""))
        waitFor("the message that waits") { shown("Sam wants to send this") }
        assertTrue(shown("Could you also book the train?"))
        assertTrue(shown("The assistant has not seen it."))
        assertFalse("it is in the conversation before it was sent on", tagged("message-from"))
        assertEquals(1, runBlocking { c.refreshSessions(force = true); c.session(id)!!.proposalCount })
        saveShot("share-waiting.png")

        // Sent on: now it is in the conversation, as Sam's, and the assistant answers it.
        composeRule.onNode(hasTestTag("proposal-cards")).assertIsDisplayed()
        composeRule.onAllNodesWithText("Send to the assistant")[0].performClick()
        waitFor("the message in the conversation", 30_000) { tagged("message-from") && shown("This message is from Sam") }
        assertTrue(shown("Sam · through a shared link"))
        assertFalse(tagged("proposal-cards"))
        waitFor("the guest to be told") { guest.seen.any { "share.proposal" in it && "\"state\":\"sent\"" in it } }

        // The next one is discarded: never said.
        Thread.sleep(1600) // a guest sends one message at a time
        assertTrue(guest.call("share.prompt", "text" to "And cancel the hotel").contains("\"state\":\"waiting\""))
        waitFor("the second message that waits") { shown("And cancel the hotel") }
        composeRule.onAllNodesWithText("Discard")[0].performClick()
        waitFor("the card to go") { !tagged("proposal-cards") }
        assertFalse(shown("And cancel the hotel"))
        waitFor("the guest to be told") { guest.seen.any { "share.proposal" in it && "\"state\":\"discarded\"" in it } }
        assertEquals(0, runBlocking { c.refreshSessions(force = true); c.session(id)!!.proposalCount })

        // The conversation's own menu says that it is shared, and opens the same sheet with the link in it.
        composeRule.onNodeWithContentDescription("More").performClick()
        waitFor("the menu") { shown("Share… (it is shared)") }
        composeRule.onNodeWithText("Share… (it is shared)").performClick()
        waitFor("the share sheet") { tagged("share-link-${link.id}") }
        assertTrue("on screen: ${textsOnScreen()}", shown("Sam") && shown("To write, each message through you") && shown("Open in 1 browser now"))
    }

    @Test
    fun aTurnThatTheHolderOfALinkStopped_saysThatItWasThem() {
        val c = box.connect(app).also { conn = it }
        val id = box.startThread(c, "Stopped from outside", "hello")
        val link = runBlocking { c.shareCreate(id, "Sam", "direct", "messages", 3600) }
        val guest = box.guest(link.url).also { guests += it }
        composeRule.setContent { Harness { ChatScreen(sessionId = id, prefill = "") } }
        waitFor("the conversation") { shown("hello") }

        assertTrue(guest.call("share.prompt", "text" to "[slow:20000] take your time").contains("\"state\":\"sent\""))
        waitFor("the guest's message") { shown("Sam · through a shared link") }
        Thread.sleep(400)
        guest.call("share.cancel")
        waitFor("word of who stopped the turn", 30_000) { shown("Stopped by Sam, through a shared link") }
    }

    @Test
    fun theListOfSessions_saysWhichIsShared_andWhichHasAMessageWaiting() {
        val c = box.connect(app).also { conn = it }
        val id = box.startThread(c, "Shared one", "hello")
        box.startThread(c, "Private one", "hello")
        val link = runBlocking { c.shareCreate(id, "Sam", "ask", "messages", 0) }
        runBlocking { c.refreshSessions(force = true) }
        composeRule.setContent { Harness { SessionsScreen() } }
        waitFor("the marker on the shared session") { shown("Shared ·") && shown("Private one") }
        // One session is marked, not both: in words, and with a sign next to its name that no long line cuts off.
        assertEquals("on screen: ${textsOnScreen()}", 1, Regex("(^|\\| )Shared ·").findAll(textsOnScreen()).count())
        assertEquals(1, composeRule.onAllNodesWithTag("session-shared-$id", useUnmergedTree = true).fetchSemanticsNodes().size)
        assertEquals(1, composeRule.onAllNodesWithContentDescription("Shared", substring = true, useUnmergedTree = true).fetchSemanticsNodes().size)

        val guest = box.guest(link.url).also { guests += it }
        waitFor("word that it is open") { shown("Shared · open in 1 browser") }
        guest.call("share.prompt", "text" to "May I?")
        waitFor("the status of the session") { shown("Message waiting") }
        saveShot("share-list.png")
    }

    @Test
    fun theHostTab_listsTheLinksOfEverySession_andEndsOne() {
        val c = box.connect(app).also { conn = it }
        val one = box.startThread(c, "First shared", "hello")
        val two = box.startThread(c, "Second shared", "hello")
        val toRead = runBlocking { c.shareCreate(one, "Riya", "", "messages", 3600) }
        val toWrite = runBlocking { c.shareCreate(two, "Sam", "direct", "all", 0) }
        runBlocking { c.refreshSessions(force = true) }
        composeRule.setContent { Harness { ManageScreen() } }
        waitFor("the links of both sessions") { tagged("share-link-${toRead.id}") && tagged("share-link-${toWrite.id}") }

        // Each says which session it shows, who it is for and what it lets its holder do.
        assertTrue(scrollIntoView("share-link-${toWrite.id}"))
        assertTrue(
            "on screen: ${textsOnScreen()}",
            shown("First shared") && shown("Second shared") && shown("Riya") && shown("Sam") &&
                shown("To read · what was said") && shown("To write, straight to the assistant · the whole thread") && shown("Good until you revoke it"),
        )
        saveShot("share-host-tab.png")

        // One is ended from here; the other stays.
        assertTrue(scrollIntoView("share-revoke-${toRead.id}"))
        composeRule.onNodeWithTag("share-revoke-${toRead.id}").performClick()
        waitFor("the link to go") { !tagged("share-link-${toRead.id}") }
        assertTrue(tagged("share-link-${toWrite.id}"))
        assertEquals(listOf(toWrite.id), runBlocking { c.shareList(null) }.map { it.id })
    }

    @Test
    fun whenTheComputerCannotBeAsked_theSheetDoesNotSayThatNobodyCanSeeTheSession() {
        // A daemon of its own, to be stopped: the one the other tests share stays up.
        val other = TestDaemon.start()
        var c: HostConnection? = null
        try {
            c = other.connect(app)
            val id = other.startThread(c, "Not known", "hello")
            runBlocking { c.shareCreate(id, "Riya", "", "messages", 3600) }
            other.stop()
            composeRule.setContent { Harness { ShareSheet(c, id, "Not known", skipPermissions = false, shares = 1, viewers = 0, onDismiss = {}) } }
            waitFor("word that the links are not known", 40_000, passTime = true) { tagged("share-unknown") }
            assertFalse("on screen: ${textsOnScreen()}", shown("Nobody but your paired devices") || tagged("share-none"))
        } finally {
            runCatching { c?.close() }
            runCatching { other.stop() }
        }
    }

    @Test
    fun aComputerWhoseDaemonCannotMakeLinks_offersNone() {
        val bin = System.getenv("AGENTC_OLD_DAEMON_BIN")?.takeIf { it.isNotBlank() }?.let { File(it.replaceFirst("~", System.getProperty("user.home")!!)) }
        assumeTrue("AGENTC_OLD_DAEMON_BIN does not name an earlier release's daemon", bin != null && bin.canExecute())
        val old = TestDaemon.start(bin)
        try {
            val c = old.connect(app).also { conn = it }
            assertFalse(c.canShare)
            old.startThread(c, "Old daemon work", "hello")
            runBlocking { c.refreshSessions(force = true) }
            composeRule.setContent { Harness { SessionsScreen() } }
            waitFor("the session") { shown("Old daemon work") }
            composeRule.onNodeWithText("Old daemon work").performTouchInput { longClick() }
            waitFor("the session's menu") { shown("Rename") }
            assertFalse("on screen: ${textsOnScreen()}", shown("Share"))
        } finally {
            runCatching { conn?.close() }
            conn = null
            runCatching { old.stop() }
        }
    }

    @Test
    fun theWordsForALink() {
        assertEquals("To read · what was said", shareAccessLabel("", "messages"))
        assertEquals("To read · the whole thread", shareAccessLabel("", "all"))
        assertEquals("To write, each message through you · what was said", shareAccessLabel("ask", "messages"))
        assertEquals("To write, straight to the assistant · the whole thread", shareAccessLabel("direct", "all"))

        val now = Calendar.getInstance().apply { set(2026, Calendar.DECEMBER, 4, 9, 0, 0) }.timeInMillis
        val then = Calendar.getInstance().apply { set(2026, Calendar.DECEMBER, 11, 8, 40, 0) }.timeInMillis
        val nextYear = Calendar.getInstance().apply { set(2027, Calendar.JANUARY, 3, 8, 40, 0) }.timeInMillis
        assertEquals("Good until you revoke it", shareLifeLabel(0, now))
        assertEquals("Good until 11 Dec, 08:40", shareLifeLabel(then, now))
        assertEquals("Good until 3 Jan 2027, 08:40", shareLifeLabel(nextYear, now))
        assertEquals("Never opened", shareOpenedLabel(0, 0, now))
        assertEquals("Never opened", shareOpenedLabel(0, then, now))
        assertEquals("Opened once, 11 Dec, 08:40", shareOpenedLabel(1, then, now))
        assertEquals("Opened 4 times, last 11 Dec, 08:40", shareOpenedLabel(4, then, now))
        assertEquals("", shareViewersLabel(0))
        assertEquals("Open in 1 browser now", shareViewersLabel(1))
        assertEquals("Open in 3 browsers now", shareViewersLabel(3))
        assertEquals("", sharedMarker(0, 2))
        assertEquals("Shared", sharedMarker(1, 0))
        assertEquals("Shared · open in 1 browser", sharedMarker(2, 1))
        assertEquals("Shared · open in 3 browsers", sharedMarker(1, 3))
    }
}
