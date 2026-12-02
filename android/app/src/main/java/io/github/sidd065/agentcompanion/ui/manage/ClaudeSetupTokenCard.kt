package io.github.sidd065.agentcompanion.ui.manage

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.ui.components.Pill
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull

data class ClaudeAuthStatusUi(
    val loggedIn: Boolean = false,
    val authMethod: String = "",
    val email: String = "",
    val planTier: String = "",
    val subscriptionType: String = "",
    val loginExpiresAt: String = "",
    val oauthTokenConfigured: Boolean = false,
    val oauthTokenSource: String = "",
    val error: String = "",
)

private val ANSI_RE = Regex("\u001B\\[[0-9;?]*[ -/]*[@-~]|\u001B\\][^\u0007]*\u0007")
private val CLAUDE_OAT_RE = Regex("sk-ant-oat[0-9]{2}-[A-Za-z0-9_-]+")
private val CONT_LINE_RE = Regex("^[A-Za-z0-9_-]{4,}$")

private fun isPlaceholderClaudeToken(tok: String): Boolean {
    val low = tok.lowercase()
    if (tok.length < 24) return true
    if ("xyz" in low && tok.length < 32) return true
    if ("example" in low || "placeholder" in low || "<token>" in low) return true
    return false
}

/** Extracts a `sk-ant-oat01-...` token from raw `claude setup-token` output or an export line. */
fun extractClaudeSetupTokenFromText(raw: String): String {
    val clean = ANSI_RE.replace(raw, "").replace("\r\n", "\n").replace("\r", "\n")
    val lines = clean.split("\n")
    for (i in lines.indices) {
        val line = lines[i]
        val m = CLAUDE_OAT_RE.find(line) ?: continue
        var tok = m.value
        val tail = line.substring(m.range.last + 1).trim()
        if (tail.isEmpty() || tail == "\"" || tail == "'") {
            var j = i + 1
            while (j < lines.size && j <= i + 4) {
                val next = lines[j].trim()
                if (next.isEmpty()) break
                if (CONT_LINE_RE.matches(next) && !next.startsWith("sk-ant-")) {
                    tok += next
                } else {
                    break
                }
                j++
            }
        }
        tok = tok.trimEnd('"', '\'', '.', ',', ';')
        if (!isPlaceholderClaudeToken(tok)) return tok
    }
    return ""
}

fun parseClaudeAuthStatus(obj: JsonObject?): ClaudeAuthStatusUi {
    if (obj == null) return ClaudeAuthStatusUi()
    fun s(k: String): String = (obj[k] as? JsonPrimitive)?.contentOrNull.orEmpty()
    fun b(k: String): Boolean = (obj[k] as? JsonPrimitive)?.booleanOrNull == true
    return ClaudeAuthStatusUi(
        loggedIn = b("loggedIn"),
        authMethod = s("authMethod"),
        email = s("email"),
        planTier = s("planTier"),
        subscriptionType = s("subscriptionType"),
        loginExpiresAt = s("loginExpiresAt"),
        oauthTokenConfigured = b("oauthTokenConfigured"),
        oauthTokenSource = s("oauthTokenSource"),
        error = s("error"),
    )
}

fun claudeAuthStatusBadgeText(auth: ClaudeAuthStatusUi): String = when {
    auth.oauthTokenConfigured -> if (!auth.loggedIn && auth.error.isNotBlank()) {
        "Setup token stored (check auth)"
    } else {
        "OAuth setup token ready"
    }
    auth.loggedIn && auth.authMethod == "claude.ai" -> "Claude.ai login active"
    auth.loggedIn -> "Claude signed in"
    else -> "Not signed in"
}

fun claudeAuthStatusSubtitle(auth: ClaudeAuthStatusUi): String {
    val parts = mutableListOf<String>()
    if (auth.oauthTokenConfigured) {
        parts += if (auth.oauthTokenSource.isNotBlank()) {
            "CLAUDE_CODE_OAUTH_TOKEN (${auth.oauthTokenSource})"
        } else {
            "CLAUDE_CODE_OAUTH_TOKEN active"
        }
    } else if (auth.authMethod.isNotBlank() && auth.authMethod != "none") {
        parts += "Method: ${auth.authMethod}"
    }
    if (auth.email.isNotBlank()) parts += auth.email
    val plan = auth.planTier.ifBlank { auth.subscriptionType }
    if (plan.isNotBlank()) parts += plan
    if (auth.oauthTokenConfigured && auth.loggedIn && auth.loginExpiresAt.isBlank()) {
        parts += "Long-lived 1-year setup token"
    } else if (auth.loginExpiresAt.isNotBlank()) {
        parts += "Expires ${auth.loginExpiresAt}"
    }
    if (auth.error.isNotBlank()) parts += auth.error
    return parts.joinToString(" · ")
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ClaudeSetupTokenSection(
    auth: ClaudeAuthStatusUi,
    activeTermId: String = "",
    launching: Boolean = false,
    onRunSetupToken: () -> Unit,
    onOpenPasteDialog: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val ex = LocalExtra.current
    val badgeColor = when {
        auth.oauthTokenConfigured && (auth.loggedIn || auth.error.isBlank()) -> ex.success
        auth.loggedIn -> MaterialTheme.colorScheme.primary
        else -> ex.warning
    }
    val subtitle = claudeAuthStatusSubtitle(auth)

    Column(
        modifier = modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(
            "Claude Code & setup-token (1-year OAuth)",
            style = MaterialTheme.typography.labelLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Pill(claudeAuthStatusBadgeText(auth), badgeColor)
            if (auth.oauthTokenConfigured) {
                Pill("Stored: ***", MaterialTheme.colorScheme.primary)
            }
        }
        if (subtitle.isNotBlank()) {
            Text(
                subtitle,
                style = MaterialTheme.typography.labelSmall,
                fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        } else {
            Text(
                "Run `claude setup-token` in a managed terminal to auto-capture & store CLAUDE_CODE_OAUTH_TOKEN, or paste a token directly.",
                style = MaterialTheme.typography.labelSmall,
                color = ex.muted,
            )
        }
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Button(
                onClick = onRunSetupToken,
                enabled = !launching,
            ) {
                Text(
                    when {
                        launching -> "Launching…"
                        activeTermId.isNotBlank() -> "Open setup-token terminal"
                        else -> "Run claude setup-token"
                    },
                )
            }
            OutlinedButton(onClick = onOpenPasteDialog) {
                Text(if (auth.oauthTokenConfigured) "Replace / clear token…" else "Paste setup token…")
            }
        }
    }
}

@Composable
fun ClaudeSetupTokenDialog(
    hasStoredToken: Boolean,
    saving: Boolean = false,
    onDismiss: () -> Unit,
    onSave: (String) -> Unit,
    onClear: () -> Unit,
) {
    var rawInput by remember { mutableStateOf("") }
    var clearToken by remember { mutableStateOf(false) }
    val extracted = remember(rawInput) { extractClaudeSetupTokenFromText(rawInput) }
    val extractedDifferent = extracted.isNotEmpty() && extracted != rawInput.trim()

    AlertDialog(
        onDismissRequest = { if (!saving) onDismiss() },
        title = { Text("Claude OAuth Setup Token") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(
                    value = rawInput,
                    onValueChange = {
                        rawInput = it
                        if (it.isNotBlank()) clearToken = false
                    },
                    label = { Text("CLAUDE_CODE_OAUTH_TOKEN") },
                    placeholder = {
                        Text(
                            if (hasStoredToken && !clearToken) {
                                "Stored (***) — paste sk-ant-oat01-… to replace"
                            } else {
                                "sk-ant-oat01-… or full setup-token output"
                            },
                        )
                    },
                    visualTransformation = PasswordVisualTransformation(),
                    singleLine = false,
                    maxLines = 4,
                    modifier = Modifier.fillMaxWidth(),
                )
                if (extractedDifferent) {
                    Text(
                        "Extracted `sk-ant-oat01-…` token from pasted output.",
                        style = MaterialTheme.typography.labelSmall,
                        color = LocalExtra.current.success,
                    )
                }
                if (hasStoredToken) {
                    FilterChip(
                        selected = clearToken,
                        onClick = {
                            clearToken = !clearToken
                            if (clearToken) rawInput = ""
                        },
                        label = { Text(if (clearToken) "Will clear stored token" else "Clear stored token") },
                    )
                }
                Text(
                    "Stored with 0600 permissions in daemon providers.json and redacted as *** across all RPCs. Revoke anytime at claude.ai/settings/claude-code.",
                    style = MaterialTheme.typography.labelSmall,
                    color = LocalExtra.current.muted,
                )
            }
        },
        confirmButton = {
            Button(
                enabled = !saving && (clearToken || (rawInput.trim().isNotEmpty() && rawInput.trim() != "***")),
                onClick = {
                    if (clearToken) {
                        onClear()
                    } else {
                        onSave(extracted.ifEmpty { rawInput.trim() })
                    }
                },
            ) {
                Text(
                    when {
                        saving -> "Saving…"
                        clearToken -> "Clear Token"
                        else -> "Save Token"
                    },
                )
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss, enabled = !saving) { Text("Cancel") }
        },
    )
}
