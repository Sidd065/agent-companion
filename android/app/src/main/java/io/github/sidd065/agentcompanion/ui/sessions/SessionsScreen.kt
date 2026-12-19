package io.github.sidd065.agentcompanion.ui.sessions

import io.github.sidd065.agentcompanion.ui.components.AppSheet
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.CallSplit
import androidx.compose.material.icons.automirrored.outlined.Chat
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Archive
import androidx.compose.material.icons.outlined.ArrowDropDown
import androidx.compose.material.icons.outlined.AutoDelete
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.DriveFileRenameOutline
import androidx.compose.material.icons.outlined.FilterList
import androidx.compose.material.icons.automirrored.outlined.StickyNote2
import androidx.compose.material.icons.outlined.PushPin
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.outlined.StopCircle
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material.icons.outlined.Unarchive
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.AssistChip
import androidx.compose.material3.AssistChipDefaults
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.core.Term
import io.github.sidd065.agentcompanion.graph
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.decode
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.BottomTabs
import io.github.sidd065.agentcompanion.ui.LocalOpenDetail
import io.github.sidd065.agentcompanion.ui.chat.Drafts
import io.github.sidd065.agentcompanion.ui.openFromList
import io.github.sidd065.agentcompanion.ui.LocalNav
import io.github.sidd065.agentcompanion.ui.Routes
import io.github.sidd065.agentcompanion.ui.activeConnection
import io.github.sidd065.agentcompanion.ui.selectActiveHost
import io.github.sidd065.agentcompanion.ui.components.EmptyState
import io.github.sidd065.agentcompanion.ui.components.LoadingBox
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.components.StatusDot
import io.github.sidd065.agentcompanion.ui.components.TextPromptDialog
import io.github.sidd065.agentcompanion.ui.components.baseName
import io.github.sidd065.agentcompanion.ui.components.copyText
import io.github.sidd065.agentcompanion.ui.components.KeepListAtTop
import io.github.sidd065.agentcompanion.ui.components.dateBucket
import io.github.sidd065.agentcompanion.ui.components.relTime
import io.github.sidd065.agentcompanion.ui.components.rememberHomeDir
import io.github.sidd065.agentcompanion.ui.components.shortPath
import io.github.sidd065.agentcompanion.core.SearchHit
import io.github.sidd065.agentcompanion.net.decode
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

fun HostConnection.homeDir(): String? = hello.value?.get("home")?.jsonPrimitive?.content

internal fun foldSearchText(s: String): String = buildString(s.length) {
    for (ch in s) {
        when (ch) {
            '\u0130', '\u0131', 'I', 'i' -> append('i')
            else -> append(ch.lowercaseChar())
        }
    }
}

internal fun parseClientSearchTerms(raw: String): List<String> {
    val q = raw.trim()
    if (q.isEmpty()) return emptyList()
    val out = ArrayList<String>()
    var i = 0
    while (i < q.length) {
        while (i < q.length && q[i].isWhitespace()) i++
        if (i >= q.length) break
        if (q[i] == '"') {
            val start = i + 1
            val end = q.indexOf('"', start)
            if (end >= start) {
                val phrase = foldSearchText(q.substring(start, end).trim())
                if (phrase.isNotEmpty()) out += phrase
                i = end + 1
                continue
            }
            val rest = foldSearchText(q.substring(start).trim())
            if (rest.isNotEmpty()) out += rest
            break
        }
        val start = i
        while (i < q.length && !q[i].isWhitespace() && q[i] != '"') i++
        val tok = foldSearchText(q.substring(start, i))
        if (tok.isNotEmpty()) out += tok
    }
    return out
}

internal fun matchesSessionSearch(query: String, s: SessionSummary, noteText: String = ""): Boolean {
    val terms = parseClientSearchTerms(query)
    if (terms.isEmpty()) return true
    val hay = foldSearchText(buildString {
        append(s.title).append('\n')
        append(s.cwd).append('\n')
        if (!s.lastText.isNullOrBlank()) append(s.lastText).append('\n')
        if (noteText.isNotBlank()) append(noteText)
    })
    return terms.all { hay.contains(it) }
}

/**
 * The banner's line while a computer is being reached. After several failed tries it adds what is usually
 * behind that, as the laptop app does.
 */
internal fun reconnectingText(label: String, attempt: Int, lastError: String?): String {
    if (attempt <= 1 && lastError == null) return "Connecting to $label…"
    val why = lastError?.trim().orEmpty()
    return buildString {
        append("Reconnecting to $label…")
        if (why.isNotEmpty()) append(' ').append(why)
        // Said once the quick tries are used up, and not on top of a reason that already says it.
        if (attempt >= 5 && "computer is off" !in why && "tunnel" !in why) append(" The computer may be asleep or offline, or its address may have changed.")
    }
}

@Composable
fun ConnectionBanner(conn: HostConnection) {
    val st by conn.rpc.state.collectAsState()
    val ex = LocalExtra.current
    val ctx = LocalContext.current
    val text = when (val s = st) {
        is ConnState.Connected -> return
        // (Made again just after a drop or a switch back to the app, and quickly so far: no banner for that.)
        is ConnState.Connecting -> if (s.quiet) return else reconnectingText(conn.config.label, s.attempt, s.lastError)
        is ConnState.Failed -> s.error
        ConnState.Idle -> "Not connected"
    }
    Surface(color = ex.warning.copy(alpha = 0.14f), modifier = Modifier.fillMaxWidth()) {
        Row(Modifier.padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Icon(Icons.Outlined.WarningAmber, null, tint = ex.warning, modifier = Modifier.size(18.dp))
            Spacer(Modifier.width(8.dp))
            Text(text, style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f), maxLines = 4)
            TextButton(onClick = { conn.rpc.reconnectNow() }) { Text("Retry") }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
fun SessionsScreen() {
    val ctx = LocalContext.current
    val g = ctx.graph
    val nav = LocalNav.current
    val snack = LocalSnack.current
    val scope = rememberCoroutineScope()
    val settings by g.prefs.flow.collectAsState()
    val allConns by g.connections.collectAsState()
    var hostFilter by rememberSaveable { mutableStateOf<String?>(null) } // null = all hosts
    val conns = allConns.filter { hostFilter == null || it.config.id == hostFilter }
    if (conns.isEmpty() && hostFilter != null) hostFilter = null
    val conn = conns.firstOrNull() ?: return
    val multi = allConns.size > 1
    val hosted by remember(conns) {
        kotlinx.coroutines.flow.combine(conns.map { c -> c.sessions.map { l -> l.map { c to it } } }) { a -> a.flatMap { it.toList() }.sortedByDescending { it.second.updatedAt } }
    }.collectAsState(emptyList())
    val hostedTerms by remember(conns) {
        kotlinx.coroutines.flow.combine(conns.map { c -> c.terms.map { l -> l.map { c to it } } }) { a -> a.flatMap { it.toList() } }
    }.collectAsState(emptyList())
    val loaded by remember(conns) { kotlinx.coroutines.flow.combine(conns.map { it.sessionsLoaded }) { a -> a.any { it } } }.collectAsState(false)
    val sessions = hosted.map { it.second }
    var filter by remember { mutableStateOf("all") }
    var agentFilter by remember { mutableStateOf<String?>(null) }
    var projectFilter by rememberSaveable { mutableStateOf<String?>(null) }
    if (hostFilter != null && projectFilter != null && !projectFilter!!.startsWith("$hostFilter:")) {
        projectFilter = null
    }
    val hostedProjects by remember(conns) {
        kotlinx.coroutines.flow.combine(conns.map { c -> c.projects.map { l -> l.map { c to it } } }) { a -> a.flatMap { it.toList() } }
    }.collectAsState(emptyList())
    var query by remember { mutableStateOf("") }
    var searching by remember { mutableStateOf(false) }
    var remoteSearching by remember { mutableStateOf(false) }
    // What the computers found, and the words they were asked for.
    var remoteHits by remember { mutableStateOf<List<Pair<HostConnection, SearchHit>>>(emptyList()) }
    var remoteQuery by remember { mutableStateOf("") }
    var refreshing by remember { mutableStateOf(false) }
    var menuFor by remember { mutableStateOf<Pair<HostConnection, SessionSummary>?>(null) }
    var notesFor by remember { mutableStateOf<Pair<HostConnection, SessionSummary>?>(null) }
    var shareFor by remember { mutableStateOf<Pair<HostConnection, String>?>(null) }
    var hostMenu by remember { mutableStateOf(false) }
    var groupMenu by remember { mutableStateOf(false) }
    fun rpc(label: String, block: suspend () -> Unit) = scope.launch {
        runCatching { block() }.onFailure { snack.showSnackbar("$label failed: ${it.message}") }
    }

    // Remote full-text search across all session transcripts & on-disk histories when typing >= 2 chars
    LaunchedEffect(query, conns, projectFilter) {
        val qTrim = query.trim()
        if (qTrim.length < 2 || conns.isEmpty()) {
            remoteHits = emptyList()
            remoteQuery = ""
            remoteSearching = false
            return@LaunchedEffect
        }
        remoteSearching = true
        delay(220)
        val merged = ArrayList<Pair<HostConnection, SearchHit>>()
        coroutineScope {
            conns.map { c ->
                async {
                    val projParam = projectFilter?.let { pf ->
                        if (pf.startsWith("${c.config.id}:")) pf.removePrefix("${c.config.id}:") else ""
                    }.orEmpty()
                    val hits = runCatching {
                        c.rpc.call("search.query", params {
                            put("query", qTrim)
                            if (projParam.isNotBlank()) put("projectId", projParam)
                            put("limit", 40)
                        }, timeoutMs = 15_000).decode(ListSerializer(SearchHit.serializer()))
                    }.getOrDefault(emptyList())
                    c to hits
                }
            }.awaitAll().forEach { (c, hits) -> hits.forEach { merged += c to it } }
        }
        remoteHits = merged
        remoteQuery = qTrim
        remoteSearching = false
    }

    val qTrim = query.trim()
    val hasQuery = qTrim.isNotEmpty()
    fun chipShows(s: SessionSummary, whole: Boolean) = when (filter) {
        "working" -> s.busy && !s.needsYou
        "input" -> s.needsYou
        "idle" -> !s.busy && !s.needsYou && !s.archived && !s.settled
        "settled" -> s.settled && !s.archived
        "archived" -> s.archived
        else -> whole || (!s.archived && !s.settled)
    }
    // The usual list: the sessions the chips are set to show, the one last worked in first.
    val visible = remember(hosted, filter, agentFilter, projectFilter) {
        hosted.filter { (c, s) ->
            chipShows(s, whole = false) && (agentFilter == null || s.agent == agentFilter) &&
                (projectFilter == null || "${c.config.id}:${s.projectId}" == projectFilter)
        }
    }
    // What a search found, the best first (SearchRank.kt). While something is typed, this takes the place of
    // the usual list: a session found by its name is to be at the top whether it is pinned or from last month.
    val ranked = remember(hosted, filter, agentFilter, projectFilter, qTrim, remoteHits, remoteQuery, settings) {
        if (!hasQuery) return@remember emptyList<RankedSession<HostConnection>>()
        rankSessions(
            query = qTrim,
            sessions = hosted.filter { (_, s) -> chipShows(s, whole = true) && (agentFilter == null || s.agent == agentFilter) },
            hostId = { it.config.id },
            local = { c, s, terms ->
                when {
                    // A settled or archived session in the whole list, and one of another project than the one
                    // picked, is shown only when the search on its computer found it.
                    filter == "all" && (s.archived || s.settled) -> null
                    projectFilter != null && "${c.config.id}:${s.projectId}" != projectFilter -> null
                    else -> localMatch(
                        terms,
                        LocalFields(
                            title = s.title, note = g.synced.note(c.config.id, s.id)?.text, lastText = s.lastText,
                            cwd = s.cwd, branch = s.branch, hostName = c.config.label, agent = s.agent,
                        ),
                    )
                }
            },
            // What the computers found for the words as they stood a moment ago is still good while more is typed.
            hits = if (stillAnswers(remoteQuery, qTrim)) remoteHits else emptyList(),
            // A session never opened here is neither working nor settled: it belongs to the whole list and to the idle ones.
            unknown = { _, hit ->
                if (filter != "all" && filter != "idle") null
                else sessionFromHit(hit).takeIf { agentFilter == null || it.agent == agentFilter }
            },
        )
    }
    val agentsPresent = sessions.map { it.agent }.distinct().sorted()
    // A computer that keeps what is deleted on it, for "Recently deleted". (What each can do comes with the
    // connection: read so that the chip appears when it has come.)
    conns.forEach { c -> androidx.compose.runtime.key(c.config.id) { c.hello.collectAsState().value } }
    val trashHost = conns.firstOrNull { it.canRestoreDeleted }
    val counts = mapOf(
        "working" to sessions.count { it.busy && !it.needsYou },
        "input" to sessions.count { it.needsYou },
    )

    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    if (searching) {
                        OutlinedTextField(query, { query = it }, placeholder = { Text("Search sessions & all message text") }, singleLine = true,
                            modifier = Modifier.fillMaxWidth().padding(end = 8.dp))
                    } else {
                        Box {
                            Row(Modifier.clip(RoundedCornerShape(8.dp)).combinedClickable(onClick = { hostMenu = true }).padding(4.dp), verticalAlignment = Alignment.CenterVertically) {
                                if (!multi || hostFilter != null) {
                                    val st by conn.rpc.state.collectAsState()
                                    StatusDot(if (st is ConnState.Connected) "idle" else "sleeping", null, size = 9)
                                    Spacer(Modifier.width(8.dp))
                                }
                                Text(if (multi && hostFilter == null) "All hosts" else conn.config.label, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                Icon(Icons.Outlined.ArrowDropDown, null)
                            }
                            DropdownMenu(hostMenu, { hostMenu = false }) {
                                if (multi) DropdownMenuItem(text = { Text("All hosts" + if (hostFilter == null) "  ✓" else "") }, onClick = { hostMenu = false; hostFilter = null })
                                allConns.forEach { c ->
                                    val st by c.rpc.state.collectAsState()
                                    DropdownMenuItem(
                                        leadingIcon = { StatusDot(if (st is ConnState.Connected) "idle" else "sleeping", null, size = 8) },
                                        text = { Text(c.config.label + if (hostFilter == c.config.id || (!multi)) "  ✓" else "") },
                                        onClick = { hostMenu = false; hostFilter = if (multi) c.config.id else null; selectActiveHost(g.prefs, scope, c.config.id) },
                                    )
                                }
                                HorizontalDivider()
                                DropdownMenuItem(text = { Text("Hosts & pairing…") }, onClick = { hostMenu = false; nav.navigate("hosts") })
                            }
                        }
                    }
                },
                actions = {
                    IconButton(onClick = { searching = !searching; if (!searching) query = "" }) {
                        Icon(if (searching) Icons.Outlined.Close else Icons.Outlined.Search, "Search")
                    }
                    Box {
                        IconButton(onClick = { groupMenu = true }) { Icon(Icons.Outlined.FilterList, "Group by") }
                        DropdownMenu(groupMenu, { groupMenu = false }) {
                            Text("Group by", style = MaterialTheme.typography.labelMedium, modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp))
                            listOf("date" to "Date", "folder" to "Folder", "status" to "Status", "host" to "Computer", "none" to "None").forEach { (k, l) ->
                                DropdownMenuItem(text = { Text(l + if (settings.groupBy == k) "  ✓" else "") }, onClick = {
                                    groupMenu = false
                                    scope.launch { g.prefs.update { it.copy(groupBy = k) } }
                                })
                            }
                        }
                    }
                    // (On a wide screen the settings are at the foot of the rail.)
                    if (!io.github.sidd065.agentcompanion.ui.LocalAppLayout.current.rail) IconButton(onClick = { nav.navigate("settings") }) { Icon(Icons.Outlined.Settings, "Settings") }
                },
            )
        },
        bottomBar = { BottomTabs(nav) },
        floatingActionButton = {
            ExtendedFloatingActionButton(onClick = { nav.openFromList(Routes.newSession(host = hostFilter)) }, icon = { Icon(Icons.Outlined.Add, "New session") }, text = { Text("New session") })
        },
    ) { pad ->
        Column(Modifier.padding(pad).fillMaxSize()) {
            conns.forEach { ConnectionBanner(it) }
            LazyRow(Modifier.testTag("session-chips"), contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                val chips = listOf("all" to "Inbox", "working" to "Working", "input" to "Needs input", "idle" to "Idle", "settled" to "Settled", "archived" to "Archived")
                items(chips) { (k, l) ->
                    val c = counts[k]
                    FilterChip(selected = filter == k, onClick = { filter = k }, label = { Text(if (c != null && c > 0) "$l · $c" else l) })
                }
                // Not a filter of this list, but where a session that was deleted is found again, next to the archived ones.
                trashHost?.let { th ->
                    item(key = "recently-deleted") {
                        AssistChip(
                            onClick = { nav.openFromList(Routes.trash(host = th.config.id)) },
                            label = { Text("Recently deleted") },
                            leadingIcon = { Icon(Icons.Outlined.AutoDelete, null, Modifier.size(AssistChipDefaults.IconSize)) },
                            modifier = Modifier.testTag("open-recently-deleted"),
                        )
                    }
                }
                if (hostedProjects.isNotEmpty()) {
                    items(hostedProjects, key = { (c, pr) -> "pr:${c.config.id}:${pr.id}" }) { (c, pr) ->
                        val projKey = "${c.config.id}:${pr.id}"
                        val projName = pr.name.ifBlank { baseName(pr.path) }
                        val chipLabel = if (multi && hostFilter == null) "${c.config.label} · $projName" else projName
                        FilterChip(
                            selected = projectFilter == projKey,
                            onClick = { projectFilter = if (projectFilter == projKey) null else projKey },
                            label = { Text(chipLabel) },
                        )
                    }
                }
                // With more than one agent on the computers, filter by agent too.
                if (agentsPresent.size > 1) items(agentsPresent) { a ->
                    FilterChip(selected = agentFilter == a, onClick = { agentFilter = if (agentFilter == a) null else a },
                        label = { Text(io.github.sidd065.agentcompanion.core.agentProduct(a)) })
                }
            }
            PullToRefreshBox(isRefreshing = refreshing, onRefresh = {
                refreshing = true
                scope.launch {
                    conns.forEach { c -> runCatching { c.refreshSessions(true) }.onFailure { snack.showSnackbar("${c.config.label}: refresh failed: ${it.message}") } }
                    refreshing = false
                }
            }, modifier = Modifier.fillMaxSize()) {
                when {
                    !loaded -> LoadingBox(text = "Loading sessions…")
                    visible.isEmpty() && filter == "all" && query.isBlank() -> EmptyState(
                        Icons.AutoMirrored.Outlined.Chat, "What are we building?",
                        if (multi && hostFilter == null) "Start an agent session in any folder on any of your computers." else "Start an agent session in any folder on ${conn.config.label}.",
                    ) { Button(onClick = { nav.openFromList(Routes.newSession(host = hostFilter)) }) { Text("Start your first session") } }
                    hasQuery && ranked.isEmpty() && remoteSearching -> LoadingBox(text = "Searching all sessions…")
                    hasQuery && ranked.isEmpty() -> EmptyState(Icons.Outlined.Search, "Nothing found", null)
                    !hasQuery && visible.isEmpty() -> EmptyState(Icons.Outlined.Search, "Nothing here", null)
                    else -> Column(Modifier.fillMaxSize()) {
                        if (remoteSearching) {
                            LinearProgressIndicator(Modifier.fillMaxWidth().height(2.dp))
                        }
                        SessionList(visible, hostedTerms, settings.groupBy, multi && hostFilter == null,
                            noteLookup = { hId, sId -> g.synced.note(hId, sId)?.text },
                            ranked = if (hasQuery) ranked else null, query = qTrim,
                            onOpen = { (c, s) -> nav.openFromList(Routes.chat(s.id, host = c.config.id)) }, onLong = { menuFor = it })
                    }
                }
            }
        }
    }

    menuFor?.let { (c, s) ->
        SessionActionsSheet(
            c, s,
            onDismiss = { menuFor = null },
            onOpenNotes = { menuFor = null; notesFor = c to s },
            onShare = { menuFor = null; shareFor = c to s.id },
            rpc = { l, b -> rpc(l, b) },
        )
    }
    shareFor?.let { (c, id) ->
        // The session as it is now: its counts change while the sheet is open.
        val cur = hosted.firstOrNull { it.first.config.id == c.config.id && it.second.id == id }?.second
        io.github.sidd065.agentcompanion.ui.chat.ShareSheet(
            c, id, cur?.displayTitle ?: "Session", skipPermissions = cur?.skipPermissions == true,
            shares = cur?.shares ?: 0, viewers = cur?.viewers ?: 0, onDismiss = { shareFor = null },
        )
    }
    notesFor?.let { (c, s) ->
        io.github.sidd065.agentcompanion.ui.chat.SessionNotesSheet(
            note = g.synced.note(c.config.id, s.id),
            sessionTitle = s.displayTitle,
            sharedBy = c.config.label.takeIf { g.synced.notesAreShared(c.config.id) },
            onSave = { txt -> g.synced.setNote(c.config.id, s.id, txt) },
            onInsertIntoComposer = { txt ->
                notesFor = null
                nav.openFromList(Routes.chat(s.id, prefill = txt, host = c.config.id))
            },
            onDismiss = { notesFor = null },
        )
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun SessionList(
    list: List<Pair<HostConnection, SessionSummary>>,
    terms: List<Pair<HostConnection, Term>>,
    groupBy: String,
    showHost: Boolean,
    noteLookup: (String, String) -> String? = { _, _ -> null },
    /** What a search found, the best first: shown in place of the usual list while something is typed. */
    ranked: List<RankedSession<HostConnection>>? = null,
    query: String = "",
    onOpen: (Pair<HostConnection, SessionSummary>) -> Unit,
    onLong: (Pair<HostConnection, SessionSummary>) -> Unit,
) {
    if (ranked != null) {
        SearchResults(ranked, terms, query, showHost, noteLookup, onOpen, onLong)
        return
    }
    val homesByHost = list.map { it.first }.distinctBy { it.config.id }.associate { c ->
        c.config.id to androidx.compose.runtime.key(c.config.id) { c.rememberHomeDir() }
    }
    // Threads with a message that was begun and not sent come first, the one written in last at the top: begun
    // on one device, they are found at once on another. (The one that is open beside the list on a wide screen
    // stays where it is while it is written in.)
    val openId = LocalOpenDetail.current.sessionId
    // (Worked out apart from the list itself: what is typed in the open thread changes nothing here, and the
    // list is then not put together again for every letter.)
    val unsent by remember(list, openId) {
        derivedStateOf {
            Drafts.version.intValue
            list.mapNotNull { p ->
                val text = if (p.second.id == openId) null else unsentText(p.first, p.second)
                if (text == null) null else Triple(p, text, maxOf(p.second.draftAt, Drafts.peek(p.first.config.id, p.second.id)?.editedAt ?: 0L))
            }.sortedByDescending { it.third }
        }
    }
    val unsentIds = unsent.map { it.first.first.config.id + it.first.second.id }.toSet()
    val shelved = list.filterNot { (c, s) -> (c.config.id + s.id) in unsentIds }
    val pinned = shelved.filter { it.second.pinned }
    val rest = shelved.filterNot { it.second.pinned }
    val groups: List<Pair<String, List<Pair<HostConnection, SessionSummary>>>> = when (groupBy) {
        "folder" -> rest.groupBy { (c, s) ->
            (if (showHost) c.config.label + " · " else "") + shortPath(s.cwd, homesByHost[c.config.id]).ifEmpty { "Unknown folder" }
        }.toList().sortedByDescending { (_, v) -> v.maxOf { it.second.updatedAt } }
        "status" -> rest.groupBy { (_, s) ->
            when {
                s.needsYou -> "Needs input"
                s.busy -> "Working"
                s.live -> "Idle"
                else -> "Not running"
            }
        }.toList().sortedBy { listOf("Needs input", "Working", "Idle", "Not running").indexOf(it.first) }
        "host" -> rest.groupBy { it.first.config.label }.toList()
        "none" -> listOf("" to rest)
        else -> rest.groupBy { dateBucket(it.second.updatedAt) }.toList()
    }
    val agyTerms = terms.filter { it.second.kind in setOf("agy", "claude", "codex") }
    // Newest first, from the top, also when the newest come from a computer that answered after the others.
    val listState = rememberLazyListState()
    KeepListAtTop(listState, list, agyTerms, groupBy)
    LazyColumn(Modifier.fillMaxSize(), state = listState, contentPadding = PaddingValues(bottom = 96.dp)) {
        if (unsent.isNotEmpty()) {
            item(key = "h:unsent") { GroupHeader("Unsent", Modifier.testTag("unsent-header")) }
            items(unsent, key = { "u:" + it.first.first.config.id + it.first.second.id }) { (p, text, _) ->
                SessionRow(p.second, p.first.rememberHomeDir(), Modifier.combinedClickable(onClick = { onOpen(p) }, onLongClick = { onLong(p) }).testTag("unsent-row-${p.second.id}"),
                    host = if (showHost) p.first.config.label else null, noteText = noteLookup(p.first.config.id, p.second.id), draftText = text)
            }
        }
        if (agyTerms.isNotEmpty()) {
            item { GroupHeader("Live in terminals") }
            items(agyTerms, key = { "t:" + it.first.config.id + it.second.id }) { (c, t) -> TermRow(c, t, if (showHost) c.config.label else null) }
        }
        if (pinned.isNotEmpty()) {
            item { GroupHeader("Pinned") }
            items(pinned, key = { "p:" + it.first.config.id + it.second.id }) { p ->
                SessionRow(p.second, p.first.rememberHomeDir(), Modifier.combinedClickable(onClick = { onOpen(p) }, onLongClick = { onLong(p) }),
                    host = if (showHost) p.first.config.label else null, noteText = noteLookup(p.first.config.id, p.second.id))
            }
        }
        groups.forEach { (g, items) ->
            if (g.isNotEmpty()) item(key = "h:$g") { GroupHeader(g) }
            items(items, key = { it.first.config.id + it.second.id }) { p ->
                SessionRow(p.second, p.first.rememberHomeDir(), Modifier.combinedClickable(onClick = { onOpen(p) }, onLongClick = { onLong(p) }).animateItem(),
                    host = if (showHost && groupBy != "host") p.first.config.label else null, noteText = noteLookup(p.first.config.id, p.second.id))
            }
        }
    }
}

/**
 * What a search found: under what the words were found in (the name, messages, the rest), the best first. No
 * pinned shelf and no groups by date or folder here: the order is the point.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun SearchResults(
    ranked: List<RankedSession<HostConnection>>,
    terms: List<Pair<HostConnection, Term>>,
    query: String,
    showHost: Boolean,
    noteLookup: (String, String) -> String?,
    onOpen: (Pair<HostConnection, SessionSummary>) -> Unit,
    onLong: (Pair<HostConnection, SessionSummary>) -> Unit,
) {
    // Agents running in terminals are not searched through; of them, the ones whose name or folder has the words.
    val words = parseClientSearchTerms(query)
    val foundTerms = terms.filter { (_, t) ->
        t.kind in setOf("agy", "claude", "codex") && foldSearchText(t.name + "\n" + t.cwd).let { hay -> words.all { hay.contains(it) } }
    }
    val sections = ranked.groupBy { it.tier }.toList()
    val listState = rememberLazyListState()
    // Other words, other results: from the top again. And the best stay on top when a computer answers late.
    LaunchedEffect(query) { listState.scrollToItem(0) }
    KeepListAtTop(listState, ranked, foundTerms)
    LazyColumn(Modifier.fillMaxSize().testTag("search-results"), state = listState, contentPadding = PaddingValues(bottom = 96.dp)) {
        if (foundTerms.isNotEmpty()) {
            item(key = "h:terminals") { GroupHeader("Live in terminals") }
            items(foundTerms, key = { "t:" + it.first.config.id + it.second.id }) { (c, t) -> TermRow(c, t, if (showHost) c.config.label else null) }
        }
        sections.forEach { (tier, rows) ->
            item(key = "tier:$tier") { GroupHeader("${tierLabel(tier)} (${rows.size})", Modifier.testTag("search-tier-$tier")) }
            items(rows, key = { it.host.config.id + it.session.id }) { r ->
                val p = r.host to r.session
                SessionRow(r.session, r.host.rememberHomeDir(),
                    Modifier.testTag("search-row-${r.session.id}").combinedClickable(onClick = { onOpen(p) }, onLongClick = { onLong(p) }).animateItem(),
                    host = if (showHost) r.host.config.label else null, noteText = noteLookup(r.host.config.id, r.session.id),
                    matchSnippet = r.snippet, matchKind = r.kind, matchAt = r.saidAt)
            }
        }
    }
}

@Composable
private fun GroupHeader(t: String, modifier: Modifier = Modifier) {
    Text(t, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary, modifier = modifier.padding(start = 20.dp, end = 16.dp, top = 14.dp, bottom = 4.dp))
}

@Composable
private fun TermRow(conn: HostConnection, t: Term, host: String?) {
    val nav = LocalNav.current
    val ex = LocalExtra.current
    val home = conn.rememberHomeDir()
    Row(
        Modifier.fillMaxWidth().combinedClickableCompat { nav.openFromList(Routes.term(t.id, host = conn.config.id)) }.padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(Icons.Outlined.Terminal, null, tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(20.dp))
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(t.name, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(
                listOfNotNull(host, shortPath(t.cwd, home), t.state?.let { termStateLabel(it) }, t.msg?.takeIf { it.isNotBlank() }).joinToString(" · "),
                style = MaterialTheme.typography.bodySmall, color = ex.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

fun termStateLabel(s: String): String = when {
    s == "working" -> "working"
    s == "done" -> "done"
    s == "idle" -> "idle"
    s.startsWith("blocked") -> "waiting for you"
    s == "failed" -> "failed"
    else -> s
}

@OptIn(ExperimentalFoundationApi::class)
private fun Modifier.combinedClickableCompat(onClick: () -> Unit): Modifier = this.combinedClickable(onClick = onClick)

/**
 * The message that was begun in a thread and not sent, or null: what is in the box on this device where
 * anything is, else what the thread's computer keeps for all the user's devices.
 */
fun unsentText(conn: HostConnection, s: SessionSummary): String? {
    val here = Drafts.peek(conn.config.id, s.id)
    val text = if (here != null && (here.value.text.isNotEmpty() || here.synced != null || !conn.hasCapability(io.github.sidd065.agentcompanion.core.CAP_DRAFTS_SYNC))) here.value.text else s.draft.orEmpty()
    return text.takeIf { it.isNotBlank() }
}

@Composable
fun SessionRow(
    s: SessionSummary, home: String?, modifier: Modifier = Modifier, host: String? = null, noteText: String? = null,
    /** The beginning of a message that was begun here or on another device and not sent. */
    draftText: String? = null,
    /** For a row that a search found: the piece that holds the words, what it is from, and when it was said. */
    matchSnippet: String? = null, matchKind: String? = null, matchAt: Long = 0,
) {
    val ex = LocalExtra.current
    // A link shows this session to someone who is not paired; with how many have it open right now.
    val shared = io.github.sidd065.agentcompanion.ui.chat.sharedMarker(s.shares, s.viewers)
    // The one that is open beside the list (on a wide screen) is marked.
    val open = LocalOpenDetail.current.sessionId == s.id
    Row(
        modifier.fillMaxWidth().then(if (open) Modifier.background(MaterialTheme.colorScheme.secondaryContainer.copy(alpha = 0.55f)) else Modifier)
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.Top,
    ) {
        Box(Modifier.padding(top = 6.dp)) { StatusDot(s.state, s.attentionMark) }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (s.forkedFrom != null) {
                    Icon(Icons.AutoMirrored.Outlined.CallSplit, "fork", Modifier.size(14.dp), tint = ex.muted)
                    Spacer(Modifier.width(4.dp))
                }
                Text(
                    s.displayTitle, style = MaterialTheme.typography.bodyLarge, fontWeight = if (s.needsYou) FontWeight.SemiBold else FontWeight.Normal,
                    maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
                )
                if (shared.isNotBlank()) {
                    Spacer(Modifier.width(6.dp))
                    Icon(Icons.Outlined.Link, shared, Modifier.size(15.dp).testTag("session-shared-${s.id}"), tint = if (s.viewers > 0) ex.running else ex.muted)
                }
                Spacer(Modifier.width(8.dp))
                Text(relTime(s.updatedAt), style = MaterialTheme.typography.labelSmall, color = ex.muted)
            }
            val status = when {
                s.attention == "question" -> "Has a question"
                s.attention == "plan" -> "Plan ready for review"
                s.attention == "permission" || s.pendingPermissions > 0 -> "Needs permission"
                // Someone with a share link wrote a message, and it waits to be sent on.
                s.proposalCount > 0 -> "Message waiting"
                // Its work was cut off (a restart, say) and nothing has started it again.
                s.interrupted && !s.busy -> "Interrupted"
                s.state == "running" -> "Working…"
                s.state == "starting" -> "Starting…"
                s.state == "error" -> "Error"
                else -> null
            }
            val sub = listOfNotNull(
                status ?: s.liveElsewhere?.let { "Open in terminal · $it" },
                // Before the details, which are the ones to be cut short when the line is too long.
                shared.takeIf { it.isNotBlank() },
                if (s.agent.isNotBlank() && s.agent != "agy") s.agentLabel else null,
                host,
                baseName(shortPath(s.cwd, home)).takeIf { it.isNotBlank() },
                s.modelName?.takeIf { it.isNotBlank() } ?: s.model,
                if (s.queued > 0) "${s.queued} queued" else null,
            ).joinToString(" · ")
            Text(
                sub, style = MaterialTheme.typography.bodySmall,
                color = if (status != null && (s.needsYou || s.proposalCount > 0)) ex.warning else if (status != null) ex.running else ex.muted,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            noteText?.takeIf { it.isNotBlank() }?.let { nt ->
                val summary = io.github.sidd065.agentcompanion.ui.chat.nextNoteSummary(nt)
                if (summary.isNotBlank()) {
                    Row(Modifier.padding(top = 2.dp), verticalAlignment = Alignment.CenterVertically) {
                        Icon(Icons.AutoMirrored.Outlined.StickyNote2, null, Modifier.size(13.dp), tint = MaterialTheme.colorScheme.secondary)
                        Spacer(Modifier.width(4.dp))
                        Text(summary, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
            if (!matchSnippet.isNullOrBlank()) {
                // Who said it and when (or what else the words were found in), then the piece itself.
                val caption = listOf(matchLabel(matchKind), relTime(matchAt)).filter { it.isNotBlank() }.joinToString(" · ")
                Surface(
                    color = MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.45f),
                    shape = RoundedCornerShape(8.dp),
                    modifier = Modifier.fillMaxWidth().padding(top = 4.dp),
                ) {
                    Row(Modifier.padding(horizontal = 8.dp, vertical = 4.dp), verticalAlignment = Alignment.Top) {
                        Icon(Icons.Outlined.Search, null, Modifier.padding(top = 2.dp).size(13.dp), tint = MaterialTheme.colorScheme.primary)
                        Spacer(Modifier.width(5.dp))
                        Text(
                            buildAnnotatedString {
                                if (caption.isNotEmpty()) withStyle(SpanStyle(color = ex.muted)) { append("$caption: ") }
                                append(matchSnippet.take(220))
                            },
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurface,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            } else if (!draftText.isNullOrBlank()) {
                // What was begun and not sent, in the place of what was last said.
                Text(
                    buildAnnotatedString {
                        withStyle(SpanStyle(color = MaterialTheme.colorScheme.error, fontWeight = FontWeight.Medium)) { append("Draft: ") }
                        append(draftText.replace(Regex("\\s+"), " ").trim().take(200))
                    },
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(top = 2.dp).testTag("session-draft-${s.id}"),
                )
            } else {
                s.lastText?.takeIf { it.isNotBlank() }?.let {
                    Text(
                        io.github.sidd065.agentcompanion.ui.chat.plainPreview(it).take(200), style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.padding(top = 2.dp),
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SessionActionsSheet(
    conn: HostConnection, s: SessionSummary, onDismiss: () -> Unit, onOpenNotes: (() -> Unit)? = null,
    /** Opens the sheet that makes and lists share links; left out where there is none to open. */
    onShare: (() -> Unit)? = null,
    rpc: (String, suspend () -> Unit) -> Unit,
) {
    val ctx = LocalContext.current
    val nav = LocalNav.current
    val snack = LocalSnack.current
    val agents by conn.agents.collectAsState()
    @Suppress("UNUSED_EXPRESSION")
    agents
    var renaming by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    AppSheet(onDismissRequest = onDismiss) {
        Column(Modifier.padding(bottom = 24.dp)) {
            Text(s.displayTitle, style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 20.dp), maxLines = 2)
            Text(s.cwd, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))
            Spacer(Modifier.height(8.dp))
            SheetItem(Icons.AutoMirrored.Outlined.Chat, "Open") { onDismiss(); nav.openFromList(Routes.chat(s.id, host = conn.config.id)) }
            if (onOpenNotes != null) {
                SheetItem(Icons.AutoMirrored.Outlined.StickyNote2, "Session notes") { onOpenNotes() }
            }
            if (onShare != null && conn.canShare && s.state != "history") {
                SheetItem(Icons.Outlined.Link, if (s.shares > 0) "Share… (it is shared)" else "Share…") { onShare() }
            }
            SheetItem(Icons.Outlined.DriveFileRenameOutline, "Rename") { renaming = true }
            SheetItem(Icons.Outlined.PushPin, if (s.pinned) "Unpin" else "Pin") {
                onDismiss(); rpc("Pin") { conn.rpc.call("session.pin", params { put("id", s.id); put("pinned", !s.pinned) }) }
            }
            if (conn.agentHasFeature(s.agent, "fork")) {
                SheetItem(Icons.AutoMirrored.Outlined.CallSplit, "Fork") {
                    onDismiss()
                    rpc("Fork") {
                        val r = conn.rpc.call("session.fork", params { put("id", s.id) }).jsonObject
                        val id = r["session"]?.jsonObject?.get("id")?.jsonPrimitive?.content
                        if (id != null) nav.openFromList(Routes.chat(id, host = conn.config.id))
                    }
                }
            }
            if (conn.agentHasFeature(s.agent, "terminal")) {
                SheetItem(Icons.Outlined.Terminal, "Open in ${s.agentLabel} terminal") {
                    onDismiss()
                    rpc("Open in terminal") {
                        val st = ctx.graph.prefs.value
                        val t = conn.rpc.call("session.openInTerminal", params {
                            put("id", s.id); put("skipPermissions", s.skipPermissions)
                            put("args", kotlinx.serialization.json.JsonArray(st.tuiResumeArgs(s.flagsAgent).map { kotlinx.serialization.json.JsonPrimitive(it) }))
                        }).decode(Term.serializer())
                        nav.openFromList(Routes.term(t.id, host = conn.config.id))
                    }
                }
            }
            if (s.live) {
                SheetItem(Icons.Outlined.StopCircle, "Stop ${s.agentLabel} process") {
                    onDismiss(); rpc("Stop") { conn.rpc.call("session.stop", params { put("id", s.id) }) }
                }
            }
            SheetItem(if (s.settled) Icons.Outlined.Unarchive else Icons.Outlined.Archive, if (s.settled) "Move to Inbox (Unsettle)" else "Settle (Mark done)") {
                onDismiss(); rpc("Settle") { conn.rpc.call("session.settle", params { put("id", s.id); put("settled", !s.settled) }) }
            }
            SheetItem(if (s.archived) Icons.Outlined.Unarchive else Icons.Outlined.Archive, if (s.archived) "Unarchive" else "Archive") {
                onDismiss(); rpc("Archive") { conn.rpc.call("session.archive", params { put("id", s.id); put("archived", !s.archived) }) }
            }
            SheetItem(Icons.Outlined.ContentCopy, "Copy session ID") { ctx.copyText(s.id, "session id"); onDismiss() }
            SheetItem(Icons.Outlined.Delete, "Delete", danger = true) { deleting = true }
        }
    }
    if (renaming) {
        TextPromptDialog("Rename session", s.title, "Title", "Rename", onDismiss = { renaming = false; onDismiss() }, onConfirm = { t ->
            rpc("Rename") { conn.rpc.call("session.rename", params { put("id", s.id); put("title", t) }) }
        })
    }
    if (deleting) {
        DeleteSessionDialog(conn, s.id, s, onDismiss = { deleting = false; onDismiss() }) {
            rpc("Delete") { deleteSession(conn, ctx.graph.synced, s.id, s.displayTitle, snack) }
        }
    }
}

@Composable
fun SheetItem(icon: ImageVector, label: String, danger: Boolean = false, onClick: () -> Unit) {
    ListItem(
        headlineContent = { Text(label, color = if (danger) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurface) },
        leadingContent = { Icon(icon, null, tint = if (danger) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant) },
        modifier = Modifier.combinedClickableCompat(onClick),
    )
}

@Suppress("unused")
private fun Modifier.bg() = this.background(androidx.compose.ui.graphics.Color.Transparent)
