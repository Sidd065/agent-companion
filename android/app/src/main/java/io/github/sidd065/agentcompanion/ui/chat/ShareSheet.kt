package io.github.sidd065.agentcompanion.ui.chat

import android.content.Context
import android.content.Intent
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.PersonOutline
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.Proposal
import io.github.sidd065.agentcompanion.core.ShareInfo
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.components.AppSheet
import io.github.sidd065.agentcompanion.ui.components.copyText
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/*
 * Sharing a session: a link that shows it in a browser to someone who is not paired.
 *
 * The sheet makes a link (who it is for, whether they may write and how, what they see, how long it is good
 * for) and lists the links the session already has, with what became of each and a way to end it. The Host tab
 * lists the links of every session the same way.
 */

/** Hands a link to another app (a chat, a mail) through the system's own share sheet. */
internal fun Context.sendLink(url: String, title: String) {
    val send = Intent(Intent.ACTION_SEND).apply {
        type = "text/plain"
        putExtra(Intent.EXTRA_TEXT, url)
        putExtra(Intent.EXTRA_SUBJECT, title)
    }
    startActivity(Intent.createChooser(send, "Send the link").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
}

/** The same, for callers outside this package. */
internal object ShareSend {
    fun Context.send(url: String, title: String) = sendLink(url, title)
}

/** One link, with what became of it and what can be done with it. */
@Composable
internal fun ShareLinkRow(link: ShareInfo, showSession: Boolean, onCopy: () -> Unit, onSend: () -> Unit, onRevoke: () -> Unit) {
    val ex = LocalExtra.current
    Column(Modifier.fillMaxWidth().padding(vertical = 8.dp).testTag("share-link-${link.id}")) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(link.label.ifBlank { "No name" }, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium)
            if (showSession) {
                Spacer(Modifier.width(8.dp))
                Text(link.title.ifBlank { "Untitled session" }, style = MaterialTheme.typography.bodySmall, color = ex.muted, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            }
        }
        Text(link.accessLabel(), style = MaterialTheme.typography.bodySmall, color = if (link.prompt == "direct") ex.warning else MaterialTheme.colorScheme.onSurfaceVariant)
        Text(
            listOf(shareLifeLabel(link.expiresAt), shareOpenedLabel(link.opens, link.lastOpened), shareViewersLabel(link.viewers),
                if (link.local) "no public address: opens only on that computer or its own network" else "").filter { it.isNotBlank() }.joinToString(" · "),
            style = MaterialTheme.typography.labelSmall, color = ex.muted,
        )
        Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            TextButton(onClick = onCopy, modifier = Modifier.testTag("share-copy-${link.id}")) { Text("Copy") }
            TextButton(onClick = onSend) { Text("Send…") }
            Spacer(Modifier.weight(1f))
            TextButton(onClick = onRevoke, modifier = Modifier.testTag("share-revoke-${link.id}")) { Text("Revoke", color = MaterialTheme.colorScheme.error) }
        }
    }
}

/**
 * The links of one computer (of one session on it when [sessionId] is given), kept up to date while shown:
 * asked for again whenever [tick] changes. Pass the sessions' own counts of links and of open connections:
 * the daemon announces those the moment a link is made, ended, opened or closed, so nothing needs asking for
 * on a timer.
 */
@Composable
internal fun rememberShareLinks(conn: HostConnection, sessionId: String?, tick: Any?): ShareLinksState {
    var links by remember(conn.config.id, sessionId) { mutableStateOf<List<ShareInfo>?>(null) }
    var failed by remember(conn.config.id, sessionId) { mutableStateOf(false) }
    LaunchedEffect(conn.config.id, sessionId, tick) {
        // Asked again until there is an answer. Without one the links are not known, which is not the same
        // as there being none.
        while (true) {
            try {
                links = conn.shareList(sessionId)
                failed = false
                break
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failed = true
            }
            delay(3000)
        }
    }
    return ShareLinksState(links, failed) { links = it }
}

/**
 * The links as far as they are known: [links] is null until the computer has answered once, and [failed] says
 * that it could not be asked last time (what is listed may then be out of date).
 */
internal class ShareLinksState(val links: List<ShareInfo>?, val failed: Boolean, val set: (List<ShareInfo>) -> Unit) {
    operator fun component1() = links
    operator fun component2() = set
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun ShareSheet(conn: HostConnection, sessionId: String, title: String, skipPermissions: Boolean, shares: Int, viewers: Int, onDismiss: () -> Unit) {
    val ctx = LocalContext.current
    val ex = LocalExtra.current
    val scope = rememberCoroutineScope()
    var label by remember { mutableStateOf("") }
    var write by remember { mutableStateOf(false) }
    var send by remember { mutableStateOf("ask") }
    var show by remember { mutableStateOf("messages") }
    var ttl by remember { mutableStateOf(DEFAULT_SHARE_TTL) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var made by remember { mutableStateOf<ShareInfo?>(null) }
    val linksState = rememberShareLinks(conn, sessionId, shares to viewers)
    val (links, setLinks) = linksState
    val focus = LocalFocusManager.current
    // What was just made is shown where it can be seen, also on a small screen or under large type.
    val madeView = remember { BringIntoViewRequester() }
    LaunchedEffect(made?.id) {
        if (made != null) {
            withFrameNanos { }
            runCatching { madeView.bringIntoView() }
        }
    }

    AppSheet(onDismissRequest = onDismiss, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        Column(Modifier.padding(horizontal = 20.dp).padding(bottom = 24.dp).imePadding().verticalScroll(rememberScrollState()).testTag("share-sheet")) {
            Text("Share “$title”", style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
            Text(
                "A link opens this session in a browser, for someone who has not paired with ${conn.config.label}.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(top = 2.dp, bottom = 12.dp),
            )
            OutlinedTextField(
                label, { label = it.take(60) }, label = { Text("Who is it for?") }, singleLine = true,
                supportingText = { Text("A name. It stands on what they send.") },
                modifier = Modifier.fillMaxWidth().testTag("share-label"),
            )
            Text("They can", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(top = 10.dp, bottom = 2.dp))
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                FilterChip(!write, onClick = { write = false }, label = { Text("Read") }, modifier = Modifier.testTag("share-read"))
                FilterChip(write, onClick = { write = true }, label = { Text("Read and write") }, modifier = Modifier.testTag("share-write"))
            }
            if (write) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    FilterChip(send == "ask", onClick = { send = "ask" }, label = { Text("I look at each message first") }, modifier = Modifier.testTag("share-ask"))
                    FilterChip(send == "direct", onClick = { send = "direct" }, label = { Text("Straight to the assistant") }, modifier = Modifier.testTag("share-direct"))
                }
                Text(
                    if (send == "ask") "What they write waits until you send it on to the assistant, or discard it."
                    else "Their messages go to the assistant as yours do. They can also stop it and answer its questions.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                if (send == "direct") {
                    Surface(color = ex.warning.copy(alpha = 0.14f), shape = RoundedCornerShape(10.dp), modifier = Modifier.fillMaxWidth().padding(top = 6.dp).testTag("share-direct-warning")) {
                        Row(Modifier.padding(10.dp)) {
                            Icon(Icons.Outlined.WarningAmber, null, tint = ex.warning, modifier = Modifier.size(18.dp))
                            Spacer(Modifier.width(8.dp))
                            Text(
                                "The assistant can run commands and read files on ${conn.config.label}" +
                                    (if (skipPermissions) ", and this session lets it do so without asking" else "") +
                                    ". Whoever has this link can tell it to. Give it only to someone you would trust with that computer.",
                                style = MaterialTheme.typography.bodySmall,
                            )
                        }
                    }
                }
            }
            Text("They see", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(top = 10.dp, bottom = 2.dp))
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                FilterChip(show == "messages", onClick = { show = "messages" }, label = { Text("What was said") }, modifier = Modifier.testTag("share-messages"))
                FilterChip(show == "all", onClick = { show = "all" }, label = { Text("The whole thread") }, modifier = Modifier.testTag("share-all"))
            }
            Text(
                if (show == "messages") "Your messages and the assistant's answers. The rest is only counted."
                else "Also thinking, commands, their output and file contents.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text("Good for", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(top = 10.dp, bottom = 2.dp))
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                SHARE_TTLS.forEach { (secs, name) -> FilterChip(ttl == secs, onClick = { ttl = secs }, label = { Text(name) }) }
            }
            error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 6.dp).testTag("share-error")) }
            Button(
                enabled = !busy,
                onClick = {
                    busy = true; error = null
                    focus.clearFocus() // the keyboard would cover what comes next
                    scope.launch {
                        runCatching { conn.shareCreate(sessionId, label.trim(), if (write) send else "", show, ttl) }
                            .onSuccess { link ->
                                made = link
                                setLinks((links.orEmpty().filterNot { it.id == link.id }) + link)
                                ctx.copyText(link.url, "share link")
                                label = ""
                            }
                            .onFailure { error = it.message ?: "Could not make the link." }
                        busy = false
                    }
                },
                modifier = Modifier.fillMaxWidth().padding(top = 12.dp).testTag("share-make"),
            ) {
                if (busy) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp) else Icon(Icons.Outlined.Link, null, Modifier.size(18.dp))
                Spacer(Modifier.width(8.dp))
                Text("Make link")
            }
            made?.let { m ->
                Surface(color = ex.running.copy(alpha = 0.12f), shape = RoundedCornerShape(10.dp), modifier = Modifier.fillMaxWidth().padding(top = 10.dp).bringIntoViewRequester(madeView).testTag("share-made")) {
                    Column(Modifier.padding(10.dp)) {
                        Text("The link is on the clipboard. Anyone who has it can open the session.", style = MaterialTheme.typography.bodySmall)
                        Text(m.url, style = MaterialTheme.typography.labelSmall, color = ex.muted, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.testTag("share-made-url"))
                        if (m.local) Text("${conn.config.label} has no public address right now: this link opens only on ${conn.config.label} itself or on its own network, not from anywhere else.", style = MaterialTheme.typography.bodySmall, color = ex.warning)
                        OutlinedButton(onClick = { ctx.sendLink(m.url, title) }, modifier = Modifier.padding(top = 4.dp)) { Text("Send it…") }
                    }
                }
            }

            HorizontalDivider(Modifier.padding(vertical = 14.dp))
            Text("Links to this session" + (links?.let { " (${it.size})" } ?: ""), style = MaterialTheme.typography.labelLarge)
            when {
                links == null && linksState.failed -> Text(
                    "Could not ask ${conn.config.label} for this session's links. Trying again…",
                    style = MaterialTheme.typography.bodySmall, color = ex.warning, modifier = Modifier.testTag("share-unknown"),
                )
                links == null -> Text("Loading…", style = MaterialTheme.typography.bodySmall, color = ex.muted)
                links.isEmpty() -> Text("None yet. Nobody but your paired devices can see this session.", style = MaterialTheme.typography.bodySmall, color = ex.muted, modifier = Modifier.testTag("share-none"))
                else -> links.forEach { l ->
                    ShareLinkRow(
                        l, showSession = false,
                        onCopy = { ctx.copyText(l.url, "share link") },
                        onSend = { ctx.sendLink(l.url, title) },
                        onRevoke = {
                            scope.launch {
                                runCatching { conn.shareRevoke(l.id) }
                                    .onSuccess { setLinks(links.filterNot { it.id == l.id }); if (made?.id == l.id) made = null }
                                    .onFailure { error = "Could not revoke the link: ${it.message}" }
                            }
                        },
                    )
                }
            }
            if (links != null && linksState.failed) {
                Text("${conn.config.label} cannot be asked right now: this list may be out of date.", style = MaterialTheme.typography.labelSmall, color = ex.warning)
            }
            Spacer(Modifier.height(8.dp))
        }
    }
}

/**
 * Messages that the holder of a share link wrote and that wait for the session's owner: each is sent on to the
 * assistant as it stands, under the name on the link, or discarded. Until then the assistant has not seen it.
 */
@Composable
fun ProposalCards(conn: HostConnection, sessionId: String, proposals: List<Proposal>, onError: (String) -> Unit) {
    if (proposals.isEmpty()) return
    val ex = LocalExtra.current
    val scope = rememberCoroutineScope()
    var busy by remember { mutableStateOf("") }
    Column(Modifier.fillMaxWidth().testTag("proposal-cards")) {
        proposals.forEach { p ->
            Surface(color = ex.warning.copy(alpha = 0.12f), modifier = Modifier.fillMaxWidth().testTag("proposal-${p.id}")) {
                Column(Modifier.padding(start = 16.dp, end = 8.dp, top = 8.dp, bottom = 4.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Icon(Icons.Outlined.PersonOutline, null, tint = ex.warning, modifier = Modifier.size(16.dp))
                        Spacer(Modifier.width(6.dp))
                        Text("${p.from.ifBlank { "Someone with a link" }} wants to send this, through a shared link:", style = MaterialTheme.typography.labelMedium, color = ex.warning)
                    }
                    Text(
                        p.text, style = MaterialTheme.typography.bodyMedium,
                        modifier = Modifier.padding(top = 4.dp).heightIn(max = 140.dp).verticalScroll(rememberScrollState()),
                    )
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text("The assistant has not seen it.", style = MaterialTheme.typography.labelSmall, color = ex.muted, modifier = Modifier.weight(1f))
                        fun decide(send: Boolean) {
                            busy = p.id
                            scope.launch {
                                runCatching { conn.shareProposal(sessionId, p.id, send) }
                                    .onFailure { onError((if (send) "Could not send it on: " else "Could not discard it: ") + it.message) }
                                busy = ""
                            }
                        }
                        TextButton(enabled = busy != p.id, onClick = { decide(false) }, modifier = Modifier.testTag("proposal-discard-${p.id}")) { Text("Discard") }
                        TextButton(enabled = busy != p.id, onClick = { decide(true) }, modifier = Modifier.testTag("proposal-send-${p.id}")) { Text("Send to the assistant") }
                    }
                }
            }
        }
    }
}
