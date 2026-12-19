package io.github.sidd065.agentcompanion.ui.chat

import io.github.sidd065.agentcompanion.ui.components.AppSheet
import android.content.Intent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.CallSplit
import androidx.compose.material.icons.automirrored.outlined.Undo
import androidx.compose.material.icons.outlined.Archive
import androidx.compose.material.icons.outlined.Compress
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.Difference
import androidx.compose.material.icons.outlined.DriveFileRenameOutline
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.Inventory2
import androidx.compose.material.icons.outlined.KeyboardArrowDown
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material.icons.outlined.StopCircle
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.SwapHoriz
import androidx.compose.material.icons.outlined.Schedule
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material.icons.automirrored.outlined.StickyNote2
import androidx.compose.material.icons.outlined.QuestionAnswer
import androidx.compose.material.icons.outlined.DataUsage
import androidx.compose.material.icons.outlined.Extension
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SmallFloatingActionButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.AppSettings
import io.github.sidd065.agentcompanion.core.Artifact
import io.github.sidd065.agentcompanion.core.CompleteHit
import io.github.sidd065.agentcompanion.core.Item
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.core.Term
import io.github.sidd065.agentcompanion.graph
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.decode
import io.github.sidd065.agentcompanion.net.params
import io.github.sidd065.agentcompanion.ui.LocalNav
import io.github.sidd065.agentcompanion.ui.Routes
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.material.icons.outlined.SelectAll
import io.github.sidd065.agentcompanion.ui.TextHolder
import io.github.sidd065.agentcompanion.ui.activeConnection
import io.github.sidd065.agentcompanion.ui.components.ConfirmDialog
import io.github.sidd065.agentcompanion.ui.components.LoadingBox
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.components.ModelPickerSheet
import io.github.sidd065.agentcompanion.ui.components.StatusDot
import io.github.sidd065.agentcompanion.ui.components.TextPromptDialog
import io.github.sidd065.agentcompanion.ui.components.baseName
import io.github.sidd065.agentcompanion.ui.components.copyText
import io.github.sidd065.agentcompanion.ui.components.fmtBytes
import io.github.sidd065.agentcompanion.ui.components.fmtTokens
import io.github.sidd065.agentcompanion.ui.components.relTime
import io.github.sidd065.agentcompanion.ui.components.rememberHomeDir
import io.github.sidd065.agentcompanion.ui.components.shortPath
import io.github.sidd065.agentcompanion.ui.sessions.ConnectionBanner
import io.github.sidd065.agentcompanion.ui.sessions.DeleteSessionDialog
import io.github.sidd065.agentcompanion.ui.sessions.deleteSession
import io.github.sidd065.agentcompanion.ui.sessions.DirectoryPicker
import io.github.sidd065.agentcompanion.ui.sessions.homeDir
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import java.io.File
import java.util.Locale

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ChatScreen(sessionId: String, prefill: String) {
    val ctx = LocalContext.current
    val g = ctx.graph
    val nav = LocalNav.current
    val snack = LocalSnack.current
    val scope = rememberCoroutineScope()
    val conn = activeConnection() ?: return
    val settings by g.prefs.flow.collectAsState()
    val store = remember(conn, sessionId) { conn.store(sessionId) }
    val summary by store.summary.collectAsState()
    val extras by store.extras.collectAsState()
    val loaded by store.loaded.collectAsState()
    val items = store.items
    val older by store.older.collectAsState()
    val loadingEarlier by store.loadingEarlier.collectAsState()
    var earlierFailed by remember(store) { mutableStateOf<String?>(null) }
    // The draft lives outside the screen, so it survives opening a diff, a file or side questions.
    val composer = remember(conn, sessionId) { Drafts.of(conn.config.id, sessionId) }
    // Leaving the thread: what was being written goes to its computer now, for the user's other devices.
    DisposableEffect(conn, sessionId) { onDispose { g.synced.flush(conn.config.id, sessionId) } }
    var prefillUsed by rememberSaveable(conn.config.id, sessionId) { mutableStateOf(false) }
    LaunchedEffect(conn.config.id, sessionId) {
        // What was brought along (a note from the thread list, a forked message) goes after what is already
        // written, as inserting a note here does: the thread's unsent message is not replaced.
        if (prefill.isNotEmpty() && !prefillUsed) composer.appendText(prefill)
        prefillUsed = true
    }
    val focus = remember { FocusRequester() }
    val listState = rememberLazyListState()
    val home = conn.rememberHomeDir()

    var sheet by remember { mutableStateOf<String?>(null) } // model|effort|mode|usage|artifacts|help|rewind
    var menu by remember { mutableStateOf(false) }
    var renaming by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    var compacting by remember { mutableStateOf(false) }
    var editingAutoResumePrompt by remember { mutableStateOf(false) }
    var userAction by remember { mutableStateOf<Item?>(null) }
    var agentAction by remember { mutableStateOf<Item?>(null) }
    var rewindTarget by remember { mutableStateOf<Item?>(null) }
    var hostPick by remember { mutableStateOf(false) }

    DisposableEffect(store, conn.config.id) {
        io.github.sidd065.agentcompanion.ui.CurrentSession.id = sessionId
        store.attach()
        val hide = g.showSession(sessionId, hostId = conn.config.id)
        g.notifier.cancelFor(conn.config.id, sessionId)
        onDispose {
            if (io.github.sidd065.agentcompanion.ui.CurrentSession.id == sessionId) {
                io.github.sidd065.agentcompanion.ui.CurrentSession.id = null
            }
            store.detach()
            hide()
        }
    }

    fun rpc(label: String, block: suspend () -> Unit) = scope.launch {
        runCatching { block() }.onFailure { snack.showSnackbar("$label: ${it.message}") }
    }

    val s = summary
    val label = s?.agentLabel ?: "agy"
    val terms by conn.terms.collectAsState()
    val isClaude = s?.isClaude == true
    val isCodex = s?.isCodex == true
    val providerModels by conn.providerModels.collectAsState()
    val codexCatalog = providerModels["codex"]
    LaunchedEffect(conn.config.id, isCodex) {
        if (isCodex) runCatching { conn.fetchProviderModels("codex", refresh = false) }
    }
    // Live state: background shells, subagents, artifacts, agent messages.
    var live by remember { mutableStateOf<io.github.sidd065.agentcompanion.core.LiveState?>(null) }
    var activityTab by remember { mutableStateOf<String?>(null) }
    var focusTask by remember { mutableStateOf<String?>(null) }
    // Asked when the thread is opened, when a turn starts or ends, and when the connection comes back: after a
    // restart of the daemon nothing of this is running any more, and with no turn in between the chips kept
    // saying "1 command running" under the notice that it had been cut off.
    val hostConnected = conn.rpc.state.collectAsState().value is ConnState.Connected
    LaunchedEffect(conn, sessionId, s?.turns, s?.state == "running", hostConnected, s?.interrupted) {
        if (!hostConnected) return@LaunchedEffect
        runCatching { conn.rpc.call("session.live", params { put("id", sessionId) }).decode(io.github.sidd065.agentcompanion.core.LiveState.serializer()) }
            .onSuccess { live = it }
    }
    LaunchedEffect(conn, sessionId) {
        conn.rpc.events.collect { ev ->
            if (ev.name != "session.live") return@collect
            val o = ev.data.jsonObject
            if (o["id"]?.jsonPrimitive?.content == sessionId) {
                runCatching { io.github.sidd065.agentcompanion.core.AppJson.decodeFromJsonElement(io.github.sidd065.agentcompanion.core.LiveState.serializer(), o["live"]!!) }
                    .onSuccess { live = it }
            }
        }
    }
    val busy = s?.state == "running" || s?.state == "starting" || s?.state == "waiting"
    val agents by conn.agents.collectAsState()
    // Side questions: Claude Code & Codex always; agy/others when advertised in agent features.
    val sideQuestions = isClaude || isCodex || conn.agentHasFeature(s?.agent, "asides") || conn.agentHasFeature(s?.agent, "sideQuestion")
    val asides by store.asides.collectAsState()
    val asideCount = asides.size
    val unseenAside by store.unseenAside.collectAsState()
    LaunchedEffect(store, sideQuestions) { if (sideQuestions) runCatching { store.refreshAsides() } }
    val rows by remember(store, settings.showThoughts) { derivedStateOf { buildRows(items.toList(), settings.showThoughts) } }
    // (The attention comes from the collected summary: a StateFlow read inside derivedStateOf is not followed, and
    // a session.changed that lands after the items left the question or plan card without its controls.)
    val attention = s?.attention
    val activeId by remember(store, attention) { derivedStateOf { activeAttentionId(items.toList(), attention) } }

    // Reversed list: index 0 is the bottom. Stay pinned there while new items
    // arrive unless the user has scrolled up to read.
    val atBottom by remember { derivedStateOf { listState.firstVisibleItemIndex <= 1 && listState.firstVisibleItemScrollOffset < 80 } }
    var follow by remember { mutableStateOf(true) }
    LaunchedEffect(atBottom) { follow = atBottom }
    LaunchedEffect(rows.size) {
        if (follow && rows.isNotEmpty()) listState.scrollToItem(0)
    }

    fun send(text: String, attachments: List<Pending>, delivery: String?) {
        val t = text.trim()
        if (sideQuestions && (t == "/btw" || t.startsWith("/btw ") || t.startsWith("/btw\n"))) {
            // A side question: answered on its own screen, never sent to the conversation.
            val q = t.removePrefix("/btw").trim()
            composer.clear()
            if (q.isNotEmpty()) {
                val st = store
                conn.scope.launch(kotlinx.coroutines.Dispatchers.Main) {
                    runCatching { st.askAside(q) }.onFailure { snack.showSnackbar(it.message ?: "Side question failed") }
                }
            }
            nav.navigate(Routes.asides(sessionId, host = conn.config.id))
            return
        }
        if (isClaude && (t == "/auto-resume" || t.startsWith("/auto-resume ") || t.startsWith("/auto-resume\n"))) {
            val arg = t.removePrefix("/auto-resume").trim()
            val act = parseClaudeAutoResumeCommand(arg, s?.autoResumeEnabled == true)
            composer.clear()
            rpc("Auto-resume") {
                conn.rpc.call("session.autoResume", params {
                    put("id", sessionId)
                    act.enabled?.let { put("enabled", it) }
                    if (act.schedule) put("schedule", true)
                    if (act.cancelPending) put("cancelPending", true)
                    if (act.resumeNow) put("resumeNow", true)
                    act.prompt?.let { put("prompt", it) }
                })
                snack.showSnackbar(act.toast)
            }
            return
        }
        if (isClaude && (t == "/low-priority" || t.startsWith("/low-priority ") || t.startsWith("/low-priority\n"))) {
            val arg = t.removePrefix("/low-priority").trim()
            composer.clear()
            openClaudeLowPriority(
                conn = conn,
                settings = settings,
                sessionId = sessionId,
                skipPerms = s?.skipPermissions ?: settings.skipPermissions("claude"),
                continuePrompt = arg.takeIf { it.isNotBlank() },
                nav = { nav.navigate(it) },
                rpc = ::rpc,
                snack = { m -> scope.launch { snack.showSnackbar(m) } },
            )
            return
        }
        if (t.startsWith("/") && !t.contains(' ')) {
            val name = t.drop(1)
            if (localCommands.any { it.name == name } && extras.commands.none { it.name == name }) {
                composer.clear(); runLocal(name, ctx = ctx, conn = conn, settings = settings, sessionId = sessionId, summary = s, items = items.toList(), setSheet = { sheet = it },
                    setRenaming = { renaming = true }, nav = { nav.navigate(it) }, rpc = ::rpc, sideQuestions = sideQuestions, snack = { m -> scope.launch { snack.showSnackbar(m) } })
                return
            }
        }
        // Claude running in one of our terminals: type the message there instead.
        val termHere = terms.firstOrNull { it.conversationId == sessionId && !it.dead }
        if (s?.liveElsewhere != null && termHere != null && attachments.isEmpty()) {
            composer.clear()
            follow = true
            // Outside this screen (see the send below): leaving the chat does not cancel it.
            conn.scope.launch(Dispatchers.Main) {
                runCatching {
                    conn.rpc.call("term.sendKeys", params { put("id", termHere.id); put("text", t.replace('\n', ' ')); put("enter", true) })
                }.onSuccess { snack.showSnackbar("Typed into the terminal") }
                    .onFailure { e ->
                        if (e is kotlinx.coroutines.CancellationException) return@onFailure
                        composer.restore(text, emptyList())
                        snack.showSnackbar("Couldn't type into the terminal: ${e.message}")
                    }
            }
            return
        }
        // Inline !command execution (Protocol v2)
        if (text.trim().startsWith("!") && text.trim().length > 1 && attachments.isEmpty()) {
            val cmd = text.trim().removePrefix("!").trim()
            composer.clear()
            follow = true
            scope.launch {
                runCatching { conn.rpc.call("session.exec", params { put("id", sessionId); put("command", cmd) }) }
                    .onFailure { snack.showSnackbar("Shell exec failed: ${it.message}") }
            }
            return
        }
        val effDelivery = delivery ?: settings.delivery.ifBlank { null }
        val prompt = params {
            put("id", sessionId)
            put("text", text)
            if (attachments.isNotEmpty()) put("attachments", AttachmentUtil.toJson(attachments))
            if (effDelivery != null) put("delivery", effDelivery)
        }
        if (conn.rpc.state.value !is ConnState.Connected) {
            // No connection right now. The message stays in the box, visibly held, and goes out when the
            // computer is reachable again. It runs outside this screen, so leaving the chat does not drop it.
            val key = HeldSends.key(conn.config.id, sessionId)
            if (HeldSends.held.value.containsKey(key)) return
            val job = conn.scope.launch(Dispatchers.Main) {
                val result = runCatching { conn.rpc.call("session.prompt", prompt, connectWaitMs = HeldSends.HOLD_MS) }
                HeldSends.clear(key)
                result.onSuccess {
                    // Take out what was sent; anything typed in the meantime stays.
                    if (composer.value.text == text) composer.clear()
                }.onFailure { e ->
                    if (e !is kotlinx.coroutines.CancellationException) {
                        snack.showSnackbar("Still no connection to ${conn.config.label}. Your message was not sent; it is still in the box.")
                    }
                }
            }
            HeldSends.put(key, HeldSends.Held(conn.config.label, System.currentTimeMillis(), job))
            return
        }
        composer.clear()
        follow = true
        // Outside this screen, like a held message: leaving the chat before the computer answers neither cancels the
        // send nor puts a message the agent may well have got back in the box as unsent (the draft outlives the
        // screen, and would go to the user's other devices).
        conn.scope.launch(Dispatchers.Main) {
            runCatching { conn.rpc.call("session.prompt", prompt) }.onFailure { e ->
                if (e is kotlinx.coroutines.CancellationException) return@onFailure
                // Don't lose what was typed, nor what was attached.
                composer.restore(text, attachments)
                snack.showSnackbar("Send failed: ${e.message}")
            }
        }
    }

    /** Asks the agent to summarise the conversation so far. Codex has its own call; the others take the command. */
    fun compactNow() {
        if (isCodex) {
            follow = true
            rpc("Compact") { conn.rpc.call("session.compact", params { put("id", sessionId) }, timeoutMs = 600_000) }
        } else send("/compact", emptyList(), null)
    }

    val actions = remember(conn, sessionId, s?.agent, extras.modes) {
        TranscriptActions(
            conn = conn, sessionId = sessionId,
            toolFor = { cid -> items.lastOrNull { it.tool?.callId == cid }?.tool },
            onUserLong = { userAction = it },
            onAgentLong = { agentAction = it },
            onSendText = { send(it, emptyList(), null) },
            onPrefill = { composer.setText(it); runCatching { focus.requestFocus() } },
            onOpenFile = {
                // Files in the conversation's brain folder (agy) or Claude's plans are artifacts: open the reviewer.
                if (it.contains("/.gemini/antigravity-cli/brain/$sessionId/") || it.contains("/.claude/plans/")) nav.navigate(Routes.artifact(sessionId, it, host = conn.config.id))
                else nav.navigate(Routes.file(it, host = conn.config.id))
            },
            onQueueAction = { it2, action ->
                if (action == "edit") {
                    composer.setText(it2.text.orEmpty())
                    rpc("Edit") { conn.rpc.call("session.queue", params { put("id", sessionId); put("itemId", it2.id); put("action", "remove") }) }
                } else rpc("Queue") { conn.rpc.call("session.queue", params { put("id", sessionId); put("itemId", it2.id); put("action", action) }) }
            },
            onLiveOutput = { cmd ->
                val t = live?.tasks?.firstOrNull { it.description.trim() == cmd.trim() } ?: live?.tasks?.singleOrNull()
                if (t != null) { focusTask = t.id; activityTab = "tasks" } else scope.launch { snack.showSnackbar("Live output appears once the command runs in the background") }
            },
            // Wording and answer formats are Claude's for each of its accounts.
            agent = if (s?.isClaude == true) "claude" else s?.agent ?: "agy",
            onApprovePlan = { switch ->
                rpc("Approve") {
                    if (switch) {
                        val acceptMode = planApprovalAcceptModeId(
                            s?.agent,
                            extras.modes?.availableModes?.map { it.id }.orEmpty(),
                        )
                        conn.rpc.call("session.setMode", params { put("id", sessionId); put("mode", acceptMode) })
                    }
                    conn.rpc.call("session.prompt", params { put("id", sessionId); put("text", "The plan looks good. Proceed with the implementation.") })
                }
            },
            onCheckpointDiff = { turnIdx ->
                scope.launch {
                    runCatching {
                        val d = conn.rpc.call("session.turnDiff", params {
                            put("id", sessionId); put("scope", "turn"); put("turnIndex", turnIdx)
                        }).decode(io.github.sidd065.agentcompanion.core.ScopedDiffResult.serializer())
                        val txt = d.files.joinToString("\n\n") { f -> "=== ${f.path} (+${f.additions} -${f.deletions}) ===\n${f.patch}" }
                            .ifBlank { d.rawDiff ?: "No diff in turn #$turnIdx" }
                        nav.navigate(Routes.text(io.github.sidd065.agentcompanion.ui.TextHolder.put("Turn #$turnIdx Diff", txt)))
                    }.onFailure { snack.showSnackbar("Turn diff failed: ${it.message}") }
                }
            },
            onCheckpointRevert = { turnIdx ->
                scope.launch {
                    runCatching {
                        conn.rpc.call("session.checkpointRevert", params {
                            put("id", sessionId); put("turnIndex", turnIdx); put("toPre", true)
                        })
                        snack.showSnackbar("Reverted workspace to before turn #$turnIdx")
                    }.onFailure { snack.showSnackbar("Revert failed: ${it.message}") }
                }
            },
        )
    }

    val photo = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(8)) { uris ->
        scope.launch { uris.forEach { u -> runCatching { composer.attachments.add(AttachmentUtil.fromUri(ctx, u)) }.onFailure { snack.showSnackbar(it.message ?: "attach failed") } } }
    }
    val file = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        scope.launch { uris.forEach { u -> runCatching { composer.attachments.add(AttachmentUtil.fromUri(ctx, u)) }.onFailure { snack.showSnackbar(it.message ?: "attach failed") } } }
    }

    val modelLabel = s?.modelName?.takeIf { it.isNotBlank() }
        ?: extras.models?.availableModels?.firstOrNull { it.modelId == s?.model }?.name?.takeIf { it.isNotBlank() }
        ?: (if (isCodex) codexCatalog?.models?.firstOrNull { it.modelId == s.model }?.name?.takeIf { it.isNotBlank() } else null)
        ?: s?.model?.takeIf { it.isNotBlank() }
        ?: (if (isCodex) codexCatalog?.defaultModelId?.takeIf { it.isNotBlank() } else null)
    val thoughtOpt = extras.configOptions.firstOrNull { it.id == "thought_level" }
    val thoughtLabel = thoughtOpt?.let { o -> o.options.firstOrNull { it.value == o.currentValue }?.name ?: o.currentValue }
        ?: if (isCodex) (s.thought?.takeIf { it.isNotBlank() } ?: "Effort") else null
    val modeLabel = extras.modes?.availableModes?.firstOrNull { it.id == s?.mode }?.name?.takeIf { it.isNotBlank() }
        ?: (if (isCodex) codexCatalog?.availableModes?.firstOrNull { it.id == s.mode }?.name?.takeIf { it.isNotBlank() } else null)
        ?: s?.mode?.takeIf { it.isNotBlank() }
    val canFork = conn.agentHasFeature(s?.agent, "fork")
    val canRewind = conn.agentHasFeature(s?.agent, "rewind")
    val canTerminal = conn.agentHasFeature(s?.agent, "terminal")
    val canHandoff = conn.hasCapability("handoff")
    val compactable = canCompact(s, extras.commands.map { it.name })
    val defaultSteer = isClaude || isCodex || conn.agentHasFeature(s?.agent, "steer")
    val cmds = remember(extras.commands, isClaude) {
        val claudeCmds = if (isClaude) listOf(
            CmdEntry("auto-resume", "Toggle or schedule 5h limit auto-resume (on|off|cancel|now|<prompt>)", false),
            CmdEntry("low-priority", "Open Claude terminal & run /low-priority (uses weekly limit)", false),
        ) else emptyList()
        val base = claudeCmds + localCommands
        base + extras.commands.filter { c -> base.none { it.name == c.name } }.map { CmdEntry(it.name, it.description, false) }
    }

    Scaffold(
        contentWindowInsets = WindowInsets(0, 0, 0, 0),
        topBar = {
            TopAppBar(
                title = {
                    Column(Modifier.clickable { renaming = true }) {
                        // Until the agent names it, a new session goes by its first message.
                        val title = s?.displayTitle?.takeIf { s.title.isNotBlank() && s.title != "New session" }
                            ?: items.firstOrNull { it.kind == "user" }?.text?.let { io.github.sidd065.agentcompanion.core.plainInlineTitle(it) }?.takeIf { it.isNotBlank() }?.take(80)
                            ?: s?.displayTitle ?: "Session"
                        Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.titleMedium)
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            StatusDot(s?.state ?: "", s?.attentionMark, size = 7)
                            Spacer(Modifier.width(6.dp))
                            Text(
                                listOfNotNull(
                                    stateLabel(s),
                                    // Ready, but a subagent or background command still runs.
                                    live?.let { l ->
                                        val agents = l.activeAgents.size
                                        val shells = l.tasks.size
                                        when {
                                            s?.state != "idle" -> null
                                            agents > 0 -> if (agents == 1) "1 agent working" else "$agents agents working"
                                            shells > 0 -> if (shells == 1) "1 command running" else "$shells commands running"
                                            else -> null
                                        }
                                    },
                                    shortPath(s?.cwd ?: "", home).takeIf { it.isNotBlank() },
                                ).joinToString(" · "),
                                style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                },
                navigationIcon = { IconButton(onClick = { nav.popBackStack() }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, null) } },
                actions = {
                    val sessionNote = g.synced.note(conn.config.id, sessionId)
                    ContextRing(s) { sheet = "usage" }
                    IconButton(onClick = { sheet = "notes" }) {
                        Icon(
                            Icons.AutoMirrored.Outlined.StickyNote2,
                            "Session notes",
                            tint = if (sessionNote != null) MaterialTheme.colorScheme.primary else androidx.compose.material3.LocalContentColor.current,
                        )
                    }
                    IconButton(onClick = { nav.navigate(Routes.diff(sessionId, host = conn.config.id)) }) { Icon(Icons.Outlined.Difference, "Changes") }
                    Box {
                        IconButton(onClick = { menu = true }) { Icon(Icons.Outlined.MoreVert, "More") }
                        DropdownMenu(menu, { menu = false }) {
                            // What belongs to this conversation
                            MenuRow(Icons.AutoMirrored.Outlined.StickyNote2, "Session notes") { menu = false; sheet = "notes" }
                            MenuRow(Icons.Outlined.Inventory2, "Artifacts") { menu = false; activityTab = "artifacts" }
                            MenuRow(Icons.Outlined.Terminal, "Background commands & agents") { menu = false; activityTab = if (live?.subagents?.isNotEmpty() == true && live?.tasks.isNullOrEmpty()) "agents" else "tasks" }
                            MenuRow(Icons.Outlined.FolderOpen, "Browse folder") { menu = false; s?.cwd?.let { nav.navigate(Routes.files(it, host = conn.config.id)) } }
                            if (sideQuestions) MenuRow(Icons.Outlined.QuestionAnswer, "Side questions" + (asideCount.takeIf { it > 0 }?.let { " ($it)" } ?: "")) {
                                menu = false; nav.navigate(Routes.asides(sessionId, host = conn.config.id))
                            }
                            // The agent's context and limits
                            if (isClaude || compactable) HorizontalDivider()
                            if (isClaude) MenuRow(Icons.Outlined.DataUsage, "Context usage") { menu = false; sheet = "context" }
                            // Between turns only: sent while the agent works, the command would arrive as part of that turn.
                            if (compactable) MenuRow(Icons.Outlined.Compress, if (busy) "Compact conversation (when the agent is done)" else "Compact conversation", enabled = !busy) { menu = false; compacting = true }
                            if (isClaude) MenuRow(Icons.Outlined.Extension, "MCP servers") { menu = false; sheet = "mcp" }
                            if (isClaude) MenuRow(
                                Icons.Outlined.Schedule,
                                if (s?.autoResumeEnabled == true) "Auto-resume (5h limit): On" else "Auto-resume after 5h limit",
                            ) {
                                menu = false
                                val next = s?.autoResumeEnabled != true
                                rpc("Auto-resume") {
                                    conn.rpc.call("session.autoResume", params { put("id", sessionId); put("enabled", next) })
                                    snack.showSnackbar(if (next) "Auto-resume armed for 5h Claude limit" else "Auto-resume disabled")
                                }
                            }
                            // Carrying the work on somewhere else
                            if (isClaude || canTerminal || canFork || canHandoff || canRewind) HorizontalDivider()
                            if (isClaude) MenuRow(Icons.Outlined.Terminal, "Continue at /low-priority") {
                                menu = false
                                openClaudeLowPriority(
                                    conn = conn,
                                    settings = settings,
                                    sessionId = sessionId,
                                    skipPerms = s?.skipPermissions ?: settings.skipPermissions("claude"),
                                    continuePrompt = null,
                                    nav = { nav.navigate(it) },
                                    rpc = ::rpc,
                                    snack = { m -> scope.launch { snack.showSnackbar(m) } },
                                )
                            }
                            if (canTerminal) MenuRow(Icons.Outlined.Terminal, "Continue in $label terminal") { menu = false; openInTerminal(conn, settings, sessionId, s?.flagsAgent, s?.skipPermissions ?: settings.skipPermissions(s?.flagsAgent), nav = { nav.navigate(it) }, rpc = ::rpc) }
                            if (canFork) MenuRow(Icons.AutoMirrored.Outlined.CallSplit, "Fork") { menu = false; fork(conn, sessionId, null, { nav.navigate(it) }, ::rpc) }
                            if (canHandoff) MenuRow(Icons.Outlined.SwapHoriz, "Hand off to another agent…") { menu = false; sheet = "handoff" }
                            // A link that shows the session in a browser to someone who is not paired. Not for a
                            // computer whose daemon cannot make one.
                            if (conn.canShare) MenuRow(Icons.Outlined.Link, if ((s?.shares ?: 0) > 0) "Share… (it is shared)" else "Share…") { menu = false; sheet = "share" }
                            if (canRewind) MenuRow(Icons.AutoMirrored.Outlined.Undo, "Rewind…") { menu = false; sheet = "rewind" }
                            // The thread itself
                            HorizontalDivider()
                            MenuRow(Icons.Outlined.DriveFileRenameOutline, "Rename") { menu = false; renaming = true }
                            MenuRow(Icons.Outlined.Share, "Export as Markdown") { menu = false; export(ctx, conn, sessionId, s?.displayTitle ?: "conversation", ::rpc) }
                            MenuRow(Icons.Outlined.Refresh, if (s?.agent == "agy" || s?.agent.isNullOrBlank()) "Reload from agy" else "Reload from disk") { menu = false; rpc("Reload") { conn.rpc.call("session.reload", params { put("id", sessionId) }, timeoutMs = 300_000) } }
                            if (s?.live == true) MenuRow(Icons.Outlined.StopCircle, "Stop $label process") { menu = false; rpc("Stop") { conn.rpc.call("session.stop", params { put("id", sessionId) }) } }
                            MenuRow(Icons.Outlined.ContentCopy, "Copy session ID") { menu = false; ctx.copyText(sessionId) }
                            MenuRow(Icons.Outlined.Archive, if (s?.archived == true) "Unarchive" else "Archive") {
                                menu = false
                                rpc("Archive") { conn.rpc.call("session.archive", params { put("id", sessionId); put("archived", s?.archived != true) }) }
                            }
                            MenuRow(Icons.Outlined.Delete, "Delete") { menu = false; deleting = true }
                        }
                    }
                },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).fillMaxSize().imePadding()) {
            ConnectionBanner(conn)
            StateBanner(s)
            val termHere = terms.firstOrNull { it.conversationId == sessionId && !it.dead }
            LiveElsewhereBanner(s, onOpenTerminal = termHere?.let { t -> { nav.navigate(Routes.term(t.id, host = conn.config.id)) } }) {
                if (canFork) fork(conn, sessionId, null, { nav.navigate(it) }, ::rpc)
            }
            ClaudeLimitBanner(
                s = s,
                onSchedule = {
                    rpc("Auto-resume") {
                        conn.rpc.call("session.autoResume", params { put("id", sessionId); put("schedule", true) })
                        snack.showSnackbar("Auto-resume scheduled at limit reset")
                    }
                },
                onCancelPending = {
                    rpc("Cancel auto-resume") {
                        conn.rpc.call("session.autoResume", params { put("id", sessionId); put("cancelPending", true) })
                        snack.showSnackbar("Cancelled pending auto-resume")
                    }
                },
                onResumeNow = {
                    rpc("Resume now") {
                        conn.rpc.call("session.autoResume", params { put("id", sessionId); put("resumeNow", true) })
                    }
                },
                onEditPrompt = { editingAutoResumePrompt = true },
                onLowPriority = {
                    openClaudeLowPriority(
                        conn = conn,
                        settings = settings,
                        sessionId = sessionId,
                        skipPerms = s?.skipPermissions ?: settings.skipPermissions("claude"),
                        continuePrompt = null,
                        nav = { nav.navigate(it) },
                        rpc = ::rpc,
                        snack = { m -> scope.launch { snack.showSnackbar(m) } },
                    )
                },
            )
            androidx.compose.foundation.layout.BoxWithConstraints(Modifier.weight(1f)) {
                if (!loaded && items.isEmpty()) {
                    LoadingBox(text = if (s?.state == "history" || s?.state == "starting") "Loading conversation…" else "Loading…")
                } else {
                    // On a wide screen the conversation keeps a width that reads well, in the middle; the whole width scrolls it.
                    LazyColumn(state = listState, reverseLayout = true, modifier = Modifier.fillMaxSize().testTag("chat-timeline"), contentPadding = io.github.sidd065.agentcompanion.ui.readablePadding(maxWidth, top = 8.dp, bottom = 12.dp)) {
                        item(key = "end") { Spacer(Modifier.height(4.dp)) }
                        if (s?.state == "running" || s?.state == "starting") {
                            item(key = "working") { WorkingIndicator(s.turnStart.takeIf { it > 0 } ?: items.lastOrNull { it.kind == "user" }?.ts ?: 0, s.status) }
                        }
                        items(rows.asReversed(), key = { it.key }) { row ->
                            TranscriptRow(row, actions, isLast = row === rows.lastOrNull(), activeId = activeId, wrap = settings.codeWrap, cwd = s?.cwd ?: "")
                        }
                        // (Last in a reversed list: at the top.) A long thread comes in parts, the latest first.
                        if (older > 0) {
                            item(key = "earlier") {
                                EarlierInThread(older, loadingEarlier, earlierFailed) {
                                    scope.launch {
                                        earlierFailed = runCatching { store.loadEarlier() }.exceptionOrNull()?.let { it.message ?: "Failed" }
                                    }
                                }
                            }
                        }
                    }
                    if (!follow) {
                        SmallFloatingActionButton(
                            onClick = { follow = true; scope.launch { listState.animateScrollToItem(0) } },
                            modifier = Modifier.align(Alignment.BottomEnd).padding(16.dp),
                        ) { Icon(Icons.Outlined.KeyboardArrowDown, "Scroll to bottom") }
                    }
                }
            }
            val currentNote = g.synced.note(conn.config.id, sessionId)
            if (currentNote != null) {
                SessionNotesBanner(
                    noteText = currentNote.text,
                    onOpen = { sheet = "notes" },
                    onToggleTopTodo = {
                        val firstUnchecked = parseNoteChecklist(currentNote.text).firstOrNull { !it.checked }
                        if (firstUnchecked != null) {
                            val toggled = toggleNoteChecklistLine(currentNote.text, firstUnchecked.lineIndex)
                            g.synced.setNote(conn.config.id, sessionId, toggled)
                        }
                    },
                )
            }
            ActivityStrip(live, onOpen = { activityTab = it }, onReview = { nav.navigate(Routes.artifact(sessionId, it.path, host = conn.config.id)) })
            unseenAside?.let { u ->
                SideAnswerBanner(u, onOpen = { nav.navigate(Routes.asides(sessionId, host = conn.config.id)) }, onDismiss = { store.unseenAside.value = null })
            }
            val suggestion = s?.suggestion
            if (!suggestion.isNullOrBlank() && !busy && composer.value.text.isBlank()) {
                SuggestionChip(suggestion) { composer.setText(suggestion); runCatching { focus.requestFocus() } }
            }
            // What a guest with a share link wrote, waiting to be sent on or discarded.
            ProposalCards(conn, sessionId, extras.proposals) { m -> scope.launch { snack.showSnackbar(m) } }
            val heldSends by HeldSends.held.collectAsState()
            val heldKey = HeldSends.key(conn.config.id, sessionId)
            heldSends[heldKey]?.let { h ->
                Surface(color = LocalExtra.current.warning.copy(alpha = 0.14f), modifier = Modifier.fillMaxWidth().testTag("held-send")) {
                    Row(Modifier.padding(start = 16.dp, end = 4.dp, top = 4.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                        CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = LocalExtra.current.warning)
                        Spacer(Modifier.width(10.dp))
                        Text(
                            "No connection to ${h.hostLabel}. Your message is held and will be sent when it is back.",
                            style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f),
                        )
                        TextButton(onClick = { HeldSends.cancel(heldKey) }) { Text("Don't send") }
                    }
                }
            }
            io.github.sidd065.agentcompanion.ui.ReadableWidth {
            Composer(
                agentName = label,
                state = composer, busy = busy, delivery = settings.delivery.ifBlank { if (defaultSteer) "steer" else "queue" }, enterSends = settings.enterSends,
                modelLabel = modelLabel, thoughtLabel = thoughtLabel,
                modeLabel = modeLabel, skipPerms = s?.skipPermissions == true, commands = cmds, focus = focus,
                onSend = ::send,
                onStop = { rpc("Stop") { conn.rpc.call("session.cancel", params { put("id", sessionId) }) } },
                onPickPhoto = { photo.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                onPickFile = { file.launch(arrayOf("*/*")) },
                onBrowseHost = { hostPick = true },
                onModel = { sheet = "model" },
                onThinking = { sheet = "effort" },
                onMode = { sheet = "mode" },
                onLocalCommand = { name ->
                    runLocal(name, ctx, conn, settings, sessionId, s, items.toList(), { sheet = it }, { renaming = true }, { nav.navigate(it) }, ::rpc, sideQuestions) { m -> scope.launch { snack.showSnackbar(m) } }
                },
                complete = { q ->
                    conn.rpc.call("fs.complete", params { put("cwd", s?.cwd ?: ""); put("query", q); put("max", 30) }).decode(ListSerializer(CompleteHit.serializer()))
                },
            )
            }
        }
    }

    // ---- sheets & dialogs ----
    when (sheet) {
        "model" -> if (isCodex || conn.agentHasFeature(s?.agent, "customModels")) {
            ModelPickerSheet(
                conn = conn,
                currentModelId = s?.model,
                provider = s?.agent?.takeIf { it.isNotBlank() } ?: "codex",
                allowDefault = false,
                fallbackModels = extras.models?.availableModels.orEmpty(),
                onDismiss = { sheet = null },
                onSelect = { id ->
                    if (id.isNotBlank()) {
                        g.scope.launch { g.prefs.update { it.withRecentCodexModel(id) } }
                        rpc("Model") { conn.rpc.call("session.setModel", params { put("id", sessionId); put("model", id) }) }
                    }
                },
            )
        } else {
            PickerSheet(
                "Model",
                extras.models?.availableModels?.map { it.modelId to (it.name + (it.description?.takeIf { d -> d.isNotBlank() && isClaude }?.let { d -> " — $d" } ?: "")) }.orEmpty(),
                s?.model, onDismiss = { sheet = null }, agentName = label,
            ) { id -> rpc("Model") { conn.rpc.call("session.setModel", params { put("id", sessionId); put("model", id) }) } }
        }
        "effort" -> {
            val effortOptions = thoughtOpt?.options?.map { it.value to it.name }?.takeIf { it.isNotEmpty() }
                ?: if (isCodex) {
                    (codexCatalog?.reasoningEfforts?.ifEmpty { listOf("low", "medium", "high", "xhigh") }
                        ?: listOf("low", "medium", "high", "xhigh"))
                        .map { it to it.replaceFirstChar { c -> c.uppercase() } }
                } else emptyList()
            val curEffort = thoughtOpt?.currentValue ?: s?.thought
            val effortTitle = if (isClaude || isCodex) "Effort" else "Thinking level"
            PickerSheet(
                effortTitle, effortOptions, curEffort, onDismiss = { sheet = null },
                agentName = label,
            ) { v -> rpc(effortTitle) { conn.rpc.call("session.setConfig", params { put("id", sessionId); put("configId", "thought_level"); put("value", v) }) } }
        }
        "mode" -> {
            val modeOptions = extras.modes?.availableModes
                ?.map { it.id to (it.name + (it.description?.takeIf { d -> d.isNotBlank() }?.let { d -> " — $d" } ?: "")) }
                ?.takeIf { it.isNotEmpty() }
                ?: if (isCodex) {
                    codexCatalog?.availableModes.orEmpty().map { m ->
                        m.id to (m.name + (m.description.takeIf { d -> d.isNotBlank() }?.let { d -> " — $d" } ?: ""))
                    }
                } else emptyList()
            PickerSheet(
                "Mode", modeOptions, s?.mode, onDismiss = { sheet = null },
                agentName = label,
            ) { v -> rpc("Mode") { conn.rpc.call("session.setMode", params { put("id", sessionId); put("mode", v) }) } }
        }
        "usage" -> UsageSheet(s, onDismiss = { sheet = null }, onCompact = { compactNow() }, onContext = if (isClaude) ({ sheet = "context" }) else null)
        "context" -> ContextUsageSheet(conn, sessionId, onDismiss = { sheet = null }, onCompact = { compactNow() })
        "handoff" -> HandoffSheet(conn, sessionId, s, settings, onDismiss = { sheet = null }) { newId, warning ->
            sheet = null
            warning?.takeIf { it.isNotBlank() }?.let { w -> scope.launch { snack.showSnackbar(w) } }
            nav.navigate(Routes.chat(newId, host = conn.config.id))
        }
        "share" -> ShareSheet(
            conn, sessionId, s?.displayTitle ?: "Session", skipPermissions = s?.skipPermissions == true,
            shares = s?.shares ?: 0, viewers = s?.viewers ?: 0, onDismiss = { sheet = null },
        )
        "mcp" -> McpStatusSheet(conn, sessionId, onDismiss = { sheet = null })
        "notes" -> SessionNotesSheet(
            note = g.synced.note(conn.config.id, sessionId),
            sessionTitle = s?.displayTitle.orEmpty(),
            sharedBy = conn.config.label.takeIf { g.synced.notesAreShared(conn.config.id) },
            onSave = { nextText -> g.synced.setNote(conn.config.id, sessionId, nextText) },
            onInsertIntoComposer = { snippet ->
                composer.appendText(snippet)
                runCatching { focus.requestFocus() }
            },
            onDismiss = { sheet = null },
        )
        "artifacts" -> { sheet = null; activityTab = "artifacts" }
        "tasks" -> { sheet = null; activityTab = if (live?.tasks.isNullOrEmpty() && live?.subagents?.isNotEmpty() == true) "agents" else "tasks" }
        "status" -> StatusSheet(s, extras, agents.firstOrNull { it.id == s?.agent }?.version, conn.config.label, onDismiss = { sheet = null }, codexCatalog = codexCatalog)
        "permissions" -> PermissionRulesSheet(conn, sessionId, onDismiss = { sheet = null })
        "memory" -> MemorySheet(conn, s?.cwd ?: "", home, onOpen = { p -> sheet = null; nav.navigate(Routes.file(p, edit = true, host = conn.config.id)) }, onDismiss = { sheet = null })
        "help" -> HelpSheet(cmds, label, onDismiss = { sheet = null }) { c -> sheet = null; composer.setText("/$c ") }
        "rewind" -> RewindPickerSheet(items.toList(), onDismiss = { sheet = null }) { rewindTarget = it; sheet = null }
    }
    activityTab?.let { tab ->
        ActivitySheet(conn, sessionId, live ?: io.github.sidd065.agentcompanion.core.LiveState(), tab,
            onDismiss = { activityTab = null; focusTask = null }, initialTaskId = focusTask) { a ->
            activityTab = null
            if (a.kind == "url" && a.url != null) runCatching { ctx.startActivity(android.content.Intent(android.content.Intent.ACTION_VIEW, android.net.Uri.parse(a.url))) }
            else nav.navigate(Routes.artifact(sessionId, a.path, host = conn.config.id))
        }
    }
    userAction?.let { it ->
        MessageActionSheet(
            it, isUser = true, onDismiss = { userAction = null },
            onCopy = { ctx.copyText(it.text.orEmpty()) },
            onSelect = { nav.navigate(Routes.select(TextHolder.put("Your message", it.text.orEmpty()))) },
            onEdit = if (canRewind) ({ rewindTarget = it }) else null,
            onFork = if (canFork) ({ fork(conn, sessionId, it.id, { r -> nav.navigate(r) }, ::rpc) }) else null,
            onRewind = if (canRewind) ({ rewindTarget = it }) else null,
        )
    }
    agentAction?.let { it ->
        MessageActionSheet(
            it, isUser = false, onDismiss = { agentAction = null },
            onCopy = { ctx.copyText(it.text.orEmpty()) },
            onSelect = { nav.navigate(Routes.select(TextHolder.put("$label's response", it.text.orEmpty()))) },
            onEdit = null,
            onFork = if (canFork) ({ fork(conn, sessionId, it.id, { r -> nav.navigate(r) }, ::rpc) }) else null,
            onRewind = if (canRewind) ({ rewindTarget = it }) else null,
            onShare = {
                ctx.startActivity(Intent.createChooser(Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, it.text.orEmpty()), "Share"))
            },
        )
    }
    rewindTarget?.let { target ->
        RewindDialog(conn, sessionId, target, onDismiss = { rewindTarget = null }) { prefillText ->
            if (!prefillText.isNullOrEmpty()) composer.setText(prefillText)
        }
    }
    if (renaming) {
        TextPromptDialog("Rename session", s?.title ?: "", "Title", "Rename", onDismiss = { renaming = false }) { t ->
            rpc("Rename") { conn.rpc.call("session.rename", params { put("id", sessionId); put("title", t) }) }
        }
    }
    if (editingAutoResumePrompt) {
        AutoResumePromptDialog(
            initial = s?.autoResumePrompt.orEmpty(),
            onDismiss = { editingAutoResumePrompt = false },
            onSave = { p ->
                editingAutoResumePrompt = false
                rpc("Auto-resume prompt") {
                    conn.rpc.call("session.autoResume", params { put("id", sessionId); put("prompt", p) })
                    snack.showSnackbar(if (p.isNotBlank()) "Updated auto-resume prompt" else "Reset auto-resume prompt to smart default")
                }
            },
        )
    }
    if (compacting) {
        ConfirmDialog(
            "Compact this conversation?",
            "$label replaces the conversation so far with its own summary to free up context. What the summary leaves out cannot be brought back.",
            "Compact", onDismiss = { compacting = false },
        ) { compactNow() }
    }
    if (deleting) {
        DeleteSessionDialog(conn, sessionId, s, onDismiss = { deleting = false }) {
            rpc("Delete") {
                deleteSession(conn, g.synced, sessionId, s?.displayTitle ?: "Untitled conversation", snack)
                nav.popBackStack()
            }
        }
    }
    if (hostPick) {
        HostFilePicker(conn, s?.cwd ?: "", onDismiss = { hostPick = false }) { path ->
            hostPick = false
            val rel = path.removePrefix((s?.cwd ?: "") + "/")
            composer.attachments.add(Pending("path", rel, path = path))
        }
    }
}

private fun stateLabel(s: SessionSummary?): String? = when {
    s == null -> null
    s.attention == "question" -> "question for you"
    s.attention == "plan" -> "plan to review"
    s.attention == "permission" || s.pendingPermissions > 0 -> "needs permission"
    s.interrupted && !s.busy -> "interrupted"
    s.state == "running" -> "working"
    s.state == "starting" -> "starting ${s.agentLabel}"
    s.status == "compacting" -> "compacting"
    s.state == "idle" -> "ready"
    s.state == "sleeping" -> "sleeping"
    s.state == "history" -> "not loaded"
    s.state == "error" -> "error"
    else -> s.state
}

@Composable
private fun StateBanner(s: SessionSummary?) {
    val ex = LocalExtra.current
    val text = when {
        s == null -> null
        s.state == "sleeping" && s.error != null -> "${s.agentLabel} stopped: ${s.error}. Send a message to restart it."
        s.state == "error" -> "Couldn't start ${s.agentLabel}: ${s.error}"
        s.error != null && s.state != "running" -> s.error
        else -> null
    } ?: return
    Surface(color = ex.danger.copy(alpha = 0.12f), modifier = Modifier.fillMaxWidth()) {
        Text(text, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp), maxLines = 4)
    }
}

@Composable
private fun ContextRing(s: SessionSummary?, onClick: () -> Unit) {
    if (s == null || s.contextSize <= 0 || s.contextUsed <= 0) return
    val frac = (s.contextUsed.toFloat() / s.contextSize).coerceIn(0f, 1f)
    Box(Modifier.size(40.dp).clickable(onClick = onClick), contentAlignment = Alignment.Center) {
        CircularProgressIndicator(progress = { maxOf(frac, 0.02f) }, modifier = Modifier.size(22.dp), strokeWidth = 3.dp,
            color = if (frac > 0.8f) LocalExtra.current.warning else MaterialTheme.colorScheme.primary,
            trackColor = MaterialTheme.colorScheme.surfaceContainerHighest)
    }
}

@Composable
private fun MenuRow(icon: androidx.compose.ui.graphics.vector.ImageVector, label: String, enabled: Boolean = true, onClick: () -> Unit) {
    DropdownMenuItem(text = { Text(label) }, leadingIcon = { Icon(icon, null) }, enabled = enabled, onClick = onClick)
}

private fun runLocal(
    name: String,
    ctx: android.content.Context,
    conn: HostConnection,
    settings: AppSettings,
    sessionId: String,
    summary: SessionSummary?,
    items: List<Item>,
    setSheet: (String) -> Unit,
    setRenaming: () -> Unit,
    nav: (String) -> Unit,
    rpc: (String, suspend () -> Unit) -> Any,
    sideQuestions: Boolean,
    snack: (String) -> Unit,
) {
    val claude = summary?.isClaude == true
    val codex = summary?.isCodex == true
    val agentName = summary?.agentLabel ?: "this agent"
    when (name) {
        "model" -> setSheet("model")
        "effort" -> setSheet("effort")
        "mode" -> setSheet("mode")
        "context", "usage" -> setSheet("usage")
        "notes", "note" -> setSheet("notes")
        "artifacts" -> setSheet("artifacts")
        "help" -> setSheet("help")
        "rewind" -> if (conn.agentHasFeature(summary?.agent, "rewind")) setSheet("rewind") else snack("Rewind isn't supported by $agentName")
        "btw" -> if (sideQuestions) nav(Routes.asides(sessionId, host = conn.config.id)) else snack("Side questions for $agentName need agentc 0.3.2 or newer on this computer")
        "mcp" -> if (claude) setSheet("mcp") else nav(Routes.MANAGE) // agy/Codex MCP servers are on the Host screen
        "tasks" -> setSheet("tasks")
        "status" -> setSheet("status")
        "permissions" -> if (claude) setSheet("permissions") else if (codex) snack("Codex permission policy is configured via Mode or Codex flags") else snack("agy asks for permission per action; set its rules in agy's settings.json")
        "memory" -> if (claude) setSheet("memory") else snack("/memory is a Claude Code feature")
        "rename" -> setRenaming()
        "new", "clear" -> nav(Routes.newSession(summary?.cwd ?: "", host = conn.config.id))
        "fork" -> if (conn.agentHasFeature(summary?.agent, "fork")) fork(conn, sessionId, null, nav, rpc) else snack("Fork isn't supported by $agentName")
        "handoff" -> if (conn.hasCapability("handoff")) setSheet("handoff") else snack("Handing off needs a newer agentc on this computer")
        "diff" -> nav(Routes.diff(sessionId, host = conn.config.id))
        "files" -> summary?.cwd?.let { nav(Routes.files(it, host = conn.config.id)) }
        "terminal" -> if (conn.agentHasFeature(summary?.agent, "terminal")) openInTerminal(conn, settings, sessionId, summary?.flagsAgent, summary?.skipPermissions ?: settings.skipPermissions(summary?.flagsAgent), nav, rpc) else snack("Terminal resume isn't supported by $agentName")
        "export" -> export(ctx, conn, sessionId, summary?.displayTitle ?: "conversation", rpc)
        "copy" -> {
            val last = items.lastOrNull { it.kind == "agent" && !it.text.isNullOrBlank() }
            if (last != null) { ctx.copyText(last.text!!); snack("Copied the latest response") } else snack("Nothing to copy yet")
        }
        "stop" -> rpc("Stop") { conn.rpc.call("session.stop", params { put("id", sessionId) }) }
        "reload" -> rpc("Reload") { conn.rpc.call("session.reload", params { put("id", sessionId) }, timeoutMs = 300_000) }
    }
}

private fun fork(conn: HostConnection, sessionId: String, itemId: String?, nav: (String) -> Unit, rpc: (String, suspend () -> Unit) -> Any) {
    rpc("Fork") {
        val r = conn.rpc.call("session.fork", params { put("id", sessionId); if (itemId != null) put("itemId", itemId) }, timeoutMs = 300_000).jsonObject
        val id = r["session"]?.jsonObject?.get("id")?.jsonPrimitive?.content ?: error("no session")
        val prefill = r["prefill"]?.jsonPrimitive?.content.orEmpty()
        // The message forked from goes to the new thread's box (through the route); this thread's unsent message
        // stays as it is, here and on the user's other devices.
        nav(Routes.chat(id, prefill, host = conn.config.id))
    }
}

private fun openClaudeLowPriority(
    conn: HostConnection,
    settings: AppSettings,
    sessionId: String,
    skipPerms: Boolean,
    continuePrompt: String?,
    nav: (String) -> Unit,
    rpc: (String, suspend () -> Unit) -> Any,
    snack: (String) -> Unit,
) {
    rpc("/low-priority") {
        val r = conn.rpc.call("session.claudeLowPriority", params {
            put("id", sessionId)
            put("skipPermissions", skipPerms)
            put("sendContinue", true)
            if (!continuePrompt.isNullOrBlank()) put("continuePrompt", continuePrompt)
            val extra = settings.tuiResumeArgs("claude")
            if (extra.isNotEmpty()) put("args", kotlinx.serialization.json.JsonArray(extra.map { kotlinx.serialization.json.JsonPrimitive(it) }))
        }).jsonObject
        val msg = r["message"]?.jsonPrimitive?.content.orEmpty()
        if (msg.isNotBlank()) snack(msg)
        val tEl = r["term"]
        if (tEl != null && tEl !is kotlinx.serialization.json.JsonNull) {
            val t = tEl.decode(Term.serializer())
            nav(Routes.term(t.id, host = conn.config.id))
        }
    }
}

private fun openInTerminal(conn: HostConnection, settings: AppSettings, sessionId: String, agent: String?, skipPerms: Boolean = settings.skipPermissions(agent), nav: (String) -> Unit, rpc: (String, suspend () -> Unit) -> Any) {
    rpc("Open in terminal") {
        val t = conn.rpc.call("session.openInTerminal", params {
            put("id", sessionId); put("skipPermissions", skipPerms)
            put("args", kotlinx.serialization.json.JsonArray(settings.tuiResumeArgs(agent).map { kotlinx.serialization.json.JsonPrimitive(it) }))
        }).decode(Term.serializer())
        nav(Routes.term(t.id, host = conn.config.id))
    }
}

private fun export(ctx: android.content.Context, conn: HostConnection, sessionId: String, title: String, rpc: (String, suspend () -> Unit) -> Any) {
    rpc("Export") {
        val md = conn.rpc.call("session.export", params { put("id", sessionId) }, timeoutMs = 120_000).jsonObject["markdown"]?.jsonPrimitive?.content.orEmpty()
        val dir = File(ctx.cacheDir, "shared").apply { mkdirs() }
        val f = File(dir, title.replace(Regex("[^A-Za-z0-9 ._-]"), "_").take(60) + ".md")
        f.writeText(md)
        val uri = androidx.core.content.FileProvider.getUriForFile(ctx, ctx.packageName + ".files", f)
        ctx.startActivity(
            Intent.createChooser(Intent(Intent.ACTION_SEND).setType("text/markdown").putExtra(Intent.EXTRA_STREAM, uri).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION), "Export conversation")
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PickerSheet(title: String, options: List<Pair<String, String>>, current: String?, onDismiss: () -> Unit, agentName: String = "agy", onPick: (String) -> Unit) {
    AppSheet(onDismissRequest = onDismiss) {
        Text(title, style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
        if (options.isEmpty()) {
            Text("Not available yet — send a message first so $agentName reports its options.", style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(20.dp))
        }
        LazyColumn(Modifier.padding(bottom = 24.dp)) {
            items(options) { (id, label) ->
                ListItem(
                    headlineContent = { Text(label) },
                    trailingContent = { if (id == current) Text("✓", color = MaterialTheme.colorScheme.primary) },
                    modifier = Modifier.clickable { onDismiss(); onPick(id) },
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun UsageSheet(s: SessionSummary?, onDismiss: () -> Unit, onCompact: () -> Unit, onContext: (() -> Unit)? = null) {
    AppSheet(onDismissRequest = onDismiss) {
        Column(Modifier.padding(horizontal = 20.dp).padding(bottom = 28.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text("Context & usage", style = MaterialTheme.typography.titleMedium)
            if (s != null && s.contextSize > 0) {
                val frac = s.contextUsed.toFloat() / s.contextSize
                Text("${fmtTokens(s.contextUsed)} of ${fmtTokens(s.contextSize)} tokens in context (${String.format(Locale.US, "%.1f", frac * 100)}%)")
                LinearProgressIndicator(progress = { frac.coerceIn(0f, 1f) }, modifier = Modifier.fillMaxWidth())
            }
            s?.usage?.let { u ->
                Text("This session (${s.turns} turns): ${fmtTokens(u.totalTokens)} tokens", style = MaterialTheme.typography.bodyMedium)
                Text("Input ${fmtTokens(u.inputTokens)} · output ${fmtTokens(u.outputTokens)} · cached ${fmtTokens(u.cachedReadTokens)} · thinking ${fmtTokens(u.thoughtTokens)}",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (u.costUsd > 0) Text("Cost so far: ${fmtUsd(u.costUsd)}", style = MaterialTheme.typography.bodyMedium)
            }
            s?.modelName?.let { Text("Model: $it", style = MaterialTheme.typography.bodySmall) }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(onClick = { onDismiss(); onCompact() }) { Text("Compact now") }
                if (onContext != null) OutlinedButton(onClick = { onDismiss(); onContext() }) { Text("What's using context") }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ArtifactsSheet(conn: HostConnection, sessionId: String, onDismiss: () -> Unit, onOpen: (String) -> Unit) {
    var list by remember(conn.config.id, sessionId) { mutableStateOf<List<Artifact>?>(null) }
    var err by remember(conn.config.id, sessionId) { mutableStateOf<String?>(null) }
    LaunchedEffect(conn.config.id, sessionId) {
        runCatching { list = conn.rpc.call("session.artifacts", params { put("id", sessionId) }).decode(ListSerializer(Artifact.serializer())) }
            .onFailure { err = it.message }
    }
    AppSheet(onDismissRequest = onDismiss) {
        Text("Artifacts", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
        Text("Plans, task lists, walkthroughs and media the agent saved for this conversation.", style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(horizontal = 20.dp))
        when {
            err != null -> Text(err!!, color = MaterialTheme.colorScheme.error, modifier = Modifier.padding(20.dp))
            list == null -> LoadingBox()
            list!!.isEmpty() -> Text("No artifacts yet.", modifier = Modifier.padding(20.dp))
            else -> LazyColumn(Modifier.padding(bottom = 24.dp)) {
                items(list!!) { a ->
                    ListItem(headlineContent = { Text(a.name) }, supportingContent = { Text("${fmtBytes(a.size)} · ${relTime(a.mtime)}") },
                        modifier = Modifier.clickable { onDismiss(); onOpen(a.path) })
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun HelpSheet(cmds: List<CmdEntry>, agentName: String, onDismiss: () -> Unit, onPick: (String) -> Unit) {
    AppSheet(onDismissRequest = onDismiss) {
        Text("Commands", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
        LazyColumn(Modifier.padding(bottom = 24.dp)) {
            items(cmds) { c ->
                ListItem(headlineContent = { Text("/" + c.name, fontFamily = FontFamily.Monospace) }, supportingContent = { Text(c.description) },
                    overlineContent = { Text(if (c.local) "app" else agentName) }, modifier = Modifier.clickable { onPick(c.name) })
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun RewindPickerSheet(items: List<Item>, onDismiss: () -> Unit, onPick: (Item) -> Unit) {
    val users = items.filter { it.kind == "user" && it.state.isNullOrEmpty() }.drop(1).reversed()
    AppSheet(onDismissRequest = onDismiss) {
        Text("Rewind to before…", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
        if (users.isEmpty()) Text("Nothing to rewind yet.", modifier = Modifier.padding(20.dp))
        LazyColumn(Modifier.padding(bottom = 24.dp)) {
            items(users) { u ->
                ListItem(headlineContent = { Text(u.text.orEmpty(), maxLines = 2, overflow = TextOverflow.Ellipsis) }, supportingContent = { Text(relTime(u.ts)) },
                    modifier = Modifier.clickable { onPick(u) })
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun MessageActionSheet(
    item: Item,
    isUser: Boolean,
    onDismiss: () -> Unit,
    onCopy: () -> Unit,
    onSelect: () -> Unit,
    onEdit: (() -> Unit)?,
    onFork: (() -> Unit)?,
    onRewind: (() -> Unit)?,
    onShare: (() -> Unit)? = null,
) {
    AppSheet(onDismissRequest = onDismiss, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        Column(Modifier.padding(bottom = 24.dp)) {
            Text(if (isUser) item.text.orEmpty().take(240) else plainPreview(item.text.orEmpty().take(600)).take(240),
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 3, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
            HorizontalDivider()
            ListItem(headlineContent = { Text("Copy message") }, leadingContent = { Icon(Icons.Outlined.ContentCopy, null) }, modifier = Modifier.clickable { onDismiss(); onCopy() })
            ListItem(headlineContent = { Text("Select text") }, supportingContent = { Text("Pick out part of the message to copy") },
                leadingContent = { Icon(Icons.Outlined.SelectAll, null) }, modifier = Modifier.clickable { onDismiss(); onSelect() })
            if (onEdit != null) ListItem(headlineContent = { Text("Edit & resend") }, supportingContent = { Text("Rewinds the conversation to before this message") },
                leadingContent = { Icon(Icons.Outlined.Edit, null) }, modifier = Modifier.clickable { onDismiss(); onEdit() })
            if (onFork != null) ListItem(headlineContent = { Text(if (isUser) "Fork from here" else "Fork after this response") },
                supportingContent = { Text(if (isUser) "New session ending before this message" else "New session that continues from here") },
                leadingContent = { Icon(Icons.AutoMirrored.Outlined.CallSplit, null) }, modifier = Modifier.clickable { onDismiss(); onFork() })
            if (onRewind != null) ListItem(headlineContent = { Text(if (isUser) "Rewind to before this" else "Rewind to here") }, leadingContent = { Icon(Icons.AutoMirrored.Outlined.Undo, null) },
                modifier = Modifier.clickable { onDismiss(); onRewind() })
            if (onShare != null) ListItem(headlineContent = { Text("Share") }, leadingContent = { Icon(Icons.Outlined.Share, null) }, modifier = Modifier.clickable { onDismiss(); onShare() })
        }
    }
}

@Composable
private fun RewindDialog(conn: HostConnection, sessionId: String, target: Item, onDismiss: () -> Unit, onDone: (String?) -> Unit) {
    val scope = rememberCoroutineScope()
    val snack = LocalSnack.current
    var files by remember { mutableStateOf<Int?>(null) }
    var busy by remember { mutableStateOf(false) }
    LaunchedEffect(target.id) {
        runCatching {
            val r = conn.rpc.call("session.revertPreview", params { put("id", sessionId); put("itemId", target.id) }).jsonObject
            val pv = r["preview"]?.jsonObject
            files = (pv?.get("codeEditPreviews") as? JsonArray)?.size ?: (pv?.get("filesChanged") as? JsonArray)?.size ?: 0
        }.onFailure { files = -1 }
    }
    fun go(conversationOnly: Boolean) {
        busy = true
        scope.launch {
            runCatching {
                val r = conn.rpc.call("session.rewind", params { put("id", sessionId); put("itemId", target.id); put("conversationOnly", conversationOnly) }, timeoutMs = 300_000).jsonObject
                onDone(r["prefill"]?.jsonPrimitive?.content)
            }.onFailure { snack.showSnackbar("Rewind failed: ${it.message}") }
            busy = false
            onDismiss()
        }
    }
    AlertDialog(
        onDismissRequest = { if (!busy) onDismiss() },
        title = { Text(if (target.kind == "user") "Rewind to before this message?" else "Rewind to this point?") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("Later messages are removed from the conversation." + if (target.kind == "user") " The message goes back into the composer so you can edit it." else "")
                when (files) {
                    null -> Text("Checking file changes…", style = MaterialTheme.typography.bodySmall)
                    -1 -> {}
                    0 -> Text("No file edits to undo.", style = MaterialTheme.typography.bodySmall)
                    else -> Text(if (files == 1) "1 file change can be undone too." else "$files file changes can be undone too.", style = MaterialTheme.typography.bodySmall)
                }
                if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
            }
        },
        confirmButton = {
            Column(horizontalAlignment = Alignment.End) {
                Button(onClick = { go(true) }, enabled = !busy) { Text("Conversation only") }
                if ((files ?: 0) > 0) TextButton(onClick = { go(false) }, enabled = !busy) { Text("Conversation and files") }
            }
        },
        dismissButton = { TextButton(onClick = onDismiss, enabled = !busy) { Text("Cancel") } },
    )
}

/** Picks a file on the host (directories navigate; files are returned). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun HostFilePicker(conn: HostConnection, start: String, onDismiss: () -> Unit, onPick: (String) -> Unit) {
    var path by remember(conn.config.id, start) { mutableStateOf(start.ifBlank { conn.homeDir() ?: "~" }) }
    var entries by remember(conn.config.id) { mutableStateOf<io.github.sidd065.agentcompanion.core.FsList?>(null) }
    LaunchedEffect(conn.config.id, path) {
        runCatching { entries = conn.rpc.call("fs.list", params { put("path", path) }).decode(io.github.sidd065.agentcompanion.core.FsList.serializer()) }
    }
    AppSheet(onDismissRequest = onDismiss) {
        Text("Attach a file from ${conn.config.label}", style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 20.dp))
        Text(entries?.path ?: path, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace, modifier = Modifier.padding(horizontal = 20.dp, vertical = 4.dp))
        LazyColumn(Modifier.padding(bottom = 24.dp)) {
            entries?.let { l ->
                if (l.parent.isNotBlank()) item { ListItem(headlineContent = { Text("..") }, modifier = Modifier.clickable { path = l.parent }) }
                items(l.entries, key = { it.path }) { e ->
                    ListItem(
                        headlineContent = { Text(e.name + if (e.isDir) "/" else "") },
                        supportingContent = { if (!e.isDir) Text(fmtBytes(e.size)) },
                        modifier = Modifier.clickable { if (e.isDir) path = e.path else onPick(e.path) },
                    )
                }
            }
        }
    }
}

fun planApprovalAcceptModeId(agent: String?, availableModeIds: List<String>): String {
    for (candidate in listOf("acceptEdits", "accept-edits", "auto-edits")) {
        if (availableModeIds.any { it == candidate }) return candidate
    }
    return if ((agent?.trim()?.ifEmpty { "agy" } ?: "agy") == "agy") "accept-edits" else "acceptEdits"
}

/**
 * At the top of a thread that came in part: the part before it is fetched when this comes into view (scrolling
 * up goes on by itself), or with the button when that failed.
 */
@Composable
private fun EarlierInThread(count: Int, loading: Boolean, failed: String?, onLoad: () -> Unit) {
    LaunchedEffect(count) { onLoad() }
    Row(
        Modifier.fillMaxWidth().padding(vertical = 12.dp).testTag("load-earlier"),
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (loading) {
            CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp)
            Spacer(Modifier.width(10.dp))
            Text("Loading earlier in this thread…", style = MaterialTheme.typography.bodySmall)
        } else {
            TextButton(onClick = onLoad) {
                Text(
                    if (failed != null) "Couldn't load the earlier part · Try again"
                    else "Show earlier · ${String.format(java.util.Locale.US, "%,d", count)} more",
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        }
    }
}
