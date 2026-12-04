package io.github.sidd065.agentcompanion.ui.sessions

import io.github.sidd065.agentcompanion.core.SearchHit
import io.github.sidd065.agentcompanion.core.SessionSummary

/*
 * The order search results are shown in.
 *
 * A search looks in a session's name, in what was said in it, in everything else that happened in it (thinking,
 * tool calls and their output) and in what stands on its row (folder, branch, computer). These are worth less
 * and less: a session named after what was typed is nearly always the one that was meant; one where the words
 * only turn up in the output of a command hardly ever is. So the results come in that order, and within each
 * group the best match first and then the newest.
 *
 * The daemon looks through the sessions themselves and says for each hit what it counts for (tier) and how weak
 * a match it is there (weak). Here the hits of all computers are put into one list in the same order, together
 * with what only the app knows (a session's note, the name of its computer). A daemon from before it ranked its
 * hits says neither: then the tier follows from where the words were found.
 *
 * The laptop app does the same in utils/searchRank.ts.
 */

/** The session's name. */
internal const val TIER_NAME = 1

/** Something the user or the assistant said. */
internal const val TIER_MESSAGE = 2

/** What happened along the way: thinking, tool calls, notices. */
internal const val TIER_OTHER = 3

/** What stands on the session's row: its folder, branch, computer, agent. Only the app looks at these. */
internal const val TIER_DETAIL = 4

internal fun tierLabel(tier: Int): String = when (tier) {
    TIER_NAME -> "In the name"
    TIER_MESSAGE -> "In messages"
    TIER_OTHER -> "In thinking and tool calls"
    else -> "In the folder, branch or computer"
}

/** The tier a hit counts in: what the daemon says, or what follows from where the words were found. */
internal fun hitTier(hit: SearchHit): Int = when {
    hit.tier in TIER_NAME..TIER_OTHER -> hit.tier
    hit.kind == "session" || hit.matchKind == "title" -> TIER_NAME
    hit.matchKind == "user" || hit.matchKind == "agent" || hit.matchKind == "aside" -> TIER_MESSAGE
    else -> TIER_OTHER
}

/** What the words were found in, for the line under a result. Empty for a message of the assistant's. */
internal fun matchLabel(kind: String?): String = when (kind) {
    null, "", "title", "agent" -> ""
    "user" -> "You"
    "aside" -> "Side question"
    "question" -> "Question"
    "draft" -> "Not sent yet"
    "plan" -> "Plan"
    "thought" -> "Thinking"
    "tool" -> "Tool call"
    "attachment" -> "Attachment"
    "perm" -> "Permission request"
    "notice" -> "Notice"
    "history" -> "Summary"
    "note" -> "Note"
    "folder" -> "Folder"
    "branch" -> "Branch"
    "computer" -> "Computer"
    "agentName" -> "Agent"
    else -> kind
}

/** What the app knows about a session without asking its computer. */
internal data class LocalFields(
    val title: String? = null,
    val note: String? = null,
    /** The assistant's last message, as the list has it. */
    val lastText: String? = null,
    val cwd: String? = null,
    val branch: String? = null,
    val hostName: String? = null,
    val agent: String? = null,
)

internal data class LocalMatch(val tier: Int, val kind: String, val snippet: String? = null)

/** A short piece of a text around the first of the words found in it. */
internal fun excerpt(text: String, terms: List<String>, before: Int = 40, after: Int = 100): String {
    val flat = text.replace(Regex("\\s+"), " ").trim()
    val folded = foldSearchText(flat)
    var at = -1
    for (t in terms) {
        val i = folded.indexOf(t)
        if (i >= 0 && (at < 0 || i < at)) at = i
    }
    at = at.coerceIn(0, flat.length)
    val start = (at - before).coerceAtLeast(0)
    val end = (at + after).coerceAtMost(flat.length)
    return (if (start > 0) "…" else "") + flat.substring(start, end).trim() + (if (end < flat.length) "…" else "")
}

/**
 * What the app itself finds for a session: every word must be in one of the things it knows about it. The
 * session then counts for the weakest of the places that were needed, as it does on the daemon: "rpi notes"
 * with "notes" in the name and "rpi" the computer is a match on the computer.
 */
internal fun localMatch(terms: List<String>, f: LocalFields): LocalMatch? {
    if (terms.isEmpty()) return null
    // Strongest first.
    val fields = listOf(
        Triple(TIER_NAME, "title", f.title),
        Triple(TIER_MESSAGE, "note", f.note),
        Triple(TIER_MESSAGE, "agent", f.lastText),
        Triple(TIER_DETAIL, "branch", f.branch),
        Triple(TIER_DETAIL, "folder", f.cwd),
        Triple(TIER_DETAIL, "computer", f.hostName),
        Triple(TIER_DETAIL, "agentName", f.agent),
    ).filter { !it.third.isNullOrBlank() }.map { it to foldSearchText(it.third!!) }
    var weakest: Triple<Int, String, String?>? = null
    for (term in terms) {
        val place = fields.firstOrNull { it.second.contains(term) }?.first ?: return null
        if (weakest == null || place.first > weakest.first) weakest = place
    }
    val w = weakest ?: return null
    return LocalMatch(w.first, w.second, if (w.second == "title") null else excerpt(w.third!!, terms))
}

/** A session that was found, with what its place in the list goes by and what to show under it. */
internal data class RankedSession<H>(
    val host: H,
    val session: SessionSummary,
    val tier: Int,
    /** Orders the sessions of one tier, lower first. */
    val weak: Int = 0,
    /** What "newest first" goes by: when the words were said, or when the session was last worked in. */
    val time: Long = 0,
    /** Where the piece shown under the row is from (see matchLabel). */
    val kind: String? = null,
    val snippet: String? = null,
    /** When that piece was said, where it is something that was said. */
    val saidAt: Long = 0,
)

/** A row for a session that only the search knows: one of an agent's own records that was never opened here. */
internal fun sessionFromHit(hit: SearchHit): SessionSummary = SessionSummary(
    id = hit.sessionId.orEmpty(),
    agent = hit.agent.ifBlank { "agy" },
    title = hit.title.ifBlank { "Untitled session" },
    cwd = hit.path.orEmpty(),
    projectId = hit.projectId,
    state = "history",
    updatedAt = hit.updatedAt,
    createdAt = hit.updatedAt,
)

/**
 * Whether what the computers found for [answered] may still be shown while [typed] stands in the field: yes
 * while more is typed after it or some of it is taken back, no once the words are others.
 */
internal fun stillAnswers(answered: String, typed: String): Boolean =
    answered.isNotEmpty() && (typed.startsWith(answered) || answered.startsWith(typed))

private fun betterHit(a: SearchHit, b: SearchHit): Boolean {
    val ta = hitTier(a)
    val tb = hitTier(b)
    if (ta != tb) return ta < tb
    if (a.weak != b.weak) return a.weak < b.weak
    return a.updatedAt > b.updatedAt
}

/**
 * The sessions a search found, the best first.
 *
 * @param sessions the sessions the app knows, already narrowed to what the screen is set to show
 * @param local what the app itself finds for a session; null when it finds nothing, and for a session that is
 *   only to be shown when the search on its computer found it (an archived one, one of another project)
 * @param hits what the computers found
 * @param unknown the row for a session that only the search knows, or null when it is not to be shown
 */
internal fun <H> rankSessions(
    query: String,
    sessions: List<Pair<H, SessionSummary>>,
    hostId: (H) -> String,
    local: (H, SessionSummary, List<String>) -> LocalMatch?,
    hits: List<Pair<H, SearchHit>>,
    unknown: (H, SearchHit) -> SessionSummary? = { _, hit -> sessionFromHit(hit) },
): List<RankedSession<H>> {
    val terms = parseClientSearchTerms(query)
    if (terms.isEmpty()) return emptyList()

    // For each session: the hit in its name, and the best of the hits in its text.
    class Found(val host: H) {
        var name: SearchHit? = null
        var text: SearchHit? = null
    }
    val found = LinkedHashMap<String, Found>()
    for ((h, hit) in hits) {
        val sid = hit.sessionId ?: continue
        val f = found.getOrPut("${hostId(h)}:$sid") { Found(h) }
        if (hit.kind == "session") {
            if (f.name == null) f.name = hit
        } else if (f.text == null || betterHit(hit, f.text!!)) {
            f.text = hit
        }
    }

    val rows = ArrayList<Pair<String, RankedSession<H>>>()
    fun add(key: String, host: H, session: SessionSummary, lastWorkedIn: Long, lm: LocalMatch?, f: Found?) {
        val candidates = ArrayList<RankedSession<H>>()
        if (f?.name != null) candidates += RankedSession(host, session, TIER_NAME, 0, lastWorkedIn)
        f?.text?.let { t ->
            candidates += RankedSession(host, session, hitTier(t), t.weak, if (t.updatedAt > 0) t.updatedAt else lastWorkedIn, t.matchKind, t.snippet, t.updatedAt)
        }
        if (lm != null) candidates += RankedSession(host, session, lm.tier, 0, lastWorkedIn, lm.kind, lm.snippet)
        // The strongest; of two equally strong, what the computer found (it knows when the words were said).
        var best: RankedSession<H>? = null
        for (c in candidates) {
            val b = best
            if (b == null || c.tier < b.tier || (c.tier == b.tier && c.weak < b.weak)) best = c
        }
        var row = best ?: return
        // A session found by its name also shows where else the words are.
        if (row.snippet.isNullOrBlank()) {
            candidates.firstOrNull { it !== row && !it.snippet.isNullOrBlank() }?.let { also ->
                row = row.copy(kind = also.kind, snippet = also.snippet, saidAt = also.saidAt)
            }
        }
        rows += key to row
    }

    for ((h, s) in sessions) {
        val key = "${hostId(h)}:${s.id}"
        val f = found.remove(key)
        val lm = local(h, s, terms)
        if (lm == null && f == null) continue
        add(key, h, s, s.updatedAt, lm, f)
    }
    // Sessions only the search knows.
    for ((key, f) in found) {
        val first = f.name ?: f.text ?: continue
        val session = unknown(f.host, first) ?: continue
        add(key, f.host, session, first.updatedAt, null, f)
    }

    return rows.sortedWith(
        compareBy<Pair<String, RankedSession<H>>> { it.second.tier }
            .thenBy { it.second.weak }
            .thenByDescending { it.second.time }
            .thenBy { it.first },
    ).map { it.second }
}
