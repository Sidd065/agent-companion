package io.github.sidd065.agentcompanion.ui

import android.text.Selection
import android.text.Spannable
import android.text.Spanned
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import io.github.sidd065.agentcompanion.core.TermLinks
import io.github.sidd065.agentcompanion.core.TermScreen
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.chat.ChatScreen
import io.github.sidd065.agentcompanion.ui.terminal.PendingCapture
import io.github.sidd065.agentcompanion.ui.terminal.TermLinkSpan
import io.github.sidd065.agentcompanion.ui.terminal.TerminalLinksSheet
import io.github.sidd065.agentcompanion.ui.terminal.TerminalScreen
import io.github.sidd065.agentcompanion.ui.terminal.TerminalTextScreen
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * The phone's terminal links, terminal text page and chat menu, run as the real screens against a real daemon,
 * a real tmux terminal sized like a phone held upright (46 columns), and the test agent.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class Phase2PhoneTest : PhoneScreenTestBase() {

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

    // ---- terminal ----

    @Test
    fun aRealTerminal_givesBackItsLinksWhole_newestFirst() {
        val conn = connect()
        try {
            val term = daemon.startTerminal(conn, terminalProgram)
            val screen = runBlocking { conn.captureTerm(term.id) }
            assertEquals("the daemon reports the terminal's width", 46, screen.width)
            assertTrue(screen.joined && screen.escapes)
            assertFalse(screen.alt)
            val text = TermLinks.parse(screen)
            val links = TermLinks.newestFirst(text.links)
            assertEquals(listOf(DOCS, RELEASE, SIGN_IN), links.map { it.url })
            assertTrue("none of them is a guess", links.all { it.exact })
            assertTrue("the wrapped sign-in link is one line of the readable text", text.plain.lines().contains(SIGN_IN))
            assertFalse(text.plain.contains('\u001b'))
        } finally {
            conn.close()
        }
    }

    @Test
    fun linksSheet_listsTheLinks_opensOneAndCopiesAnother() {
        val conn = connect()
        try {
            val term = daemon.startTerminal(conn, terminalProgram)
            var dismissed = 0
            composeRule.setContent {
                Harness { Box(Modifier.fillMaxSize()) { TerminalLinksSheet(conn, term.id, onDismiss = { dismissed++ }, onSelectText = {}) } }
            }
            waitFor("three links in the sheet") { composeRule.onAllNodesWithTag("term-link").fetchSemanticsNodes().size == 3 }
            composeRule.onNodeWithText(SIGN_IN).assertExists()
            composeRule.onNodeWithText(RELEASE).assertExists()
            composeRule.onNodeWithText("accounts.example.com").assertExists()
            assertEquals("no link here is a guess, so no warning", 0, composeRule.onAllNodesWithText("Put together from", substring = true).fetchSemanticsNodes().size)
            saveShot("p2-01-terminal-links-sheet.png")

            // Copy the long sign-in link (the oldest, so the last row): it arrives whole.
            composeRule.onAllNodesWithContentDescription("Copy link")[2].performClick()
            assertEquals(SIGN_IN, clipboard())
            assertEquals("copying keeps the list open", 0, dismissed)

            // Tap the newest: it opens in the browser and the list closes.
            assertNull(nextOpenedLink())
            composeRule.onAllNodesWithTag("term-link")[0].performClick()
            settle()
            assertEquals(DOCS, nextOpenedLink())
            assertEquals(1, dismissed)
        } finally {
            conn.close()
        }
    }

    @Test
    fun selectTextPage_selectsAcrossLines_opensLinks_andCopiesTheWrappedLinkWhole() {
        val conn = connect()
        try {
            val term = daemon.startTerminal(conn, terminalProgram)
            composeRule.setContent { Harness { TerminalTextScreen(term.id, fontSp = 12) } }
            waitFor("the terminal text") { findTerminalText() != null }
            val tv = findTerminalText()!!
            val text = tv.text.toString()
            assertEquals(
                "Sign in at:\n$SIGN_IN\nRelease notes:\n  https://github.com/Sidd065/agent-companion/r\n  eleases/tag/v0.6.6\nDocs: $DOCS (see section 2).\nREADY",
                text,
            )
            saveShot("p2-02-terminal-select-text.png")

            // Ordinary text selection, over as many lines as wanted.
            val from = text.indexOf("Sign in at:")
            val to = text.indexOf("READY") + "READY".length
            composeRule.runOnUiThread { Selection.setSelection(tv.text as Spannable, from, to) }
            assertEquals(from to to, tv.selectionStart to tv.selectionEnd)
            composeRule.runOnUiThread { Selection.removeSelection(tv.text as Spannable) }

            // Every row of a link is the link.
            val spans = (tv.text as Spanned).getSpans(0, text.length, TermLinkSpan::class.java)
            assertEquals(setOf(SIGN_IN, RELEASE, DOCS), spans.map { it.url }.toSet())
            assertNull(nextOpenedLink())
            val (x, y) = pointOf(tv, text.indexOf("eleases/tag/v0.6.6") + 5)
            tap(tv, x, y)
            assertEquals("a tap on the second row of the wrapped link opens the whole address", RELEASE, nextOpenedLink())

            // A tap on plain text, or beside a short row, opens nothing.
            val (px, py) = pointOf(tv, text.indexOf("Release notes:") + 3)
            tap(tv, px, py)
            assertNull(nextOpenedLink())
            val (_, ry) = pointOf(tv, text.indexOf("eleases/tag/v0.6.6") + 5)
            tap(tv, tv.width - 12f, ry)
            assertNull(nextOpenedLink())

            composeRule.onNodeWithContentDescription("Copy all").performClick()
            assertTrue("the copy has the sign-in link unbroken", clipboard().lines().contains(SIGN_IN))
        } finally {
            conn.close()
        }
    }

    @Test
    fun selectTextPage_includesEarlierOutput_andOpensAtTheLatest() {
        val conn = connect()
        try {
            // 150 lines of output in a 24-row terminal: most of it has scrolled away.
            val term = daemon.startTerminal(
                conn,
                "#!/bin/sh\ni=1\nwhile [ \$i -le 150 ]; do echo \"line \$i of the build log\"; i=\$((i+1)); done\n" +
                    "echo 'Deployed to https://example.com/deploy/150'\necho READY\nexec sleep 600\n",
            )
            composeRule.setContent { Harness { TerminalTextScreen(term.id, fontSp = 12) } }
            waitFor("the terminal text") { findTerminalText() != null }
            val tv = findTerminalText()!!
            val text = tv.text.toString()
            assertTrue("output that scrolled off the terminal is here too", text.startsWith("line 1 of the build log\nline 2 of the build log\n"))
            assertTrue(text.endsWith("Deployed to https://example.com/deploy/150\nREADY"))
            val scroller = tv.parent as android.widget.ScrollView
            waitFor("the page to show the end of the output") { scroller.scrollY > 0 && scroller.scrollY == tv.height - scroller.height }
            val shot = saveShot("p2-02b-terminal-select-text-long.png")
            // The scrolled text must stay inside its own area: the strip between the bar and the text holds only
            // the hint, in its muted colour, never the terminal's bright text.
            val at = IntArray(2)
            scroller.getLocationOnScreen(at)
            val bright = (at[1] - 70 until at[1] - 4).sumOf { y -> (0 until shot.width step 3).count { x -> android.graphics.Color.luminance(shot.getPixel(x, y)) > 0.55f } }
            assertEquals("terminal text drawn above its area, over the hint", 0, bright)

            val screen = runBlocking { conn.captureTerm(term.id) }
            assertEquals(listOf("https://example.com/deploy/150"), TermLinks.newestFirst(TermLinks.parse(screen).links).map { it.url })
            assertTrue("the terminal keeps history for a program that scrolls", screen.history > 100 && !screen.alt)
        } finally {
            conn.close()
        }
    }

    @Test
    fun selectTextPage_showsWhatWasCapturedBeforeLeavingTheTerminal_andRefreshReadsItAgain() {
        val conn = connect()
        try {
            val term = daemon.startTerminal(conn, terminalProgram)
            // What the terminal screen hands over when "Select text" is chosen (here: a marker, to tell it apart).
            PendingCapture.put(term.id, TermScreen(text = "captured while still attached\n", width = 46))
            composeRule.setContent { Harness { TerminalTextScreen(term.id, fontSp = 12) } }
            waitFor("the handed-over capture") { findTerminalText()?.text?.toString() == "captured while still attached" }
            assertNull("it is handed out once", PendingCapture.take(term.id))

            composeRule.onNodeWithContentDescription("Read the terminal again").performClick()
            waitFor("a fresh read of the terminal") { findTerminalText()?.text?.startsWith("Sign in at:") == true }
        } finally {
            conn.close()
        }
    }

    @Test
    fun linksSheet_leadsToTheSelectTextPage() {
        val conn = connect()
        try {
            val term = daemon.startTerminal(conn, terminalProgram)
            var open = true
            composeRule.setContent {
                Harness {
                    val nav = LocalNav.current
                    Box(Modifier.fillMaxSize()) {
                        if (open) TerminalLinksSheet(conn, term.id, onDismiss = { open = false }, onSelectText = { nav.navigate(Routes.termText(term.id, 12, host = daemon.config.id)) })
                    }
                }
            }
            waitFor("the sheet") { composeRule.onAllNodesWithTag("term-links-select").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithTag("term-links-select").performClick()
            waitFor("the select-text page") { findTerminalText() != null }
            composeRule.onNodeWithText("Select text").assertExists()
        } finally {
            conn.close()
        }
    }

    @Test
    fun terminalScreen_offersLinksInTheBar_andSelectTextInTheMenu() {
        val conn = connect()
        try {
            val term = daemon.startTerminal(conn, terminalProgram)
            composeRule.setContent { Harness { TerminalScreen(term.id) } }
            waitFor("the terminal's bar") { composeRule.onAllNodesWithContentDescription("Links").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithContentDescription("Paste").assertExists()
            Thread.sleep(800) // let the terminal draw what tmux sends
            saveShot("p2-03-terminal-screen.png")

            composeRule.onNodeWithContentDescription("Links").performClick()
            waitFor("links from the bar button") { composeRule.onAllNodesWithTag("term-link").fetchSemanticsNodes().size == 3 }
            shadowOf(app).clearNextStartedActivities()
            composeRule.onAllNodesWithTag("term-link")[1].performClick()
            settle()
            assertEquals(RELEASE, nextOpenedLink())
            waitFor("the sheet to close") { composeRule.onAllNodesWithTag("term-link").fetchSemanticsNodes().isEmpty() }

            composeRule.onNodeWithContentDescription("More").performClick()
            waitFor("the menu") { composeRule.onAllNodesWithText("Select text").fetchSemanticsNodes().isNotEmpty() }
            saveShot("p2-03b-terminal-menu.png")
            composeRule.onNodeWithText("Select text").performClick()
            waitFor("the select-text page") { findTerminalText() != null }
        } finally {
            conn.close()
        }
    }

    /**
     * A long-press in the live terminal opens the terminal view's own menu: Copy, Paste and a third entry it
     * calls "More…", which asks for a context menu. Nothing built one, so on a real phone the entry did nothing.
     */
    @Test
    fun terminalScreen_theLongPressMenusLastEntry_opensTheSelectTextPage() {
        val conn = connect()
        try {
            assertEquals("Select text…", app.getString(com.termux.view.R.string.text_selection_more))
            val term = daemon.startTerminal(conn, terminalProgram)
            composeRule.setContent { Harness { TerminalScreen(term.id) } }
            waitFor("the terminal view") { findView(com.termux.view.TerminalView::class.java) != null }
            assertNull("the live terminal, not the page", findTerminalText())
            // What the entry does when it is tapped.
            composeRule.runOnUiThread { findView(com.termux.view.TerminalView::class.java)!!.showContextMenu() }
            waitFor("the select-text page") { findTerminalText() != null }
            assertTrue(findTerminalText()!!.text.toString().contains("READY"))
        } finally {
            conn.close()
        }
    }

    // ---- chat ----

    @Test
    fun chatMenu_handOff_startsANewThreadThatGetsTheFirstInstruction() {
        val conn = connect()
        try {
            val source = daemon.startThread(conn, "Pelican work", "Remember the code word PELICAN-42.")
            val opened = ArrayList<String>()
            composeRule.setContent { Harness(onThreadOpened = { opened.add(it) }) { ChatScreen(sessionId = source, prefill = "") } }
            waitFor("the conversation") { composeRule.onAllNodesWithText("Remember the code word PELICAN-42.").fetchSemanticsNodes().isNotEmpty() }

            composeRule.onNodeWithContentDescription("More").performClick()
            waitFor("the menu") { composeRule.onAllNodesWithText("Hand off to another agent…").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithText("Compact conversation").assertExists()
            saveShot("p2-04-chat-menu.png")
            composeRule.onNodeWithText("Hand off to another agent…").performClick()

            waitFor("the hand-off sheet") { composeRule.onAllNodesWithTag("handoff-go").fetchSemanticsNodes().isNotEmpty() }
            // The test agent is the only one installed here, so it is the one offered: a fresh thread with the same agent.
            composeRule.onNodeWithTag("handoff-agent-fakeacp").assertIsSelected()
            composeRule.onNodeWithText("Same agent", substring = true).assertExists()
            // Agents that are not installed on this computer are listed, but cannot be picked.
            composeRule.onNodeWithTag("handoff-agent-claude").assertIsNotEnabled()
            val usable = composeRule.onNodeWithTag("handoff-agent-fakeacp").fetchSemanticsNode().boundsInRoot
            val missing = composeRule.onNodeWithTag("handoff-agent-claude").fetchSemanticsNode().boundsInRoot
            assertTrue("the agents that can be picked come first", usable.top < missing.top || (usable.top == missing.top && usable.left < missing.left))
            assertTrue("and are on screen without scrolling sideways", usable.right <= 1080f)
            composeRule.onNodeWithTag("handoff-first").performTextInput("Say the code word.")
            saveShot("p2-05-handoff-sheet.png")
            composeRule.onNodeWithTag("handoff-go").performClick()

            waitFor("the new thread to open", 60_000) { opened.isNotEmpty() }
            val created = opened.single()
            assertTrue(created != source)
            composeRule.onNodeWithTag("opened-thread").assertExists()

            // On the computer: a new thread, tied to the old one, that received the instruction.
            daemon.awaitIdle(conn, created)
            val s = conn.session(created)!!
            assertEquals("Pelican work (fakeacp)", s.title)
            assertEquals(source, s.forkedFrom)
            assertEquals("fakeacp", s.agent)
            val md = runBlocking { conn.rpc.call("session.export", params { put("id", created) }).jsonObject["markdown"]!!.jsonPrimitive.content }
            assertTrue("the first instruction was sent in the new thread:\n$md", md.contains("Say the code word."))
            assertNotNull("the old thread is still there", conn.session(source))
        } finally {
            conn.close()
        }
    }

    @Test
    fun chatMenu_compact_isOfferedOnlyBetweenTurns() {
        val conn = connect()
        try {
            val id = daemon.startThread(conn, "Busy thread", "Hello.")
            runBlocking { conn.rpc.call("session.prompt", params { put("id", id); put("text", "[slow:6000] work for a while") }) }
            composeRule.setContent { Harness { ChatScreen(sessionId = id, prefill = "") } }
            waitFor("the agent to be working") { composeRule.onAllNodesWithText("working", substring = true).fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithContentDescription("More").performClick()
            waitFor("the menu") { composeRule.onAllNodesWithText("Compact conversation", substring = true).fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithText("Compact conversation (when the agent is done)").assertIsNotEnabled()
            // The menu stays open; when the turn ends the entry becomes usable.
            waitFor("the turn to end", 40_000) { composeRule.onAllNodesWithText("Compact conversation").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithText("Compact conversation").assertIsEnabled()
        } finally {
            conn.close()
        }
    }

    @Test
    fun chatMenu_compact_asksFirst_thenTellsTheAgent() {
        val conn = connect()
        try {
            val id = daemon.startThread(conn, "Long thread", "First message of a long thread.")
            composeRule.setContent { Harness { ChatScreen(sessionId = id, prefill = "") } }
            waitFor("the conversation") { composeRule.onAllNodesWithText("First message of a long thread.").fetchSemanticsNodes().isNotEmpty() }
            fun sentToAgent() = composeRule.onAllNodesWithText("/compact").fetchSemanticsNodes().isNotEmpty()

            composeRule.onNodeWithContentDescription("More").performClick()
            waitFor("the menu") { composeRule.onAllNodesWithText("Compact conversation").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithText("Compact conversation").performClick()
            waitFor("the question") { composeRule.onAllNodesWithText("Compact this conversation?").fetchSemanticsNodes().isNotEmpty() }
            saveShot("p2-06-compact-question.png")
            assertFalse("nothing is sent before the answer", sentToAgent())

            composeRule.onNodeWithText("Compact").performClick()
            waitFor("the agent to be told to compact", 30_000) { sentToAgent() }
            waitFor("the agent's answer", 30_000) { composeRule.onAllNodesWithText("FakeACP reply to: /compact").fetchSemanticsNodes().isNotEmpty() }
            // And on the computer the turn is part of the thread.
            val md = runBlocking { conn.rpc.call("session.export", params { put("id", id) }).jsonObject["markdown"]!!.jsonPrimitive.content }
            assertTrue(md, md.contains("/compact"))
        } finally {
            conn.close()
        }
    }
}
