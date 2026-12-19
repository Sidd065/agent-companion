package io.github.sidd065.agentcompanion.ui.files

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.rememberTransformableState
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.transformable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.WrapText
import androidx.compose.material.icons.automirrored.outlined.Chat
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Code
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.DriveFileRenameOutline
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.Preview
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Save
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Surface
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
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
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import coil3.compose.AsyncImage
import io.github.sidd065.agentcompanion.core.FsEntry
import io.github.sidd065.agentcompanion.core.ReadResult
import io.github.sidd065.agentcompanion.graph
import io.github.sidd065.agentcompanion.net.decode
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.LocalNav
import io.github.sidd065.agentcompanion.ui.Routes
import io.github.sidd065.agentcompanion.ui.activeConnection
import io.github.sidd065.agentcompanion.ui.components.ConfirmDialog
import io.github.sidd065.agentcompanion.ui.components.ErrorBox
import io.github.sidd065.agentcompanion.ui.components.LoadingBox
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.components.MarkdownInFolder
import io.github.sidd065.agentcompanion.ui.components.MarkdownText
import io.github.sidd065.agentcompanion.ui.components.TextPromptDialog
import io.github.sidd065.agentcompanion.ui.components.copyText
import io.github.sidd065.agentcompanion.ui.components.fmtBytes
import io.github.sidd065.agentcompanion.ui.components.rememberHomeDir
import io.github.sidd065.agentcompanion.ui.components.relTime
import io.github.sidd065.agentcompanion.ui.components.shortPath
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import io.github.sidd065.agentcompanion.ui.theme.codeStyle
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.put

private val langByExt = mapOf(
    "kt" to "kotlin", "kts" to "kotlin", "java" to "java", "go" to "go", "py" to "python", "js" to "javascript", "jsx" to "javascript",
    "ts" to "typescript", "tsx" to "typescript", "rs" to "rust", "c" to "c", "h" to "c", "cpp" to "cpp", "hpp" to "cpp", "cs" to "csharp",
    "rb" to "ruby", "php" to "php", "swift" to "swift", "sh" to "shell", "bash" to "shell", "zsh" to "shell", "json" to "json",
    "yaml" to "yaml", "yml" to "yaml", "toml" to "toml", "xml" to "xml", "html" to "html", "css" to "css", "sql" to "sql", "dart" to "dart",
)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun FileScreen(path: String, startEditing: Boolean, initialLine: Int = io.github.sidd065.agentcompanion.ui.PendingFileJump.consume(path)) {
    val ctx = LocalContext.current
    val nav = LocalNav.current
    val snack = LocalSnack.current
    val scope = rememberCoroutineScope()
    val conn = activeConnection() ?: return
    val hostId = conn.config.id
    val home = conn.rememberHomeDir()
    val settings by ctx.graph.prefs.flow.collectAsState()
    var stat by remember(hostId, path) { mutableStateOf<FsEntry?>(null) }
    var content by remember(hostId, path) { mutableStateOf<ReadResult?>(null) }
    var loading by remember(hostId, path) { mutableStateOf(true) }
    var error by remember(hostId, path) { mutableStateOf<String?>(null) }
    val allDownloads by FileTransfer.downloads.collectAsState()
    val activeDownload = allDownloads.firstOrNull { it.hostId == hostId && it.remotePath == path }
    var editing by remember(hostId, path) { mutableStateOf(startEditing) }
    var draft by remember(hostId, path) { mutableStateOf("") }
    var targetLine by remember(hostId, path) { mutableIntStateOf(initialLine) }
    var preview by remember(hostId, path) { mutableStateOf(initialLine <= 0) }
    var saving by remember(hostId, path) { mutableStateOf(false) }
    var conflict by remember(hostId, path) { mutableStateOf(false) }
    var menu by remember(hostId, path) { mutableStateOf(false) }
    var renaming by remember(hostId, path) { mutableStateOf(false) }
    var deleting by remember(hostId, path) { mutableStateOf(false) }
    var permDeleting by remember(hostId, path) { mutableStateOf(false) }
    var discard by remember(hostId, path) { mutableStateOf(false) }
    var reload by remember(hostId, path) { mutableIntStateOf(0) }
    val name = path.substringAfterLast('/')
    val ext = name.substringAfterLast('.', "").lowercase()
    val isImage = stat?.mime?.startsWith("image/") == true && ext != "svg"
    val isVideo = io.github.sidd065.agentcompanion.ui.components.isVideoPath(name) || stat?.mime?.startsWith("video/") == true
    val isMarkdown = ext == "md" || ext == "markdown"

    LaunchedEffect(hostId, path, reload) {
        error = null
        loading = true
        content = null
        runCatching {
            val st = conn.rpc.call("fs.stat", params { put("path", path) }).decode(FsEntry.serializer())
            stat = st
            if (!(st.mime?.startsWith("image/") == true && ext != "svg") && st.size <= 8L * 1024 * 1024) {
                val r = conn.rpc.call("fs.read", params { put("path", path); put("max", 2L * 1024 * 1024) }, timeoutMs = 120_000).decode(ReadResult.serializer())
                content = r
                val loadedText = r.editableTextOrNull()
                if (loadedText != null && (editing || draft.isEmpty())) draft = loadedText
            }
        }.onFailure { error = it.message }
        loading = false
    }

    fun startDownload() {
        FileTransfer.enqueueDownload(ctx, conn, path) { res ->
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
    val baseText = content?.editableTextOrNull()
    val dirty = editing && baseText != null && draft != baseText
    BackHandler(enabled = dirty) { discard = true }

    fun save(force: Boolean) {
        saving = true
        scope.launch {
            runCatching {
                val e = conn.rpc.call("fs.write", params {
                    put("path", path); put("text", draft)
                    if (!force) content?.mtime?.let { put("expectMtime", it) }
                }).decode(FsEntry.serializer())
                content = content?.copy(text = draft, mtime = e.mtime, size = e.size)
                stat = e
                snack.showSnackbar("Saved")
            }.onFailure {
                if (it.message?.contains("changed on disk") == true) conflict = true else snack.showSnackbar("Save failed: ${it.message}")
            }
            saving = false
        }
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    Column {
                        Text(name + if (dirty) " •" else "", maxLines = 1, overflow = TextOverflow.Ellipsis)
                        stat?.let { Text("${fmtBytes(it.size)} · ${relTime(it.mtime)}", style = MaterialTheme.typography.labelSmall, color = LocalExtra.current.muted) }
                    }
                },
                navigationIcon = { IconButton(onClick = { if (dirty) discard = true else nav.popBackStack() }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, null) } },
                actions = {
                    if (baseText != null && content?.truncated == false) {
                        if (editing) {
                            IconButton(onClick = { save(false) }, enabled = dirty && !saving) { Icon(Icons.Outlined.Save, "Save") }
                        } else {
                            if (isMarkdown) IconButton(onClick = { preview = !preview }) { Icon(if (preview) Icons.Outlined.Code else Icons.Outlined.Preview, "Toggle preview") }
                            if (!isMarkdown || !preview) IconButton(onClick = { scope.launch { ctx.graph.prefs.update { it.copy(codeWrap = !it.codeWrap) } } }) {
                                Icon(Icons.AutoMirrored.Outlined.WrapText, if (settings.codeWrap) "Don't wrap lines" else "Wrap lines",
                                    tint = if (settings.codeWrap) MaterialTheme.colorScheme.primary else androidx.compose.ui.graphics.Color.Unspecified)
                            }
                            IconButton(onClick = { draft = baseText; editing = true }) { Icon(Icons.Outlined.Edit, "Edit") }
                        }
                    }
                    if (stat != null && !editing) {
                        IconButton(
                            onClick = { startDownload() },
                            enabled = activeDownload?.status != DownloadStatus.Running,
                        ) {
                            if (activeDownload?.status == DownloadStatus.Running) {
                                CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                            } else {
                                Icon(Icons.Outlined.Download, "Download to phone")
                            }
                        }
                    }
                    Box {
                        IconButton(onClick = { menu = true }) { Icon(Icons.Outlined.MoreVert, null) }
                        DropdownMenu(menu, { menu = false }) {
                            DropdownMenuItem(text = { Text("Download to phone") }, leadingIcon = { Icon(Icons.Outlined.Download, null) }, onClick = {
                                menu = false
                                startDownload()
                            })
                            DropdownMenuItem(text = { Text("Share") }, leadingIcon = { Icon(Icons.Outlined.Share, null) }, onClick = {
                                menu = false; scope.launch { runCatching { FileTransfer.share(ctx, conn, path) }.onFailure { snack.showSnackbar("${it.message}") } }
                            })
                            DropdownMenuItem(text = { Text("Open with…") }, leadingIcon = { Icon(Icons.AutoMirrored.Outlined.OpenInNew, null) }, onClick = {
                                menu = false; scope.launch { runCatching { FileTransfer.openWith(ctx, conn, path) }.onFailure { snack.showSnackbar("${it.message}") } }
                            })
                            DropdownMenuItem(text = { Text("Ask an agent about this file") }, leadingIcon = { Icon(Icons.AutoMirrored.Outlined.Chat, null) }, onClick = {
                                menu = false; nav.navigate(Routes.newSession(path.substringBeforeLast('/'), "@$name ", host = hostId))
                            })
                            DropdownMenuItem(text = { Text("Open folder") }, leadingIcon = { Icon(Icons.Outlined.FolderOpen, null) }, onClick = {
                                menu = false; nav.navigate(Routes.files(path.substringBeforeLast('/'), host = hostId))
                            })
                            DropdownMenuItem(text = { Text("Copy path") }, leadingIcon = { Icon(Icons.Outlined.Link, null) }, onClick = { menu = false; ctx.copyText(path) })
                            DropdownMenuItem(text = { Text("Rename") }, leadingIcon = { Icon(Icons.Outlined.DriveFileRenameOutline, null) }, onClick = { menu = false; renaming = true })
                            DropdownMenuItem(text = { Text("Reload") }, leadingIcon = { Icon(Icons.Outlined.Refresh, null) }, onClick = { menu = false; editing = false; draft = ""; reload++ })
                            DropdownMenuItem(text = { Text("Delete") }, leadingIcon = { Icon(Icons.Outlined.Delete, null) }, onClick = { menu = false; deleting = true })
                        }
                    }
                },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).fillMaxSize().imePadding()) {
            activeDownload?.let { dl ->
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
            Box(Modifier.weight(1f).fillMaxWidth()) {
            when {
                error != null -> ErrorBox(error!!) { reload++ }
                stat == null || loading -> LoadingBox()
                isImage -> ZoomableImage(io.github.sidd065.agentcompanion.net.RemoteImage(conn.config.id, path = path, mtime = stat!!.mtime))
                isVideo -> Box(Modifier.fillMaxSize().padding(16.dp), contentAlignment = Alignment.Center) {
                    io.github.sidd065.agentcompanion.ui.components.RemoteVideoPlayerCard(hostId = conn.config.id, remotePath = path, caption = name)
                }
                content == null || content!!.binary -> BinaryInfo(
                    e = stat!!,
                    download = activeDownload,
                    onDownload = { startDownload() },
                    onOpenDownloaded = {
                        activeDownload?.let { dl ->
                            if (!FileTransfer.openDownloaded(ctx, dl)) {
                                scope.launch { snack.showSnackbar("Saved to ${dl.displayPath ?: "Downloads"}") }
                            }
                        }
                    },
                    onOpen = { scope.launch { runCatching { FileTransfer.openWith(ctx, conn, path) }.onFailure { snack.showSnackbar("${it.message}") } } },
                )
                editing -> Editor(draft, onChange = { draft = it })
                isMarkdown && preview -> Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp)) {
                    // Its relative links and pictures are the files next to it.
                    MarkdownInFolder(parentFolder(path).orEmpty()) { MarkdownText(content!!.text.orEmpty()) }
                    Spacer(Modifier.height(40.dp))
                }
                else -> CodeView(content!!.text.orEmpty(), langByExt[ext], settings.codeWrap, truncated = content!!.truncated, highlightLine = targetLine)
            }
            }
        }
    }

    if (conflict) {
        AlertDialog(
            onDismissRequest = { conflict = false },
            title = { Text("File changed on disk") },
            text = { Text("Someone (probably the agent) changed $name after you opened it.") },
            confirmButton = { TextButton(onClick = { conflict = false; save(true) }) { Text("Overwrite") } },
            dismissButton = { TextButton(onClick = { conflict = false; editing = false; draft = ""; reload++ }) { Text("Discard mine & reload") } },
        )
    }
    if (discard) {
        ConfirmDialog("Discard changes?", "Your edits to $name haven't been saved.", "Discard", destructive = true, onDismiss = { discard = false }) {
            editing = false; nav.popBackStack()
        }
    }
    if (renaming) {
        TextPromptDialog("Rename", name, "New name", "Rename", onDismiss = { renaming = false }) { n ->
            scope.launch {
                runCatching { conn.rpc.call("fs.rename", params { put("from", path); put("to", path.substringBeforeLast('/') + "/" + n) }) }
                    .onSuccess { nav.popBackStack(); nav.navigate(Routes.file(path.substringBeforeLast('/') + "/" + n, host = hostId)) }
                    .onFailure { snack.showSnackbar("Rename failed: ${it.message}") }
            }
        }
    }
    if (deleting) {
        ConfirmDialog("Move $name to trash?", shortPath(path, home), "Move to trash", destructive = true,
            onDismiss = { deleting = false }) {
            deleting = false
            scope.launch {
                val arr = JsonArray(listOf(JsonPrimitive(path)))
                runCatching { conn.rpc.call("fs.delete", params { put("paths", arr) }) }
                    .onSuccess { nav.popBackStack() }
                    .onFailure { e ->
                        if (e.message?.contains("TRASH_UNSUPPORTED") == true) {
                            permDeleting = true
                        } else {
                            snack.showSnackbar("Delete failed: ${e.message}")
                        }
                    }
            }
        }
    }
    if (permDeleting) {
        ConfirmDialog("Delete permanently?", "The trash isn't available for this location on ${conn.config.label}. Delete $name permanently?", "Delete", destructive = true,
            onDismiss = { permDeleting = false }) {
            permDeleting = false
            scope.launch {
                val arr = JsonArray(listOf(JsonPrimitive(path)))
                runCatching { conn.rpc.call("fs.delete", params { put("paths", arr); put("permanent", true) }) }
                    .onSuccess { nav.popBackStack() }
                    .onFailure { e -> snack.showSnackbar("Delete failed: ${e.message}") }
            }
        }
    }
}

@Composable
private fun Editor(text: String, onChange: (String) -> Unit) {
    val ex = LocalExtra.current
    val hs = rememberScrollState()
    val vs = rememberScrollState()
    Box(Modifier.fillMaxSize().background(ex.codeBg)) {
        BasicTextField(
            value = text,
            onValueChange = onChange,
            textStyle = codeStyle.copy(color = MaterialTheme.colorScheme.onSurface),
            cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
            modifier = Modifier.fillMaxSize().verticalScroll(vs).horizontalScroll(hs).padding(12.dp),
        )
    }
}

/**
 * [text] as a Markdown code block. Its fence is longer than any run of backticks in the text, so a line of the file
 * that is itself a fence (a Markdown file, a string in a script) does not end the block early.
 */
internal fun fencedCode(text: String, lang: String?): String {
    val longest = Regex("`+").findAll(text).maxOfOrNull { it.value.length } ?: 0
    val fence = "`".repeat(maxOf(3, longest + 1))
    return "$fence${lang.orEmpty()}\n$text\n$fence"
}

@Composable
private fun CodeView(text: String, lang: String?, wrap: Boolean, truncated: Boolean, highlightLine: Int = 0) {
    val ex = LocalExtra.current
    if (highlightLine <= 0 && text.length <= 60_000 && lang != null) {
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(8.dp)) {
            if (truncated) Text("Showing the first 2 MB.", style = MaterialTheme.typography.labelSmall, color = ex.warning)
            MarkdownText(remember(text, lang) { fencedCode(text, lang) })
            Spacer(Modifier.height(40.dp))
        }
        return
    }
    val lines = remember(text) { text.split('\n') }
    val listState = androidx.compose.foundation.lazy.rememberLazyListState()
    LaunchedEffect(highlightLine, lines.size) {
        if (highlightLine > 0 && lines.isNotEmpty()) {
            val targetIdx = (highlightLine - 1).coerceIn(0, lines.size - 1)
            listState.scrollToItem((targetIdx - 3).coerceAtLeast(0))
        }
    }
    val hs = rememberScrollState()
    SelectionContainer {
        LazyColumn(
            state = listState,
            modifier = Modifier.fillMaxSize().background(ex.codeBg).let { if (wrap) it else it.horizontalScroll(hs) }.padding(vertical = 8.dp),
        ) {
            if (truncated) item { Text("Showing the first 2 MB.", style = MaterialTheme.typography.labelSmall, color = ex.warning, modifier = Modifier.padding(8.dp)) }
            itemsIndexed(lines) { i, l ->
                val isTarget = highlightLine > 0 && (i + 1) == highlightLine
                Row(
                    Modifier
                        .fillMaxWidth()
                        .background(if (isTarget) ex.warning.copy(alpha = 0.22f) else androidx.compose.ui.graphics.Color.Transparent),
                ) {
                    Text(
                        (i + 1).toString().padStart(5),
                        style = codeStyle,
                        color = if (isTarget) ex.warning else ex.muted,
                        modifier = Modifier.width(48.dp),
                    )
                    val code = l.replace("\t", "    ")
                    Text(code, softWrap = wrap, modifier = Modifier.padding(end = 16.dp),
                        style = if (wrap) codeStyle.copy(textIndent = androidx.compose.ui.text.style.TextIndent(restLine = ((code.length - code.trimStart().length + 2) * 0.6).em)) else codeStyle)
                }
            }
        }
    }
}

/** The longest side a picture is decoded at when zoomed in: about what a phone draws in one piece. */
private const val FULL_RES_MAX = 4096

/**
 * A picture that can be zoomed into (two fingers, or a double tap) and moved about. It is shown at the size of
 * the screen at first; once zoomed in, a copy at the size it really has (up to [FULL_RES_MAX] on its longest
 * side) is put over it, so that zooming in shows the picture's detail, not the screen-sized copy made larger.
 * The bytes come once: the second decode reuses them (RemoteImageFetcher). Its semantics say the size of the
 * copy on show, for tests.
 */
@Composable
internal fun ZoomableImage(model: Any) {
    val ctx = LocalContext.current
    var scale by remember(model) { mutableFloatStateOf(1f) }
    var offset by remember(model) { mutableStateOf(Offset.Zero) }
    var box by remember { mutableStateOf(androidx.compose.ui.unit.IntSize.Zero) }
    var sharp by remember(model) { mutableStateOf(false) }
    var shown by remember(model) { mutableStateOf("") }
    // (Moved only as far as the picture reaches: it is scaled about the middle of the box.)
    fun keepIn(o: Offset, s: Float): Offset {
        val mx = (s - 1f) * box.width / 2f
        val my = (s - 1f) * box.height / 2f
        return Offset(o.x.coerceIn(-mx, mx), o.y.coerceIn(-my, my))
    }
    val state = rememberTransformableState { zoom, pan, _ ->
        scale = (scale * zoom).coerceIn(1f, 8f)
        offset = if (scale == 1f) Offset.Zero else keepIn(offset + pan, scale)
        if (scale > 1.2f) sharp = true
    }
    val layer = Modifier.fillMaxSize().graphicsLayer(scaleX = scale, scaleY = scale, translationX = offset.x, translationY = offset.y)
    val sizeOf = { st: coil3.compose.AsyncImagePainter.State.Success -> "${st.result.image.width}x${st.result.image.height}" }
    Box(
        Modifier.fillMaxSize()
            .onSizeChanged { box = it }
            .pointerInput(model) {
                detectTapGestures(onDoubleTap = { p ->
                    if (scale > 1f) {
                        scale = 1f
                        offset = Offset.Zero
                    } else {
                        // Zoomed in where the finger is.
                        val s = 2.5f
                        val c = Offset(box.width / 2f, box.height / 2f)
                        scale = s
                        offset = keepIn((p - c) * (1f - s), s)
                        sharp = true
                    }
                })
            }
            .transformable(state)
            .semantics { stateDescription = shown }
            .testTag("zoomable-image"),
        contentAlignment = Alignment.Center,
    ) {
        AsyncImage(
            model = model, contentDescription = null, contentScale = androidx.compose.ui.layout.ContentScale.Fit, modifier = layer,
            onSuccess = { if (!sharp || shown.isEmpty()) shown = sizeOf(it) },
        )
        if (sharp) {
            val full = remember(model) {
                coil3.request.ImageRequest.Builder(ctx).data(model)
                    .size(FULL_RES_MAX, FULL_RES_MAX)
                    .precision(coil3.size.Precision.INEXACT)
                    .build()
            }
            AsyncImage(
                model = full, contentDescription = null, contentScale = androidx.compose.ui.layout.ContentScale.Fit,
                modifier = layer.testTag("zoomable-image-full"),
                onSuccess = { shown = sizeOf(it) },
            )
        }
    }
}

@Composable
internal fun DownloadStatusBanner(
    task: DownloadTask,
    onCancel: () -> Unit,
    onOpen: () -> Unit,
    onDismiss: () -> Unit,
) {
    val ex = LocalExtra.current
    val bg = when (task.status) {
        DownloadStatus.Failed -> ex.danger.copy(alpha = 0.14f)
        DownloadStatus.Done -> ex.success.copy(alpha = 0.14f)
        else -> MaterialTheme.colorScheme.secondaryContainer
    }
    Surface(color = bg, modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    val title = when (task.status) {
                        DownloadStatus.Running -> {
                            val pct = task.fraction?.let { "${(it * 100).toInt()}%" }
                            listOfNotNull("Downloading ${task.fileName}", pct).joinToString(" · ")
                        }
                        DownloadStatus.Done -> "Saved ${task.fileName}"
                        DownloadStatus.Failed -> "Download failed: ${task.fileName}"
                        DownloadStatus.Cancelled -> "Cancelled ${task.fileName}"
                    }
                    Text(title, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    val sub = when (task.status) {
                        DownloadStatus.Running -> if (task.totalBytes > 0L) "${fmtBytes(task.doneBytes)} / ${fmtBytes(task.totalBytes)}" else "Starting…"
                        DownloadStatus.Done -> task.displayPath ?: "Downloads/AgentCompanion"
                        DownloadStatus.Failed -> task.error ?: "Unknown error"
                        DownloadStatus.Cancelled -> "Removed partial file"
                    }
                    Text(sub, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
                when (task.status) {
                    DownloadStatus.Running -> TextButton(onClick = onCancel) { Text("Cancel") }
                    DownloadStatus.Done -> {
                        if (task.uri != null) TextButton(onClick = onOpen) { Text("Open") }
                        IconButton(onClick = onDismiss) { Icon(Icons.Outlined.Close, "Dismiss", Modifier.size(18.dp)) }
                    }
                    DownloadStatus.Failed, DownloadStatus.Cancelled -> {
                        IconButton(onClick = onDismiss) { Icon(Icons.Outlined.Close, "Dismiss", Modifier.size(18.dp)) }
                    }
                }
            }
            if (task.status == DownloadStatus.Running) {
                Spacer(Modifier.height(4.dp))
                val frac = task.fraction
                if (frac != null) {
                    LinearProgressIndicator(progress = { frac }, modifier = Modifier.fillMaxWidth())
                } else {
                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                }
            }
        }
    }
}

@Composable
private fun BinaryInfo(
    e: FsEntry,
    download: DownloadTask?,
    onDownload: () -> Unit,
    onOpenDownloaded: () -> Unit,
    onOpen: () -> Unit,
) {
    val running = download?.status == DownloadStatus.Running
    val done = download?.status == DownloadStatus.Done
    Column(Modifier.fillMaxSize().padding(32.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
        Icon(entryIcon(e), null, Modifier.padding(8.dp))
        Text(e.name, style = MaterialTheme.typography.titleMedium)
        Text("${fmtBytes(e.size)} · ${e.mime ?: "binary"} · ${e.mode}", style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
        Spacer(Modifier.height(20.dp))
        if (running && download != null) {
            val frac = download.fraction
            if (frac != null) {
                LinearProgressIndicator(progress = { frac }, modifier = Modifier.fillMaxWidth(0.75f))
                Spacer(Modifier.height(8.dp))
                Text("${fmtBytes(download.doneBytes)} / ${fmtBytes(download.totalBytes)} (${(frac * 100).toInt()}%)", style = MaterialTheme.typography.bodySmall)
            } else {
                CircularProgressIndicator(Modifier.size(28.dp), strokeWidth = 2.5.dp)
                Spacer(Modifier.height(8.dp))
                Text("Downloading…", style = MaterialTheme.typography.bodySmall)
            }
            Spacer(Modifier.height(14.dp))
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Button(onClick = onDownload, enabled = !running) {
                Text(if (running) "Downloading…" else if (done) "Download again" else "Download")
            }
            if (done && download != null && download.uri != null) {
                OutlinedButton(onClick = onOpenDownloaded) { Text("Open saved") }
            } else {
                OutlinedButton(onClick = onOpen) { Text("Open with…") }
            }
        }
    }
}

fun ReadResult.editableTextOrNull(): String? = if (binary) null else (text ?: "")
