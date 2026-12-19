package io.github.sidd065.agentcompanion.core

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement

val AppJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    encodeDefaults = true
    isLenient = true
    coerceInputValues = true
}

@Serializable
data class HostConfig(
    /** The daemon's host id (derived from its identity key). */
    val id: String,
    val name: String,
    /** Base URL, normally https://<random>.trycloudflare.com (changes when the tunnel restarts). */
    val url: String,
    /** The daemon's static X25519 public key (base64url), learned from the pairing QR code. */
    val hostKey: String,
    /** This phone's key for this host: public half, and the private half wrapped by the Android Keystore. */
    val devicePub: String,
    val devicePrivWrapped: String,
    val deviceId: String = "",
    val fingerprint: String = "",
    val pairedAt: Long = 0,
    val notify: Boolean = true,
) {
    val label: String
        get() = name.ifBlank {
            val stripped = url.removePrefix("https://").removePrefix("http://").substringBefore('/')
            val hostPart = stripped.substringBefore(':')
            val isIpOrLocal = hostPart == "localhost" || hostPart.all { it.isDigit() || it == '.' || it == '[' || it == ']' }
            if (isIpOrLocal) stripped else stripped.substringBefore('.')
        }
}

@Serializable
data class Usage(
    val inputTokens: Long = 0,
    val outputTokens: Long = 0,
    val cachedReadTokens: Long = 0,
    val cachedWriteTokens: Long = 0,
    val thoughtTokens: Long = 0,
    val totalTokens: Long = 0,
    /** Spend reported by the agent (Claude Code), in US dollars. */
    val costUsd: Double = 0.0,
)

@Serializable
data class SessionSummary(
    val id: String,
    val agent: String = "agy",
    val title: String = "",
    val cwd: String = "",
    val state: String = "",
    val live: Boolean = false,
    val known: Boolean = false,
    val attention: String? = null,
    /** Work in this thread was cut off (by a restart, say); the agent is told with the next message (agentc 0.6.8+). */
    val interrupted: Boolean = false,
    val pendingPermissions: Int = 0,
    val queued: Int = 0,
    val model: String? = null,
    val modelName: String? = null,
    val mode: String? = null,
    val thought: String? = null,
    val skipPermissions: Boolean = true,
    val autoAllowReads: Boolean = false,
    val createdAt: Long = 0,
    val updatedAt: Long = 0,
    val lastText: String? = null,
    val contextUsed: Long = 0,
    val contextSize: Long = 0,
    val usage: Usage = Usage(),
    val turns: Int = 0,
    val archived: Boolean = false,
    val pinned: Boolean = false,
    val forkedFrom: String? = null,
    val origin: String? = null,
    val error: String? = null,
    val pid: Int = 0,
    /** Transient agent status, e.g. "compacting" (Claude Code). */
    val status: String? = null,
    /** Predicted next prompt (Claude Code). */
    val suggestion: String? = null,
    /** Set when another Claude Code process on the computer has this conversation open (its status). */
    val liveElsewhere: String? = null,
    /** When the running turn began (ms); also set for turns the agent started on its own. */
    val turnStart: Long = 0,
    val projectId: String? = null,
    val worktreePath: String? = null,
    val branch: String? = null,
    val settled: Boolean = false,
    val snoozedUntil: Long = 0,
    /**
     * What the user has written for themselves in this thread, kept by its computer for all their devices
     * (core/SyncedTexts.kt): the message they have not sent yet and their notes, each with when it was last
     * changed (the computer's clock, ms) and by which app.
     */
    val draft: String? = null,
    val draftAt: Long = 0,
    val draftBy: String? = null,
    val note: String? = null,
    val noteAt: Long = 0,
    val noteBy: String? = null,
    /**
     * Share links (a session shown in a browser to someone who is not paired): how many lead to this session,
     * in how many browsers it is open through them now, and how many messages their holders wrote that wait
     * for the owner to send them on.
     */
    val shares: Int = 0,
    val viewers: Int = 0,
    val proposalCount: Int = 0,
    val lastCheckpoint: TurnCheckpoint? = null,
    val autoResumeEnabled: Boolean = false,
    val autoResumeAt: Long = 0,
    val autoResumePrompt: String? = null,
    val autoResumePending: String? = null,
    val autoResumeReason: String? = null,
    val rateLimitedUntil: Long = 0,
    val rateLimitType: String? = null,
    val lowPriorityOffer: Boolean = false,
    /** The kind of agent: "claude" for every Claude account (0.6.14 daemons and later), "agy", "codex", "acp". */
    val driver: String? = null,
    /** For a thread of another Claude account than the default one: that account's name. */
    val account: String? = null,
) {
    val busy: Boolean get() = state == "running" || state == "starting" || state == "waiting"
    val needsInput: Boolean get() = !attention.isNullOrEmpty() || state == "waiting"
    /** The thread waits for the user: the agent asked something, or its work was cut off. */
    val needsYou: Boolean get() = needsInput || (interrupted && !busy)
    /** What marks the thread as waiting for the user, for its status dot: the agent's request, or "interrupted". */
    val attentionMark: String? get() = attention?.takeIf { it.isNotEmpty() } ?: if (interrupted && !busy) "interrupted" else null
    val displayTitle: String get() = plainInlineTitle(title).ifBlank { "Untitled conversation" }
    /** Claude Code, with any of its accounts. */
    val isClaude: Boolean get() = agent == "claude" || driver == "claude"
    val isCodex: Boolean get() = agent == "codex"
    /** How the agent is named in messages ("agy", "Claude", "Codex", "Claude (Work)" for another Claude account). */
    val agentLabel: String get() = if (isClaude && agent != "claude" && !account.isNullOrBlank()) "Claude ($account)" else if (isClaude) "Claude" else agentLabel(agent)
    /** The agent whose saved launch flags apply: Claude's for every Claude account. */
    val flagsAgent: String get() = if (isClaude) "claude" else agent
}

/** The agent whose saved launch flags apply to threads of this one: Claude's for every Claude account. */
fun flagsAgentOf(agent: String?, agents: List<AgentProfile>): String? =
    if (agent != null && agent != "claude" && agents.firstOrNull { it.id == agent }?.driver == "claude") "claude" else agent

private val inlineCodeTitleRe = Regex("`+([^`]+)`+")
private val inlineLinkTitleRe = Regex("\\[([^\\]]+)\\]\\([^)]*\\)")
private val inlineEmphTitleRe = Regex("(?<![\\w\\\\])(\\*\\*|__|~~|\\*|_)(?=\\S)(.+?)(?<=\\S)\\1(?!\\w)")

/** Strips raw Markdown marks (backticks, emphasis, headings, links) for clean single-line UI titles. */
fun plainInlineTitle(raw: String): String {
    if (raw.isBlank()) return ""
    var t = raw.lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty()
    t = t.trimStart('#', ' ')
    t = t.replace(inlineCodeTitleRe, "$1").replace(inlineLinkTitleRe, "$1")
    repeat(2) { t = t.replace(inlineEmphTitleRe, "$2") }
    return t.replace(Regex("\\s+"), " ").trim()
}

@Serializable
data class SessionNote(
    val text: String = "",
    val updatedAt: Long = 0L,
    /** The text this device and the thread's computer last had in common (core/SyncedTexts.kt). */
    val synced: String? = null,
)

/** A deleted session that its computer keeps for a while and can put back ("Recently deleted"). */
@Serializable
data class TrashItem(
    val id: String,
    val agent: String = "agy",
    val title: String = "",
    val cwd: String = "",
    /** Its notes when it was deleted. */
    val note: String? = null,
    val updatedAt: Long = 0,
    val deletedAt: Long = 0,
    /** When it is deleted for good. */
    val expiresAt: Long = 0,
    /** The room it takes on the computer, in bytes. */
    val size: Long = 0,
) {
    val displayTitle: String get() = plainInlineTitle(title).ifBlank { "Untitled conversation" }
}

/** What a computer keeps of the sessions deleted on it, the most recently deleted first, and for how many days. */
@Serializable
data class TrashList(val items: List<TrashItem> = emptyList(), val days: Int = 30)

fun agentLabel(agent: String?): String = when {
    agent.isNullOrBlank() || agent == "agy" -> "agy"
    agent == "claude" -> "Claude"
    agent == "codex" -> "Codex"
    else -> agent.replaceFirstChar { it.uppercase() }
}

fun agentProduct(agent: String?): String = when {
    agent.isNullOrBlank() || agent == "agy" -> "agy"
    agent == "claude" -> "Claude Code"
    agent == "codex" -> "Codex / OpenRouter"
    else -> agent.replaceFirstChar { it.uppercase() }
}

@Serializable
data class ModelInfo(val modelId: String, val name: String = "", val description: String? = null)

@Serializable
data class Models(val availableModels: List<ModelInfo> = emptyList(), val currentModelId: String? = null)

@Serializable
data class ModeInfo(val id: String, val name: String = "", val description: String? = null)

@Serializable
data class Modes(val availableModes: List<ModeInfo> = emptyList(), val currentModeId: String? = null)

@Serializable
data class ConfigValue(val value: String, val name: String = "", val description: String? = null)

@Serializable
data class ConfigOption(
    val id: String,
    val name: String = "",
    val category: String? = null,
    val type: String = "select",
    val currentValue: String? = null,
    val options: List<ConfigValue> = emptyList(),
)

@Serializable
data class SlashCommand(val name: String, val description: String = "")

@Serializable
data class SessionExtras(
    val addDirs: List<String> = emptyList(),
    val models: Models? = null,
    val modes: Modes? = null,
    val configOptions: List<ConfigOption> = emptyList(),
    val commands: List<SlashCommand> = emptyList(),
    /** Agent details (Claude Code: plan, version, output style, agents). */
    val info: JsonElement? = null,
    val resumeAt: String? = null,
    val checkpoints: List<TurnCheckpoint> = emptyList(),
    /** Messages that holders of share links wrote and that wait for the owner to send them on. */
    val proposals: List<Proposal> = emptyList(),
)

@Serializable
data class Block(
    val type: String,
    val mime: String? = null,
    val uri: String? = null,
    val name: String? = null,
    val text: String? = null,
)

@Serializable
data class Tool(
    val callId: String,
    val name: String? = null,
    val kind: String? = null,
    val title: String? = null,
    val status: String? = null,
    val locations: JsonElement? = null,
    val input: JsonElement? = null,
    val output: JsonElement? = null,
    val content: JsonElement? = null,
    val startTs: Long = 0,
    val endTs: Long = 0,
)

@Serializable
data class PermOption(val optionId: String, val name: String = "", val kind: String = "")

@Serializable
data class Perm(
    val reqId: String,
    val callId: String? = null,
    val title: String? = null,
    val toolKind: String? = null,
    val options: List<PermOption> = emptyList(),
    val chosen: String? = null,
    /** Claude Code: tool name, request kind (tool|question|plan), its input (questions/plan), reason and the answer given. */
    val tool: String? = null,
    val kind: String? = null,
    val input: JsonElement? = null,
    val reason: String? = null,
    val blockedPath: String? = null,
    val subagent: Boolean = false,
    val answer: JsonElement? = null,
)

@Serializable
data class Turn(
    val turnIndex: Int = 0,
    val stopReason: String = "",
    val usage: Usage? = null,
    val durationMs: Long = 0,
    val error: String? = null,
    val checkpoint: TurnCheckpoint? = null,
    /** Who stopped the turn when it was not the owner: the name on the share link whose holder did. */
    val stoppedBy: String = "",
)

@Serializable
data class Item(
    val id: String,
    val kind: String,
    val seq: Long = 0,
    val ts: Long = 0,
    val text: String? = null,
    val blocks: List<Block>? = null,
    val state: String? = null,
    val tool: Tool? = null,
    val plan: JsonElement? = null,
    val perm: Perm? = null,
    val level: String? = null,
    val turn: Turn? = null,
    val trunc: Boolean = false,
    /** The agent's id for this message (Claude message uuid). */
    val ref: String? = null,
    /** On a message that came through a share link, not from the owner: who the link is for, and which link. */
    val from: String? = null,
    val link: String? = null,
)

@Serializable
data class Op(
    val seq: Long = 0,
    val op: String,
    val id: String? = null,
    val item: Item? = null,
    val text: String? = null,
    val items: List<Item>? = null,
    /** In a reset sent to a phone that holds only the latest part of a thread: how many items come before. */
    val older: Int = 0,
)

@Serializable
data class AgentNotification(
    val id: String = "",
    val seq: Long = 0,
    val sessionId: String? = null,
    val termId: String? = null,
    val kind: String = "",
    val title: String = "",
    val body: String = "",
    val reqId: String? = null,
    val options: List<PermOption> = emptyList(),
    val ts: Long = 0,
)

@Serializable
data class Term(
    val id: String,
    val name: String = "",
    val kind: String = "shell",
    val cwd: String = "",
    val command: String = "",
    val created: Long = 0,
    val attached: Int = 0,
    val width: Int = 0,
    val height: Int = 0,
    val state: String? = null,
    val msg: String? = null,
    val origin: String? = null,
    val conversationId: String? = null,
    val currentCommand: String? = null,
    val dead: Boolean = false,
)

@Serializable
data class FsEntry(
    val name: String,
    val path: String,
    val type: String,
    val size: Long = 0,
    val mtime: Long = 0,
    val mode: String = "",
    val hidden: Boolean = false,
    val target: String? = null,
    val targetType: String? = null,
    val mime: String? = null,
    val children: Int = 0,
) {
    val isDir: Boolean get() = type == "dir" || targetType == "dir"
}

@Serializable
data class FsList(
    val path: String,
    val parent: String = "",
    val entries: List<FsEntry> = emptyList(),
    val gitBranch: String = "",
)

@Serializable
data class ReadResult(
    val path: String,
    val size: Long = 0,
    val mtime: Long = 0,
    val text: String? = null,
    val base64: String? = null,
    val binary: Boolean = false,
    val truncated: Boolean = false,
    val mime: String? = null,
)

@Serializable
data class AgentProfile(
    val id: String,
    val name: String = "",
    val driver: String? = null,
    val command: String = "",
    val version: String? = null,
    val available: Boolean = false,
    val planned: Boolean = false,
    val builtin: Boolean = false,
    val reason: String? = null,
    val features: List<String> = emptyList(),
    /** For Claude Code: which of its accounts this is, as the user named it (0.6.14 daemons and later). */
    val account: String? = null,
) {
    /** A short name: "Claude · Work" for another Claude account, else the name. */
    val shortName: String get() = if (driver == "claude" && !account.isNullOrBlank()) "Claude · $account" else name.ifBlank { id }
}

@Serializable
data class CompleteHit(val path: String, val dir: Boolean = false, val abs: String = "")

@Serializable
data class GitFile(val path: String, val status: String = "", val added: Int = 0, val removed: Int = 0)

@Serializable
data class GitDiff(
    val repo: Boolean = false,
    val root: String? = null,
    val branch: String? = null,
    val files: List<GitFile> = emptyList(),
    val diff: String = "",
    val truncated: Boolean = false,
    // git.show (one commit): what it is.
    val sha: String? = null,
    val subject: String? = null,
)

@Serializable
data class GitCommit(
    val sha: String,
    val short: String = "",
    val subject: String = "",
    val author: String = "",
    val time: Long = 0,
    val files: Int = 0,
    val added: Int = 0,
    val removed: Int = 0,
    /** On this branch but not on its upstream or main: what was added here. */
    val mine: Boolean = false,
)

@Serializable
data class GitLog(
    val repo: Boolean = false,
    val root: String? = null,
    val branch: String? = null,
    val commits: List<GitCommit> = emptyList(),
    /** What the "mine" commits are missing from: the upstream (e.g. origin/main) or main/master. */
    val base: String? = null,
    /** [base] is the branch's upstream, so those commits are unpushed. */
    val upstream: Boolean = false,
)

@Serializable
data class AgentFileDiff(
    val uri: String = "",
    val originalContent: String? = null,
    val modifiedContent: String? = null,
    val isArtifactFile: Boolean = false,
    val hasModelEdited: Boolean = false,
    val truncated: Boolean = false,
)

@Serializable
data class Artifact(val name: String, val path: String, val size: Long = 0, val mtime: Long = 0)

@Serializable
data class CmdResult(
    val args: List<String> = emptyList(),
    val stdout: String = "",
    val stderr: String = "",
    val exitCode: Int = 0,
    val durationMs: Long = 0,
)

@Serializable
data class McpServer(
    val name: String,
    val command: String? = null,
    val args: List<String>? = null,
    val env: Map<String, String>? = null,
    val url: String? = null,
    val headers: Map<String, String>? = null,
    val type: String? = null,
    val disabled: Boolean = false,
)

@Serializable
data class McpList(val servers: List<McpServer> = emptyList(), val path: String = "", val cli: String? = null, val error: String? = null)

@Serializable
data class ConfigFileInfo(
    val name: String,
    val path: String,
    val desc: String = "",
    val exists: Boolean = false,
    val size: Long = 0,
    val dir: Boolean = false,
)

@Serializable
data class SkillInfo(
    val name: String,
    val description: String = "",
    val path: String = "",
    val source: String = "",
    val scope: String = "",
)

@Serializable
data class AgyModel(val id: String, val name: String = "", val default: Boolean = false)

/**
 * agy launch flags chosen on the phone. Saved in app settings and applied to
 * every new chat session (`agy acp …`), agy terminal (`agy …`) and adopted
 * conversation.
 */
@Serializable
data class AgyFlags(
    val skipPermissions: Boolean = true,
    val autoAllowReads: Boolean = false,
    val sandbox: Boolean = false,
    val model: String = "",
    val effort: String = "",
    val mode: String = "",
    val agent: String = "",
    val addDirs: List<String> = emptyList(),
    val disableTelemetry: Boolean = false,
    val includeDefaultCustomizations: Boolean = true,
    val acpExtra: String = "",
    // Terminal (TUI) only
    val project: String = "",
    val newProject: Boolean = false,
    val remoteControl: Boolean = false,
    val remoteAgent: Boolean = false,
    val settingsJson: String = "",
    val tuiExtra: String = "",
) {
    /** Flags for `agy` in a terminal (without --dangerously-skip-permissions, sent separately). */
    fun tuiArgs(): List<String> = buildList {
        if (sandbox) add("--sandbox")
        if (model.isNotBlank()) { add("--model"); add(model.trim()) }
        if (effort.isNotBlank()) { add("--effort"); add(effort.trim()) }
        // The TUI's --mode takes accept-edits|auto|plan; "default" means no flag.
        if (mode.isNotBlank() && mode != "default") { add("--mode"); add(mode.trim()) }
        if (agent.isNotBlank()) { add("--agent"); add(agent.trim()) }
        addDirs.filter { it.isNotBlank() }.forEach { add("--add-dir"); add(it) }
        if (project.isNotBlank()) { add("--project"); add(project.trim()) }
        if (newProject) add("--new-project")
        if (remoteControl) add("--remote-control")
        if (remoteAgent) add("--remote-agent")
        if (settingsJson.isNotBlank()) { add("--settings"); add(settingsJson.trim()) }
        addAll(splitArgs(tuiExtra))
    }

    /**
     * Terminal flags for continuing an existing conversation: only how the process
     * runs. Model, effort, mode, agent and project stay as the conversation has them
     * (matching what the daemon does when a chat session resumes a past conversation).
     */
    fun tuiResumeArgs(): List<String> =
        copy(model = "", effort = "", mode = "", agent = "", project = "", newProject = false, remoteAgent = false).tuiArgs()

    /** Flags for `agy acp` (chat sessions); model/mode/effort are applied over ACP. */
    fun acpArgs(): List<String> = buildList {
        if (skipPermissions) add("--dangerously-skip-permissions")
        if (sandbox) add("--sandbox")
        if (agent.isNotBlank()) { add("--agent"); add(agent.trim()) }
        addDirs.filter { it.isNotBlank() }.forEach { add("--add-dir"); add(it) }
        if (disableTelemetry) add("--disable-telemetry")
        addAll(acpExtraArgs())
    }

    /** ACP flags without a dedicated daemon field. */
    fun acpExtraArgs(): List<String> = buildList {
        if (!includeDefaultCustomizations) add("--include-default-customizations=false")
        addAll(splitArgs(acpExtra))
    }

    fun tuiPreview(): String = (listOf("agy") + (if (skipPermissions) listOf("--dangerously-skip-permissions") else emptyList()) + tuiArgs().map(::shellQuote)).joinToString(" ")

    fun acpPreview(): String = (listOf("agy", "acp") + acpArgs().map(::shellQuote)).joinToString(" ") +
        listOfNotNull(model.takeIf { it.isNotBlank() }?.let { "model=$it" }, effort.takeIf { it.isNotBlank() }?.let { "effort=$it" },
            mode.takeIf { it.isNotBlank() }?.let { "mode=$it" }).joinToString(", ").let { if (it.isEmpty()) "" else "  ($it)" }

    /** JSON for the daemon's session.create / session.open "flags". */
    fun daemonJson(): kotlinx.serialization.json.JsonObject = kotlinx.serialization.json.buildJsonObject {
        put("skipPermissions", kotlinx.serialization.json.JsonPrimitive(skipPermissions))
        if (autoAllowReads) put("autoAllowReads", kotlinx.serialization.json.JsonPrimitive(true))
        put("sandbox", kotlinx.serialization.json.JsonPrimitive(sandbox))
        put("disableTelemetry", kotlinx.serialization.json.JsonPrimitive(disableTelemetry))
        if (agent.isNotBlank()) put("agentName", kotlinx.serialization.json.JsonPrimitive(agent.trim()))
        if (model.isNotBlank()) put("model", kotlinx.serialization.json.JsonPrimitive(model.trim()))
        if (mode.isNotBlank()) put("mode", kotlinx.serialization.json.JsonPrimitive(mode.trim()))
        if (effort.isNotBlank()) put("thought", kotlinx.serialization.json.JsonPrimitive(effort.trim()))
        if (addDirs.isNotEmpty()) put("addDirs", kotlinx.serialization.json.JsonArray(addDirs.map { kotlinx.serialization.json.JsonPrimitive(it) }))
        val extra = acpExtraArgs()
        if (extra.isNotEmpty()) put("extraArgs", kotlinx.serialization.json.JsonArray(extra.map { kotlinx.serialization.json.JsonPrimitive(it) }))
    }
}

/**
 * Claude Code launch flags chosen on the phone. Saved in app settings and
 * applied to every new Claude chat session (`claude -p …` behind the daemon),
 * Claude terminal (`claude …`) and adopted conversation.
 */
@Serializable
data class ClaudeFlags(
    val skipPermissions: Boolean = true,
    val model: String = "",
    val effort: String = "",
    val mode: String = "",
    val agent: String = "",
    val addDirs: List<String> = emptyList(),
    val allowedTools: String = "",
    val disallowedTools: String = "",
    val appendSystemPrompt: String = "",
    val fallbackModel: String = "",
    val maxBudgetUsd: String = "",
    val mcpConfig: String = "",
    val strictMcpConfig: Boolean = false,
    val settingsJson: String = "",
    val extra: String = "",
    // Terminal (TUI) only
    val worktree: Boolean = false,
    val tuiExtra: String = "",
) {
    /** Flags shared by chat sessions and terminals (no model/mode/effort). */
    fun commonArgs(): List<String> = buildList {
        if (allowedTools.isNotBlank()) { add("--allowedTools"); add(allowedTools.trim()) }
        if (disallowedTools.isNotBlank()) { add("--disallowedTools"); add(disallowedTools.trim()) }
        if (appendSystemPrompt.isNotBlank()) { add("--append-system-prompt"); add(appendSystemPrompt.trim()) }
        if (fallbackModel.isNotBlank()) { add("--fallback-model"); add(fallbackModel.trim()) }
        if (mcpConfig.isNotBlank()) { add("--mcp-config"); add(mcpConfig.trim()) }
        if (strictMcpConfig) add("--strict-mcp-config")
        if (settingsJson.isNotBlank()) { add("--settings"); add(settingsJson.trim()) }
    }

    /** Extra flags for chat sessions (the daemon adds the protocol and session flags). */
    fun headlessExtraArgs(): List<String> = buildList {
        addAll(commonArgs())
        maxBudgetUsd.trim().toDoubleOrNull()?.takeIf { it > 0 }?.let { add("--max-budget-usd"); add(maxBudgetUsd.trim()) }
        addAll(splitArgs(extra))
    }

    /** Flags for `claude` in a terminal (skip-permissions is sent separately). */
    fun tuiArgs(): List<String> = buildList {
        if (model.isNotBlank()) { add("--model"); add(model.trim()) }
        if (effort.isNotBlank()) { add("--effort"); add(effort.trim()) }
        if (mode.isNotBlank() && mode != "default") { add("--permission-mode"); add(mode.trim()) }
        if (agent.isNotBlank()) { add("--agent"); add(agent.trim()) }
        addDirs.filter { it.isNotBlank() }.forEach { add("--add-dir"); add(it) }
        addAll(commonArgs())
        if (worktree) add("--worktree")
        addAll(splitArgs(tuiExtra))
    }

    /** Terminal flags for continuing an existing conversation (process options only). */
    fun tuiResumeArgs(): List<String> = copy(model = "", effort = "", mode = "", agent = "", worktree = false).tuiArgs()

    fun tuiPreview(): String = (listOf("claude") + (if (skipPermissions && (mode.isBlank() || mode == "default")) listOf("--dangerously-skip-permissions") else emptyList()) +
        tuiArgs().map(::shellQuote)).joinToString(" ")

    fun headlessPreview(): String {
        val parts = mutableListOf("claude", "-p")
        if (model.isNotBlank()) parts += listOf("--model", model.trim())
        if (effort.isNotBlank()) parts += listOf("--effort", effort.trim())
        if (mode.isNotBlank() && mode != "default") parts += listOf("--permission-mode", mode.trim())
        else if (skipPermissions) parts += "--dangerously-skip-permissions"
        if (agent.isNotBlank()) parts += listOf("--agent", agent.trim())
        addDirs.filter { it.isNotBlank() }.forEach { parts += listOf("--add-dir", it) }
        parts += headlessExtraArgs()
        return parts.joinToString(" ") { if (it == "claude" || it == "-p") it else shellQuote(it) }
    }

    /** JSON for the daemon's session.create / session.open "flags". */
    fun daemonJson(): kotlinx.serialization.json.JsonObject = kotlinx.serialization.json.buildJsonObject {
        put("skipPermissions", kotlinx.serialization.json.JsonPrimitive(skipPermissions))
        if (agent.isNotBlank()) put("agentName", kotlinx.serialization.json.JsonPrimitive(agent.trim()))
        if (model.isNotBlank()) put("model", kotlinx.serialization.json.JsonPrimitive(model.trim()))
        if (mode.isNotBlank()) put("mode", kotlinx.serialization.json.JsonPrimitive(mode.trim()))
        if (effort.isNotBlank()) put("thought", kotlinx.serialization.json.JsonPrimitive(effort.trim()))
        if (addDirs.isNotEmpty()) put("addDirs", kotlinx.serialization.json.JsonArray(addDirs.map { kotlinx.serialization.json.JsonPrimitive(it) }))
        val extra = headlessExtraArgs()
        if (extra.isNotEmpty()) put("extraArgs", kotlinx.serialization.json.JsonArray(extra.map { kotlinx.serialization.json.JsonPrimitive(it) }))
    }
}

/**
 * Codex / OpenRouter launch flags chosen on the phone. Saved in app settings and
 * applied to every new Codex chat session (`codex app-server` behind the daemon),
 * Codex terminal (`codex …`) and resumed conversation.
 */
/**
 * Normalizes a Codex model slug for `codex` TUI `-m <slug>`, matching daemon
 * `codex.NormalizeOpenRouterSlug` + `ResolveProviderAndModel`:
 * - Preserves single-slash OpenRouter router slugs (`"openrouter/free"`, `"openrouter/auto"`,
 *   case-normalizing `"OpenRouter/auto:nitro"` -> `"openrouter/auto:nitro"`).
 * - Normalizes bare trailing-slash `"openrouter/"` / `"OpenRouter/   "` -> `""`.
 * - Strips leading case-insensitive `"openrouter/"` on 2+-slash vendor slugs
 *   (`"OpenRouter/google/gemini-2.5-flash"` -> `"google/gemini-2.5-flash"`).
 * - Strips leading case-insensitive `"openai/"` when `provider` is `"openai"` / `"native"`.
 */
fun normalizeCodexTuiModelSlug(rawModel: String, provider: String = ""): String {
    val s = rawModel.trim()
    if (s.isEmpty()) return ""
    val prefix = "openrouter/"
    var norm = if (s.length >= prefix.length && s.substring(0, prefix.length).equals(prefix, ignoreCase = true)) {
        val rest = s.substring(prefix.length).trim()
        when {
            rest.isEmpty() -> ""
            rest.contains('/') -> rest
            else -> prefix + rest
        }
    } else {
        s
    }
    val fp = provider.trim().lowercase()
    if (fp == "openai" || fp == "native") {
        val oaPrefix = "openai/"
        if (norm.length >= oaPrefix.length && norm.substring(0, oaPrefix.length).equals(oaPrefix, ignoreCase = true)) {
            norm = norm.substring(oaPrefix.length).trim()
        }
    }
    return norm
}

@Serializable
data class CodexFlags(
    val skipPermissions: Boolean = false,
    val model: String = "",
    val effort: String = "",          // "" | "low" | "medium" | "high" | "xhigh"
    val mode: String = "",            // "" | "default" | "plan" | "acceptEdits" | "auto" | "full-access"
    val approvalPolicy: String = "",  // "" | "untrusted" | "on-request" | "never"
    val sandbox: String = "",         // "" | "read-only" | "workspace-write" | "danger-full-access"
    val provider: String = "",        // "" (auto) | "openrouter" | "openai"
    val addDirs: List<String> = emptyList(),
    val extraArgs: String = "",
    val tuiExtra: String = "",
) {
    val effectiveSkipPermissions: Boolean
        get() = skipPermissions || mode.trim() == "full-access" ||
            (approvalPolicy.trim() == "never" && sandbox.trim() == "danger-full-access")

    /** Extra flags for `codex app-server` sessions. */
    fun headlessExtraArgs(): List<String> = splitArgs(extraArgs)

    /**
     * Flags for `codex` TUI in a terminal (note: `--dangerously-bypass-approvals-and-sandbox`
     * is added by the daemon when `skipPermissions` is true and no explicit policy is passed).
     * Verified against `codex-cli 0.172.0`:
     * - Explicit `provider` (`"openai"` / `"openrouter"`) emits `-c model_provider="<provider>"`
     *   (overriding `CodexTermLaunch`'s prepended `-c model_provider="openrouter"` when `"openai"` is chosen).
     * - `-m <slug>` strips leading `openrouter/` unless `provider == "openai"`.
     * - Reasoning effort uses `-c model_reasoning_effort="<effort>"` (no `--effort` CLI flag exists).
     * - `approval_policy = "untrusted"` was removed from `codex-cli 0.172.0` CLI/TUI config parsing,
     *   so both `"on-request"` and `"untrusted"` map to `-a on-request` (`"never"` -> `-a never`).
     */
    fun tuiArgs(): List<String> = buildList {
        val cleanProvider = provider.trim().lowercase()
        when (cleanProvider) {
            "openai", "native" -> { add("-c"); add("model_provider=\"openai\"") }
            "openrouter" -> { add("-c"); add("model_provider=\"openrouter\"") }
        }
        val cleanModel = normalizeCodexTuiModelSlug(model, cleanProvider)
        if (cleanModel.isNotBlank()) { add("-m"); add(cleanModel) }
        if (effort.isNotBlank()) {
            add("-c"); add("model_reasoning_effort=\"${effort.trim()}\"")
        }
        val effSandbox = sandbox.trim().ifBlank {
            when (mode.trim()) {
                "plan" -> "read-only"
                "acceptEdits", "auto" -> "workspace-write"
                "full-access" -> "danger-full-access"
                else -> ""
            }
        }
        val effApproval = approvalPolicy.trim().ifBlank {
            when (mode.trim()) {
                "default", "plan", "acceptEdits" -> "on-request"
                "auto", "full-access" -> "never"
                else -> ""
            }
        }
        if (!effectiveSkipPermissions) {
            if (effSandbox.isNotBlank()) { add("-s"); add(effSandbox) }
            when (effApproval) {
                "on-request", "untrusted" -> { add("-a"); add("on-request") }
                "never" -> { add("-a"); add("never") }
            }
        }
        addDirs.filter { it.isNotBlank() }.forEach { add("--add-dir"); add(it) }
        addAll(splitArgs(extraArgs))
        addAll(splitArgs(tuiExtra))
    }

    /** Terminal flags for continuing an existing Codex conversation (`codex resume <id>`). */
    fun tuiResumeArgs(): List<String> =
        copy(provider = "", model = "", effort = "", mode = "", approvalPolicy = "", sandbox = "").tuiArgs()

    fun tuiPreview(): String = (
        listOf("codex") +
            (if (effectiveSkipPermissions) listOf("--dangerously-bypass-approvals-and-sandbox") else emptyList()) +
            tuiArgs().map(::shellQuote)
        ).joinToString(" ")

    fun headlessPreview(): String {
        val base = (listOf("codex", "app-server") + headlessExtraArgs().map(::shellQuote)).joinToString(" ")
        val meta = listOfNotNull(
            provider.takeIf { it.isNotBlank() }?.let { "provider=${it.trim()}" },
            model.takeIf { it.isNotBlank() }?.let { "model=${it.trim()}" },
            effort.takeIf { it.isNotBlank() }?.let { "effort=${it.trim()}" },
            mode.takeIf { it.isNotBlank() }?.let { "mode=${it.trim()}" },
            approvalPolicy.takeIf { it.isNotBlank() }?.let { "approval=${it.trim()}" },
            sandbox.takeIf { it.isNotBlank() }?.let { "sandbox=${it.trim()}" },
            if (effectiveSkipPermissions) "full-access" else null,
        ).joinToString(", ")
        return if (meta.isEmpty()) base else "$base  ($meta)"
    }

    /**
     * JSON for the daemon's `session.create` / `session.subscribe` `"flags"`.
     * Emits `{}` when completely untouched so daemon/provider defaults apply;
     * explicitly emits `"skipPermissions": false` when a non-bypass mode/policy/sandbox
     * is chosen so daemon `DefaultSkip=true` does NOT override Supervised/Plan into `danger-full-access`.
     */
    fun daemonJson(): kotlinx.serialization.json.JsonObject = kotlinx.serialization.json.buildJsonObject {
        if (effectiveSkipPermissions) {
            put("skipPermissions", kotlinx.serialization.json.JsonPrimitive(true))
        } else if (mode.isNotBlank() || approvalPolicy.isNotBlank() || sandbox.isNotBlank()) {
            put("skipPermissions", kotlinx.serialization.json.JsonPrimitive(false))
        }
        if (provider.isNotBlank()) put("provider", kotlinx.serialization.json.JsonPrimitive(provider.trim()))
        if (model.isNotBlank()) put("model", kotlinx.serialization.json.JsonPrimitive(model.trim()))
        if (mode.isNotBlank()) put("mode", kotlinx.serialization.json.JsonPrimitive(mode.trim()))
        if (effort.isNotBlank()) put("effort", kotlinx.serialization.json.JsonPrimitive(effort.trim()))
        if (approvalPolicy.isNotBlank()) put("approvalPolicy", kotlinx.serialization.json.JsonPrimitive(approvalPolicy.trim()))
        if (sandbox.isNotBlank()) put("sandbox", kotlinx.serialization.json.JsonPrimitive(sandbox.trim()))
        val cleanDirs = addDirs.filter { it.isNotBlank() }
        if (cleanDirs.isNotEmpty()) {
            put("addDirs", kotlinx.serialization.json.JsonArray(cleanDirs.map { kotlinx.serialization.json.JsonPrimitive(it) }))
        }
        val ex = headlessExtraArgs()
        if (ex.isNotEmpty()) {
            put("extraArgs", kotlinx.serialization.json.JsonArray(ex.map { kotlinx.serialization.json.JsonPrimitive(it) }))
        }
    }
}

private val argRe = Regex("""[^\s"']+|"((?:[^"\\]|\\.)*)"|'([^']*)'""")

/** Splits a shell-like argument string (supports '…' and "…" quoting). */
fun splitArgs(s: String): List<String> = argRe.findAll(s.trim()).map { m ->
    when {
        m.value.startsWith("\"") -> m.groupValues[1].replace("\\\"", "\"")
        m.value.startsWith("'") -> m.groupValues[2]
        else -> m.value
    }
}.toList()

fun shellQuote(a: String): String = if (a.isNotEmpty() && a.all { it.isLetterOrDigit() || it in "-_./=:@,+%~" }) a else "'" + a.replace("'", "'\\''") + "'"

/** A side question (/btw) about a Claude conversation: answered from it without becoming part of it. */
@Serializable
data class Aside(
    val id: String,
    val question: String = "",
    val answer: String = "",
    val error: String = "",
    val state: String = "pending", // pending|done|failed
    val ts: Long = 0,
    val doneTs: Long = 0,
    val followUp: String = "",
)
