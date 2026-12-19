package io.github.sidd065.agentcompanion.ui.sessions

import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.StickyNote2
import androidx.compose.material.icons.outlined.LinkOff
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SnackbarDuration
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.SyncedTextHub
import io.github.sidd065.agentcompanion.core.AgentProfile
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.core.agentProduct
import io.github.sidd065.agentcompanion.graph
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.components.ConfirmDialog
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.json.put

/** How many days a computer keeps a deleted session before it is deleted for good (the daemon's TrashRetention). */
internal const val TRASH_DAYS = 30

/**
 * What the question before deleting a session says. [text] is what becomes of the session; [shared] and [notes]
 * are there only when they apply, and stand out: they are what is lost without a thought when a session is
 * deleted in passing.
 */
internal data class DeleteWarning(
    val text: String,
    /** Its share links end, and whoever has it open through one loses it. */
    val shared: String? = null,
    /** It has notes, and what becomes of them. */
    val notes: String? = null,
    /** The start of the notes, to know them by. */
    val notePreview: String? = null,
)

/**
 * @param product the agent's name ([agentName]).
 * @param host the computer's name.
 * @param canRestore the computer keeps what is deleted for a while ([HostConnection.canRestoreDeleted]).
 * @param shares how many share links lead to the session; [viewers], in how many browsers it is open through them now.
 * @param note the session's notes.
 */
internal fun deleteWarning(
    product: String,
    host: String,
    canRestore: Boolean,
    shares: Int,
    viewers: Int,
    note: String?,
    days: Int = TRASH_DAYS,
): DeleteWarning {
    val text = if (canRestore) {
        "It goes to Recently deleted on $host, where it can be restored for ${plural(days, "day")}. After that it is deleted for good."
    } else {
        "This permanently deletes the conversation from $product on $host."
    }
    val shared = if (shares <= 0) null else buildString {
        val links = if (shares == 1) "its share link" else "its $shares share links"
        if (viewers > 0) {
            append("It is shared, and open in ${plural(viewers, "browser")} now. Deleting it ends $links, and whoever is looking at it loses it.")
        } else {
            append("It is shared. Deleting it ends $links.")
        }
        // (A restored session comes back without them: a link that ended stays ended.)
        if (canRestore) append(" Restoring it later doesn't bring ${if (shares == 1) "the link" else "the links"} back.")
    }
    val preview = notePreview(note)
    val notes = when {
        preview == null -> null
        canRestore -> "It has notes. They are kept with it in Recently deleted."
        else -> "It has notes. They are deleted with it."
    }
    return DeleteWarning(text, shared, notes, preview)
}

/** The start of a session's notes on one line, at most [max] characters and then "…". Null when there are none. */
internal fun notePreview(note: String?, max: Int = 160): String? {
    val flat = note.orEmpty().replace(Regex("\\s+"), " ").trim()
    if (flat.isEmpty()) return null
    return if (flat.length <= max) flat else flat.take(max).trimEnd() + "…"
}

private fun plural(n: Int, one: String) = "$n ${if (n == 1) one else one + "s"}"

/** The agent's name ([agentProduct]); another Claude account than the default one goes by its own ("Claude · Work"). */
internal fun agentName(agent: String?, agents: List<AgentProfile>): String =
    agents.firstOrNull { it.id == agent && it.id != "claude" && it.driver == "claude" }?.shortName ?: agentProduct(agent)

/**
 * Asks before a session is deleted, from its menu in the list or from the session itself: what becomes of it
 * on its computer, and what else goes with it. [s] is the session as it was when the menu was opened; its
 * counts are followed while the dialog is up.
 */
@Composable
fun DeleteSessionDialog(conn: HostConnection, id: String, s: SessionSummary?, onDismiss: () -> Unit, onConfirm: () -> Unit) {
    val g = LocalContext.current.graph
    val sessions by conn.sessions.collectAsState()
    val agents by conn.agents.collectAsState()
    val cur = sessions.firstOrNull { it.id == id } ?: s
    // The notes as this phone has them (the computer's, or with an older daemon this phone's own), else as the computer has them.
    val note = g.synced.note(conn.config.id, id)?.text ?: cur?.note
    val w = deleteWarning(agentName(cur?.agent, agents), conn.config.label, conn.canRestoreDeleted, cur?.shares ?: 0, cur?.viewers ?: 0, note)
    val extra: (@Composable () -> Unit)? = if (w.shared == null && w.notes == null) null else {
        {
            w.shared?.let { WarningLine(Icons.Outlined.LinkOff, it, "delete-warning-shared") }
            w.notes?.let { WarningLine(Icons.AutoMirrored.Outlined.StickyNote2, it, "delete-warning-notes") }
            w.notePreview?.let {
                Surface(color = MaterialTheme.colorScheme.surfaceContainerHighest, shape = RoundedCornerShape(8.dp), modifier = Modifier.fillMaxWidth().padding(start = 26.dp)) {
                    Text(
                        it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp).testTag("delete-note-preview"),
                    )
                }
            }
        }
    }
    ConfirmDialog("Delete session?", w.text, "Delete", onDismiss = onDismiss, destructive = true, extra = extra, onConfirm = onConfirm)
}

@Composable
private fun WarningLine(icon: ImageVector, text: String, tag: String) {
    Row(Modifier.testTag(tag), verticalAlignment = Alignment.Top) {
        Icon(icon, null, Modifier.padding(top = 2.dp).size(18.dp), tint = MaterialTheme.colorScheme.error)
        Spacer(Modifier.width(8.dp))
        Text(text, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error)
    }
}

/**
 * Deletes a session. When its computer keeps what is deleted for a while, what was written in the session a
 * moment ago (its notes, a message not sent yet) goes there first, to be kept with it; and the message that
 * says it is deleted offers to put it back. The message belongs to the connection, not to the screen it was
 * deleted from: the session's own screen closes as the session goes, and the message stays.
 */
suspend fun deleteSession(conn: HostConnection, synced: SyncedTextHub, id: String, title: String, snack: SnackbarHostState) {
    if (conn.canRestoreDeleted) withTimeoutOrNull(3_000) { synced.settle(conn.config.id, id) }
    conn.rpc.call("session.delete", params { put("id", id) })
    if (!conn.canRestoreDeleted) return
    conn.scope.launch(Dispatchers.Main) {
        val answer = snack.showSnackbar("Deleted “$title”", actionLabel = "Undo", duration = SnackbarDuration.Long)
        if (answer != SnackbarResult.ActionPerformed) return@launch
        runCatching { conn.trashRestore(id) }.onFailure { snack.showSnackbar("Couldn't restore “$title”: ${it.message}") }
    }
}
