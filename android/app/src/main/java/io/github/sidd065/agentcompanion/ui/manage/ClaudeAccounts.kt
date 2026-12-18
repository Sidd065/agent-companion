package io.github.sidd065.agentcompanion.ui.manage

import android.content.ClipData
import android.content.ClipboardManager
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.decode
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.LocalNav
import io.github.sidd065.agentcompanion.ui.Routes
import io.github.sidd065.agentcompanion.ui.components.ConfirmDialog
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.components.TextPromptDialog
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put

/** The daemon keeps more than one Claude account (0.6.14 and later). */
const val CAP_CLAUDE_ACCOUNTS = "claude.accounts"

@Serializable
data class ClaudeAccountAuth(
    val loggedIn: Boolean = false,
    val authMethod: String? = null,
    val email: String? = null,
    val subscriptionType: String? = null,
    val planTier: String? = null,
    val oauthTokenConfigured: Boolean = false,
    val error: String? = null,
)

/** One Claude login on a computer (`claude.accounts`); threads run as one of them. */
@Serializable
data class ClaudeAccountInfo(
    val id: String,
    val name: String = "",
    val dir: String = "",
    val default: Boolean = false,
    val enabled: Boolean = true,
    val threads: Int = 0,
    val auth: ClaudeAccountAuth? = null,
)

/** Who an account is signed in as, in a few words (the laptop's utils/claudeAccounts.ts says it the same way). */
fun claudeAccountStatus(a: ClaudeAccountInfo): String {
    val auth = a.auth ?: return "Checking…"
    if (!auth.loggedIn) return if (auth.oauthTokenConfigured) "Setup token stored, not working" else "Not signed in"
    val who = auth.email ?: if (auth.authMethod == "claude.ai") "Claude account" else auth.authMethod ?: "Signed in"
    return listOfNotNull(who, auth.planTier ?: auth.subscriptionType, "setup token".takeIf { auth.oauthTokenConfigured }).joinToString(" · ")
}

/** The folder the daemon picks for a name (core/claude_accounts.go accountSlug), for the hint. */
fun claudeAccountSlug(name: String): String {
    val slug = name.lowercase().split(Regex("[^a-z0-9]+")).filter { it.isNotEmpty() }.joinToString("-").take(24).trimEnd('-')
    return slug.ifEmpty { "account" }
}

private data class SignIn(
    val account: String,
    val busy: Boolean = true,
    val url: String? = null,
    val termId: String? = null,
    val code: String = "",
    val message: String? = null,
)

private fun JsonObject.str(k: String): String? = (this[k] as? JsonPrimitive)?.contentOrNull
private fun JsonObject.obj(k: String): JsonObject? = this[k] as? JsonObject

/**
 * Manage → Claude Code: the Claude accounts of a computer. Each keeps its own login and its own conversations, in
 * a folder of its own; a thread runs as the account it is started with. Signing in runs Claude Code's own login
 * on the computer: the page it asks to open and the code that page gives pass through here.
 */
@Composable
fun ClaudeAccountsBlock(conn: HostConnection) {
    val nav = LocalNav.current
    val snack = LocalSnack.current
    val scope = rememberCoroutineScope()
    val ex = LocalExtra.current
    val uri = LocalUriHandler.current
    val ctx = LocalContext.current
    var reload by remember(conn.config.id) { mutableIntStateOf(0) }
    var accounts by remember(conn.config.id) { mutableStateOf<List<ClaudeAccountInfo>?>(null) }
    var error by remember(conn.config.id) { mutableStateOf<String?>(null) }
    var signIn by remember(conn.config.id) { mutableStateOf<SignIn?>(null) }
    var newName by remember(conn.config.id) { mutableStateOf("") }
    var newDir by remember(conn.config.id) { mutableStateOf("") }
    var adding by remember(conn.config.id) { mutableStateOf(false) }
    var renaming by remember(conn.config.id) { mutableStateOf<ClaudeAccountInfo?>(null) }
    var removing by remember(conn.config.id) { mutableStateOf<ClaudeAccountInfo?>(null) }

    // Changed from another device, or by a sign-in that ended: shown afresh.
    val changedElsewhere by conn.claudeAccountsVersion.collectAsState()
    LaunchedEffect(conn.config.id, reload, changedElsewhere) {
        runCatching {
            val res = conn.rpc.call("claude.accounts", timeoutMs = 30_000).jsonObject
            res["accounts"]?.decode(ListSerializer(ClaudeAccountInfo.serializer())) ?: emptyList()
        }.onSuccess { accounts = it; error = null }.onFailure { error = it.message }
    }

    // The agents to start a thread with follow by themselves (providers.changed).
    fun changed() {
        reload++
    }

    // A message that does not hold up what comes next (showSnackbar returns only when it is gone).
    fun say(text: String) {
        scope.launch { snack.showSnackbar(text) }
    }

    fun startSignIn(account: String) {
        signIn = SignIn(account)
        scope.launch {
            runCatching {
                conn.rpc.call("claude.login", params { put("account", account); put("action", "start") }, timeoutMs = 45_000).jsonObject
            }.onSuccess { res ->
                val auth = res.obj("auth")
                if (res.str("status") == "ended") {
                    signIn = null
                    say(
                        if ((auth?.get("loggedIn") as? JsonPrimitive)?.contentOrNull == "true") "Signed in" + (auth.str("email")?.let { " as $it" } ?: "")
                        else res.str("message") ?: "The sign-in ended",
                    )
                    changed()
                    return@onSuccess
                }
                val url = res.str("url")
                signIn = SignIn(
                    account, busy = false, url = url, termId = res.obj("term")?.str("id"),
                    message = if (url == null) res.str("message") ?: "Claude did not show a page to open yet. Open the terminal to see what it says." else null,
                )
            }.onFailure {
                signIn = null
                say("Sign-in failed: ${it.message}")
            }
        }
    }

    fun sendCode() {
        val cur = signIn ?: return
        val code = cur.code.trim()
        if (code.isEmpty() || cur.busy) return
        signIn = cur.copy(busy = true, message = null)
        scope.launch {
            runCatching {
                conn.rpc.call("claude.login", params { put("account", cur.account); put("action", "code"); put("code", code) }, timeoutMs = 45_000).jsonObject
            }.onSuccess { res ->
                when (res.str("status")) {
                    "signedIn" -> {
                        signIn = null
                        say("Signed in" + (res.obj("auth")?.str("email")?.let { " as $it" } ?: ""))
                        changed()
                    }
                    "failed" -> {
                        signIn = cur.copy(busy = false, code = "", url = null,
                            message = "That did not sign in" + (res.str("message")?.let { ": $it" } ?: "") + ". Start again for a new page.")
                        reload++
                    }
                    else -> signIn = cur.copy(busy = false, code = "", message = res.str("message") ?: "Still checking. Open the terminal to see what Claude says.")
                }
            }.onFailure { signIn = cur.copy(busy = false, message = it.message) }
        }
    }

    Block("Claude accounts", action = { TextButton(onClick = { reload++ }) { Text("Refresh") } }) {
        Text(
            "Each account has its own login and its own conversations, in a folder of its own. A thread runs as the account you start it with: pick it as the agent.",
            style = MaterialTheme.typography.bodySmall, color = ex.muted,
        )
        error?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
        if (accounts == null && error == null) LinearProgressIndicator(Modifier.fillMaxWidth().padding(vertical = 6.dp))
        accounts.orEmpty().forEach { a ->
            val signedIn = a.auth?.loggedIn == true
            Column(Modifier.fillMaxWidth().padding(vertical = 6.dp).testTag("claude-account-${a.id}"), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Box(Modifier.size(9.dp).clip(CircleShape).background(if (signedIn) ex.success else ex.warning))
                    Spacer(Modifier.width(8.dp))
                    Text(a.name, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f, fill = false))
                    if (a.default) Text("  default", style = MaterialTheme.typography.labelSmall, color = ex.muted)
                    if (!a.enabled) Text("  off", style = MaterialTheme.typography.labelSmall, color = ex.warning)
                    if (a.threads > 0) Text("  ${a.threads} thread" + (if (a.threads == 1) "" else "s"), style = MaterialTheme.typography.labelSmall, color = ex.muted)
                }
                Text(claudeAccountStatus(a), style = MaterialTheme.typography.bodySmall, modifier = Modifier.testTag("claude-account-status-${a.id}"))
                Text(a.dir, style = MaterialTheme.typography.labelSmall, fontFamily = FontFamily.Monospace, color = ex.muted)
                Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (signedIn) {
                        OutlinedButton(onClick = { startSignIn(a.id) }, enabled = signIn?.busy != true, modifier = Modifier.testTag("claude-account-signin-${a.id}")) { Text("Sign in again") }
                    } else {
                        Button(onClick = { startSignIn(a.id) }, enabled = signIn?.busy != true, modifier = Modifier.testTag("claude-account-signin-${a.id}")) { Text("Sign in") }
                    }
                    TextButton(onClick = { renaming = a }) { Text("Rename") }
                    if (!a.default) TextButton(onClick = { removing = a }, enabled = a.threads == 0) { Text("Remove") }
                }
                val mine = signIn?.takeIf { it.account == a.id }
                if (mine != null) {
                    Surface(shape = RoundedCornerShape(12.dp), color = MaterialTheme.colorScheme.surfaceContainerHigh, modifier = Modifier.fillMaxWidth().testTag("claude-signin-panel")) {
                        Column(Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            if (mine.busy && mine.url == null) LinearProgressIndicator(Modifier.fillMaxWidth())
                            mine.url?.let { url ->
                                Text("1. Open the sign-in page and sign in with this account.", style = MaterialTheme.typography.bodySmall)
                                Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Button(onClick = { runCatching { uri.openUri(url) } }, modifier = Modifier.testTag("claude-signin-open")) { Text("Open sign-in page") }
                                    OutlinedButton(onClick = {
                                        ctx.getSystemService(ClipboardManager::class.java)?.setPrimaryClip(ClipData.newPlainText("Sign-in link", url))
                                    }) { Text("Copy link") }
                                }
                                Text(url, style = MaterialTheme.typography.labelSmall, fontFamily = FontFamily.Monospace, color = ex.muted, maxLines = 1,
                                    overflow = TextOverflow.Ellipsis, modifier = Modifier.testTag("claude-signin-url"))
                                Text("2. Paste the code the page shows.", style = MaterialTheme.typography.bodySmall)
                                OutlinedTextField(
                                    mine.code, { signIn = mine.copy(code = it) }, singleLine = true, label = { Text("Code") },
                                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done, autoCorrectEnabled = false),
                                    keyboardActions = KeyboardActions(onDone = { sendCode() }),
                                    modifier = Modifier.fillMaxWidth().testTag("claude-signin-code"),
                                )
                                Button(onClick = { sendCode() }, enabled = !mine.busy && mine.code.isNotBlank(), modifier = Modifier.testTag("claude-signin-send")) {
                                    Text(if (mine.busy) "Checking…" else "Sign in")
                                }
                            }
                            mine.message?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = ex.warning, modifier = Modifier.testTag("claude-signin-message")) }
                            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                if (mine.url == null && !mine.busy) OutlinedButton(onClick = { startSignIn(a.id) }) { Text("Start again") }
                                mine.termId?.let { tid -> TextButton(onClick = { nav.navigate(Routes.term(tid, host = conn.config.id)) }) { Text("Show terminal") } }
                                TextButton(onClick = {
                                    signIn = null
                                    scope.launch { runCatching { conn.rpc.call("claude.login", params { put("account", a.id); put("action", "cancel") }) } }
                                }) { Text("Cancel") }
                            }
                        }
                    }
                }
            }
        }
        HorizontalDivider(Modifier.padding(vertical = 6.dp))
        Text("Add an account", style = MaterialTheme.typography.bodyMedium)
        OutlinedTextField(newName, { newName = it.take(60) }, singleLine = true, label = { Text("Name, e.g. Work") },
            modifier = Modifier.fillMaxWidth().testTag("claude-account-new-name"))
        OutlinedTextField(newDir, { newDir = it }, singleLine = true, label = { Text("Folder (optional)") },
            // Under the field, not as a placeholder: a placeholder shows only while the field has the focus.
            supportingText = {
                if (newDir.isBlank()) Text("Empty: ~/.claude-" + (if (newName.isBlank()) "<name>" else claudeAccountSlug(newName)), fontFamily = FontFamily.Monospace)
            },
            modifier = Modifier.fillMaxWidth().testTag("claude-account-new-dir"))
        Button(
            onClick = {
                adding = true
                scope.launch {
                    runCatching {
                        conn.rpc.call("claude.addAccount", params {
                            put("name", newName.trim())
                            if (newDir.isNotBlank()) put("dir", newDir.trim())
                        }).jsonObject
                    }.onSuccess { res ->
                        newName = ""; newDir = ""
                        say("Added ${res.str("name")}. Sign it in to start threads with it.")
                        changed()
                        res.str("id")?.let { startSignIn(it) }
                    }.onFailure { say("Could not add the account: ${it.message}") }
                    adding = false
                }
            },
            enabled = !adding && newName.isNotBlank(),
            modifier = Modifier.testTag("claude-account-add"),
        ) { Text(if (adding) "Adding…" else "Add account") }
    }

    renaming?.let { a ->
        TextPromptDialog("Rename account", initial = a.name, label = "Name", confirm = "Rename", onDismiss = { renaming = null }) { name ->
            scope.launch {
                runCatching { conn.rpc.call("claude.renameAccount", params { put("id", a.id); put("name", name.trim()) }) }
                    .onSuccess { changed() }
                    .onFailure { say("Rename failed: ${it.message}") }
            }
        }
    }
    removing?.let { a ->
        ConfirmDialog("Remove ${a.name}?", "Its folder (${a.dir}) stays on the computer with its login and conversations: adding an account with that folder again brings them back.",
            "Remove", onDismiss = { removing = null }, destructive = true) {
            scope.launch {
                runCatching { conn.rpc.call("claude.removeAccount", params { put("id", a.id) }) }
                    .onSuccess { if (signIn?.account == a.id) signIn = null; changed() }
                    .onFailure { say("Remove failed: ${it.message}") }
            }
        }
    }
}
