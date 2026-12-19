package io.github.sidd065.agentcompanion.net

import android.util.Log
import androidx.compose.runtime.mutableStateListOf
import io.github.sidd065.agentcompanion.core.AgentNotification
import io.github.sidd065.agentcompanion.core.Aside
import io.github.sidd065.agentcompanion.core.AgentProfile
import io.github.sidd065.agentcompanion.core.AppJson
import io.github.sidd065.agentcompanion.core.HostConfig
import io.github.sidd065.agentcompanion.core.Item
import io.github.sidd065.agentcompanion.core.Op
import io.github.sidd065.agentcompanion.core.Proposal
import io.github.sidd065.agentcompanion.core.SessionExtras
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.core.ShareInfo
import io.github.sidd065.agentcompanion.core.TrashList
import io.github.sidd065.agentcompanion.BuildConfig
import io.github.sidd065.agentcompanion.desktop.CAP_DESKTOP
import io.github.sidd065.agentcompanion.desktop.DesktopInfo
import io.github.sidd065.agentcompanion.core.CustomModel
import io.github.sidd065.agentcompanion.core.DeviceKeys
import io.github.sidd065.agentcompanion.core.Project
import io.github.sidd065.agentcompanion.core.ProviderConfig
import io.github.sidd065.agentcompanion.core.ProviderModelsResult
import io.github.sidd065.agentcompanion.core.ProvidersListResult
import io.github.sidd065.agentcompanion.core.Term
import io.github.sidd065.agentcompanion.core.TermScreen
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.longOrNull
import kotlinx.serialization.json.put
import okhttp3.OkHttpClient
import java.util.concurrent.ConcurrentHashMap

fun <T> JsonElement.decode(ser: KSerializer<T>): T = AppJson.decodeFromJsonElement(ser, this)

inline fun params(block: kotlinx.serialization.json.JsonObjectBuilder.() -> Unit): JsonObject = buildJsonObject(block)

/** Everything the app knows about one daemon (one machine). */
class HostConnection(
    val config: HostConfig,
    private val http: OkHttpClient,
    deviceName: String,
    private val onNotifySeq: (hostId: String, seq: Long) -> Unit,
    private val lastNotifSeq: () -> Long,
    private val onConnectedHook: suspend (HostConnection) -> Unit = {},
    val flagsProvider: (agent: String) -> JsonObject? = { null },
    private val keyPairProvider: (HostConfig) -> Noise.KeyPair = DeviceKeys::keyPair,
    private val onHostUrl: (hostId: String, url: String) -> Unit = { _, _ -> },
) {
    // What fails in a call made in passing (a list refreshed after connecting, say) is written down, not thrown
    // on: the connection that call went out on may already be gone, and an exception nobody catches ends the app.
    val scope = CoroutineScope(
        SupervisorJob() + Dispatchers.Default +
            kotlinx.coroutines.CoroutineExceptionHandler { _, e -> Log.w("Host", "${config.label}: ${e.message}") },
    )
    val rpc = RpcClient(config, http, scope, deviceName, keyPairProvider)
    private val deviceName = deviceName

    private val _sessions = MutableStateFlow<List<SessionSummary>>(emptyList())
    val sessions: StateFlow<List<SessionSummary>> = _sessions
    val sessionsLoaded = MutableStateFlow(false)
    private val _terms = MutableStateFlow<List<Term>>(emptyList())
    val terms: StateFlow<List<Term>> = _terms
    private val _hello = MutableStateFlow<JsonObject?>(null)
    val hello: StateFlow<JsonObject?> = _hello
    private val _desktop = MutableStateFlow<DesktopInfo?>(null)
    /** What the computer last said about its graphical desktop: when asked ([refreshDesktop]) or by itself. */
    val desktop: StateFlow<DesktopInfo?> = _desktop
    private val _agents = MutableStateFlow<List<AgentProfile>>(emptyList())
    val agents: StateFlow<List<AgentProfile>> = _agents
    private val _projects = MutableStateFlow<List<Project>>(emptyList())
    val projects: StateFlow<List<Project>> = _projects
    private val _providerModels = MutableStateFlow<Map<String, ProviderModelsResult>>(emptyMap())
    val providerModels: StateFlow<Map<String, ProviderModelsResult>> = _providerModels
    private val _notifications = MutableSharedFlow<AgentNotification>(extraBufferCapacity = 64)
    val notifications: SharedFlow<AgentNotification> = _notifications
    private val _claudeSetupTokenNotices = MutableSharedFlow<String>(extraBufferCapacity = 16)
    val claudeSetupTokenNotices: SharedFlow<String> = _claudeSetupTokenNotices
    /** Goes up when the computer's Claude accounts changed (added, renamed, removed, signed in). */
    private val _claudeAccountsVersion = MutableStateFlow(0)
    val claudeAccountsVersion: StateFlow<Int> = _claudeAccountsVersion
    /** Goes up when what the computer keeps of deleted sessions changed: one was deleted, restored or deleted for good, from any device. */
    private val _trashVersion = MutableStateFlow(0)
    val trashVersion: StateFlow<Int> = _trashVersion

    private val stores = ConcurrentHashMap<String, SessionStore>()

    init {
        scope.launch { rpc.events.collect { ev -> runCatching { onEvent(ev) }.onFailure { Log.w("Host", "event ${ev.name}: $it") } } }
        scope.launch {
            rpc.state.collect { st ->
                if (st is ConnState.Connected) onConnected(st.hello)
            }
        }
    }

    fun start() = rpc.start()
    fun stop() = rpc.stop()
    fun close() {
        rpc.stop()
        scope.cancel()
    }

    fun store(id: String): SessionStore = stores.getOrPut(id) { SessionStore(id, this) }

    private suspend fun onConnected(hello: JsonObject) {
        _hello.value = hello
        hello["agents"]?.let { a -> runCatching { _agents.value = a.decode(ListSerializer(AgentProfile.serializer())) } }
        hello["sessions"]?.let { s ->
            runCatching { _sessions.value = s.decode(ListSerializer(SessionSummary.serializer())) }
            sessionsLoaded.value = true
        }
        for (st in stores.values) {
            st.summaryFrom(_sessions.value.firstOrNull { it.id == st.id })
            if (st.isAttached) st.subscribe()
            if (st.asidesLoaded) scope.launch { runCatching { st.refreshAsides() } }
        }
        _providerModels.value = emptyMap()
        if (_agents.value.any { it.id == "codex" && it.available }) {
            scope.launch { runCatching { fetchProviderModels("codex", refresh = false) } }
        }
        scope.launch { runCatching { refreshTerms() } }
        scope.launch { runCatching { refreshProjects() } }
        scope.launch { runCatching { refreshDesktop() } }
        scope.launch { catchUpNotifications() }
        scope.launch { runCatching { onConnectedHook(this@HostConnection) } }
    }

    private suspend fun catchUpNotifications() {
        val last = lastNotifSeq()
        val res = runCatching { rpc.call("notifications.since", params { put("seq", last) }) }.getOrNull() ?: return
        val list = runCatching { res.decode(ListSerializer(AgentNotification.serializer())) }.getOrNull() ?: return
        if (list.isEmpty()) return
        val maxSeq = list.maxOf { it.seq }
        if (last > 0 && maxSeq >= last) {
            val cutoff = System.currentTimeMillis() - 30 * 60_000
            list.filter { it.seq > last && it.ts > cutoff }.forEach { _notifications.emit(it) }
        }
        onNotifySeq(config.id, maxSeq)
    }

    private suspend fun onEvent(ev: ServerEvent) {
        when (ev.name) {
            "session.changed" -> {
                val s = ev.data.decode(SessionSummary.serializer())
                upsertSession(s)
                stores[s.id]?.let { st -> withContext(Dispatchers.Main) { st.summaryFrom(s) } }
            }
            "session.removed" -> {
                val id = ev.data.jsonObject["id"]?.jsonPrimitive?.content ?: return
                _sessions.value = _sessions.value.filterNot { it.id == id }
            }
            "sessions.invalidate" -> refreshSessions(false)
            "session.snapshot", "session.delta", "session.ops", "session.config", "session.usage" -> {
                val obj = ev.data.jsonObject
                val id = obj["id"]?.jsonPrimitive?.content ?: return
                val st = stores[id] ?: return
                val parsed = SessionStore.parse(ev.name, obj)
                withContext(Dispatchers.Main) { st.apply(parsed) }
                parsed.summary?.let { upsertSession(it) }
            }
            "session.aside" -> {
                val obj = ev.data.jsonObject
                val st = stores[obj["id"]?.jsonPrimitive?.content ?: return] ?: return
                val a = obj["aside"]?.decode(Aside.serializer()) ?: return
                withContext(Dispatchers.Main) { st.onAside(a, fromEvent = true) }
            }
            "session.asides" -> {
                val obj = ev.data.jsonObject
                val st = stores[obj["id"]?.jsonPrimitive?.content ?: return] ?: return
                val list = obj["asides"]?.takeIf { it !is JsonNull }?.decode(ListSerializer(Aside.serializer())) ?: emptyList()
                withContext(Dispatchers.Main) { st.setAsides(list) }
            }
            // Messages that holders of share links wrote and that wait for the owner.
            "session.proposals" -> {
                val obj = ev.data.jsonObject
                val st = stores[obj["id"]?.jsonPrimitive?.content ?: return] ?: return
                val list = obj["proposals"]?.takeIf { it !is JsonNull }?.decode(ListSerializer(Proposal.serializer())) ?: emptyList()
                withContext(Dispatchers.Main) { st.extras.value = st.extras.value.copy(proposals = list) }
            }
            "notify" -> {
                val n = ev.data.decode(AgentNotification.serializer())
                onNotifySeq(config.id, n.seq)
                _notifications.emit(n)
            }
            "host.url" -> {
                val url = ev.data.jsonObject["url"]?.jsonPrimitive?.content
                    ?.takeIf { it.startsWith("https://") || it.startsWith("http://") }
                if (url != null) onHostUrl(config.id, url)
            }
            "terms.changed" -> {
                runCatching { _terms.value = ev.data.decode(ListSerializer(Term.serializer())) }
            }
            "desktop.changed" -> {
                runCatching { _desktop.value = ev.data.decode(DesktopInfo.serializer()) }
            }
            "projects.changed" -> {
                runCatching { _projects.value = ev.data.decode(ListSerializer(Project.serializer())) }
            }
            "providers.changed" -> {
                runCatching { _agents.value = ev.data.decode(ListSerializer(AgentProfile.serializer())) }
                _providerModels.value = emptyMap()
                if (_agents.value.any { it.id == "codex" && it.available }) {
                    scope.launch { runCatching { fetchProviderModels("codex", refresh = false) } }
                }
            }
            "claude.accounts" -> _claudeAccountsVersion.value++
            "trash.changed" -> _trashVersion.value++
            "claude.setupToken" -> {
                val obj = runCatching { ev.data.jsonObject }.getOrNull()
                val msg = obj?.get("message")?.jsonPrimitive?.contentOrNull?.takeIf { it.isNotBlank() }
                if (msg != null) _claudeSetupTokenNotices.emit(msg)
            }
        }
    }

    private fun upsertSession(s: SessionSummary) {
        val cur = _sessions.value
        val i = cur.indexOfFirst { it.id == s.id }
        _sessions.value = if (i >= 0) cur.toMutableList().also { it[i] = s } else listOf(s) + cur
    }

    suspend fun refreshSessions(force: Boolean) {
        val res = rpc.call("sessions.list", params { put("force", force) })
        _sessions.value = if (res is JsonNull) emptyList() else res.decode(ListSerializer(SessionSummary.serializer()))
        sessionsLoaded.value = true
    }

    suspend fun refreshTerms() {
        val res = rpc.call("term.list")
        _terms.value = if (res is JsonNull) emptyList() else res.decode(ListSerializer(Term.serializer()))
    }

    /**
     * The terminal's text: the screen and up to [lines] rows above it, with lines the terminal wrapped put back
     * together and hyperlinks kept.
     *
     * Daemons before 0.6.7 return the rows as shown and no size. The width then comes from [knownWidth], the
     * width this phone's own view of the terminal has just set, or else from the terminal list, which can be a
     * few seconds behind after a resize.
     */
    suspend fun captureTerm(termId: String, lines: Int = 2000, knownWidth: Int = 0): TermScreen {
        val sc = rpc.call("term.capture", params {
            put("id", termId); put("lines", lines); put("joined", true); put("escapes", true)
        }, timeoutMs = 30_000).decode(TermScreen.serializer())
        if (sc.width > 0) return sc
        return sc.copy(width = knownWidth.takeIf { it > 0 } ?: _terms.value.firstOrNull { it.id == termId }?.width ?: 0)
    }

    suspend fun refreshProjects() {
        val res = rpc.call("projects.list")
        _projects.value = if (res is JsonNull) emptyList() else res.decode(ListSerializer(Project.serializer()))
    }

    val protocolVersion: Int
        get() = _hello.value?.get("protocolVersion")?.jsonPrimitive?.content?.toIntOrNull() ?: 1

    // ---- share links: a session shown in a browser to someone who is not paired ----

    /** Whether this computer's daemon can make share links (one from before them cannot). */
    val canShare: Boolean get() = hasCapability("share.links")

    /** The links to one session, or all of this computer's when [sessionId] is null. */
    suspend fun shareList(sessionId: String?): List<ShareInfo> =
        // Without a connection this gives up soon: whoever shows the list says that it is not known, and asks again.
        rpc.call("share.list", params { if (sessionId != null) put("sessionId", sessionId) }, connectWaitMs = 4_000).decode(ListSerializer(ShareInfo.serializer()))

    /**
     * Makes a link. [send]: "" its holder reads, "ask" they write and each message waits for the owner, "direct"
     * what they write goes to the agent. [show]: "messages" or "all". [ttlSec]: 0 for a link without an end.
     */
    suspend fun shareCreate(sessionId: String, label: String, send: String, show: String, ttlSec: Long): ShareInfo =
        rpc.call("share.create", params {
            put("sessionId", sessionId); put("label", label); put("prompt", send); put("show", show); put("ttlSec", ttlSec)
        }).decode(ShareInfo.serializer())

    suspend fun shareRevoke(id: String) {
        rpc.call("share.revoke", params { put("id", id) })
    }

    /** Sends a guest's waiting message on to the agent, or discards it. */
    suspend fun shareProposal(sessionId: String, id: String, send: Boolean) {
        rpc.call("share.proposal", params { put("sessionId", sessionId); put("id", id); put("send", send) })
    }

    // ---- deleted sessions, which the computer keeps for a while ("Recently deleted") ----

    /** Whether this computer keeps a deleted session for a while, so that it can be restored (one from before cannot). */
    val canRestoreDeleted: Boolean get() = hasCapability(CAP_TRASH)

    suspend fun trashList(): TrashList = rpc.call("trash.list").decode(TrashList.serializer())

    /**
     * Puts a deleted session back where it was. The computer then tells every app that its list changed; the
     * session is returned when agentc kept it itself (one it only listed from the agent's history comes back there).
     */
    suspend fun trashRestore(id: String): SessionSummary? =
        rpc.call("trash.restore", params { put("id", id) }).jsonObject["session"]
            ?.takeIf { it !is JsonNull }
            ?.let { runCatching { it.decode(SessionSummary.serializer()) }.getOrNull() }

    /** Deletes one session in Recently deleted for good, or all of them when [id] is null. Returns how many went. */
    suspend fun trashPurge(id: String?): Int =
        rpc.call("trash.purge", params { if (id == null) put("all", true) else put("id", id) }).jsonObject["purged"]?.jsonPrimitive?.intOrNull ?: 0

    /** Asks the computer about its desktop. Null from a daemon that knows nothing of desktops. */
    suspend fun refreshDesktop(): DesktopInfo? {
        if (!hasCapability(CAP_DESKTOP)) {
            _desktop.value = null
            return null
        }
        val info = rpc.call("desktop.info", timeoutMs = 20_000).decode(DesktopInfo.serializer())
        _desktop.value = info
        return info
    }

    fun hasCapability(cap: String): Boolean {
        val arr = _hello.value?.get("capabilities") as? kotlinx.serialization.json.JsonArray ?: return false
        return arr.any { it.jsonPrimitive.content == cap }
    }

    val openRouterConfigured: Boolean
        get() = _hello.value?.get("openRouterConfigured")?.jsonPrimitive?.booleanOrNull == true ||
            _providerModels.value["codex"]?.openRouterConfigured == true

    fun agentHasFeature(agent: String?, feature: String): Boolean {
        val id = agent?.ifBlank { "agy" } ?: "agy"
        val profile = _agents.value.firstOrNull { it.id == id }
        if (profile != null && profile.features.isNotEmpty()) {
            return feature in profile.features
        }
        return when (id) {
            "agy" -> feature in setOf("fork", "rewind", "terminal", "modes", "effort")
            "claude" -> feature in setOf("fork", "rewind", "terminal", "steer", "asides", "sideQuestion", "effort", "modes")
            "codex" -> feature in setOf(
                "fork", "rewind", "terminal", "steer", "asides", "sideQuestion",
                "effort", "modes", "openrouter", "customModels", "thinking", "diffs",
                "permissions", "questions", "plans",
            )
            else -> false
        }
    }

    suspend fun fetchProviderModels(provider: String = "codex", refresh: Boolean = false): ProviderModelsResult {
        if (!refresh) {
            _providerModels.value[provider]?.takeIf { it.models.isNotEmpty() || it.customModels.isNotEmpty() }?.let { return it }
        }
        val res = rpc.call(
            "providers.models",
            params { put("provider", provider); if (refresh) put("refresh", true) },
            timeoutMs = 60_000,
        ).decode(ProviderModelsResult.serializer())
        _providerModels.value = _providerModels.value + (provider to res)
        return res
    }

    /**
     * Updates customModels (and optional defaultModel) on the daemon via `providers.upsert`
     * while strictly preserving all existing env secrets (`"***"` or `env = null`).
     */
    suspend fun saveProviderCustomModels(
        providerId: String = "codex",
        customModels: List<CustomModel>,
        defaultModel: String? = null,
    ): ProviderModelsResult {
        val list = rpc.call("providers.list").decode(ProvidersListResult.serializer())
        val existing = list.configs.firstOrNull { it.id == providerId }
        val agentProf = list.agents.firstOrNull { it.id == providerId }
        val cleanedCustoms = customModels
            .map { CustomModel(slug = it.slug.trim(), name = it.name.trim()) }
            .filter { it.slug.isNotEmpty() }
            .distinctBy { it.slug }
        val merged = if (existing != null) {
            existing.copy(
                customModels = cleanedCustoms,
                defaultModel = defaultModel ?: existing.defaultModel,
                // CRITICAL: keep existing.env untouched so "***" secret values are preserved by daemon!
            )
        } else {
            ProviderConfig(
                id = providerId,
                name = agentProf?.name?.ifBlank { "Codex" } ?: "Codex",
                driver = agentProf?.driver?.ifBlank { providerId } ?: providerId,
                enabled = true,
                env = null, // null preserves any prior env in providers.go
                defaultModel = defaultModel.orEmpty(),
                customModels = cleanedCustoms,
                builtin = agentProf?.builtin ?: (providerId == "codex"),
                features = agentProf?.features.orEmpty(),
            )
        }
        val payload = AppJson.encodeToJsonElement(ProviderConfig.serializer(), merged).jsonObject
        rpc.call("providers.upsert", payload)
        _providerModels.value = _providerModels.value - providerId
        return fetchProviderModels(providerId, refresh = false)
    }

    fun session(id: String): SessionSummary? = _sessions.value.firstOrNull { it.id == id }

    // ---- encrypted side channels & file transfer (all inside the secure channel) ----

    /** Opens another encrypted connection (used for terminals). */
    fun openSocket(hello: JsonObject, listener: SecureSocket.Listener): SecureSocket {
        val full = buildJsonObject {
            put("v", 1); put("name", deviceName); put("platform", "android"); put("app", BuildConfig.VERSION_NAME)
            hello.forEach { (k, v) -> put(k, v) }
        }
        return SecureSocket(http, config.url, DeviceKeys.unb64url(config.hostKey), keyPairProvider(config), full, listener).also { it.connect() }
    }

    /** Streams a remote file into [out] in 1 MiB chunks; returns the size. */
    suspend fun download(path: String, out: java.io.OutputStream, onProgress: (done: Long, total: Long) -> Unit = { _, _ -> }): Long =
        readChunks("fs.download", "path", path, out, onProgress)

    suspend fun readFileBytes(path: String, max: Long = 64L shl 20): ByteArray {
        val bos = java.io.ByteArrayOutputStream()
        val size = download(path, bos) { done, _ -> if (done > max) throw RpcException("file is too large to preview") }
        if (size > max) throw RpcException("file is too large to preview")
        return bos.toByteArray()
    }

    suspend fun readAttachment(ref: String): ByteArray {
        val bos = java.io.ByteArrayOutputStream()
        readChunks("attachment.read", "ref", ref, bos) { _, _ -> }
        return bos.toByteArray()
    }

    private suspend fun readChunks(method: String, key: String, value: String, out: java.io.OutputStream, onProgress: (Long, Long) -> Unit): Long =
        ChunkTransfer.readChunks(out = out, onProgress = onProgress) { offset, length ->
            rpc.call(method, params { put(key, value); put("offset", offset); put("length", length) }, timeoutMs = 120_000).jsonObject
        }

    /** Uploads [input] to [path] in chunks (atomic: the file appears when complete). */
    /**
     * Sends a file in pieces. When the connection drops under it (the phone cut the network of the app while it
     * was in the background, a network change) it waits for the computer to be back, up to
     * [UPLOAD_RECONNECT_WAIT_MS], and goes on where it was: the computer keeps a started upload for 15 minutes.
     */
    suspend fun upload(path: String, input: java.io.InputStream, overwrite: Boolean, onProgress: (Long) -> Unit = {}): JsonObject {
        val id = persist { wait ->
            rpc.call("fs.uploadStart", params { put("path", path); put("overwrite", overwrite); put("mkdirs", true) }, connectWaitMs = wait)
        }.jsonObject["id"]!!.jsonPrimitive.content
        try {
            val buf = ByteArray(512 * 1024)
            var off = 0L
            while (true) {
                var n = 0
                while (n < buf.size) {
                    val r = input.read(buf, n, buf.size - n)
                    if (r < 0) break
                    n += r
                }
                if (n == 0) break
                val data = android.util.Base64.encodeToString(buf, 0, n, android.util.Base64.NO_WRAP)
                val at = off
                persist(
                    // The computer takes the bytes in order only: sent again a piece it has, it says so. That piece
                    // had arrived before the connection went.
                    again = { e -> if (e.message?.contains("unexpected offset") == true) JsonNull else null },
                ) { wait -> rpc.call("fs.uploadChunk", params { put("id", id); put("offset", at); put("data", data) }, connectWaitMs = wait) }
                off += n
                onProgress(off)
                if (n < buf.size) break
            }
            val sent = off
            return persist(
                // Finished just before the connection went, the computer no longer knows the upload: the file tells.
                again = again@{ e ->
                    if (e.message?.contains("not found") != true) return@again null
                    val st = runCatching { rpc.call("fs.stat", params { put("path", path) }, timeoutMs = 15_000, connectWaitMs = 30_000) }.getOrNull()
                    val size = (st as? JsonObject)?.get("size")?.jsonPrimitive?.longOrNull
                    if (size == sent) buildJsonObject { put("bytes", sent) } else null
                },
            ) { wait -> rpc.call("fs.uploadFinish", params { put("id", id) }, connectWaitMs = wait) }.jsonObject
        } catch (e: Exception) {
            // Also when the upload was cancelled: the daemon is told, in a coroutine that is not cancelled itself.
            withContext(kotlinx.coroutines.NonCancellable) {
                runCatching { rpc.call("fs.uploadAbort", params { put("id", id) }, timeoutMs = 10_000, connectWaitMs = 2_000) }
            }
            throw e
        }
    }

    /**
     * Makes a call, and makes it again when the connection failed under it (not when the computer said no),
     * waiting for the computer to be back. [again] is told the error the computer gave to a call made again, and
     * returns a result when that means it had been done before the connection went.
     */
    private suspend fun persist(again: (suspend (RpcException) -> JsonElement?)? = null, call: suspend (connectWaitMs: Long) -> JsonElement): JsonElement {
        var firstFailure = 0L
        var tries = 0
        while (true) {
            try {
                return call(if (tries == 0) 15_000L else UPLOAD_RECONNECT_WAIT_MS)
            } catch (e: RpcException) {
                if (e.remote) {
                    if (tries > 0 && again != null) again(e)?.let { return it }
                    throw e
                }
                if (firstFailure == 0L) firstFailure = System.currentTimeMillis()
                if (tries >= 50 || System.currentTimeMillis() - firstFailure > UPLOAD_RECONNECT_WAIT_MS) throw e
                tries++
            }
        }
    }

    companion object {
        /** How long an upload waits for its computer when the connection drops under it. */
        const val UPLOAD_RECONNECT_WAIT_MS = 5 * 60_000L
    }
}

/** The follow-up context agentc adds itself (see asidePrompt in the daemon), for older versions. */
internal fun legacyAsidePrompt(list: List<Aside>, question: String, followUp: String?): String {
    val chain = ArrayList<Aside>()
    var cur = followUp
    while (!cur.isNullOrEmpty() && chain.size < 6) {
        val prev = list.firstOrNull { it.id == cur && it.state == "done" } ?: break
        chain.add(0, prev)
        cur = prev.followUp
    }
    if (chain.isEmpty()) return question
    return buildString {
        append("This continues an earlier side conversation about this session:\n")
        chain.forEach { append("\nQuestion: ").append(it.question).append("\n\nYour answer:\n").append(it.answer).append('\n') }
        append("\nFollow-up question: ").append(question)
    }
}

/** Parsed transcript event. */
data class StoreEvent(
    val kind: String,
    val summary: SessionSummary? = null,
    val extras: SessionExtras? = null,
    val seq: Long = 0,
    val items: List<Item>? = null,
    val ops: List<Op>? = null,
    val used: Long = -1,
    val size: Long = -1,
    /** How many items of the thread come before [items] (a snapshot of its latest part). */
    val older: Int = 0,
)

/**
 * The daemon sends a phone only the latest part of a thread (and the parts before it on request), when it can
 * (agentc 0.6.12). A thread of thousands of tool calls is tens of megabytes: sent whole, it took more memory to
 * read than the app has, and the app was closed by the system.
 */
const val CAP_SESSION_WINDOW = "session.window"

/**
 * A deleted session goes to Recently deleted on its computer, and can be restored from there for 30 days. A
 * computer without this deletes it for good at once.
 */
const val CAP_TRASH = "trash"

/** Live transcript of one session, mirrored from the daemon. */
class SessionStore(val id: String, private val conn: HostConnection) {
    val items = mutableStateListOf<Item>()
    private val index = HashMap<String, Int>()
    var seq: Long = 0
        private set
    /** How many items of the thread come before the first one held here; fetched with [loadEarlier]. */
    val older = MutableStateFlow(0)
    val loadingEarlier = MutableStateFlow(false)
    val summary = MutableStateFlow<SessionSummary?>(conn.session(id))
    val extras = MutableStateFlow(SessionExtras())
    val loaded = MutableStateFlow(false)
    private var attachCount = 0
    val isAttached: Boolean get() = attachCount > 0

    fun attach() {
        attachCount++
        if (attachCount == 1) subscribe()
    }

    fun detach() {
        attachCount = (attachCount - 1).coerceAtLeast(0)
        if (attachCount == 0) {
            conn.scope.launch { runCatching { conn.rpc.call("session.unsubscribe", params { put("id", id) }) } }
        }
    }

    fun subscribe() {
        val since = if (loaded.value) seq else 0L
        conn.scope.launch {
            runCatching {
                conn.rpc.call("session.subscribe", params {
                    put("id", id); put("since", since)
                    if (conn.hasCapability(CAP_SESSION_WINDOW)) put("tail", WINDOW)
                    summary.value?.agent?.takeIf { it.isNotBlank() }
                        ?.let { conn.flagsProvider(it) }
                        ?.takeIf { it.isNotEmpty() }
                        ?.let { put("flags", it) }
                })
            }
                .onFailure { Log.w("SessionStore", "subscribe $id: ${it.message}") }
        }
    }

    fun summaryFrom(s: SessionSummary?) {
        if (s != null) summary.value = s
    }

    private fun reindex() {
        index.clear()
        items.forEachIndexed { i, it -> index[it.id] = i }
    }

    fun apply(ev: StoreEvent) {
        ev.summary?.let { summary.value = it }
        ev.extras?.let { extras.value = it }
        when (ev.kind) {
            "session.snapshot" -> {
                items.clear()
                items.addAll(ev.items.orEmpty())
                reindex()
                older.value = ev.older
                seq = ev.seq
                loaded.value = true
            }
            "session.delta", "session.ops" -> {
                var resync = false
                for (op in ev.ops.orEmpty()) {
                    if (op.seq != 0L && op.seq <= seq) continue
                    if (op.seq != 0L) seq = op.seq
                    when (op.op) {
                        "add" -> op.item?.let { item ->
                            val i = index[item.id]
                            if (i != null) items[i] = item else {
                                index[item.id] = items.size
                                items.add(item)
                            }
                        }
                        "set" -> op.item?.let { item ->
                            val i = index[item.id]
                            if (i != null) {
                                items[i] = item
                            } else if (older.value == 0) {
                                index[item.id] = items.size
                                items.add(item)
                            }
                            // (With earlier items not held, an unknown one is one of them: it changed where this
                            // phone does not show it, and comes as it is now when those are fetched.)
                        }
                        "append" -> {
                            val i = op.id?.let { index[it] }
                            if (i == null) resync = true else {
                                val cur = items[i]
                                items[i] = cur.copy(text = (cur.text ?: "") + (op.text ?: ""), seq = op.seq)
                            }
                        }
                        "remove" -> op.id?.let { rid ->
                            index[rid]?.let { items.removeAt(it); reindex() }
                        }
                        "reset" -> {
                            items.clear()
                            items.addAll(op.items.orEmpty())
                            reindex()
                            older.value = op.older
                        }
                    }
                }
                if (ev.kind == "session.delta") {
                    seq = maxOf(seq, ev.seq)
                    loaded.value = true
                }
                if (resync) {
                    loaded.value = false
                    seq = 0
                    subscribe()
                }
            }
            "session.usage" -> {
                summary.value = summary.value?.copy(contextUsed = ev.used, contextSize = ev.size)
            }
        }
    }

    fun itemIndex(itemId: String): Int = index[itemId] ?: -1

    /**
     * Fetches the part of the thread before the items held (up to [WINDOW] items, fewer when they are large).
     * Returns false when there is nothing to fetch or a fetch is under way.
     */
    suspend fun loadEarlier(): Boolean {
        if (older.value <= 0 || !loadingEarlier.compareAndSet(false, true)) return false
        try {
            val first = withContext(Dispatchers.Main) { items.firstOrNull()?.id } ?: return false
            val res = try {
                conn.rpc.call("session.items", params { put("id", id); put("before", first); put("limit", WINDOW) }).jsonObject
            } catch (e: RpcException) {
                // The daemon no longer has that item (the thread was replaced meanwhile): start again from its end.
                if (e.remote) withContext(Dispatchers.Main) { loaded.value = false; seq = 0; subscribe() }
                throw e
            }
            val page = res["items"]?.takeIf { it !is JsonNull }?.decode(itemsSer) ?: emptyList()
            val left = res["older"]?.jsonPrimitive?.intOrNull ?: 0
            withContext(Dispatchers.Main) {
                // Unless the thread was replaced while this page was on its way.
                if (items.firstOrNull()?.id == first) {
                    items.addAll(0, page.filter { it.id !in index })
                    reindex()
                    older.value = left
                }
            }
            return true
        } finally {
            loadingEarlier.value = false
        }
    }

    // ---- side questions (/btw) ----

    /** Side questions, oldest first. agentc keeps them; older versions only answer, so they live here. */
    val asides = MutableStateFlow<List<Aside>>(emptyList())
    /** A side answer that arrived while the side questions screen wasn't open. */
    val unseenAside = MutableStateFlow<Aside?>(null)
    /** How many side question screens are open for this session. */
    var asideViewers = 0
    var asidesLoaded = false
        private set
    private val keepsAsides: Boolean
        get() {
            val agent = summary.value?.agent?.ifBlank { "agy" } ?: "agy"
            val prof = conn.agents.value.firstOrNull { it.id == agent }
            return if (prof != null) "asides" in prof.features else agent == "codex"
        }
    private val isClaude: Boolean get() = summary.value?.isClaude == true
    private val isCodex: Boolean get() = summary.value?.agent == "codex"
    val sideQuestions: Boolean get() = keepsAsides || isClaude || isCodex

    fun onAside(a: Aside, fromEvent: Boolean = false) {
        val cur = asides.value
        val i = cur.indexOfFirst { it.id == a.id }
        val wasPending = i >= 0 && cur[i].state == "pending"
        asides.value = if (i >= 0) cur.toMutableList().also { it[i] = a } else cur + a
        if (fromEvent && a.state != "pending" && (wasPending || i < 0) && asideViewers == 0) unseenAside.value = a
    }

    fun setAsides(list: List<Aside>) {
        asides.value = list
        unseenAside.value = unseenAside.value?.takeIf { u -> list.any { it.id == u.id } }
    }

    suspend fun refreshAsides() {
        if (!keepsAsides) return
        val list = conn.rpc.call("session.asides", params { put("id", id) }).decode(ListSerializer(Aside.serializer()))
        asidesLoaded = true
        withContext(Dispatchers.Main) { setAsides(list) }
    }

    /** Asks a side question; the answer arrives later (see [asides]). */
    suspend fun askAside(question: String, followUp: String? = null) {
        if (keepsAsides) {
            val a = conn.rpc.call("session.aside", params {
                put("id", id); put("question", question)
                if (!followUp.isNullOrEmpty()) put("followUp", followUp)
            }).decode(Aside.serializer())
            withContext(Dispatchers.Main) { onAside(a) }
            return
        }
        // agentc 0.3.0: answer directly; the result stays on this phone.
        val label = summary.value?.agentLabel ?: "this agent"
        if (!isClaude && !isCodex) throw RpcException("Side questions for $label need agentc 0.3.2 or newer on this computer")
        if (isCodex) {
            val a = conn.rpc.call("session.aside", params {
                put("id", id); put("question", question)
                if (!followUp.isNullOrEmpty()) put("followUp", followUp)
            }).decode(Aside.serializer())
            withContext(Dispatchers.Main) { onAside(a) }
            return
        }
        if (asides.value.any { it.state == "pending" }) throw RpcException("$label is still answering the previous side question")
        val a = Aside("local-" + System.nanoTime(), question, ts = System.currentTimeMillis(), followUp = followUp.orEmpty())
        withContext(Dispatchers.Main) { onAside(a) }
        conn.scope.launch {
            val done = runCatching {
                conn.rpc.call("session.control", params {
                    put("id", id); put("subtype", "side_question")
                    put("params", params { put("question", legacyAsidePrompt(asides.value, question, followUp)) })
                }, timeoutMs = 300_000).jsonObject["response"]?.jsonPrimitive?.content?.takeIf { it.isNotBlank() } ?: throw RpcException("$label returned no answer")
            }.fold({ a.copy(state = "done", answer = it, doneTs = System.currentTimeMillis()) },
                { a.copy(state = "failed", error = it.message ?: "failed", doneTs = System.currentTimeMillis()) })
            withContext(Dispatchers.Main) { onAside(done, fromEvent = true) }
        }
    }

    /** Deletes one side question, or every answered one when [asideId] is null. */
    suspend fun deleteAside(asideId: String?) {
        val keep = asides.value.filterNot { if (asideId == null) it.state != "pending" else it.id == asideId }
        if (keepsAsides && asideId?.startsWith("local-") != true) {
            conn.rpc.call("session.asideDelete", params { put("id", id); put("asideId", asideId ?: "") })
        }
        withContext(Dispatchers.Main) { setAsides(keep) }
    }

    companion object {
        private val itemsSer = ListSerializer(Item.serializer())
        private val opsSer = ListSerializer(Op.serializer())

        /** How many items a phone asks for at a time (the daemon also keeps them to a few megabytes). */
        const val WINDOW = 400

        fun parse(name: String, obj: JsonObject): StoreEvent {
            val sess = obj["session"]?.takeIf { it !is JsonNull }
            val summary = sess?.let { runCatching { it.decode(SessionSummary.serializer()) }.getOrNull() }
            val extras = sess?.let { runCatching { it.decode(SessionExtras.serializer()) }.getOrNull() }
            return when (name) {
                "session.snapshot" -> StoreEvent(name, summary, extras, obj["seq"]?.jsonPrimitive?.longOrNull ?: 0,
                    items = obj["items"]?.takeIf { it !is JsonNull }?.decode(itemsSer) ?: emptyList(),
                    older = obj["older"]?.jsonPrimitive?.intOrNull ?: 0)
                "session.delta" -> StoreEvent(name, summary, extras, obj["seq"]?.jsonPrimitive?.longOrNull ?: 0,
                    ops = obj["ops"]?.takeIf { it !is JsonNull }?.decode(opsSer) ?: emptyList())
                "session.ops" -> StoreEvent(name, ops = obj["ops"]?.takeIf { it !is JsonNull }?.decode(opsSer) ?: emptyList())
                "session.usage" -> StoreEvent(name, used = obj["used"]?.jsonPrimitive?.longOrNull ?: 0, size = obj["size"]?.jsonPrimitive?.longOrNull ?: 0)
                else -> StoreEvent(name, summary, extras)
            }
        }
    }
}

@Suppress("unused")
private fun JsonElement.arr() = jsonArray
