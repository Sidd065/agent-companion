package io.github.sidd065.agentcompanion.ui.chat

import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow

/**
 * Messages sent while the connection to their computer was down. A message is held and goes out when the
 * computer is reachable again, instead of vanishing from the box and coming back with an error some seconds
 * later. Kept outside the chat screen: a held message belongs to its conversation and stays held when the
 * user looks at something else.
 */
object HeldSends {
    /** How long a message is held before the app gives up and says so. */
    const val HOLD_MS = 120_000L

    data class Held(val hostLabel: String, val since: Long, val job: Job)

    private val _held = MutableStateFlow<Map<String, Held>>(emptyMap())
    val held: StateFlow<Map<String, Held>> = _held

    fun key(hostId: String, sessionId: String) = "$hostId:$sessionId"

    fun put(key: String, h: Held) { _held.value = _held.value + (key to h) }

    fun clear(key: String) { if (key in _held.value) _held.value = _held.value - key }

    /** Gives the message up: nothing is sent and the text stays in the box. */
    fun cancel(key: String) {
        _held.value[key]?.job?.cancel()
        clear(key)
    }
}
