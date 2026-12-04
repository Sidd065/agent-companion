package io.github.sidd065.agentcompanion.ui.chat

import io.github.sidd065.agentcompanion.core.ShareInfo
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale

/*
 * Share links, as their owner sees them: the words for what a link allows, how long it is good for and what
 * became of it. (What a link is, and what its holder can do, is decided by the daemon: see its share.go.)
 * The laptop app says the same things in utils/shareLinks.ts.
 */

/** How long a new link can be good for; 0 is a link without an end. */
internal val SHARE_TTLS: List<Pair<Long, String>> = listOf(
    3600L to "1 hour",
    86_400L to "1 day",
    7 * 86_400L to "7 days",
    30 * 86_400L to "30 days",
    0L to "Until I revoke it",
)
internal const val DEFAULT_SHARE_TTL = 7 * 86_400L

/** "To read · what was said", "To write, each message through you · the whole thread". */
internal fun shareAccessLabel(prompt: String, show: String): String {
    val may = when (prompt) {
        "direct" -> "To write, straight to the assistant"
        "ask" -> "To write, each message through you"
        else -> "To read"
    }
    return may + " · " + if (show == "all") "the whole thread" else "what was said"
}

private fun shareDay(ms: Long, now: Long): String {
    val sameYear = Calendar.getInstance().apply { timeInMillis = ms }.get(Calendar.YEAR) == Calendar.getInstance().apply { timeInMillis = now }.get(Calendar.YEAR)
    return SimpleDateFormat(if (sameYear) "d MMM, HH:mm" else "d MMM yyyy, HH:mm", Locale.getDefault()).format(Date(ms))
}

/** "Good until 11 Dec, 08:40", "Good until you revoke it". */
internal fun shareLifeLabel(expiresAt: Long, now: Long = System.currentTimeMillis()): String =
    if (expiresAt > 0) "Good until " + shareDay(expiresAt, now) else "Good until you revoke it"

/** "Never opened", "Opened once, 3 Dec, 21:04", "Opened 4 times, last 3 Dec, 21:04". */
internal fun shareOpenedLabel(opens: Int, lastOpened: Long, now: Long = System.currentTimeMillis()): String = when {
    opens <= 0 || lastOpened <= 0 -> "Never opened"
    opens == 1 -> "Opened once, " + shareDay(lastOpened, now)
    else -> "Opened $opens times, last " + shareDay(lastOpened, now)
}

/** "", "Open in 1 browser now", "Open in 3 browsers now": connections, which is what the daemon can count. */
internal fun shareViewersLabel(viewers: Int): String =
    if (viewers <= 0) "" else "Open in $viewers ${if (viewers == 1) "browser" else "browsers"} now"

/** The short marker on a session that is shared: "Shared", "Shared · open in 2 browsers". */
internal fun sharedMarker(shares: Int, viewers: Int): String = when {
    shares <= 0 -> ""
    viewers > 0 -> "Shared · open in $viewers ${if (viewers == 1) "browser" else "browsers"}"
    else -> "Shared"
}

internal fun ShareInfo.accessLabel() = shareAccessLabel(prompt, show)
