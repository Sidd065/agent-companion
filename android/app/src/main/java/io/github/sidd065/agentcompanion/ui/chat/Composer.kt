package io.github.sidd065.agentcompanion.ui.chat

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Shield
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.AlternateEmail
import androidx.compose.material.icons.outlined.AttachFile
import androidx.compose.material.icons.outlined.Bolt
import androidx.compose.material.icons.outlined.CloseFullscreen
import androidx.compose.material.icons.outlined.Code
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Image
import androidx.compose.material.icons.outlined.OpenInFull
import androidx.compose.material.icons.outlined.Psychology
import androidx.compose.material.icons.outlined.Stop
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.automirrored.outlined.InsertDriveFile
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.SnapshotStateList
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.CompleteHit
import io.github.sidd065.agentcompanion.ui.sessions.AttachmentChip
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.coroutines.delay

data class CmdEntry(val name: String, val description: String, val local: Boolean)

/** Commands the app implements itself (mirroring agy's TUI-only slash commands). */
val localCommands = listOf(
    CmdEntry("model", "Switch model", true),
    CmdEntry("effort", "Change thinking level", true),
    CmdEntry("mode", "Change agent mode (ask first, accept edits, plan)", true),
    CmdEntry("new", "Start a new session in this folder", true),
    CmdEntry("clear", "Start a new session in this folder", true),
    CmdEntry("fork", "Branch this conversation into a new session", true),
    CmdEntry("handoff", "Continue this work in a new thread, with another agent or a fresh context", true),
    CmdEntry("rewind", "Roll the conversation (and files) back to an earlier message", true),
    CmdEntry("rename", "Rename this session", true),
    CmdEntry("diff", "Show uncommitted changes and agent edits", true),
    CmdEntry("context", "Context window and token usage", true),
    CmdEntry("usage", "Context window and token usage", true),
    CmdEntry("copy", "Copy the latest response", true),
    CmdEntry("export", "Export the conversation as Markdown", true),
    CmdEntry("notes", "Your notes & next steps for this session", true),
    CmdEntry("artifacts", "Plans, task lists and other files the agent saved", true),
    CmdEntry("files", "Browse this session's folder", true),
    CmdEntry("terminal", "Continue this conversation in the agent's terminal UI", true),
    CmdEntry("btw", "Ask a side question without adding it to the conversation", true),
    CmdEntry("tasks", "Background commands and subagents", true),
    CmdEntry("status", "Model, mode, folder, usage and IDs of this session", true),
    CmdEntry("permissions", "Permission rules that apply here (Claude Code)", true),
    CmdEntry("memory", "Open or create the CLAUDE.md memory files (Claude Code)", true),
    CmdEntry("mcp", "MCP servers and their status", true),
    CmdEntry("stop", "Stop the agent process (it resumes on your next message)", true),
    CmdEntry("reload", "Reload the conversation from the agent's history", true),
    CmdEntry("help", "List commands", true),
)

class ComposerState {
    private var shown by mutableStateOf(TextFieldValue(""))

    /** What is in the box. Every change of its text, whoever makes it, is told to [onText]. */
    var value: TextFieldValue
        get() = shown
        set(v) {
            val changed = v.text != shown.text
            shown = v
            if (changed) {
                editedAt = System.currentTimeMillis()
                onText?.invoke()
            }
        }

    /**
     * For a message that is on the user's other devices too (core/SyncedTexts.kt): when its text was last
     * changed on this device, and the text this device and the thread's computer last had in common.
     */
    var editedAt = 0L
    var synced: String? = null
    internal var onText: (() -> Unit)? = null
    val attachments: SnapshotStateList<Pending> = mutableStateListOf()
    fun setText(t: String) { value = TextFieldValue(t, TextRange(t.length)) }
    fun clear() { value = TextFieldValue(""); attachments.clear() }

    /** Adds [text] on a line of its own after what's already typed. */
    fun appendText(text: String) {
        val cur = value.text.trimEnd()
        setText(if (cur.isEmpty()) text else "$cur\n$text")
    }

    /**
     * Puts back a message that could not be sent: its text, unless something new was typed meanwhile, and its
     * attachments (an attachment-only message is all attachments).
     */
    fun restore(text: String, files: List<Pending>) {
        if (value.text.isBlank()) setText(text)
        files.forEach { f -> if (attachments.none { it === f }) attachments.add(f) }
    }

    /** Adds [text] as a Markdown quote after what's already typed, ready for a reply below it. */
    fun appendQuote(text: String, heading: String? = null) {
        val quote = buildString {
            heading?.let { append("> ").append(it).append("\n>\n") }
            text.trimEnd().lines().forEachIndexed { i, l -> if (i > 0) append('\n'); append(if (l.isBlank()) ">" else "> $l") }
        }
        val cur = value.text.trimEnd()
        setText((if (cur.isEmpty()) "" else "$cur\n\n") + quote + "\n\n")
    }
}

/**
 * Unsent messages per session, so a draft survives leaving the chat. Their text is also on the user's other
 * devices where the thread's computer keeps it (SyncedTextHub looks after that, and hears of every change
 * through [onEdit]); attachments stay on the device they were added on.
 */
object Drafts {
    private val map = HashMap<String, ComposerState>()

    /** Counts the threads that have gained an unsent message, for lists that show them. */
    val version = androidx.compose.runtime.mutableIntStateOf(0)

    /** Told of every change to the text of a thread's unsent message. */
    var onEdit: ((hostId: String, sessionId: String) -> Unit)? = null

    fun of(hostId: String, sessionId: String): ComposerState = map.getOrPut("$hostId/$sessionId") {
        version.intValue++
        ComposerState().also { st -> st.onText = { onEdit?.invoke(hostId, sessionId) } }
    }

    /** The unsent message of a thread, if anything was ever written or put there. */
    fun peek(hostId: String, sessionId: String): ComposerState? = map["$hostId/$sessionId"]

    fun forget(hostId: String, sessionId: String) {
        if (map.remove("$hostId/$sessionId") != null) version.intValue++
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
fun Composer(
    agentName: String = "agy",
    state: ComposerState,
    busy: Boolean,
    delivery: String,
    enterSends: Boolean,
    modelLabel: String?,
    thoughtLabel: String?,
    modeLabel: String?,
    skipPerms: Boolean,
    commands: List<CmdEntry>,
    focus: FocusRequester,
    onSend: (String, List<Pending>, String?) -> Unit,
    onStop: () -> Unit,
    onPickPhoto: () -> Unit,
    onPickFile: () -> Unit,
    onBrowseHost: () -> Unit,
    onModel: () -> Unit,
    onThinking: () -> Unit,
    onMode: () -> Unit,
    onLocalCommand: (String) -> Unit,
    complete: suspend (String) -> List<CompleteHit>,
) {
    val ex = LocalExtra.current
    var plusMenu by remember { mutableStateOf(false) }
    var expandedEditor by remember { mutableStateOf(false) }
    val showExpand = shouldShowComposerExpandButton(state.value.text)
    val text = state.value.text
    val cursor = state.value.selection.start.coerceIn(0, text.length)
    // Slash command suggestions: "/xyz" as the first token.
    val slashQuery = if (text.startsWith("/") && !text.contains(' ') && !text.contains('\n')) text.drop(1) else null
    val slashHits = slashQuery?.let { q -> commands.filter { it.name.startsWith(q, true) || (q.length > 1 && it.name.contains(q, true)) }.take(30) } ?: emptyList()
    // @mention: token before the cursor starting with @.
    val before = text.substring(0, cursor)
    val atToken = Regex("""(?:^|\s)@([^\s@]*)$""").find(before)?.groupValues?.get(1)
    var fileHits by remember { mutableStateOf<List<CompleteHit>>(emptyList()) }
    LaunchedEffect(atToken) {
        if (atToken == null) { fileHits = emptyList(); return@LaunchedEffect }
        delay(200)
        fileHits = runCatching { complete(atToken) }.getOrDefault(emptyList())
    }
    val canSend = text.isNotBlank() || state.attachments.isNotEmpty()
    val defaultDelivery = if (delivery == "steer") "steer" else "queue"

    fun send(alt: Boolean) {
        if (!canSend) return
        val d = if (busy) (if (alt) (if (defaultDelivery == "queue") "steer" else "queue") else defaultDelivery) else null
        onSend(text, state.attachments.toList(), d)
    }

    Surface(color = MaterialTheme.colorScheme.surface, tonalElevation = 2.dp) {
        Column(Modifier.fillMaxWidth().navigationBarsPadding()) {
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f))
            // Suggestions
            if (slashHits.isNotEmpty()) {
                Suggestions {
                    items(slashHits, key = { "c:" + it.name }) { c ->
                        SuggestionRow(if (c.local) Icons.Outlined.Tune else Icons.Outlined.Code, "/" + c.name, c.description) {
                            if (c.local) {
                                state.clear()
                                onLocalCommand(c.name)
                            } else {
                                state.setText("/" + c.name + " ")
                            }
                        }
                    }
                }
            } else if (atToken != null && fileHits.isNotEmpty()) {
                Suggestions {
                    items(fileHits, key = { "f:" + it.path }) { h ->
                        SuggestionRow(if (h.dir) Icons.Outlined.Folder else Icons.AutoMirrored.Outlined.InsertDriveFile, h.path, null) {
                            val start = before.length - atToken.length - 1
                            val newText = text.substring(0, start) + "@" + h.path + " " + text.substring(cursor)
                            state.value = TextFieldValue(newText, TextRange(start + h.path.length + 2))
                            if (!h.dir && state.attachments.none { it.path == h.abs }) {
                                state.attachments.add(Pending("path", h.path, path = h.abs))
                            }
                        }
                    }
                }
            }
            if (state.attachments.isNotEmpty()) {
                Row(Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 10.dp, vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    state.attachments.toList().forEachIndexed { i, a -> AttachmentChip(a) { state.attachments.removeAt(i) } }
                }
            }
            // Config chips
            Row(
                Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 10.dp, vertical = 4.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                val conciseModel = if (modelLabel != null && thoughtLabel != null && modelLabel.endsWith(" ($thoughtLabel)", ignoreCase = true)) {
                    modelLabel.dropLast(thoughtLabel.length + 3).trim()
                } else {
                    modelLabel ?: "Model"
                }
                MiniChip(Icons.Outlined.Bolt, conciseModel, onModel)
                if (thoughtLabel != null) MiniChip(Icons.Outlined.Psychology, thoughtLabel, onThinking)
                MiniChip(Icons.Outlined.Tune, modeLabel ?: "Mode", onMode)
                if (skipPerms) {
                    Surface(
                        color = ex.warning.copy(alpha = 0.14f),
                        shape = RoundedCornerShape(50),
                        border = androidx.compose.foundation.BorderStroke(1.dp, ex.warning.copy(alpha = 0.4f)),
                    ) {
                        Row(Modifier.padding(horizontal = 7.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                            Icon(Icons.Outlined.Shield, null, Modifier.size(12.dp), tint = ex.warning)
                            Spacer(Modifier.width(3.dp))
                            Text("Bypass", style = MaterialTheme.typography.labelSmall, color = ex.warning, maxLines = 1)
                        }
                    }
                }
            }
            Row(Modifier.padding(start = 4.dp, end = 8.dp, bottom = 6.dp), verticalAlignment = Alignment.Bottom) {
                Box {
                    IconButton(onClick = { plusMenu = true }) { Icon(Icons.Outlined.Add, "Add") }
                    DropdownMenu(plusMenu, { plusMenu = false }) {
                        DropdownMenuItem(text = { Text("Photos") }, leadingIcon = { Icon(Icons.Outlined.Image, null) }, onClick = { plusMenu = false; onPickPhoto() })
                        DropdownMenuItem(text = { Text("File from phone") }, leadingIcon = { Icon(Icons.Outlined.AttachFile, null) }, onClick = { plusMenu = false; onPickFile() })
                        DropdownMenuItem(text = { Text("File on computer") }, leadingIcon = { Icon(Icons.Outlined.Folder, null) }, onClick = { plusMenu = false; onBrowseHost() })
                        DropdownMenuItem(text = { Text("Mention a file (@)") }, leadingIcon = { Icon(Icons.Outlined.AlternateEmail, null) }, onClick = {
                            plusMenu = false
                            val t = state.value.text
                            state.setText(if (t.isEmpty() || t.endsWith(" ") || t.endsWith("\n")) "$t@" else "$t @")
                            runCatching { focus.requestFocus() }
                        })
                        DropdownMenuItem(text = { Text("Commands (/)") }, leadingIcon = { Icon(Icons.Outlined.Code, null) }, onClick = {
                            plusMenu = false; state.setText("/"); runCatching { focus.requestFocus() }
                        })
                        DropdownMenuItem(text = { Text("Expand prompt editor") }, leadingIcon = { Icon(Icons.Outlined.OpenInFull, null) }, onClick = {
                            plusMenu = false; expandedEditor = true
                        })
                    }
                }
                Surface(
                    modifier = Modifier.weight(1f),
                    shape = RoundedCornerShape(22.dp),
                    color = MaterialTheme.colorScheme.surfaceContainerHigh,
                ) {
                    Column(Modifier.fillMaxWidth()) {
                        TextField(
                            value = state.value,
                            onValueChange = { state.value = it },
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp, max = 180.dp).focusRequester(focus),
                            placeholder = { Text(if (busy) (if (defaultDelivery == "queue") "Queue a message…" else "Steer the agent…") else "Message $agentName…") },
                            shape = RoundedCornerShape(22.dp),
                            colors = TextFieldDefaults.colors(
                                focusedIndicatorColor = Color.Transparent, unfocusedIndicatorColor = Color.Transparent,
                                focusedContainerColor = Color.Transparent, unfocusedContainerColor = Color.Transparent,
                            ),
                            keyboardOptions = KeyboardOptions(imeAction = if (enterSends) ImeAction.Send else ImeAction.Default),
                            keyboardActions = KeyboardActions(onSend = { send(false) }),
                            singleLine = false,
                            maxLines = 8,
                        )
                        if (showExpand) {
                            Row(
                                modifier = Modifier.fillMaxWidth().padding(start = 14.dp, end = 6.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                val lineCnt = state.value.text.count { it == '\n' } + 1
                                Text(
                                    if (lineCnt > 1) "$lineCnt lines · ${state.value.text.length} chars" else "${state.value.text.length} chars",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = ex.muted,
                                )
                                IconButton(
                                    onClick = { expandedEditor = true },
                                    modifier = Modifier.size(34.dp).testTag("composer_expand_btn"),
                                ) {
                                    Icon(
                                        Icons.Outlined.OpenInFull,
                                        contentDescription = "Expand prompt",
                                        modifier = Modifier.size(18.dp),
                                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                            }
                        }
                    }
                }
                Spacer(Modifier.width(6.dp))
                val showStop = busy && !canSend
                Box(
                    Modifier.size(46.dp).clip(CircleShape)
                        .background(if (showStop) ex.danger.copy(alpha = 0.9f) else if (canSend) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.surfaceContainerHighest)
                        .combinedClickable(
                            onClick = { if (showStop) onStop() else send(false) },
                            onLongClick = { if (!showStop) send(true) },
                        ),
                    contentAlignment = Alignment.Center,
                ) {
                    Icon(
                        if (showStop) Icons.Outlined.Stop else Icons.AutoMirrored.Filled.Send,
                        if (showStop) "Stop" else "Send",
                        tint = if (showStop || canSend) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
    }

    if (expandedEditor) {
        ExpandedPromptDialog(
            value = state.value,
            onValueChange = { state.value = it },
            placeholder = if (busy) (if (defaultDelivery == "queue") "Queue a message…" else "Steer the agent…") else "Message $agentName…",
            canSend = canSend,
            attachments = state.attachments,
            onRemoveAttachment = { idx -> if (idx in state.attachments.indices) state.attachments.removeAt(idx) },
            onPickPhoto = onPickPhoto,
            onPickFile = onPickFile,
            onSend = {
                expandedEditor = false
                send(false)
            },
            onCollapse = { expandedEditor = false },
        )
    }
}

/**
 * Pure helper deciding when the inline ChatGPT-style expand prompt button (`OpenInFull`)
 * appears on the mobile composer: shown once the prompt is multi-line or long enough to
 * benefit from a full-screen editor, while keeping single short replies uncluttered.
 */
fun shouldShowComposerExpandButton(text: String, visualLineCount: Int = 1): Boolean {
    if (text.isEmpty()) return false
    return visualLineCount >= 2 || text.contains('\n') || text.length >= 45
}

/**
 * Full-screen mobile prompt editor (ChatGPT-style): fills the viewport above the keyboard
 * with a top-right collapse button (`CloseFullscreen`) and bottom-right circular Send button,
 * preserving the exact `TextFieldValue` text and cursor selection seamlessly.
 */
@Composable
fun ExpandedPromptDialog(
    value: TextFieldValue,
    onValueChange: (TextFieldValue) -> Unit,
    placeholder: String,
    canSend: Boolean,
    attachments: List<Pending> = emptyList(),
    onRemoveAttachment: ((Int) -> Unit)? = null,
    onPickPhoto: (() -> Unit)? = null,
    onPickFile: (() -> Unit)? = null,
    onSend: () -> Unit,
    onCollapse: () -> Unit,
) {
    val ex = LocalExtra.current
    val expandedFocus = remember { FocusRequester() }
    LaunchedEffect(Unit) {
        delay(40)
        runCatching { expandedFocus.requestFocus() }
    }
    Dialog(
        onDismissRequest = onCollapse,
        properties = DialogProperties(
            usePlatformDefaultWidth = false,
            decorFitsSystemWindows = false,
        ),
    ) {
        Surface(
            modifier = Modifier.fillMaxSize().testTag("expanded_prompt_dialog"),
            color = MaterialTheme.colorScheme.background,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .statusBarsPadding()
                    .navigationBarsPadding()
                    .imePadding(),
            ) {
                // Top bar with top-right collapse button (matches ChatGPT full-screen editor)
                Row(
                    modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 6.dp, bottom = 2.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    val lineCnt = if (value.text.isEmpty()) 0 else value.text.count { it == '\n' } + 1
                    Text(
                        if (lineCnt > 0) "$lineCnt lines · ${value.text.length} chars" else "Prompt",
                        style = MaterialTheme.typography.labelMedium,
                        color = ex.muted,
                    )
                    IconButton(
                        onClick = onCollapse,
                        modifier = Modifier.testTag("composer_collapse_btn"),
                    ) {
                        Icon(
                            Icons.Outlined.CloseFullscreen,
                            contentDescription = "Collapse prompt",
                            tint = MaterialTheme.colorScheme.onBackground,
                        )
                    }
                }

                // Full-height scrollable borderless editor
                TextField(
                    value = value,
                    onValueChange = onValueChange,
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxWidth()
                        .padding(horizontal = 4.dp)
                        .focusRequester(expandedFocus)
                        .testTag("expanded_prompt_textfield"),
                    placeholder = { Text(placeholder) },
                    textStyle = MaterialTheme.typography.bodyLarge,
                    colors = TextFieldDefaults.colors(
                        focusedIndicatorColor = Color.Transparent,
                        unfocusedIndicatorColor = Color.Transparent,
                        focusedContainerColor = Color.Transparent,
                        unfocusedContainerColor = Color.Transparent,
                    ),
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Default),
                    singleLine = false,
                )

                // Attachment preview strip if present
                if (attachments.isNotEmpty() && onRemoveAttachment != null) {
                    Row(
                        Modifier
                            .horizontalScroll(rememberScrollState())
                            .padding(horizontal = 14.dp, vertical = 6.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        attachments.forEachIndexed { i, a -> AttachmentChip(a) { onRemoveAttachment(i) } }
                    }
                }

                // Bottom action row right above keyboard: optional attach icons on left, prominent Send button on right
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 14.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (onPickPhoto != null) {
                            IconButton(onClick = onPickPhoto) {
                                Icon(Icons.Outlined.Image, "Attach photo", tint = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                        if (onPickFile != null) {
                            IconButton(onClick = onPickFile) {
                                Icon(Icons.Outlined.AttachFile, "Attach file", tint = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }
                    Box(
                        modifier = Modifier
                            .size(46.dp)
                            .clip(CircleShape)
                            .background(if (canSend) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.surfaceContainerHighest)
                            .clickable(enabled = canSend, onClick = onSend)
                            .testTag("expanded_composer_send_btn"),
                        contentAlignment = Alignment.Center,
                    ) {
                        Icon(
                            Icons.Rounded.ArrowUpward,
                            contentDescription = "Send",
                            tint = if (canSend) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun Suggestions(content: androidx.compose.foundation.lazy.LazyListScope.() -> Unit) {
    Surface(color = MaterialTheme.colorScheme.surfaceContainer) {
        LazyColumn(Modifier.fillMaxWidth().heightIn(max = 260.dp), content = content)
    }
}

@Composable
private fun SuggestionRow(icon: ImageVector, title: String, sub: String?, onClick: () -> Unit) {
    Row(Modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 14.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        Icon(icon, null, Modifier.size(18.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
        Spacer(Modifier.width(10.dp))
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, fontFamily = FontFamily.Monospace, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (!sub.isNullOrBlank()) Text(sub, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
private fun MiniChip(icon: ImageVector, label: String, onClick: () -> Unit) {
    Row(
        Modifier.clip(RoundedCornerShape(50)).background(MaterialTheme.colorScheme.surfaceContainerHigh).clickable(onClick = onClick)
            .padding(horizontal = 8.dp, vertical = 5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(icon, null, Modifier.size(14.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
        Spacer(Modifier.width(4.dp))
        Text(label, style = MaterialTheme.typography.labelMedium, maxLines = 1)
    }
}
