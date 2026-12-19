package io.github.sidd065.agentcompanion

import android.content.Context
import androidx.compose.runtime.mutableStateMapOf
import io.github.sidd065.agentcompanion.core.CAP_DRAFTS_SYNC
import io.github.sidd065.agentcompanion.core.CAP_NOTES_SYNC
import io.github.sidd065.agentcompanion.core.SessionNote
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.core.SyncedTexts
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.chat.Drafts
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

/**
 * What the user writes for themselves in a thread, the same on all their devices: the message they have not
 * sent yet, and their notes on the thread. This is where the app's pieces meet for it: the texts on this
 * device (the composer's, [Drafts]; the notes, kept here and saved in the settings), every paired computer
 * (which keeps the text and says when it changes), and the rules for what goes where ([SyncedTexts]).
 *
 * A computer with an older daemon keeps no such text: for its threads everything stays on this device, as it
 * always did. Everything here runs on the main thread.
 */
class SyncedTextHub(private val graph: AppGraph) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    /** The name this app goes by with the daemons, made up once: by it a daemon tells whose change one was. */
    val origin: String by lazy {
        val sp = graph.app.getSharedPreferences("agentc.sync", Context.MODE_PRIVATE)
        sp.getString("origin", null) ?: ("android-" + (1..12).map { "0123456789abcdef".random() }.joinToString("")).also {
            sp.edit().putString("origin", it).apply()
        }
    }

    // ---- notes ----

    /** Notes by "host:session". Changed here first and saved in the settings after, so that what was just typed is what is read. */
    private val notes = mutableStateMapOf<String, SessionNote>()
    private var notesLoaded = false
    private fun noteKey(hostId: String, sessionId: String) = "${hostId.trim()}:${sessionId.trim()}"

    /** The notes on a thread, or null when there are none. (Read in a composition, it follows changes.) */
    fun note(hostId: String, sessionId: String): SessionNote? = notes[noteKey(hostId, sessionId)]?.takeIf { it.text.isNotBlank() }

    /** The user changed the notes on a thread. */
    fun setNote(hostId: String, sessionId: String, text: String) {
        putNote(hostId, sessionId, text, keepAgreed = true)
        hosts[hostId]?.notes?.edited(sessionId)
    }

    private fun putNote(hostId: String, sessionId: String, text: String, keepAgreed: Boolean) {
        val key = noteKey(hostId, sessionId)
        val cur = notes[key]
        if (text.isBlank()) {
            // (Notes that are empty are not kept at all, except for what was agreed about them.)
            if (cur?.synced != null && keepAgreed) notes[key] = SessionNote("", System.currentTimeMillis(), cur.synced) else notes.remove(key)
        } else {
            notes[key] = SessionNote(text, System.currentTimeMillis(), if (keepAgreed) cur?.synced else text)
        }
        saveNotes()
    }

    private fun saveNotes() {
        val snapshot = notes.toMap()
        graph.scope.launch { graph.prefs.update { it.copy(sessionNotes = snapshot) } }
    }

    // ---- one computer ----

    private inner class Host(val conn: HostConnection) {
        val hostId = conn.config.id
        val seen = HashMap<String, String>()
        var job: Job? = null

        val drafts = SyncedTexts(scope, object : SyncedTexts.Port {
            override fun canSync() = conn.hasCapability(CAP_DRAFTS_SYNC)
            override suspend fun push(sessionId: String, text: String) {
                conn.rpc.call("session.draft.set", buildJsonObject { put("id", sessionId); put("draft", text); put("origin", origin) })
            }

            override fun read(sessionId: String): SyncedTexts.Local {
                val st = Drafts.peek(hostId, sessionId) ?: return SyncedTexts.Local("", 0, null)
                return SyncedTexts.Local(st.value.text, st.editedAt, st.synced)
            }

            override fun replace(sessionId: String, text: String) = Drafts.of(hostId, sessionId).setText(text)
            override fun agreed(sessionId: String, text: String) {
                // (A thread nothing was ever written in on this device needs no memory of having agreed on nothing.)
                val st = if (text.isEmpty()) Drafts.peek(hostId, sessionId) else Drafts.of(hostId, sessionId)
                st?.synced = text
            }
        })

        val notes = SyncedTexts(scope, object : SyncedTexts.Port {
            override fun canSync() = conn.hasCapability(CAP_NOTES_SYNC)
            override suspend fun push(sessionId: String, text: String) {
                conn.rpc.call("session.note.set", buildJsonObject { put("id", sessionId); put("note", text); put("origin", origin) })
            }

            override fun read(sessionId: String): SyncedTexts.Local {
                val n = this@SyncedTextHub.notes[noteKey(hostId, sessionId)] ?: return SyncedTexts.Local("", 0, null)
                return SyncedTexts.Local(n.text, n.updatedAt, n.synced)
            }

            override fun replace(sessionId: String, text: String) = putNote(hostId, sessionId, text, keepAgreed = false)
            override fun agreed(sessionId: String, text: String) {
                val key = noteKey(hostId, sessionId)
                val cur = this@SyncedTextHub.notes[key]
                if (cur == null) {
                    if (text.isNotEmpty()) return // nothing here to remember it for
                    return
                }
                if (cur.synced == text) return
                this@SyncedTextHub.notes[key] = cur.copy(synced = text)
                saveNotes()
            }
        }, delayMs = 800)

        /** What the computer says its threads hold: looked at for every thread whose text or time is new. */
        fun heard(list: List<SessionSummary>) {
            if (conn.rpc.state.value !is ConnState.Connected) return
            for (s in list) {
                val d = "${s.draftAt}\u0000${s.draft.orEmpty()}"
                if (seen.put("d" + s.id, d) != d) drafts.remote(s.id, s.draft.orEmpty(), s.draftAt)
                val n = "${s.noteAt}\u0000${s.note.orEmpty()}"
                if (seen.put("n" + s.id, n) != n) notes.remote(s.id, s.note.orEmpty(), s.noteAt)
            }
        }
    }

    private val hosts = HashMap<String, Host>()

    init {
        Drafts.onEdit = { hostId, sessionId -> hosts[hostId]?.drafts?.edited(sessionId) }
        scope.launch {
            // The notes saved on this device, before anything is compared with a computer.
            graph.prefs.flow.first().sessionNotes.forEach { (k, v) -> if (!notes.containsKey(k)) notes[k] = v }
            notesLoaded = true
            graph.connections.collect { list ->
                val now = list.associateBy { it.config.id }
                for (id in hosts.keys.toList()) {
                    if (hosts[id]?.conn !== now[id]) hosts.remove(id)?.job?.cancel()
                }
                for (c in list) {
                    if (hosts.containsKey(c.config.id)) continue
                    val h = Host(c)
                    hosts[c.config.id] = h
                    h.job = scope.launch {
                        launch { c.sessions.collect { h.heard(it) } }
                        launch {
                            c.rpc.state.collect { st ->
                                // A computer that was out of reach is compared with afresh when it is back.
                                if (st is ConnState.Connected) h.heard(c.sessions.value) else h.seen.clear()
                            }
                        }
                        // Its word on what it can do arrives with the connection: look again when it has.
                        launch { c.hello.collect { h.seen.clear(); h.heard(c.sessions.value) } }
                    }
                }
            }
        }
        // Leaving the app: what was typed a moment ago goes to its computer now.
        scope.launch { graph.foreground.collect { if (!it) flush() } }
    }

    /** Sends what waits, now: for one thread's unsent message, or for everything. */
    fun flush(hostId: String? = null, sessionId: String? = null) {
        for (h in hosts.values) {
            if (hostId != null && h.hostId != hostId) continue
            h.drafts.flush(sessionId)
            if (sessionId == null) h.notes.flush()
        }
    }

    /**
     * Sends what waits for one thread, its unsent message and its notes, and returns once its computer has them
     * (or they could not be handed over): before the thread is deleted, so that the computer keeps them with it.
     */
    suspend fun settle(hostId: String, sessionId: String) = withContext(Dispatchers.Main.immediate) {
        val h = hosts[hostId] ?: return@withContext
        coroutineScope {
            launch { h.drafts.settle(sessionId) }
            launch { h.notes.settle(sessionId) }
        }
    }

    /** Whether the thread's computer keeps its notes for all the user's devices. */
    fun notesAreShared(hostId: String): Boolean = hosts[hostId]?.conn?.hasCapability(CAP_NOTES_SYNC) == true
}
