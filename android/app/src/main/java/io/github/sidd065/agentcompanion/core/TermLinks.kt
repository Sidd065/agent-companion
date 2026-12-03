package io.github.sidd065.agentcompanion.core

import kotlinx.serialization.Serializable

/** What `term.capture` returns. Daemons before 0.6.7 send only [text]. */
@Serializable
data class TermScreen(
    val text: String = "",
    val width: Int = 0,
    val height: Int = 0,
    /** The program draws its own full screen: there is no history behind it. */
    val alt: Boolean = false,
    val history: Int = 0,
    /** Lines that the terminal wrapped at its edge were put back together. */
    val joined: Boolean = false,
    /** [text] still carries colour and hyperlink sequences. */
    val escapes: Boolean = false,
)

/** A web link found in terminal text. */
data class TermLink(
    val url: String,
    /** Where the link's visible text sits in [TermText.plain], one range per row it occupies. */
    val ranges: List<IntRange>,
    /**
     * True when the address is certain: the program marked it as a hyperlink, or it sits unbroken on one line.
     * False when it was pieced together from rows the program wrapped itself.
     */
    val exact: Boolean,
)

/** Terminal text as people read it (no escape sequences, no padding), with its links in reading order. */
data class TermText(val plain: String, val links: List<TermLink>)

/**
 * Finds the links in a terminal capture.
 *
 * A phone-sized terminal is about 45 columns wide, so most links do not fit on one row. There are three cases:
 *  - A program printed the link and the terminal wrapped it. The daemon rejoins those rows ([TermScreen.joined]);
 *    with an older daemon the rows come back split and each one is exactly as wide as the terminal.
 *  - A program that draws its own screen (Claude Code, agy) wrapped the link itself, usually behind an indent.
 *    Nothing in the text says the rows belong together, but such programs mark links as hyperlinks (OSC 8), and
 *    that sequence carries the whole address on every row.
 *  - Neither helps: the rows are put back together by their shape, and the result is marked as a guess.
 */
object TermLinks {
    private const val ESC = '\u001b'
    private const val BEL = '\u0007'

    private const val URL_CHARS = "A-Za-z0-9\\-._~:/?#\\[\\]@!\$&'()*+,;=%"
    private val urlRe = Regex("https?://[$URL_CHARS]+", RegexOption.IGNORE_CASE)
    private val urlRunRe = Regex("^[$URL_CHARS]+")
    /** Characters a box-drawing program puts at the side of its panels. */
    private const val FRAME = "│┃║|"
    /** An address never ends on one of these: it goes on in the next row. */
    private const val UNFINISHED = "-=&%_+@~#"
    /** An address may end on one of these, but a row break right after one is a common place to be cut. */
    private const val SEPARATORS = "/.?:,"
    private const val SENTENCE_END = ".,;:!?"
    /** A word carrying one of these, or a digit, looks like a piece of an address rather than prose. */
    private const val ADDRESS_MARKS = "/.=&%?#_-"

    private class Span(var start: Int, var end: Int, val url: String)

    fun parse(screen: TermScreen): TermText = parse(screen.text, screen.width)

    /** @param width the terminal's width in columns, or 0 when unknown (it is then taken from the widest row). */
    fun parse(raw: String, width: Int): TermText {
        val spans = ArrayList<Span>()
        val plain = strip(raw, spans)
        val lines = splitLines(plain)
        val cols = if (width > 0) width else lines.maxOfOrNull { displayWidth(plain, it.first, it.last + 1) } ?: 0

        val links = ArrayList<TermLink>()
        // Hyperlinks first: their address is exact, whatever the rows look like.
        var i = 0
        while (i < spans.size) {
            val url = spans[i].url
            val ranges = ArrayList<IntRange>()
            var j = i
            // Rows of one link follow each other with only line breaks and indentation in between.
            while (j < spans.size && spans[j].url == url && (j == i || onlyLayoutBetween(plain, spans[j - 1].end, spans[j].start))) {
                ranges.add(spans[j].start until spans[j].end)
                j++
            }
            if (isWeb(url)) links.add(TermLink(url, ranges, exact = true))
            i = j
        }

        // Then addresses that are simply written out.
        var li = 0
        while (li < lines.size) {
            val line = lines[li]
            // Where an address begins on this row: written out from its "http(s)://" on, or cut by the row's edge
            // inside the "http(s)://" itself ("...and also ht" / "tps://example.com/..."), which leaves nothing
            // on either row that reads as an address.
            val starts = ArrayList<Pair<Int, Int>>()
            for (m in urlRe.findAll(plain.substring(line.first, line.last + 1))) starts.add((line.first + m.range.first) to (line.first + m.range.last + 1))
            val cutAt = schemeCutAtEdge(plain, line, cols)
            if (cutAt != null) starts.add(cutAt to contentEnd(plain, line))
            for ((s, e) in starts) {
                val schemeCut = s == cutAt
                if (spans.any { it.start < e && s < it.end }) continue // already known exactly
                val ranges = arrayListOf(s until e)
                val sb = StringBuilder(plain.substring(s, e))
                var joinedRows = false
                // Does the address run into the edge of a full row? Then it may go on in the next one.
                var row = li
                var rowRange = line
                var fragEnd = e
                while (row + 1 < lines.size && cols > 0 && fragEnd == contentEnd(plain, rowRange) && isFullRow(plain, rowRange, cols)) {
                    val next = lines[row + 1]
                    val from = contentStart(plain, next)
                    val run = urlRunRe.find(plain.substring(from, next.last + 1))?.value ?: break
                    if (run.startsWith("http://", true) || run.startsWith("https://", true)) break // a new link, not a continuation
                    if (schemeCut && !isWeb(sb.toString())) {
                        // Half of "https://" so far: the next row has to supply the rest of it and something
                        // after it. When it does, nothing else explains the two rows.
                        if (urlRe.matchAt(sb.toString() + run, 0) == null) break
                    } else {
                        // The next row may just as well be ordinary text after an address that happened to end at
                        // the edge. Join only when the address is clearly unfinished or the next word reads like more
                        // of it, or it stands alone on its row after a cut at a separator or at the very edge.
                        val last = sb.last()
                        val wholeRow = from + run.length == contentEnd(plain, next)
                        val atVeryEdge = rowWidth(plain, rowRange) == cols
                        // "...see https://example.com/docs." and then "Next, run the tool": a sentence ended, a new one began.
                        if (last in SENTENCE_END && run.first().isUpperCase() && !wholeRow) break
                        val join = last in UNFINISHED || run.any { it in ADDRESS_MARKS || it.isDigit() } ||
                            (wholeRow && (last in SEPARATORS || run.length >= 8 || atVeryEdge))
                        if (!join) break
                    }
                    sb.append(run)
                    ranges.add(from until from + run.length)
                    joinedRows = true
                    row++
                    rowRange = next
                    fragEnd = from + run.length
                }
                val url = trimTrailing(sb.toString())
                val cut = sb.length - url.length
                if (cut > 0) {
                    val last = ranges.removeAt(ranges.size - 1)
                    if (last.last - cut >= last.first) ranges.add(last.first..(last.last - cut))
                }
                // What began as half an "https://" counts only if the next row made an address of it.
                if (schemeCut && !(joinedRows && urlRe.matchEntire(url) != null)) continue
                if (url.length > "https://".length && ranges.isNotEmpty()) links.add(TermLink(url, ranges, exact = !joinedRows))
            }
            li++
        }
        links.sortBy { it.ranges.first().first }
        return TermText(plain, links)
    }

    /** One entry per address, the one seen last first: the newest output is at the bottom of a terminal. */
    fun newestFirst(links: List<TermLink>): List<TermLink> {
        val seen = LinkedHashMap<String, TermLink>()
        for (l in links.sortedByDescending { it.ranges.last().last }) {
            val prev = seen[l.url]
            // Prefer the certain reading when the same address was also pieced together elsewhere.
            if (prev == null || (!prev.exact && l.exact)) seen[l.url] = l
        }
        // A guessed address that is only the beginning of a certain one is that same link, cut short.
        val exact = seen.values.filter { it.exact }.map { it.url }
        return seen.values.filter { l -> l.exact || exact.none { it != l.url && it.startsWith(l.url) } }
    }

    fun isWeb(url: String) = url.startsWith("http://", true) || url.startsWith("https://", true)

    // ---- text ----

    /**
     * Removes escape sequences and the spaces programs pad rows with, and notes where hyperlinks are.
     * Offsets in [spans] refer to the returned text.
     */
    private fun strip(raw: String, spans: MutableList<Span>): String {
        val out = StringBuilder(raw.length)
        var lineStart = 0
        var open: Span? = null

        fun closeOpen(at: Int) {
            val o = open ?: return
            o.end = at
            if (o.end > o.start) spans.add(o)
            open = null
        }

        /** Drops the padding at the end of the current row and returns where the row now ends. */
        fun trimRow(): Int {
            var end = out.length
            while (end > lineStart && (out[end - 1] == ' ' || out[end - 1] == '\t')) end--
            var k = spans.size - 1
            while (k >= 0 && spans[k].start >= lineStart) {
                val sp = spans[k]
                if (sp.end > end) sp.end = end
                if (sp.end <= sp.start) spans.removeAt(k)
                k--
            }
            open?.let { if (it.start > end) it.start = end }
            out.setLength(end)
            return end
        }

        var i = 0
        val n = raw.length
        while (i < n) {
            val c = raw[i]
            when {
                c == ESC && i + 1 < n -> {
                    when (raw[i + 1]) {
                        '[' -> { // CSI ... final byte
                            i += 2
                            while (i < n && raw[i] !in '@'..'~') i++
                            i++
                        }
                        ']' -> { // OSC ... BEL | ESC \
                            val start = i + 2
                            var j = start
                            while (j < n && raw[j] != BEL && !(raw[j] == ESC && j + 1 < n && raw[j + 1] == '\\')) j++
                            val payload = raw.substring(start, minOf(j, n))
                            i = if (j < n && raw[j] == BEL) j + 1 else j + 2
                            if (payload.startsWith("8;")) {
                                val uri = payload.split(';', limit = 3).getOrNull(2).orEmpty()
                                closeOpen(out.length)
                                if (uri.isNotEmpty()) open = Span(out.length, out.length, uri)
                            }
                        }
                        'P', '^', '_', 'X' -> { // DCS, PM, APC, SOS ... ESC \
                            var j = i + 2
                            while (j < n && !(raw[j] == ESC && j + 1 < n && raw[j + 1] == '\\')) j++
                            i = j + 2
                        }
                        '(', ')', '*', '+', '#', '%', ' ' -> i += 3
                        else -> i += 2
                    }
                }
                c == '\n' -> {
                    val end = trimRow()
                    // A link still open here goes on in the next row: this row's piece ends with the row.
                    val continues = open?.url
                    closeOpen(end)
                    out.append('\n')
                    lineStart = out.length
                    if (continues != null) open = Span(lineStart, lineStart, continues)
                    i++
                }
                c == '\t' -> { out.append(c); i++ }
                c < ' ' || c == '\u007f' -> i++ // other control characters carry no text
                else -> { out.append(c); i++ }
            }
        }
        closeOpen(trimRow())
        // Unused rows below the last output come back as empty lines.
        var end = out.length
        while (end > 0 && out[end - 1] == '\n') end--
        out.setLength(end)
        spans.removeAll { it.start >= end }
        spans.sortBy { it.start }
        return out.toString()
    }

    private fun splitLines(text: String): List<IntRange> {
        val lines = ArrayList<IntRange>()
        var s = 0
        while (s <= text.length) {
            val nl = text.indexOf('\n', s).let { if (it < 0) text.length else it }
            lines.add(s until nl)
            s = nl + 1
        }
        return lines
    }

    private fun onlyLayoutBetween(text: String, from: Int, to: Int): Boolean {
        if (to < from) return false
        var newlines = 0
        for (k in from until to) {
            val c = text[k]
            if (c == '\n') newlines++ else if (c != ' ' && c != '\t' && c !in FRAME) return false
        }
        return newlines <= 1
    }

    /** Index just past the row's last character, not counting a panel border at its right side. */
    private fun contentEnd(text: String, line: IntRange): Int {
        var e = line.last + 1
        while (e > line.first && text[e - 1] == ' ') e--
        if (e > line.first && text[e - 1] in FRAME) {
            var b = e - 1
            while (b > line.first && text[b - 1] == ' ') b--
            // A lone "|" directly after text is part of the text; a border stands apart from it.
            if (b < e - 1 || text[e - 1] != '|') e = b
        }
        return e
    }

    /** Index of the row's first character after indentation and a panel border at its left side. */
    private fun contentStart(text: String, line: IntRange): Int {
        var s = line.first
        val end = line.last + 1
        while (s < end && text[s] == ' ') s++
        if (s < end && text[s] in FRAME) {
            s++
            while (s < end && text[s] == ' ') s++
        }
        return s
    }

    private fun rowWidth(text: String, line: IntRange): Int {
        var e = line.last + 1
        while (e > line.first && text[e - 1] == ' ') e--
        return displayWidth(text, line.first, e)
    }

    /** A row the program filled to the edge (allowing the one or two columns some programs keep free). */
    private fun isFullRow(text: String, line: IntRange, cols: Int): Boolean {
        val w = rowWidth(text, line)
        return w >= cols - 2 && w <= cols
    }

    /**
     * Where the edge of a full row cut an address inside its "http://" or "https://": the index at which the
     * "h", "htt", "https:/" (or the whole of it, with nothing after) begins, or null. Only at the start of a
     * word: the "h" that ends "with" begins nothing.
     */
    private fun schemeCutAtEdge(text: String, line: IntRange, cols: Int): Int? {
        if (cols <= 0 || !isFullRow(text, line, cols)) return null
        val end = contentEnd(text, line)
        for (len in minOf("https://".length, end - line.first) downTo 1) {
            val start = end - len
            val tail = text.substring(start, end)
            if (!"https://".startsWith(tail, ignoreCase = true) && !"http://".startsWith(tail, ignoreCase = true)) continue
            if (start > line.first && (text[start - 1].isLetterOrDigit() || text[start - 1] in ADDRESS_MARKS || text[start - 1] in ":@~+")) continue
            return start
        }
        return null
    }

    private fun trimTrailing(url: String): String {
        var e = url.length
        while (e > 0) {
            val c = url[e - 1]
            val drop = when (c) {
                '.', ',', ';', ':', '!', '?', '\'', '*' -> true
                ')' -> url.substring(0, e).count { it == ')' } > url.substring(0, e).count { it == '(' }
                ']' -> url.substring(0, e).count { it == ']' } > url.substring(0, e).count { it == '[' }
                else -> false
            }
            if (!drop) break
            e--
        }
        return url.substring(0, e)
    }

    /** Columns the text takes in a terminal: wide (CJK, emoji) characters take two, combining marks none. */
    fun displayWidth(text: String, from: Int = 0, to: Int = text.length): Int {
        var w = 0
        var k = from
        while (k < to) {
            val cp = text.codePointAt(k)
            k += Character.charCount(cp)
            w += when {
                cp in 0x0300..0x036F || cp in 0x200B..0x200F || cp in 0xFE00..0xFE0F || cp == 0x2060 -> 0
                cp in 0x1100..0x115F || cp in 0x2E80..0xA4CF || cp in 0xAC00..0xD7A3 || cp in 0xF900..0xFAFF ||
                    cp in 0xFE30..0xFE4F || cp in 0xFF00..0xFF60 || cp in 0xFFE0..0xFFE6 ||
                    cp in 0x1F300..0x1FAFF || cp in 0x20000..0x3FFFD -> 2
                else -> 1
            }
        }
        return w
    }
}
