package io.github.sidd065.agentcompanion.ui.sessions

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.StickyNote2
import androidx.compose.material.icons.outlined.ArrowDropDown
import androidx.compose.material.icons.outlined.AutoDelete
import androidx.compose.material.icons.outlined.RestoreFromTrash
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.TrashItem
import io.github.sidd065.agentcompanion.core.TrashList
import io.github.sidd065.agentcompanion.graph
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.ui.LocalNav
import io.github.sidd065.agentcompanion.ui.activeConnection
import io.github.sidd065.agentcompanion.ui.components.ConfirmDialog
import io.github.sidd065.agentcompanion.ui.components.EmptyState
import io.github.sidd065.agentcompanion.ui.components.ErrorBox
import io.github.sidd065.agentcompanion.ui.components.LoadingBox
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.components.fmtBytes
import io.github.sidd065.agentcompanion.ui.components.rememberHomeDir
import io.github.sidd065.agentcompanion.ui.components.shortPath
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

/**
 * Recently deleted: the sessions deleted on one computer in the last 30 days, which that computer keeps
 * (daemon/internal/core/trash.go). Each can be put back where it was, or deleted for good before its time is up.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun RecentlyDeletedScreen() {
    val g = LocalContext.current.graph
    val nav = LocalNav.current
    val snack = LocalSnack.current
    val scope = rememberCoroutineScope()
    val allConns by g.connections.collectAsState()
    // Another computer picked here; the one selected in the rest of the app stays as it is.
    var picked by rememberSaveable { mutableStateOf<String?>(null) }
    val conn = picked?.let { id -> allConns.firstOrNull { it.config.id == id } } ?: activeConnection() ?: return
    // (What each computer can do comes with its connection: read so that this is drawn again when it has come.)
    allConns.forEach { c -> androidx.compose.runtime.key(c.config.id) { c.hello.collectAsState().value } }
    val hello = conn.hello.collectAsState().value
    // The computers that keep what is deleted on them, to go from one to another.
    val keeping = allConns.filter { it.canRestoreDeleted }
    val connected = conn.rpc.state.collectAsState().value is ConnState.Connected
    val version by conn.trashVersion.collectAsState()
    val agents by conn.agents.collectAsState()
    val home = conn.rememberHomeDir()
    var list by remember(conn) { mutableStateOf<TrashList?>(null) }
    var loadError by remember(conn) { mutableStateOf<String?>(null) }
    var reload by remember { mutableIntStateOf(0) }
    // What is being done to a session (restored, deleted for good), and what went wrong with it last.
    val working = remember(conn) { mutableStateMapOf<String, Boolean>() }
    val failed = remember(conn) { mutableStateMapOf<String, String>() }
    var purging by remember { mutableStateOf<TrashItem?>(null) }
    var emptying by remember { mutableStateOf(false) }
    var emptyingNow by remember(conn) { mutableStateOf(false) }
    var emptyError by remember(conn) { mutableStateOf<String?>(null) }

    // Asked again when a session is deleted, restored or deleted for good on any device, and when the computer is back.
    LaunchedEffect(conn, connected, hello, version, reload) {
        if (!connected || !conn.canRestoreDeleted) return@LaunchedEffect
        try {
            list = conn.trashList()
            loadError = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            loadError = e.message ?: "no answer"
        }
    }

    fun gone(id: String) {
        list = list?.let { l -> l.copy(items = l.items.filterNot { it.id == id }) }
    }

    fun restore(item: TrashItem) {
        working[item.id] = true
        failed.remove(item.id)
        scope.launch {
            try {
                conn.trashRestore(item.id)
                gone(item.id)
                launch { snack.showSnackbar("Restored “${item.displayTitle}”") }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failed[item.id] = (e.message ?: "").ifBlank { "It couldn't be restored." }.replaceFirstChar { it.uppercase() }
            } finally {
                working.remove(item.id)
                reload++
            }
        }
    }

    fun purge(item: TrashItem) {
        working[item.id] = true
        failed.remove(item.id)
        scope.launch {
            try {
                conn.trashPurge(item.id)
                gone(item.id)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failed[item.id] = "Couldn't delete it: ${e.message}"
            } finally {
                working.remove(item.id)
                reload++
            }
        }
    }

    fun empty() {
        emptyingNow = true
        emptyError = null
        scope.launch {
            try {
                conn.trashPurge(null)
                list = list?.copy(items = emptyList())
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                emptyError = "Not everything could be deleted: ${e.message}"
            } finally {
                emptyingNow = false
                reload++
            }
        }
    }

    val deleted = list?.items.orEmpty()
    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    Column {
                        Text("Recently deleted", maxLines = 1, overflow = TextOverflow.Ellipsis)
                        var hostMenu by remember { mutableStateOf(false) }
                        Box {
                            Row(Modifier.clickable(enabled = keeping.size > 1) { hostMenu = true }, verticalAlignment = Alignment.CenterVertically) {
                                Text("on ${conn.config.label}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
                                if (keeping.size > 1) Icon(Icons.Outlined.ArrowDropDown, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.primary)
                            }
                            DropdownMenu(hostMenu, { hostMenu = false }) {
                                keeping.forEach { c ->
                                    DropdownMenuItem(text = { Text(c.config.label + if (c.config.id == conn.config.id) "  ✓" else "") }, onClick = {
                                        hostMenu = false
                                        picked = c.config.id
                                    })
                                }
                            }
                        }
                    }
                },
                navigationIcon = { IconButton(onClick = { nav.popBackStack() }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") } },
                actions = {
                    TextButton(
                        onClick = { emptying = true }, enabled = deleted.isNotEmpty() && connected && !emptyingNow,
                        colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                        modifier = Modifier.testTag("trash-empty"),
                    ) { Text("Empty") }
                },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).fillMaxSize()) {
            ConnectionBanner(conn)
            val l = list
            when {
                hello != null && !conn.canRestoreDeleted -> EmptyState(
                    Icons.Outlined.AutoDelete, "Not on ${conn.config.label}",
                    "Its agentc deletes a session for good at once. A newer one keeps it here for $TRASH_DAYS days.",
                )
                l == null && loadError != null -> ErrorBox("Couldn't ask ${conn.config.label} what was deleted: $loadError", onRetry = { reload++ })
                l == null -> LoadingBox(text = "Loading…")
                l.items.isEmpty() -> EmptyState(
                    Icons.Outlined.AutoDelete, "Nothing deleted in the last ${l.days} days.",
                    "A session deleted on ${conn.config.label} stays here for ${l.days} days, and can be restored.",
                    modifier = Modifier.testTag("trash-nothing"),
                )
                else -> {
                    val now = System.currentTimeMillis()
                    LazyColumn(Modifier.fillMaxSize().testTag("trash-list"), contentPadding = PaddingValues(bottom = 24.dp)) {
                        item(key = "about") {
                            Text(
                                "Deleted sessions stay here for ${l.days} days, then they are deleted for good.",
                                style = MaterialTheme.typography.bodySmall, color = LocalExtra.current.muted,
                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
                            )
                        }
                        loadError?.let { e -> item(key = "load-error") { ErrorBox("Couldn't ask ${conn.config.label} again: $e", onRetry = { reload++ }) } }
                        emptyError?.let { e -> item(key = "empty-error") { ErrorBox(e) } }
                        items(l.items, key = { it.id }) { item ->
                            TrashRow(
                                item, agentName(item.agent, agents), home, now, working[item.id] == true || emptyingNow, failed[item.id],
                                onRestore = { restore(item) }, onPurge = { purging = item },
                            )
                        }
                    }
                }
            }
        }
    }

    purging?.let { item ->
        ConfirmDialog("Delete “${item.displayTitle}” for good?", "This can't be undone.", "Delete", destructive = true, onDismiss = { purging = null }) {
            purge(item)
        }
    }
    if (emptying) {
        ConfirmDialog("Empty Recently deleted?", emptyTrashText(deleted.size), "Empty", destructive = true, onDismiss = { emptying = false }) {
            empty()
        }
    }
}

@Composable
private fun TrashRow(item: TrashItem, agent: String, home: String?, now: Long, busy: Boolean, error: String?, onRestore: () -> Unit, onPurge: () -> Unit) {
    val ex = LocalExtra.current
    Column(Modifier.fillMaxWidth().testTag("trash-row-${item.id}").padding(start = 16.dp, end = 16.dp, top = 10.dp)) {
        Text(item.displayTitle, style = MaterialTheme.typography.bodyLarge, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(
            listOf(agent, shortPath(item.cwd, home)).filter { it.isNotBlank() }.joinToString(" · "),
            style = MaterialTheme.typography.bodySmall, color = ex.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
        )
        Text(
            listOfNotNull(deletedAgo(item.deletedAt, now), item.size.takeIf { it > 0 }?.let { fmtBytes(it) }).joinToString(" · "),
            style = MaterialTheme.typography.bodySmall, color = ex.muted,
        )
        // Close to its end, it says so in another colour.
        Text(
            deletedForGoodIn(item.expiresAt, now), style = MaterialTheme.typography.bodySmall,
            color = if (item.expiresAt - now < 3 * DAY_MS) ex.warning else ex.muted,
        )
        notePreview(item.note)?.let { preview ->
            Row(Modifier.padding(top = 4.dp).testTag("trash-note-${item.id}"), verticalAlignment = Alignment.Top) {
                Icon(Icons.AutoMirrored.Outlined.StickyNote2, null, Modifier.padding(top = 2.dp).size(13.dp), tint = MaterialTheme.colorScheme.secondary)
                Spacer(Modifier.width(4.dp))
                Text(preview, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
            }
        }
        error?.let {
            Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error, modifier = Modifier.padding(top = 4.dp).testTag("trash-error-${item.id}"))
        }
        Row(Modifier.padding(vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            OutlinedButton(onClick = onRestore, enabled = !busy, modifier = Modifier.testTag("trash-restore-${item.id}")) {
                Icon(Icons.Outlined.RestoreFromTrash, null, Modifier.size(18.dp))
                Spacer(Modifier.width(6.dp))
                Text("Restore")
            }
            TextButton(
                onClick = onPurge, enabled = !busy, modifier = Modifier.testTag("trash-purge-${item.id}"),
                colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
            ) { Text("Delete now") }
        }
    }
    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f))
}

private const val MINUTE_MS = 60_000L
private const val HOUR_MS = 60 * MINUTE_MS
private const val DAY_MS = 24 * HOUR_MS

private fun count(n: Long, one: String) = "$n ${if (n == 1L) one else one + "s"}"

/** "Deleted just now", "Deleted 5 minutes ago", "Deleted 3 hours ago", "Deleted 2 days ago". */
internal fun deletedAgo(deletedAt: Long, now: Long = System.currentTimeMillis()): String {
    val d = (now - deletedAt).coerceAtLeast(0)
    return when {
        d < MINUTE_MS -> "Deleted just now"
        d < HOUR_MS -> "Deleted ${count(d / MINUTE_MS, "minute")} ago"
        d < DAY_MS -> "Deleted ${count(d / HOUR_MS, "hour")} ago"
        else -> "Deleted ${count(d / DAY_MS, "day")} ago"
    }
}

/** "Deleted for good in 30 days", "… in 5 hours", "… in less than an hour", and "… soon" once its time is up. */
internal fun deletedForGoodIn(expiresAt: Long, now: Long = System.currentTimeMillis()): String {
    val left = expiresAt - now
    return when {
        // (The computer deletes it the next time it looks, which it does every so often.)
        left <= 0 -> "Deleted for good soon"
        left < HOUR_MS -> "Deleted for good in less than an hour"
        left < DAY_MS -> "Deleted for good in ${count(Math.round(left.toDouble() / HOUR_MS), "hour")}"
        else -> "Deleted for good in ${count(Math.round(left.toDouble() / DAY_MS), "day")}"
    }
}

/** What the question before emptying Recently deleted says, with how many sessions go. */
internal fun emptyTrashText(n: Int): String =
    (if (n == 1) "The 1 session in it is deleted for good." else "The $n sessions in it are deleted for good.") + " This can't be undone."
