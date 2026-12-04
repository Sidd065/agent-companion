package io.github.sidd065.agentcompanion.ui

import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.sessions.SessionsScreen
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

/**
 * What a search puts first, on the list of sessions, against real daemons.
 *
 * One computer has five sessions of the agent's own: one named after the word, two where the word was said,
 * one where a longer word starts with it, and one where it only turns up in what a tool gave back. The last of
 * these is the newest and the first the oldest, so the list as it used to be (the session last worked in
 * first, under "Today", "This week"...) would show them the other way round. A second computer has a newer
 * session that only mentions a word the first computer has a session named after.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class SearchRankScreenTest : PhoneScreenTestBase() {

    private class Seed(val id: String, val title: String, val updatedAt: String, val lines: List<Triple<String, String, String>>)

    companion object {
        private lateinit var box: TestDaemon
        private lateinit var other: TestDaemon
        private lateinit var named: String
        private lateinit var mentioned: String

        private val SEEDS = listOf(
            Seed("rank-name", "Quokka migration", "2026-10-01T04:00:00Z", listOf(Triple("USER_INPUT", "2026-10-01T04:00:00Z", "Move the tables over."))),
            Seed("rank-said-old", "Alpha", "2026-11-10T04:00:00Z", listOf(Triple("USER_INPUT", "2026-11-10T04:00:00Z", "<USER_REQUEST>\nWhat does the quokka count give today?\n</USER_REQUEST>"))),
            Seed(
                "rank-said-new", "Beta", "2026-11-20T04:00:00Z",
                listOf(Triple("USER_INPUT", "2026-11-20T03:59:00Z", "And now?"), Triple("PLANNER_RESPONSE", "2026-11-20T04:00:00Z", "The quokka is fine.")),
            ),
            Seed("rank-longer-word", "Gamma", "2026-11-25T04:00:00Z", listOf(Triple("PLANNER_RESPONSE", "2026-11-25T04:00:00Z", "Welcome to quokkaland."))),
            Seed(
                "rank-tool", "Delta", "2026-12-01T04:00:00Z",
                listOf(Triple("USER_INPUT", "2026-12-01T03:59:00Z", "List the files."), Triple("RUN_COMMAND", "2026-12-01T04:00:00Z", "quokka.csv notes.txt")),
            ),
        )

        /** The agent's own records of the sessions, where the daemon finds the ones it has never opened. */
        private fun seedAgentRecords(home: File) {
            val agy = File(home, ".gemini/antigravity-cli")
            File(agy, "conversations").mkdirs()
            File(agy, "cache").mkdirs()
            val conversations = buildJsonObject {
                for (s in SEEDS) {
                    put(s.id, buildJsonObject {
                        put("summary", buildJsonObject {
                            put("Title", s.title); put("NumSteps", s.lines.size); put("UpdatedAt", s.updatedAt)
                            put("WorkspaceURIs", buildJsonArray { add("file://${home.absolutePath}") })
                        })
                    })
                }
            }
            File(agy, "cache/conversation_metadata.json").writeText(buildJsonObject { put("conversations", conversations) }.toString())
            for (s in SEEDS) {
                File(agy, "conversations/${s.id}.db").writeText("db")
                val logs = File(agy, "brain/${s.id}/.system_generated/logs").apply { mkdirs() }
                File(logs, "transcript.jsonl").writeText(
                    s.lines.joinToString("\n") { (type, at, content) -> buildJsonObject { put("type", type); put("created_at", at); put("content", content) }.toString() } + "\n",
                )
            }
        }

        @JvmStatic
        @BeforeClass
        fun startDaemons() {
            box = TestDaemon.start()
            other = TestDaemon.start()
            seedAgentRecords(box.work.parentFile!!)
            fun thread(d: TestDaemon, title: String, prompt: String): String = runBlocking {
                val c = d.newConnection()
                c.start()
                withTimeout(10_000) { c.rpc.state.first { it is ConnState.Connected } }
                d.startThread(c, title, prompt).also { c.close() }
            }
            named = thread(box, "Wombat notes", "hello there")
            Thread.sleep(50)
            mentioned = thread(other, "Something else", "tell me about the wombat")
        }

        @JvmStatic
        @AfterClass
        fun stopDaemons() {
            runCatching { box.stop() }
            runCatching { other.stop() }
        }
    }

    override val daemon: TestDaemon get() = box

    private val opened = ArrayList<HostConnection>()

    @After
    fun closeConnections() {
        opened.forEach { runCatching { it.close() } }
    }

    /** The list of sessions with both computers connected. */
    private fun openList() {
        val conns = listOf(box.newConnection("box"), other.newConnection("other")).onEach { opened += it }
        runBlocking {
            for (c in conns) {
                c.start()
                withTimeout(10_000) { c.rpc.state.first { it is ConnState.Connected } }
                c.refreshSessions(force = true)
                c.refreshTerms()
            }
        }
        box.installAll(app, conns)
        composeRule.setContent { Harness { SessionsScreen() } }
        waitFor("the sessions of both computers") { shown("Quokka migration") && shown("Something else") }
    }

    private fun search(words: String) {
        composeRule.onNodeWithContentDescription("Search").performClick()
        settle()
        composeRule.onNode(hasSetTextAction()).performTextInput(words)
    }

    private fun shown(text: String) = composeRule.onAllNodesWithText(text).fetchSemanticsNodes().isNotEmpty()

    /** The sessions a search lists, from the top. */
    private fun found(): List<String> = composeRule
        .onAllNodes(SemanticsMatcher("a search result") { it.config.getOrNull(SemanticsProperties.TestTag)?.startsWith("search-row-") == true })
        .fetchSemanticsNodes()
        .sortedBy { it.boundsInRoot.top }
        .map { it.config[SemanticsProperties.TestTag].removePrefix("search-row-") }

    @Test
    fun whatASearchFinds_comesUnderWhatItWasFoundIn_theNameFirst() {
        openList()
        search("quokka")
        val top = listOf("rank-name", "rank-said-new", "rank-said-old", "rank-longer-word")
        waitFor("the sessions with the word, the best first", passTime = true) { found().take(4) == top }

        composeRule.onNodeWithText("In the name (1)").assertIsDisplayed()
        composeRule.onNodeWithText("In messages (3)").assertIsDisplayed()
        // Under each: who said it and when, and the place.
        composeRule.onNodeWithText("What does the quokka count give today?", substring = true).assertIsDisplayed()
        assertTrue("on screen: ${textsOnScreen()}", textsOnScreen().contains(Regex("You · [^:]+: What does the quokka count")))
        composeRule.onNodeWithText("The quokka is fine.", substring = true).assertIsDisplayed()
        saveShot("search-ranked.png")

        // Last, what was only in the output of a tool, although it is the newest of them all.
        composeRule.onNodeWithTag("search-results").performScrollToNode(hasTestTag("search-row-rank-tool"))
        settle()
        composeRule.onNodeWithText("In thinking and tool calls (1)").assertIsDisplayed()
        assertTrue("on screen: ${textsOnScreen()}", textsOnScreen().contains(Regex("Tool call · [^:]+: quokka\\.csv")))
        assertEquals("rank-tool", found().last())
    }

    @Test
    fun ofTwoComputers_theSessionNamedAfterTheWord_comesBeforeTheNewerOneThatMentionsIt() {
        openList()
        search("wombat")
        waitFor("the two sessions with the word", passTime = true) { found() == listOf(named, mentioned) }
        composeRule.onNodeWithText("In the name (1)").assertIsDisplayed()
        composeRule.onNodeWithText("In messages (1)").assertIsDisplayed()
        assertTrue("on screen: ${textsOnScreen()}", textsOnScreen().contains("tell me about the wombat"))
        saveShot("search-ranked-two-computers.png")

        // Closing the search brings the usual list back: by day, the session last worked in first.
        composeRule.onNodeWithContentDescription("Search").performClick()
        waitFor("the usual list") { !shown("In the name (1)") && shown("Today") && shown("Quokka migration") }
        assertTrue(found().isEmpty())
    }

    /**
     * A computer whose daemon does not order its results yet (0.6.9 and before) sends them newest first and
     * says only where the words were found. The groups are right all the same; within a group it is the newest
     * first, so the longer word that merely starts with the letters is not told from the word itself.
     *
     * Runs only when AGENTC_OLD_DAEMON_BIN names such a daemon's binary.
     */
    @Test
    fun withADaemonThatDoesNotOrderItsResultsYet_theGroupsAreRight_newestFirstWithinEach() {
        val bin = System.getenv("AGENTC_OLD_DAEMON_BIN")?.takeIf { it.isNotBlank() }?.let { File(it.replaceFirst("~", System.getProperty("user.home")!!)) }
        assumeTrue("AGENTC_OLD_DAEMON_BIN does not name an earlier release's daemon", bin != null && bin.canExecute())
        val old = TestDaemon.start(bin)
        try {
            seedAgentRecords(old.work.parentFile!!)
            val c = old.newConnection("old").also { opened += it }
            runBlocking {
                c.start()
                withTimeout(10_000) { c.rpc.state.first { it is ConnState.Connected } }
                c.refreshSessions(force = true)
                c.refreshTerms()
            }
            old.installAll(app, listOf(c))
            composeRule.setContent { Harness { SessionsScreen() } }
            waitFor("the sessions of the older daemon") { shown("Quokka migration") }
            search("quokka")
            val top = listOf("rank-name", "rank-longer-word", "rank-said-new", "rank-said-old")
            waitFor("the sessions with the word, group by group", passTime = true) { found().take(4) == top }
            composeRule.onNodeWithText("In the name (1)").assertIsDisplayed()
            composeRule.onNodeWithText("In messages (3)").assertIsDisplayed()
            composeRule.onNodeWithTag("search-results").performScrollToNode(hasTestTag("search-row-rank-tool"))
            settle()
            composeRule.onNodeWithText("In thinking and tool calls (1)").assertIsDisplayed()
            assertEquals("rank-tool", found().last())
        } finally {
            runCatching { old.stop() }
        }
    }

    @Test
    fun aSearchThatFindsNothing_saysSo() {
        openList()
        search("no-session-has-this-word")
        waitFor("word that nothing was found", passTime = true) { shown("Nothing found") }
    }
}
