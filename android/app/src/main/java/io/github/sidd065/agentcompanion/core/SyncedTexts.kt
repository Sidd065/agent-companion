package io.github.sidd065.agentcompanion.core

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Text the user writes for themselves in a thread, the same on all their devices: the message they have not
 * sent yet (begun on the laptop, finished on the phone), and their notes on the thread.
 *
 * The computer the thread runs on keeps the text (daemon/internal/core/synced.go) and tells every app when it
 * changes. This is the app's side of that, for one kind of text on one computer. It decides two things:
 *
 *  - when what was typed here goes to the computer: a moment after the last keystroke, and at once when asked
 *    (leaving the thread, the app going to the background);
 *  - whether what the computer says replaces what is here. It does, unless something typed here is still on
 *    its way (then that will be the last word). After being out of touch, whichever was written last stays.
 *
 * Where the text itself lives is not this class's business: it is handed a [Port] for that. A computer with an
 * older daemon keeps no such text; for its threads nothing is sent and nothing is taken, and the text stays on
 * this device as it always did. (The laptop app's state/textSync.ts is the same thing in its language.)
 *
 * Everything here runs on the thread of [scope] (the main thread in the app).
 */
class SyncedTexts(
    private val scope: CoroutineScope,
    private val port: Port,
    /** How long after the last keystroke the text is sent. */
    private val delayMs: Long = 600,
) {
    data class Local(
        val text: String,
        /** When it was last changed on this device (this device's clock, ms). */
        val editedAt: Long,
        /** The text as this device and the computer last had it in common; null when they never compared. */
        val synced: String?,
    )

    interface Port {
        /** Whether the computer keeps this kind of text for the user's devices. */
        fun canSync(): Boolean

        /** Hands the text to the computer. Throws when it could not be handed over. */
        suspend fun push(sessionId: String, text: String)
        fun read(sessionId: String): Local

        /** Puts another device's text in the place of what is here. */
        fun replace(sessionId: String, text: String)

        /** Remembers the text this device and the computer have in common. */
        fun agreed(sessionId: String, text: String)
    }

    private class Pending {
        var timer: Job? = null
        var sending = false
    }

    private val pending = HashMap<String, Pending>()
    private fun state(sessionId: String) = pending.getOrPut(sessionId) { Pending() }

    /** The text of a thread changed on this device. */
    fun edited(sessionId: String) {
        if (sessionId.isEmpty() || !port.canSync()) return
        val p = state(sessionId)
        val local = port.read(sessionId)
        p.timer?.cancel()
        p.timer = null
        // Nothing the computer does not have: the text was put here by this class, or typed and taken back.
        if (local.synced != null && local.text == local.synced) return
        p.timer = scope.launch {
            delay(delayMs)
            p.timer = null
            send(sessionId)
        }
    }

    /** Sends what waits, now: for one thread, or for all of them. */
    fun flush(sessionId: String? = null) {
        for ((id, p) in pending.entries.toList()) {
            if (p.timer == null || (sessionId != null && id != sessionId)) continue
            p.timer?.cancel()
            p.timer = null
            scope.launch { send(id) }
        }
    }

    /**
     * Sends what waits for one thread now, and returns once its computer has it or it could not be handed over:
     * for a thread about to be deleted, so that what its computer keeps of it is what was last written here.
     * What is on its way already is waited for, a few seconds at most.
     */
    suspend fun settle(sessionId: String) {
        val p = pending[sessionId] ?: return
        var waited = 0L
        while (p.sending && waited < 5_000) {
            delay(25)
            waited += 25
        }
        val timer = p.timer ?: return
        timer.cancel()
        p.timer = null
        send(sessionId)
    }

    private suspend fun send(sessionId: String) {
        val p = state(sessionId)
        if (p.sending) {
            // One at a time, in order: what changed meanwhile goes when this one is through.
            if (p.timer == null) p.timer = scope.launch { delay(50); p.timer = null; send(sessionId) }
            return
        }
        val text = port.read(sessionId).text
        p.sending = true
        try {
            port.push(sessionId, text)
            port.agreed(sessionId, text)
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (_: Throwable) {
            // Not handed over (the computer is out of reach, or the text too long for it): it stays here, not
            // agreed on, and is looked at again when the computer next says what it has.
        } finally {
            p.sending = false
        }
        // Typed on while it was being sent: that goes next.
        if (p.timer == null && port.read(sessionId).text != text) edited(sessionId)
    }

    /**
     * What the computer has for a thread: said with its list of threads, and whenever any app changes it.
     * [at] is the computer's time of the last change (0 when it never had any).
     */
    fun remote(sessionId: String, text: String, at: Long) {
        if (sessionId.isEmpty() || !port.canSync()) return
        val p = state(sessionId)
        // Something typed here is on its way: it reaches the computer after what this is about, and will be
        // what every device ends up with.
        if (p.timer != null || p.sending) return
        val local = port.read(sessionId)
        if (local.text == text) {
            if (local.synced != text) port.agreed(sessionId, text)
            return
        }
        val untouchedHere = local.synced != null && local.text == local.synced
        if (untouchedHere || local.text.isEmpty() || at > local.editedAt) {
            // Another device's text. (Agreed first: the change this makes here is then seen as nothing to send.)
            port.agreed(sessionId, text)
            port.replace(sessionId, text)
            port.agreed(sessionId, text)
            return
        }
        // Written here while out of touch, and later than what the computer has: this one stays, and goes there.
        scope.launch { send(sessionId) }
    }

    /** Forgets a thread that is gone. */
    fun drop(sessionId: String) {
        pending.remove(sessionId)?.timer?.cancel()
    }

    /** Whether something typed here has not reached the computer yet. */
    fun waiting(sessionId: String): Boolean = pending[sessionId]?.let { it.timer != null || it.sending } == true
}

/** The capabilities of a daemon that keeps unsent messages and notes for all the user's devices. */
const val CAP_DRAFTS_SYNC = "drafts.sync"
const val CAP_NOTES_SYNC = "notes.sync"
