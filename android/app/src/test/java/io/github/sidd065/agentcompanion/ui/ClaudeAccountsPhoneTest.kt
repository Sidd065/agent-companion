package io.github.sidd065.agentcompanion.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.AgentProfile
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.core.flagsAgentOf
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.manage.ClaudeAccountInfo
import io.github.sidd065.agentcompanion.ui.manage.ClaudeAccountsBlock
import io.github.sidd065.agentcompanion.ui.manage.claudeAccountSlug
import io.github.sidd065.agentcompanion.ui.manage.claudeAccountStatus
import io.github.sidd065.agentcompanion.ui.manage.ClaudeAccountAuth
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File
import java.util.UUID

/**
 * A second Claude account, from the phone: added and signed in from Manage → Claude Code against a real daemon
 * (Claude's own login runs on the computer: the page it asks to open and the code that page gives pass through
 * the phone), and a thread of it is a Claude thread.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class ClaudeAccountsPhoneTest : PhoneScreenTestBase() {

    companion object {
        private lateinit var box: TestDaemon
        private lateinit var fakeDir: File

        /**
         * Claude Code's stand-in: `auth login` shows a page to open and keeps the code it is given as who signed
         * in, in the account's folder ($CLAUDE_CONFIG_DIR, else ~/.claude); `auth status` says who that is; a
         * thread only gets its control requests answered.
         */
        private val fakeClaude = """
            #!/usr/bin/env python3
            import json, os, sys
            folder = os.environ.get("CLAUDE_CONFIG_DIR") or os.path.join(os.environ["HOME"], ".claude")
            who = os.path.join(folder, "who")
            if "--version" in sys.argv:
                print("2.1.334 (Claude Code)")
                sys.exit(0)
            if sys.argv[1:3] == ["auth", "status"]:
                if os.path.exists(who):
                    print(json.dumps({"loggedIn": True, "authMethod": "claude.ai", "email": open(who).read().strip(), "subscriptionType": "max"}))
                    sys.exit(0)
                print(json.dumps({"loggedIn": False, "authMethod": "none"}))
                sys.exit(1)
            if sys.argv[1:3] == ["auth", "login"]:
                print("If the browser didn't open, visit:", flush=True)
                print("https://claude.ai/oauth/authorize?fake-%d" % os.getpid(), flush=True)
                code = input("Paste code here if prompted > ").strip()
                os.makedirs(folder, exist_ok=True)
                open(who, "w").write(code)
                print("Login successful.", flush=True)
                sys.exit(0)
            for line in sys.stdin:
                if not line.strip():
                    continue
                msg = json.loads(line)
                if msg.get("type") == "control_request":
                    resp = {"models": [], "commands": []} if msg["request"]["subtype"] == "initialize" else {}
                    sys.stdout.write(json.dumps({"type": "control_response", "response": {"subtype": "success", "request_id": msg["request_id"], "response": resp}}) + "\n")
                    sys.stdout.flush()
        """.trimIndent() + "\n"

        @JvmStatic
        @BeforeClass
        fun startDaemon() {
            fakeDir = File(System.getProperty("user.home")!!, ".cache/agc-claude-" + UUID.randomUUID().toString().take(6)).apply { mkdirs() }
            val claude = File(fakeDir, "claude").apply { writeText(fakeClaude); setExecutable(true) }
            box = TestDaemon.start(claude = claude)
        }

        @JvmStatic
        @AfterClass
        fun stopDaemon() {
            runCatching { box.stop() }
            fakeDir.deleteRecursively()
        }
    }

    override val daemon: TestDaemon get() = box

    private var conn: HostConnection? = null

    @After
    fun closeAll() {
        runCatching { conn?.close() }
    }

    private fun shown(text: String) = composeRule.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()
    private fun tagged(tag: String) = composeRule.onAllNodesWithTag(tag).fetchSemanticsNodes().isNotEmpty()

    @Test
    fun aSecondAccountIsAddedAndSignedIn_apartFromTheFirst_andIsAnAgentToStartThreadsWith() {
        val c = box.connect(app).also { conn = it }
        composeRule.setContent { Harness { Column(Modifier.verticalScroll(rememberScrollState()).padding(12.dp)) { ClaudeAccountsBlock(c) } } }
        waitFor("the default account") { tagged("claude-account-claude") }
        waitFor("its status") { shown("Not signed in") }

        composeRule.onNodeWithTag("claude-account-new-name").performTextInput("Work")
        settle()
        assertTrue("the folder it will get is shown", shown("~/.claude-work"))
        composeRule.onNodeWithTag("claude-account-add").performClick()

        // Signing in comes next by itself: the page to open, and a box for the code it gives.
        waitFor("the sign-in page", timeoutMs = 30_000) { tagged("claude-signin-url") }
        assertTrue(shown("https://claude.ai/oauth/authorize?fake-"))
        saveShot("claude-accounts-signin.png")
        scrollIntoView("claude-signin-open")
        composeRule.onNodeWithTag("claude-signin-open").performClick()
        settle()
        val opened = nextOpenedLink()
        assertTrue("opened $opened", opened?.startsWith("https://claude.ai/oauth/authorize?fake-") == true)

        scrollIntoView("claude-signin-code")
        composeRule.onNodeWithTag("claude-signin-code").performTextInput("me@work.example")
        scrollIntoView("claude-signin-send")
        composeRule.onNodeWithTag("claude-signin-send").performClick()
        waitFor("signed in", timeoutMs = 40_000) { shown("me@work.example · max") }
        assertFalse(tagged("claude-signin-panel"))
        // The default account did not take that login.
        assertTrue(shown("Not signed in"))
        saveShot("claude-accounts-signed-in.png")

        // An agent to start threads with, named with the account.
        waitFor("the account as an agent") { c.agents.value.any { it.id == "claude-work" } }
        val work = c.agents.value.first { it.id == "claude-work" }
        assertEquals("claude", work.driver)
        assertEquals("Work", work.account)
        assertEquals("Claude · Work", work.shortName)
        assertEquals("claude", flagsAgentOf("claude-work", c.agents.value))
        assertEquals("codex", flagsAgentOf("codex", c.agents.value))

        // A thread of it is a Claude thread, and says which account.
        val id = runBlocking {
            c.rpc.call("session.create", params { put("agent", "claude-work"); put("cwd", box.work.absolutePath) }, timeoutMs = 60_000)
                .jsonObject["session"]!!.jsonObject["id"]!!.jsonPrimitive.content
        }
        runBlocking { c.refreshSessions(force = true) }
        val s: SessionSummary = c.sessions.value.first { it.id == id }
        assertTrue(s.isClaude)
        assertEquals("Claude (Work)", s.agentLabel)
        assertEquals("claude", s.flagsAgent)
    }

    @Test
    fun anAccountSaysWhoItIs_andWhatFolderItWillGet() {
        val a = ClaudeAccountInfo(id = "claude-work", name = "Work", dir = "/h/.claude-work")
        assertEquals("Checking…", claudeAccountStatus(a))
        assertEquals("Not signed in", claudeAccountStatus(a.copy(auth = ClaudeAccountAuth())))
        assertEquals("me@work.example · max", claudeAccountStatus(a.copy(auth = ClaudeAccountAuth(loggedIn = true, authMethod = "claude.ai", email = "me@work.example", subscriptionType = "max"))))
        // The same as the daemon's (core/claude_accounts.go accountSlug) and the laptop's.
        assertEquals("work", claudeAccountSlug("  work  "))
        assertEquals("client-n-code-co", claudeAccountSlug("Client · Ünïcode & Co."))
        assertEquals("account", claudeAccountSlug(""))
        assertEquals("abcdefghijklmnopqrstuvw", claudeAccountSlug("abcdefghijklmnopqrstuvw x"))
        // An old daemon says nothing of drivers: "claude" is Claude, other ids are what they are.
        val old = SessionSummary(id = "x", agent = "claude")
        assertTrue(old.isClaude)
        assertEquals("Claude", old.agentLabel)
        assertFalse(SessionSummary(id = "y", agent = "gemini").isClaude)
        assertEquals("Claude Code", AgentProfile("claude", "Claude Code", driver = "claude").shortName)
    }
}
