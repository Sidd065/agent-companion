package io.github.sidd065.agentcompanion.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToKey
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.dp
import androidx.navigation.NavType
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import androidx.navigation.navArgument
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.RpcException
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.chat.ChatScreen
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.components.fmtBytes
import io.github.sidd065.agentcompanion.ui.manage.ManageScreen
import io.github.sidd065.agentcompanion.ui.sessions.RecentlyDeletedScreen
import io.github.sidd065.agentcompanion.ui.sessions.SessionsScreen
import io.github.sidd065.agentcompanion.ui.sessions.notePreview
import io.github.sidd065.agentcompanion.ui.theme.AppTheme
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.put
import org.junit.After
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
 * Deleting a session and getting it back, on the phone's real screens against a real daemon: the question
 * before it is deleted says what else goes (its notes, its share links), the message after it offers Undo, and
 * Recently deleted lists it until it is restored or deleted for good. With a daemon from before Recently
 * deleted, deleting is as it was.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class RecentlyDeletedPhoneTest : PhoneScreenTestBase() {

    companion object {
        private lateinit var box: TestDaemon

        /** Notes longer than what the question shows of them. */
        private const val NOTE = "The notes that matter: the staging database moved to db-7 on Monday, and the old one goes on the 20th.\n\n" +
            "- [ ] move the cron jobs\n- [ ] tell Riya when it is done\n- [ ] check that the backups ran"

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

    /** A phone held upright: what is picked from a list opens over it. (A test before may have left a tablet's layout.) */
    @Before
    fun phoneLayout() {
        AppLayoutNow.value = AppLayout()
    }

    @After
    fun closeAll() {
        guests.forEach { runCatching { it.close() } }
        // Nothing is left in Recently deleted for the next test.
        conn?.takeIf { it.canRestoreDeleted }?.let { c -> runCatching { runBlocking { c.trashPurge(null) } } }
        runCatching { conn?.close() }
        conn = null
    }

    private fun shown(text: String) = composeRule.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()
    private fun tagged(tag: String) = composeRule.onAllNodesWithTag(tag).fetchSemanticsNodes().isNotEmpty()

    /** A session's row in the list (or anything else that is named exactly so; not the message about it). */
    private fun row(title: String) = composeRule.onAllNodesWithText(title).fetchSemanticsNodes().isNotEmpty()

    /** Taps an entry of a menu or sheet that may be below what is in view (a sheet opens half way up). */
    private fun choose(entry: String) = composeRule.onNodeWithText(entry).performSemanticsAction(SemanticsActions.OnClick)

    /** The list of sessions with the screens it leads to here, and the app's messages along the foot, as in the app. */
    @Composable
    private fun App(host: String = box.config.id, root: @Composable () -> Unit = { SessionsScreen() }) {
        val nav = rememberNavController()
        val snack = remember { SnackbarHostState() }
        val hArg = navArgument("h") { type = NavType.StringType; defaultValue = "" }
        @Composable
        fun Screen(h: String?, content: @Composable () -> Unit) =
            HostScope(h?.ifBlank { null } ?: host) { Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) { content() } }
        AppTheme(theme = "dark", dynamic = false, textScale = 1f) {
            CompositionLocalProvider(LocalNav provides nav, LocalSnack provides snack) {
                Box(Modifier.fillMaxSize()) {
                    NavHost(nav, startDestination = "root") {
                        composable("root") { Screen(null) { root() } }
                        composable(ROUTE_TRASH, arguments = listOf(hArg)) { entry -> Screen(entry.arguments?.getString("h")) { RecentlyDeletedScreen() } }
                        composable(
                            ROUTE_CHAT,
                            arguments = listOf(navArgument("sid") { type = NavType.StringType }, navArgument("prefill") { type = NavType.StringType; defaultValue = "" }, hArg),
                        ) { entry -> Screen(entry.arguments?.getString("h")) { ChatScreen(sessionId = entry.arguments?.getString("sid").orEmpty(), prefill = "") } }
                    }
                    SnackbarHost(snack, Modifier.align(Alignment.BottomCenter).padding(bottom = 12.dp))
                }
            }
        }
    }

    @Test
    fun aDeletedSession_warnsOfItsNotes_goesToRecentlyDeleted_andComesBackFromThereWithThem() {
        val c = box.connect(app).also { conn = it }
        assertTrue("this daemon keeps what is deleted", c.canRestoreDeleted)
        val id = box.startThread(c, "Planning the week", "Hello there")
        runBlocking {
            c.rpc.call("session.note.set", params { put("id", id); put("note", NOTE); put("origin", "laptop-1") })
            c.refreshSessions(force = true)
        }
        assertEquals(NOTE, c.session(id)?.note)
        composeRule.setContent { App() }
        waitFor("the session") { row("Planning the week") }

        // Deleted from its menu in the list. The question says where it goes, and that its notes go with it.
        composeRule.onNodeWithText("Planning the week").performTouchInput { longClick() }
        waitFor("the session's menu") { shown("Copy session ID") }
        choose("Delete")
        waitFor("the question") { shown("Delete session?") }
        assertTrue(textsOnScreen(), shown("It goes to Recently deleted on dev-box, where it can be restored for 30 days. After that it is deleted for good."))
        assertTrue(textsOnScreen(), tagged("delete-warning-notes") && shown("It has notes. They are kept with it in Recently deleted."))
        composeRule.onNodeWithTag("delete-note-preview").assertTextEquals(notePreview(NOTE)!!)
        assertTrue("the start of the notes, cut short: ${notePreview(NOTE)}", notePreview(NOTE)!!.startsWith("The notes that matter: the staging database moved to db-7") && notePreview(NOTE)!!.endsWith("…"))
        assertFalse("nothing about links: it isn't shared", tagged("delete-warning-shared"))
        saveShot("trash-delete-question.png")
        composeRule.onNodeWithTag("confirm-dialog-confirm").performClick()

        // It leaves the list, and a message says so, with a way back.
        waitFor("the session to leave the list") { !row("Planning the week") }
        waitFor("word that it was deleted") { shown("Deleted “Planning the week”") && shown("Undo") }
        val kept = runBlocking { c.trashList() }.items.single()
        assertEquals(id, kept.id)
        assertEquals("its notes are kept with it", NOTE, kept.note)
        assertTrue(kept.size > 0)

        // Recently deleted is next to the archived sessions.
        composeRule.onNodeWithTag("session-chips").performScrollToKey("recently-deleted")
        settle()
        composeRule.onNodeWithTag("open-recently-deleted").performClick()
        waitFor("the deleted session in Recently deleted") { tagged("trash-row-$id") }
        assertTrue(
            textsOnScreen(),
            shown("Planning the week") && shown("Fakeacp") && shown("Deleted for good in 30 days") && shown(fmtBytes(kept.size)) &&
                Regex("Deleted (just now|\\d+ minutes? ago)").containsMatchIn(textsOnScreen()),
        )
        assertTrue(textsOnScreen(), tagged("trash-note-$id") && shown(notePreview(NOTE)!!))
        saveShot("trash-list.png")

        // Restored: it is back in the list, with its notes.
        composeRule.onNodeWithTag("trash-restore-$id").performClick()
        waitFor("Recently deleted to be empty") { shown("Nothing deleted in the last 30 days.") }
        assertTrue(runBlocking { c.trashList() }.items.isEmpty())
        runBlocking { c.refreshSessions(force = true) }
        assertEquals(NOTE, c.session(id)?.note)
        composeRule.onNodeWithContentDescription("Back").performClick()
        waitFor("the session back in the list") { row("Planning the week") }
    }

    @Test
    fun deletedFromItsOwnScreen_aSharedSessionSaysItsLinksEnd_keepsNotesJustWritten_andUndoBringsItBack() {
        val c = box.connect(app).also { conn = it }
        val id = box.startThread(c, "Shared plan", "Hello there")
        val link = runBlocking { c.shareCreate(id, "Sam", "", "messages", 3600) }
        val guest = box.guest(link.url).also { guests += it }
        waitFor("the computer to count the browser it is open in") {
            runBlocking { c.refreshSessions(force = false) }
            c.session(id)?.viewers == 1
        }
        composeRule.setContent { App() }
        waitFor("the session") { row("Shared plan") }
        composeRule.onNodeWithText("Shared plan").performClick()
        waitFor("the conversation") { shown("FakeACP reply to: Hello there") }

        composeRule.onNodeWithContentDescription("More").performClick()
        waitFor("the menu") { row("Delete") }
        choose("Delete")
        waitFor("the question") { tagged("delete-warning-shared") }
        assertTrue(
            textsOnScreen(),
            shown(
                "It is shared, and open in 1 browser now. Deleting it ends its share link, and whoever is looking at it loses it. " +
                    "Restoring it later doesn't bring the link back.",
            ),
        )
        assertFalse("no notes to speak of", tagged("delete-warning-notes"))
        saveShot("trash-delete-shared-question.png")

        // Notes written on this phone a moment ago, which it sends only once the typing has stopped: they still
        // reach the computer before the session goes, and are kept with it.
        val justNow = "Written on the phone a moment before deleting it"
        composeRule.runOnUiThread { app.graph.synced.setNote(c.config.id, id, justNow) }
        waitFor("the question to speak of them") { tagged("delete-warning-notes") }
        composeRule.onNodeWithTag("confirm-dialog-confirm").performClick()

        // Back at the list, without it. Whoever had the link open is told that it ended.
        waitFor("the list without it, and word that it was deleted") { !row("Shared plan") && shown("Deleted “Shared plan”") }
        waitFor("the guest to be told") { guest.seen.any { "share.ended" in it } }
        assertEquals("the notes written just before", justNow, runBlocking { c.trashList() }.items.single().note)

        // Undo, on the message that outlived the session's screen: it is back with its notes, without its link.
        composeRule.onNodeWithText("Undo").performClick()
        waitFor("the session back in the list") { row("Shared plan") }
        assertTrue(runBlocking { c.trashList() }.items.isEmpty())
        assertTrue("its link stays ended", runBlocking { c.shareList(id) }.isEmpty())
        runBlocking { c.refreshSessions(force = true) }
        assertEquals(justNow, c.session(id)?.note)
    }

    @Test
    fun recentlyDeleted_deletesOneForGood_andIsEmptied() {
        val c = box.connect(app).also { conn = it }
        val one = box.startThread(c, "Old draft one", "hello")
        val two = box.startThread(c, "Old draft two", "hello")
        runBlocking { for (id in listOf(one, two)) c.rpc.call("session.delete", params { put("id", id) }) }

        // Found from the computer's page too, which says how much is in it.
        composeRule.setContent { App { ManageScreen() } }
        waitFor("Recently deleted on the computer's page") { tagged("host-trash-open") && shown("2 sessions in it now") }
        assertTrue(textsOnScreen(), shown("Sessions deleted on dev-box are kept for 30 days, and can be restored."))
        scrollIntoView("host-trash-open")
        composeRule.onNodeWithTag("host-trash-open").performClick()
        waitFor("both deleted sessions") { tagged("trash-row-$one") && tagged("trash-row-$two") }
        assertTrue(textsOnScreen(), shown("on dev-box"))

        composeRule.onNodeWithTag("trash-purge-$one").performClick()
        waitFor("the question") { shown("Delete “Old draft one” for good?") }
        assertTrue(shown("This can't be undone."))
        composeRule.onNodeWithTag("confirm-dialog-confirm").performClick()
        waitFor("it to go") { !tagged("trash-row-$one") }
        assertEquals(listOf(two), runBlocking { c.trashList() }.items.map { it.id })

        composeRule.onNodeWithTag("trash-empty").performClick()
        waitFor("the question") { shown("Empty Recently deleted?") }
        assertTrue(textsOnScreen(), shown("The 1 session in it is deleted for good. This can't be undone."))
        composeRule.onNodeWithTag("confirm-dialog-confirm").performClick()
        waitFor("nothing left") { shown("Nothing deleted in the last 30 days.") }
        assertTrue(runBlocking { c.trashList() }.items.isEmpty())
        // Deleted for good: nothing brings it back.
        val again = runCatching { runBlocking { c.trashRestore(two) } }.exceptionOrNull()
        assertTrue("restored a session that was deleted for good: $again", again is RpcException && again.remote)
        composeRule.onNodeWithContentDescription("Back").performClick()
        waitFor("the computer's page to say it is empty") { shown("Nothing in it now.") }
    }

    /**
     * A computer whose daemon deletes for good at once (from before Recently deleted): the question says so, as
     * it always did, the notes on this phone go with the session, and nothing offers to undo it.
     *
     * Runs only when AGENTC_OLD_DAEMON_BIN names such a daemon's binary.
     */
    @Test
    fun withADaemonThatKeepsNothing_deletingIsAsBefore() {
        val bin = System.getenv("AGENTC_OLD_DAEMON_BIN")?.takeIf { it.isNotBlank() }?.let { File(it.replaceFirst("~", System.getProperty("user.home")!!)) }
        assumeTrue("AGENTC_OLD_DAEMON_BIN does not name an earlier release's daemon", bin != null && bin.canExecute())
        val old = TestDaemon.start(bin)
        try {
            val c = old.connect(app).also { conn = it }
            assertFalse(c.canRestoreDeleted)
            val id = old.startThread(c, "Old daemon work", "hello")
            runBlocking { c.refreshSessions(force = true) }
            composeRule.runOnUiThread { app.graph.synced.setNote(c.config.id, id, "kept on this phone only") }
            composeRule.setContent { App(host = old.config.id) }
            waitFor("the session") { row("Old daemon work") }
            // Nowhere to find it again.
            val chips = composeRule.onNodeWithTag("session-chips").fetchSemanticsNode()
            assertEquals(-1, chips.config[SemanticsProperties.IndexForKey]("recently-deleted"))

            composeRule.onNodeWithText("Old daemon work").performTouchInput { longClick() }
            waitFor("the session's menu") { shown("Copy session ID") }
            choose("Delete")
            waitFor("the question") { shown("Delete session?") }
            assertTrue(textsOnScreen(), shown("This permanently deletes the conversation from Fakeacp on dev-box."))
            assertTrue(textsOnScreen(), shown("It has notes. They are deleted with it."))
            assertFalse(textsOnScreen(), shown("Recently deleted"))
            composeRule.onNodeWithTag("confirm-dialog-confirm").performClick()
            waitFor("the session to go") { !row("Old daemon work") }
            assertFalse("an Undo for what can't be brought back", shown("Undo"))
        } finally {
            runCatching { conn?.close() }
            conn = null
            runCatching { old.stop() }
        }
    }
}
