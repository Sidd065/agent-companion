package io.github.sidd065.agentcompanion.ui.files

import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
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
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.Chat
import androidx.compose.material.icons.automirrored.outlined.InsertDriveFile
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.ContentCut
import androidx.compose.material.icons.outlined.CreateNewFolder
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Difference
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.DriveFileRenameOutline
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material.icons.outlined.Image
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material.icons.outlined.NoteAdd
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material.icons.outlined.Upload
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.VisibilityOff
import androidx.compose.material3.AssistChip
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.SnapshotStateList
import androidx.compose.runtime.toMutableStateList
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.FsEntry
import io.github.sidd065.agentcompanion.core.FsList
import io.github.sidd065.agentcompanion.core.Term
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.decode
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.BottomTabs
import io.github.sidd065.agentcompanion.ui.LocalOpenDetail
import io.github.sidd065.agentcompanion.ui.openFromList
import io.github.sidd065.agentcompanion.ui.LocalNav
import io.github.sidd065.agentcompanion.ui.Routes
import io.github.sidd065.agentcompanion.ui.activeConnection
import io.github.sidd065.agentcompanion.ui.components.ConfirmDialog
import io.github.sidd065.agentcompanion.ui.components.EmptyState
import io.github.sidd065.agentcompanion.ui.components.ErrorBox
import io.github.sidd065.agentcompanion.ui.components.HostSelectorBar
import io.github.sidd065.agentcompanion.ui.components.LoadingBox
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.components.TextPromptDialog
import io.github.sidd065.agentcompanion.ui.components.copyText
import io.github.sidd065.agentcompanion.ui.components.fmtBytes
import io.github.sidd065.agentcompanion.ui.components.rememberHomeDir
import io.github.sidd065.agentcompanion.ui.components.relTime
import io.github.sidd065.agentcompanion.ui.components.shortPath
import io.github.sidd065.agentcompanion.ui.selectActiveHost
import io.github.sidd065.agentcompanion.ui.sessions.ConnectionBanner
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.coroutines.launch
import androidx.compose.foundation.clickable
import androidx.compose.runtime.collectAsState
import io.github.sidd065.agentcompanion.graph
import androidx.compose.material.icons.outlined.ArrowDropDown
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.put

fun entryIcon(e: FsEntry): ImageVector = when {
    e.isDir -> Icons.Outlined.Folder
    e.type == "symlink" -> Icons.Outlined.Link
    e.mime?.startsWith("image/") == true -> Icons.Outlined.Image
    e.mime?.startsWith("text/") == true || e.name.substringAfterLast('.', "") in codeExts -> Icons.Outlined.Description
    else -> Icons.AutoMirrored.Outlined.InsertDriveFile
}

val codeExts = setOf("kt", "kts", "java", "go", "py", "js", "ts", "tsx", "jsx", "rs", "c", "h", "cpp", "hpp", "cs", "rb", "php", "swift", "sh", "bash", "zsh",
    "json", "yaml", "yml", "toml", "xml", "html", "css", "scss", "md", "txt", "gradle", "sql", "lua", "dart", "vue", "svelte", "ini", "conf", "env", "mk", "dockerfile")

class PerHostFilesState(initialPaths: Map<String, String> = emptyMap()) {
    private val paths = LinkedHashMap<String, String>(initialPaths)

    fun pathFor(hostId: String, initialPath: String = "", home: String? = null): String {
        val cur = paths[hostId]
        if (!cur.isNullOrBlank() && !(cur == "~" && !home.isNullOrBlank())) return cur
        val resolved = initialPath.ifBlank { home ?: "~" }
        paths[hostId] = resolved
        return resolved
    }

    fun setPath(hostId: String, newPath: String) {
        paths[hostId] = newPath
    }

    fun snapshot(): Map<String, String> = paths.toMap()
}

internal val PathsByHostSaver: Saver<Map<String, String>, Any> = listSaver(
    save = { map -> map.entries.map { (k, v) -> "$k\u0000$v" } },
    restore = { list ->
        buildMap {
            for (entry in list) {
                val idx = entry.indexOf('\u0000')
                if (idx > 0) put(entry.substring(0, idx), entry.substring(idx + 1))
            }
        }
    },
)

/** The items picked in the list. */
internal val SelectionSaver: Saver<SnapshotStateList<String>, Any> = listSaver(
    save = { it.toList() },
    restore = { it.toMutableStateList() },
)

/** Items picked for Copy or Move that wait for "Paste here": the operation first, then their paths. */
internal val ClipboardSaver: Saver<Pair<String, List<String>>?, Any> = Saver(
    save = { c -> c?.let { (op, paths) -> arrayListOf(op).apply { addAll(paths) } } },
    restore = { saved -> (saved as? List<*>)?.filterIsInstance<String>()?.takeIf { it.isNotEmpty() }?.let { it.first() to it.drop(1) } },
)

/** The folder [path] is in ("/a/b" → "/a", "/a" → "/"); null at the top, and for a path that isn't absolute ("~"). */
internal fun parentFolder(path: String): String? {
    val p = path.trimEnd('/')
    if (!p.startsWith("/")) return null
    return p.substringBeforeLast('/').ifEmpty { "/" }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
fun FilesScreen(initialPath: String, standalone: Boolean = false) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val nav = LocalNav.current
    val snack = LocalSnack.current
    val scope = rememberCoroutineScope()
    val conn = activeConnection() ?: return
    // As the list of two panes, what is picked opens beside it, in place of what was there. As a folder that
    // was itself opened from somewhere (standalone), what is picked opens on top of it.
    fun open(route: String) = if (standalone) nav.navigate(route) else nav.openFromList(route)
    val hostId = conn.config.id
    val home = conn.rememberHomeDir()
    val settings by g.prefs.flow.collectAsState()
    val allConns by g.connections.collectAsState()
    val agents by conn.agents.collectAsState()
    val connState by conn.rpc.state.collectAsState()
    val isConnected = connState is ConnState.Connected

    var pathsByHost by rememberSaveable(stateSaver = PathsByHostSaver) { mutableStateOf(emptyMap()) }
    var standalonePath by rememberSaveable(hostId, initialPath) { mutableStateOf(initialPath) }
    val path = if (standalone) {
        when {
            standalonePath.isNotBlank() && !(standalonePath == "~" && !home.isNullOrBlank()) -> standalonePath
            initialPath.isNotBlank() -> initialPath
            !home.isNullOrBlank() -> home
            else -> "~"
        }
    } else {
        PerHostFilesState(pathsByHost).pathFor(hostId, initialPath, home)
    }
    fun updatePath(next: String) {
        if (standalone) {
            standalonePath = next
        } else {
            val state = PerHostFilesState(pathsByHost)
            state.setPath(hostId, next)
            pathsByHost = state.snapshot()
        }
    }

    var listing by remember(hostId) { mutableStateOf<FsList?>(null) }
    var error by remember(hostId) { mutableStateOf<String?>(null) }
    var hidden by rememberSaveable { mutableStateOf(false) }
    var reload by remember(hostId) { mutableIntStateOf(0) }
    var refreshing by remember(hostId) { mutableStateOf(false) }
    // What the user was doing here (picking items, copying or moving some, searching) is still there when they come
    // back from a file they opened.
    val selected = rememberSaveable(hostId, saver = SelectionSaver) { mutableStateListOf<String>() }
    var clipboard by rememberSaveable(hostId, stateSaver = ClipboardSaver) { mutableStateOf<Pair<String, List<String>>?>(null) } // op -> paths
    var menu by remember(hostId) { mutableStateOf(false) }
    var dialog by remember(hostId) { mutableStateOf<String?>(null) } // newfile|newfolder|rename|delete|permdelete
    var pendingPerm by remember(hostId) { mutableStateOf<List<String>>(emptyList()) }
    var searching by rememberSaveable(hostId) { mutableStateOf(false) }
    var query by rememberSaveable(hostId) { mutableStateOf("") }
    // What the search found (null while it runs), or why it could not.
    var results by remember(hostId) { mutableStateOf<List<FsEntry>?>(null) }
    var searchError by remember(hostId) { mutableStateOf<String?>(null) }
    var searchAgain by remember(hostId) { mutableIntStateOf(0) }

    LaunchedEffect(hostId, home) {
        if (!standalone && !home.isNullOrBlank() && (pathsByHost[hostId].isNullOrBlank() || pathsByHost[hostId] == "~")) {
            pathsByHost = pathsByHost + (hostId to home)
        } else if (standalone && standalonePath.isBlank()) {
            standalonePath = initialPath.ifBlank { home ?: "~" }
        }
    }
    LaunchedEffect(hostId, path, hidden, reload, isConnected) {
        if (path.isBlank()) return@LaunchedEffect
        error = null
        if (listing?.path != path && !(path == "~" && listing?.path == home)) {
            listing = null
        }
        runCatching {
            val fetched = conn.rpc.call("fs.list", params { put("path", path); put("hidden", hidden) }).decode(FsList.serializer())
            listing = fetched
            if (!standalone && (pathsByHost[hostId].isNullOrBlank() || pathsByHost[hostId] == "~")) {
                pathsByHost = pathsByHost + (hostId to fetched.path)
            }
        }.onFailure { error = it.message }
        refreshing = false
    }
    val cur = listing?.path ?: path
    // A search shows what it found, that it runs, that it found nothing or that it failed; never the folder as if
    // that were what it found.
    val searchOn = searching && query.length >= 2
    LaunchedEffect(hostId, cur, query, hidden, searchAgain) {
        results = null
        searchError = null
        if (query.length < 2) return@LaunchedEffect
        kotlinx.coroutines.delay(350)
        try {
            val r = conn.rpc.call("fs.search", params { put("root", cur); put("query", query); put("max", 200); put("hidden", hidden) })
            // (Older daemons answer a search without hits with null.)
            results = if (r is kotlinx.serialization.json.JsonNull) emptyList() else r.decode(ListSerializer(FsEntry.serializer()))
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Exception) {
            searchError = e.message ?: "The search failed"
        }
    }
    // Up a folder: the one above what is listed, or above the folder that could not be listed.
    val up = listing?.parent?.takeIf { it.isNotBlank() } ?: parentFolder(cur)
    BackHandler(enabled = selected.isNotEmpty() || searching || (!standalone && up != null && cur != home)) {
        when {
            selected.isNotEmpty() -> selected.clear()
            searching -> { searching = false; query = "" }
            else -> up?.let { updatePath(it) }
        }
    }
    fun rpc(label: String, block: suspend () -> Unit) = scope.launch {
        runCatching { block() }.onFailure { snack.showSnackbar("$label: ${it.message}") }
        reload++
    }
    // Uploads go on in the app's own scope, with their progress in a banner below (UploadStatusBanner), also
    // when this screen is left and come back to.
    val upload = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        if (uris.isNotEmpty()) FileTransfer.startUploads(ctx, conn, uris, listing?.path ?: path)
    }
    // A file that arrived in the folder on screen is shown in it.
    LaunchedEffect(hostId) {
        FileTransfer.uploaded.collect { (h, dir) ->
            if (h == hostId && dir.trimEnd('/') == (listing?.path ?: path).trimEnd('/')) reload++
        }
    }

    Scaffold(
        topBar = {
            if (selected.isNotEmpty()) {
                TopAppBar(
                    title = { Text("${selected.size} selected") },
                    navigationIcon = { IconButton(onClick = { selected.clear() }) { Icon(Icons.Outlined.Close, null) } },
                    actions = {
                        IconButton(onClick = { clipboard = "copy" to selected.toList(); selected.clear() }) { Icon(Icons.Outlined.ContentCopy, "Copy") }
                        IconButton(onClick = { clipboard = "move" to selected.toList(); selected.clear() }) { Icon(Icons.Outlined.ContentCut, "Cut") }
                        if (selected.size == 1) IconButton(onClick = { dialog = "rename" }) { Icon(Icons.Outlined.DriveFileRenameOutline, "Rename") }
                        IconButton(onClick = { dialog = "delete" }) { Icon(Icons.Outlined.Delete, "Delete") }
                        Box {
                            IconButton(onClick = { menu = true }) { Icon(Icons.Outlined.MoreVert, null) }
                            DropdownMenu(menu, { menu = false }) {
                                DropdownMenuItem(text = { Text("Download to phone") }, leadingIcon = { Icon(Icons.Outlined.Download, null) }, onClick = {
                                    menu = false
                                    val entriesByPath = (listing?.entries.orEmpty() + results.orEmpty()).associateBy { it.path }
                                    val paths = selected.toList(); selected.clear()
                                    val filesOnly = paths.filter { entriesByPath[it]?.isDir != true }
                                    val skippedDirs = paths.size - filesOnly.size
                                    if (filesOnly.isEmpty()) {
                                        scope.launch { snack.showSnackbar("Folders cannot be downloaded directly — open a folder and pick files inside") }
                                    } else {
                                        if (skippedDirs > 0) {
                                            scope.launch { snack.showSnackbar("Skipped $skippedDirs folder(s); downloading ${filesOnly.size} file(s)") }
                                        }
                                        filesOnly.forEach { fp ->
                                            FileTransfer.enqueueDownload(ctx, conn, fp) { res ->
                                                scope.launch {
                                                    res.onSuccess { snack.showSnackbar("Saved to ${it.displayPath}") }
                                                        .onFailure {
                                                            if (it !is kotlinx.coroutines.CancellationException) {
                                                                snack.showSnackbar("Download failed: ${it.message}")
                                                            }
                                                        }
                                                }
                                            }
                                        }
                                    }
                                })
                                if (selected.size == 1) DropdownMenuItem(text = { Text("Share") }, leadingIcon = { Icon(Icons.Outlined.Share, null) }, onClick = {
                                    menu = false; val p = selected.first(); selected.clear()
                                    scope.launch { runCatching { FileTransfer.share(ctx, conn, p) }.onFailure { snack.showSnackbar("${it.message}") } }
                                })
                                DropdownMenuItem(text = { Text("Copy path") }, leadingIcon = { Icon(Icons.Outlined.Link, null) }, onClick = {
                                    menu = false; ctx.copyText(selected.joinToString("\n")); selected.clear()
                                })
                                DropdownMenuItem(text = { Text("Ask an agent about these") }, leadingIcon = { Icon(Icons.AutoMirrored.Outlined.Chat, null) }, onClick = {
                                    menu = false
                                    val mention = selected.joinToString(" ") { "@" + it.removePrefix("$cur/") }
                                    selected.clear()
                                    open(Routes.newSession(cur, "$mention ", host = hostId))
                                })
                            }
                        }
                    },
                )
            } else {
                TopAppBar(
                    title = {
                        if (searching) {
                            OutlinedTextField(query, { query = it }, placeholder = { Text("Search in ${shortPath(cur, home)}") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                        } else {
                            Column {
                                Text(cur.trimEnd('/').substringAfterLast('/').ifEmpty { "/" }, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                val hosts = settings.hosts
                                var hostMenu by remember(hostId) { mutableStateOf(false) }
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    if (hosts.size > 1 && !standalone) Box {
                                        Row(Modifier.clickable { hostMenu = true }, verticalAlignment = Alignment.CenterVertically) {
                                            Text("on ${conn.config.label}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
                                            Icon(Icons.Outlined.ArrowDropDown, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.primary)
                                        }
                                        DropdownMenu(hostMenu, { hostMenu = false }) {
                                            hosts.forEach { h ->
                                                DropdownMenuItem(text = { Text(h.label + if (h.id == hostId) "  ✓" else "") }, onClick = {
                                                    hostMenu = false
                                                    selectActiveHost(g.prefs, scope, h.id)
                                                })
                                            }
                                        }
                                    }
                                    listing?.gitBranch?.takeIf { it.isNotBlank() }?.let {
                                        if (hosts.size > 1 && !standalone) Spacer(Modifier.width(8.dp))
                                        Text("git: $it", style = MaterialTheme.typography.labelSmall, color = LocalExtra.current.success)
                                    }
                                }
                            }
                        }
                    },
                    navigationIcon = {
                        if (standalone) IconButton(onClick = { nav.popBackStack() }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, null) }
                    },
                    actions = {
                        IconButton(onClick = { searching = !searching; query = "" }) { Icon(if (searching) Icons.Outlined.Close else Icons.Outlined.Search, "Search") }
                        IconButton(onClick = { hidden = !hidden }) { Icon(if (hidden) Icons.Outlined.Visibility else Icons.Outlined.VisibilityOff, "Hidden files") }
                        Box {
                            IconButton(onClick = { menu = true }) { Icon(Icons.Outlined.MoreVert, null) }
                            DropdownMenu(menu, { menu = false }) {
                                DropdownMenuItem(text = { Text("Start a session here") }, leadingIcon = { Icon(Icons.AutoMirrored.Outlined.Chat, null) },
                                    onClick = { menu = false; open(Routes.newSession(cur, host = hostId)) })
                                DropdownMenuItem(text = { Text("Open terminal here") }, leadingIcon = { Icon(Icons.Outlined.Terminal, null) }, onClick = {
                                    menu = false
                                    rpc("Terminal") {
                                        val t = conn.rpc.call("term.create", params { put("kind", "shell"); put("cwd", cur) }).decode(Term.serializer())
                                        open(Routes.term(t.id, host = hostId))
                                    }
                                })
                                DropdownMenuItem(text = { Text("Run agy TUI here") }, leadingIcon = { Icon(Icons.Outlined.Terminal, null) }, onClick = {
                                    menu = false
                                    rpc("Terminal") {
                                        val fl = settings.agyFlags
                                        val t = conn.rpc.call("term.create", params {
                                            put("kind", "agy"); put("cwd", cur); put("skipPermissions", fl.skipPermissions)
                                            put("args", JsonArray(fl.tuiArgs().map { JsonPrimitive(it) }))
                                        }).decode(Term.serializer())
                                        open(Routes.term(t.id, host = hostId))
                                    }
                                })
                                if (agents.any { it.id == "claude" && it.available }) {
                                    DropdownMenuItem(text = { Text("Run Claude Code here") }, leadingIcon = { Icon(Icons.Outlined.Terminal, null) }, onClick = {
                                        menu = false
                                        rpc("Terminal") {
                                            val fl = settings.claudeFlags
                                            val t = conn.rpc.call("term.create", params {
                                                put("kind", "claude"); put("cwd", cur); put("skipPermissions", fl.skipPermissions)
                                                put("args", JsonArray(fl.tuiArgs().map { JsonPrimitive(it) }))
                                            }).decode(Term.serializer())
                                            open(Routes.term(t.id, host = hostId))
                                        }
                                    })
                                }
                                if (agents.any { it.id == "codex" && it.available }) {
                                    DropdownMenuItem(text = { Text("Run Codex here") }, leadingIcon = { Icon(Icons.Outlined.Terminal, null) }, onClick = {
                                        menu = false
                                        rpc("Terminal") {
                                            val fl = settings.codexFlags
                                            val t = conn.rpc.call("term.create", params {
                                                put("kind", "codex"); put("cwd", cur); put("skipPermissions", fl.effectiveSkipPermissions)
                                                val a = fl.tuiArgs()
                                                if (a.isNotEmpty()) put("args", JsonArray(a.map { JsonPrimitive(it) }))
                                            }).decode(Term.serializer())
                                            open(Routes.term(t.id, host = hostId))
                                        }
                                    })
                                }
                                if (listing?.gitBranch?.isNotBlank() == true) {
                                    DropdownMenuItem(text = { Text("Git changes") }, leadingIcon = { Icon(Icons.Outlined.Difference, null) }, onClick = { menu = false; open(Routes.diff(path = cur, host = hostId)) })
                                }
                                HorizontalDivider()
                                DropdownMenuItem(text = { Text("New file") }, leadingIcon = { Icon(Icons.Outlined.NoteAdd, null) }, onClick = { menu = false; dialog = "newfile" })
                                DropdownMenuItem(text = { Text("New folder") }, leadingIcon = { Icon(Icons.Outlined.CreateNewFolder, null) }, onClick = { menu = false; dialog = "newfolder" })
                                DropdownMenuItem(text = { Text("Upload from phone") }, leadingIcon = { Icon(Icons.Outlined.Upload, null) }, onClick = { menu = false; upload.launch(arrayOf("*/*")) })
                                DropdownMenuItem(text = { Text("Copy path") }, leadingIcon = { Icon(Icons.Outlined.Link, null) }, onClick = { menu = false; ctx.copyText(cur) })
                                DropdownMenuItem(text = { Text("Refresh") }, leadingIcon = { Icon(Icons.Outlined.Refresh, null) }, onClick = { menu = false; reload++ })
                            }
                        }
                    },
                )
            }
        },
        bottomBar = { if (!standalone) BottomTabs(nav) },
    ) { pad ->
        Column(Modifier.padding(pad).fillMaxSize()) {
            // Host switching is handled cleanly by the TopAppBar dropdown (no duplicate stacked bar).
            ConnectionBanner(conn)
            val activeDownloads by FileTransfer.downloads.collectAsState()
            activeDownloads.firstOrNull { it.hostId == hostId }?.let { dl ->
                DownloadStatusBanner(
                    task = dl,
                    onCancel = { FileTransfer.cancelDownload(dl.id) },
                    onOpen = {
                        if (!FileTransfer.openDownloaded(ctx, dl)) {
                            scope.launch { snack.showSnackbar("Saved to ${dl.displayPath ?: "Downloads"}") }
                        }
                    },
                    onDismiss = { FileTransfer.dismissDownload(dl.id) },
                )
            }
            val uploads by FileTransfer.uploads.collectAsState()
            uploads.filter { it.hostId == hostId }.groupBy { it.batch }.values.lastOrNull()?.let { batch ->
                UploadStatusBanner(
                    batch,
                    onCancel = { FileTransfer.cancelUploads(batch.first().batch) },
                    onDismiss = { FileTransfer.dismissUploads(batch.first().batch) },
                )
            }
            Breadcrumbs(cur, home) { updatePath(it) }
            clipboard?.let { (op, paths) ->
                Surface(color = MaterialTheme.colorScheme.secondaryContainer) {
                    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text("${paths.size} item(s) to ${if (op == "copy") "copy" else "move"}", style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
                        TextButton(onClick = {
                            val (o, ps) = clipboard!!
                            clipboard = null
                            rpc(if (o == "copy") "Copy" else "Move") {
                                ps.forEach { p ->
                                    conn.rpc.call(if (o == "copy") "fs.copy" else "fs.rename", params { put("from", p); put("to", cur) })
                                }
                            }
                        }) { Text("Paste here") }
                        TextButton(onClick = { clipboard = null }) { Text("Cancel") }
                    }
                }
            }
            error?.let { ErrorBox(it) { reload++ } }
            PullToRefreshBox(isRefreshing = refreshing, onRefresh = { refreshing = true; reload++ }, modifier = Modifier.fillMaxSize()) {
                val entries = if (searchOn) results else listing?.entries
                when {
                    searchOn && searchError != null -> ErrorBox("Couldn't search: $searchError") { searchAgain++ }
                    searchOn && results == null -> LoadingBox(text = "Searching…")
                    !searchOn && listing == null && error == null -> LoadingBox()
                    entries == null -> {}
                    entries.isEmpty() -> EmptyState(if (searchOn) Icons.Outlined.Search else Icons.Outlined.Folder, if (searchOn) "No matches" else "Empty folder", null)
                    else -> LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
                        items(entries, key = { it.path }) { e ->
                            val sel = e.path in selected
                            // The file that is open beside the list (on a wide screen) is marked.
                            val shown = !standalone && !e.isDir && LocalOpenDetail.current.path == e.path
                            EntryRow(e, sel, showPath = searchOn, home = home, modifier = (if (shown) Modifier.background(MaterialTheme.colorScheme.secondaryContainer.copy(alpha = 0.55f)) else Modifier).combinedClickable(
                                onClick = {
                                    when {
                                        selected.isNotEmpty() -> if (sel) selected.remove(e.path) else selected.add(e.path)
                                        e.isDir -> { updatePath(e.path); searching = false; query = "" }
                                        else -> open(Routes.file(e.path, host = hostId))
                                    }
                                },
                                onLongClick = { if (sel) selected.remove(e.path) else selected.add(e.path) },
                            ))
                        }
                    }
                }
            }
        }
    }

    when (dialog) {
        "newfile" -> TextPromptDialog("New file", "", "File name", "Create", onDismiss = { dialog = null }) { name ->
            rpc("Create") {
                conn.rpc.call("fs.create", params { put("path", "$cur/$name") })
                open(Routes.file("$cur/$name", edit = true, host = hostId))
            }
        }
        "newfolder" -> TextPromptDialog("New folder", "", "Folder name", "Create", onDismiss = { dialog = null }) { name ->
            rpc("Create folder") { conn.rpc.call("fs.mkdir", params { put("path", "$cur/$name") }) }
        }
        "rename" -> {
            val p = selected.firstOrNull()
            if (p == null) dialog = null else TextPromptDialog("Rename", p.substringAfterLast('/'), "New name", "Rename", onDismiss = { dialog = null }) { name ->
                selected.clear()
                rpc("Rename") { conn.rpc.call("fs.rename", params { put("from", p); put("to", p.substringBeforeLast('/') + "/" + name) }) }
            }
        }
        "delete" -> {
            val paths = selected.toList()
            ConfirmDialog("Move ${paths.size} item(s) to trash?", paths.joinToString("\n") { shortPath(it, home) }.take(600), "Move to trash", destructive = true,
                onDismiss = { dialog = null }) {
                selected.clear()
                scope.launch {
                    runCatching { conn.rpc.call("fs.delete", params { put("paths", JsonArray(paths.map { JsonPrimitive(it) })) }) }
                        .onFailure { e ->
                            if (e.message?.contains("TRASH_UNSUPPORTED") == true) {
                                pendingPerm = paths; dialog = "permdelete"
                            } else snack.showSnackbar("Delete: ${e.message}")
                        }
                    reload++
                }
            }
        }
        "permdelete" -> {
            val paths = pendingPerm
            ConfirmDialog("Delete permanently?", "The trash isn't available for this location. Delete ${paths.size} item(s) permanently?", "Delete", destructive = true,
                onDismiss = { dialog = null }) {
                rpc("Delete") { conn.rpc.call("fs.delete", params { put("paths", JsonArray(paths.map { JsonPrimitive(it) })); put("permanent", true) }) }
            }
        }
    }
}

@Composable
private fun Breadcrumbs(path: String, home: String?, onGo: (String) -> Unit) {
    val parts = path.trim('/').split('/').filter { it.isNotEmpty() }
    Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 12.dp, vertical = 2.dp), verticalAlignment = Alignment.CenterVertically) {
        if (home != null) {
            IconButton(onClick = { onGo(home) }, modifier = Modifier.size(32.dp)) { Icon(Icons.Outlined.Home, "Home", Modifier.size(18.dp)) }
        }
        AssistChip(onClick = { onGo("/") }, label = { Text("/") })
        var acc = ""
        parts.forEach { p ->
            acc += "/$p"
            val target = acc
            Text(" › ", color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text(p, style = MaterialTheme.typography.labelLarge, modifier = Modifier.clip(RoundedCornerShape(6.dp)).combinedClickableNoLong { onGo(target) }.padding(6.dp))
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
private fun Modifier.combinedClickableNoLong(onClick: () -> Unit) = this.combinedClickable(onClick = onClick)

@Composable
private fun EntryRow(e: FsEntry, selected: Boolean, showPath: Boolean, home: String?, modifier: Modifier) {
    val ex = LocalExtra.current
    Row(
        modifier.fillMaxWidth().background(if (selected) MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.45f) else MaterialTheme.colorScheme.surface)
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(entryIcon(e), null, tint = if (e.isDir) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant)
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Text(e.name, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis,
                color = if (e.hidden) ex.muted else MaterialTheme.colorScheme.onSurface)
            Text(
                if (showPath) shortPath(e.path, home) else listOfNotNull(
                    if (!e.isDir) fmtBytes(e.size) else null,
                    relTime(e.mtime),
                    e.target?.let { "→ $it" },
                ).joinToString(" · "),
                style = MaterialTheme.typography.bodySmall, color = ex.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
                fontFamily = if (showPath) FontFamily.Monospace else FontFamily.Default,
            )
        }
    }
}

@Suppress("unused")
private fun unused(c: HostConnection, a: Arrangement.Horizontal) = Unit
