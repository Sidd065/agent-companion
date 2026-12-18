package io.github.sidd065.agentcompanion.ui.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.AgentProfile
import io.github.sidd065.agentcompanion.core.AppSettings
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.core.agentProduct
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.components.AppSheet
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

/** The agent a handoff goes to unless the user picks another: a different one if there is one. */
internal fun defaultHandoffTarget(agents: List<AgentProfile>, current: String?): String? {
    val cur = current?.ifBlank { "agy" } ?: "agy"
    val usable = agents.filter { it.available }
    return (usable.firstOrNull { it.id != cur } ?: usable.firstOrNull())?.id
}

/**
 * Starts a new thread, with another agent or the same one, that picks this work up from a summary the daemon
 * writes: the latest turns in detail, the user's messages, the state of the folder and where the full record is.
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun HandoffSheet(
    conn: HostConnection,
    sessionId: String,
    session: SessionSummary?,
    settings: AppSettings,
    onDismiss: () -> Unit,
    onHandedOff: (newSessionId: String, warning: String?) -> Unit,
) {
    val scope = rememberCoroutineScope()
    val agents by conn.agents.collectAsState()
    val current = session?.agent?.ifBlank { "agy" } ?: "agy"
    var target by remember(agents, current) { mutableStateOf(defaultHandoffTarget(agents, current)) }
    var first by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    fun handOff() {
        val to = target ?: return
        busy = true
        error = null
        scope.launch {
            runCatching {
                val res = conn.rpc.call("session.handoff", params {
                    put("id", sessionId)
                    put("targetAgent", to)
                    if (first.isNotBlank()) put("prompt", first.trim())
                    // The launch settings this phone uses for new threads of that agent (0.6.7 daemons and later).
                    put("flags", settings.flagsJson(io.github.sidd065.agentcompanion.core.flagsAgentOf(to, conn.agents.value)))
                }, timeoutMs = 180_000).jsonObject
                val id = res["session"]?.jsonObject?.get("id")?.jsonPrimitive?.content ?: error("The computer did not start a new thread")
                id to res["warning"]?.jsonPrimitive?.contentOrNull
            }.onSuccess { (id, warning) ->
                // The answer may arrive on a network thread; opening the new thread belongs to the main one.
                withContext(Dispatchers.Main.immediate) { onHandedOff(id, warning) }
            }.onFailure { error = it.message ?: "Handoff failed" }
            busy = false
        }
    }

    AppSheet(onDismissRequest = { if (!busy) onDismiss() }, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        Column(
            // Scrolls, so the button stays reachable on a small screen with the keyboard up.
            Modifier.imePadding().verticalScroll(rememberScrollState()).padding(horizontal = 20.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text("Hand off to another agent", style = MaterialTheme.typography.titleMedium)
            Text(
                "Starts a new thread that picks up this work. It is given the latest turns in detail, your messages, " +
                    "the state of the folder and where to find the complete record. This thread stays as it is.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text("Continue with", style = MaterialTheme.typography.labelLarge)
            if (agents.none { it.available }) {
                Text("No agent is available on ${conn.config.label} right now.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
            // Wrapped, with the agents that can be picked first: the choice is never off to the side.
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                agents.sortedByDescending { it.available }.forEach { a ->
                    FilterChip(
                        selected = target == a.id, enabled = a.available && !busy,
                        onClick = { target = a.id },
                        label = { Text(a.name.ifBlank { agentProduct(a.id) } + if (!a.available && a.planned) " · soon" else "") },
                        modifier = Modifier.testTag("handoff-agent-${a.id}"),
                    )
                }
            }
            if (target == current) {
                Text(
                    "Same agent: a fresh thread that starts from the summary instead of the whole conversation.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            OutlinedTextField(
                first, { first = it },
                enabled = !busy,
                label = { Text("What should it do first? (optional)") },
                placeholder = { Text("Continue with the remaining tests…") },
                supportingText = { Text("Left empty, the new thread waits for your first message.") },
                modifier = Modifier.fillMaxWidth().heightIn(min = 96.dp, max = 220.dp).testTag("handoff-first"),
            )
            error?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error, modifier = Modifier.testTag("handoff-error")) }
            Button(
                onClick = { handOff() }, enabled = !busy && target != null,
                modifier = Modifier.fillMaxWidth().height(52.dp).testTag("handoff-go"),
            ) {
                if (busy) {
                    CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = MaterialTheme.colorScheme.onPrimary)
                    Spacer(Modifier.width(10.dp))
                    Text("Starting ${agentProduct(target)}…")
                } else {
                    Text("Hand off")
                }
            }
        }
    }
}

/** Whether the agent can summarise its own conversation to free up context. */
internal fun canCompact(session: SessionSummary?, commandNames: Collection<String>): Boolean =
    session?.isClaude == true || session?.isCodex == true || "compact" in commandNames
