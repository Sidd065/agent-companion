package io.github.sidd065.agentcompanion.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * The fixtures are what tmux 3.6 really returned for a 46-column terminal (a phone held upright):
 * a shell printing a link, and Claude Code 2.1.334 echoing a prompt and answering with a link.
 */
class TermLinksTest {
    private val long = "https://github.com/Sidd065/agent-companion/releases/download/v0.6.6/agent-companion_0.6.6_amd64.deb?utm=abc&token=0123456789abcdef0123456789abcdef"
    private val e = "\u001b"

    private fun urls(t: TermText) = t.links.map { it.url }
    private fun shown(t: TermText, l: TermLink) = l.ranges.joinToString("") { t.plain.substring(it.first, it.last + 1) }

    // ---- a program printed the link; the terminal wrapped it ----

    @Test
    fun linkRejoinedByTheDaemon_isFoundWholeAndCertain() {
        val joined = "Open this link to sign in:\n$long\nshort: https://example.com/a (done).\n$ \n\n\n"
        val t = TermLinks.parse(TermScreen(text = joined, width = 46, joined = true))
        assertEquals(listOf(long, "https://example.com/a"), urls(t))
        assertTrue(t.links.all { it.exact })
        assertEquals("the row padding and the empty rows below are gone", "Open this link to sign in:\n$long\nshort: https://example.com/a (done).\n$", t.plain)
        assertEquals(long, shown(t, t.links[0]))
    }

    @Test
    fun olderDaemon_rowsSplitAtTheEdge_arePutBackTogether() {
        // `tmux capture-pane -p` without -J: every row of the link is exactly 46 columns.
        val rows = """
            Open this link to sign in:
            https://github.com/Sidd065/agent-companion/rel
            eases/download/v0.6.6/agent-companion_0.6.6_am
            d64.deb?utm=abc&token=0123456789abcdef01234567
            89abcdef
            short: https://example.com/a (done).
        """.trimIndent()
        for (width in listOf(46, 0)) { // 0: the daemon did not say; the widest row tells
            val t = TermLinks.parse(rows, width)
            assertEquals("width=$width", listOf(long, "https://example.com/a"), urls(t))
            assertFalse("pieced together from rows, so not certain", t.links[0].exact)
            assertEquals(4, t.links[0].ranges.size)
            assertEquals(long, shown(t, t.links[0]))
            assertTrue(t.links[1].exact)
        }
    }

    /**
     * Seen on a real phone, 52 columns wide, against a 0.6.6 daemon: two of four links were missing from the
     * list. The row's edge had fallen inside their "https://", so neither row held anything that reads as a link.
     */
    @Test
    fun aRowBreakInsideTheScheme_isPutBackTogether() {
        val rows = """
            Report at http://127.0.0.1:19573/healthz and also ht
            tps://www.iana.org/help/example-domains
            A very long address that wraps across the line: http
            s://example.org/a/really/long/path/that/keeps/going/
            and/going/until/it/wraps/around/the/screen/edge/inde
            x.html?x=1&y=2
            line five: the quick brown fox
        """.trimIndent()
        val iana = "https://www.iana.org/help/example-domains"
        val org = "https://example.org/a/really/long/path/that/keeps/going/and/going/until/it/wraps/around/the/screen/edge/index.html?x=1&y=2"
        for (width in listOf(52, 0)) {
            val t = TermLinks.parse(rows, width)
            assertEquals("width=$width", listOf("http://127.0.0.1:19573/healthz", iana, org), urls(t))
            assertTrue(t.links[0].exact)
            assertFalse("pieced together from rows, so not certain", t.links[1].exact)
            assertEquals(iana, shown(t, t.links[1]))
            assertEquals(2, t.links[1].ranges.size)
            assertEquals(org, shown(t, t.links[2]))
            assertEquals(4, t.links[2].ranges.size)
        }
    }

    @Test
    fun aRowBreakAnywhereInTheScheme_isPutBackTogether() {
        val url = "https://example.com/docs/getting-started"
        for (cut in 1..8) { // "h" | "ttps://...", ... , "https://" | "example.com/..."
            val lead = "x".repeat(29 - cut) + " " // the row is 30 columns, full to the edge
            val t = TermLinks.parse(lead + url.take(cut) + "\n" + url.drop(cut) + "\nplain words after it\n", 30)
            assertEquals("cut after ${url.take(cut)}", listOf(url), urls(t))
            assertFalse(t.links[0].exact)
        }
        // The same with "http://".
        val plainUrl = "http://localhost:3000/status"
        val t = TermLinks.parse("see the page that is at htt\n" + "p://localhost:3000/status\n", 27)
        assertEquals(listOf(plainUrl), urls(t))
    }

    @Test
    fun wordsThatOnlyLookLikeTheStartOfAScheme_areNotLinks() {
        // "with" at the edge ends in an h; "ttps" is not the rest of anything.
        assertEquals(emptyList<String>(), urls(TermLinks.parse("the tool was run together with\nttps://example.com as its name\n", 30)))
        // A lone h, and no "ttp(s)://" after it.
        assertEquals(emptyList<String>(), urls(TermLinks.parse("see the column that is named h\nttp is a protocol, they say.\n", 30)))
        // "https://" named in a sentence at the edge, and then prose.
        assertEquals(emptyList<String>(), urls(TermLinks.parse("the address begins with https://\nand then the name of the site.\n", 32)))
        // Not a full row: nothing was cut.
        assertEquals(emptyList<String>(), urls(TermLinks.parse("short ht\ntps://example.com/x was cut by hand\n", 40)))
    }

    @Test
    fun olderDaemon_indentedLink_isPutBackTogether() {
        val rows = "indented:\n" +
            "    https://github.com/Sidd065/agent-companion\n" +
            "/releases/download/v0.6.6/agent-companion_0.6.\n" +
            "6_amd64.deb?utm=abc&token=0123456789abcdef0123\n" +
            "456789abcdef\n"
        assertEquals(listOf(long), urls(TermLinks.parse(rows, 46)))
    }

    @Test
    fun aTailOfPlainLettersAfterACutAtTheVeryEdge_stillBelongsToTheLink() {
        // 46 columns: the row is cut by the terminal in the middle of a word.
        val rows = "https://example.com/some/path/to/agent-compani\non\n"
        assertEquals(46, rows.lines()[0].length)
        assertEquals(listOf("https://example.com/some/path/to/agent-companion"), urls(TermLinks.parse(rows, 46)))
    }

    // ---- a program that draws its own screen wrapped the link itself ----

    /** `capture-pane -e -J` of Claude Code's reply: two plain spaces, then each row marked as the same hyperlink. */
    private val claudeReplyWithEscapes =
        "$e[38;5;231m●$e[39m See the link below for details.\n" +
            "  $e[94m$e]8;id=1nn1kvh;$long$e\\https://github.com/Sidd065/agent-companion/r$e]8;;$e\\\n" +
            "$e[39m  $e[94m$e]8;id=1nn1kvh;$long$e\\eleases/download/v0.6.6/agent-companion_0.6.$e]8;;$e\\\n" +
            "$e[39m  $e[94m$e]8;id=1nn1kvh;$long$e\\6_amd64.deb?utm=abc&token=0123456789abcdef01$e]8;;$e\\\n" +
            "$e[39m  $e[94m$e]8;id=1nn1kvh;$long$e\\23456789abcdef$e[39m$e]8;;$e\\\n" +
            "$e[38;5;246m✻ Brewed for 1s · done 8:53 PM$e[39m\n\n\n"

    @Test
    fun claudeCodeReply_theHyperlinkGivesTheExactAddress() {
        val t = TermLinks.parse(TermScreen(text = claudeReplyWithEscapes, width = 46, alt = true, joined = true, escapes = true))
        assertEquals("one link, not four fragments", listOf(long), urls(t))
        val link = t.links.single()
        assertTrue(link.exact)
        assertEquals("every row of the link is tappable", 4, link.ranges.size)
        assertEquals(long, shown(t, link))
        assertFalse("no escape sequences in the readable text", t.plain.contains(e))
        assertEquals(
            "● See the link below for details.\n" +
                "  https://github.com/Sidd065/agent-companion/r\n" +
                "  eleases/download/v0.6.6/agent-companion_0.6.\n" +
                "  6_amd64.deb?utm=abc&token=0123456789abcdef01\n" +
                "  23456789abcdef\n" +
                "✻ Brewed for 1s · done 8:53 PM",
            t.plain,
        )
    }

    @Test
    fun claudeCodePromptEcho_rowsWrappedByTheProgram_arePutBackTogether() {
        // The echoed prompt is not a hyperlink. Rows are 45 of 46 columns, indented by two, and padded with spaces.
        val rows = "❯ Reply with exactly these two lines and    \n" +
            "  nothing else: (1) the sentence: See the     \n" +
            "  link below for details. (2) this link on    \n" +
            "  its own: https://github.com/Sidd065/agent-c \n" +
            "  ompanion/releases/download/v0.6.6/agent-com \n" +
            "  panion_0.6.6_amd64.deb?utm=abc&token=012345 \n" +
            "  6789abcdef0123456789abcdef                  \n"
        val t = TermLinks.parse(rows, 46)
        assertEquals(listOf(long), urls(t))
        assertFalse(t.links.single().exact)
    }

    @Test
    fun wholeClaudeScreen_listsTheLinkOnce_preferringTheCertainReading() {
        val echo = "  its own: https://github.com/Sidd065/agent-c \n" +
            "  ompanion/releases/download/v0.6.6/agent-com \n" +
            "  panion_0.6.6_amd64.deb?utm=abc&token=012345 \n" +
            "  6789abcdef0123456789abcdef                  \n"
        val t = TermLinks.parse(echo + claudeReplyWithEscapes, 46)
        assertEquals(2, t.links.size)
        val list = TermLinks.newestFirst(t.links)
        assertEquals(listOf(long), list.map { it.url })
        assertTrue(list.single().exact)
    }

    @Test
    fun panelBorders_areNotPartOfTheLink() {
        // A program that draws a box: every row is as wide as the terminal, border included.
        val inner = listOf("Docs: https://example.com/a/very/long/address", "/that/continues/here.html", "Next step: run the tool.")
        val w = inner.maxOf { it.length }
        val rows = inner.joinToString("\n") { "\u2502 " + it.padEnd(w) + " \u2502" } + "\n"
        val t = TermLinks.parse(rows, w + 4)
        assertEquals(listOf("https://example.com/a/very/long/address/that/continues/here.html"), urls(t))
        assertFalse(t.plain.substring(t.links.single().ranges[1].first, t.links.single().ranges[1].last + 1).contains("\u2502"))
    }

    // ---- not gluing things together that do not belong together ----

    @Test
    fun aLinkThatHappensToEndAtTheEdge_isNotGluedToTheNextSentence() {
        val rows = "For the details see https://example.com/docs\nfor more information on this topic.\n"
        val t = TermLinks.parse(rows, rows.lines()[0].length)
        assertEquals(listOf("https://example.com/docs"), urls(t))
        assertTrue(t.links.single().exact)
    }

    @Test
    fun aLinkThatEndsASentenceAtTheEdge_isNotGluedToTheNextSentence() {
        val rows = "The steps are described at https://example.com/docs.\nREADME.md is updated as well, see below.\n"
        val t = TermLinks.parse(rows, rows.lines()[0].length)
        assertEquals(listOf("https://example.com/docs"), urls(t))
        assertTrue(t.links.single().exact)
        // ...while an address cut after a dot does continue when the rest stands alone on its row.
        val cut = "https://example.com/files/agent-companion_0.6.\n6_amd64.deb\n"
        assertEquals(listOf("https://example.com/files/agent-companion_0.6.6_amd64.deb"), urls(TermLinks.parse(cut, cut.lines()[0].length)))
    }

    @Test
    fun twoLinksOnRowsOfTheirOwn_stayTwoLinks() {
        val rows = "https://a.example.com/first/link/that/fills/the/row\nhttps://b.example.com/second\n"
        val t = TermLinks.parse(rows, rows.lines()[0].length)
        assertEquals(listOf("https://a.example.com/first/link/that/fills/the/row", "https://b.example.com/second"), urls(t))
    }

    @Test
    fun aLongLineAlreadyRejoinedByTheDaemon_isNotExtendedIntoTheNextLine() {
        // 150 columns in a 46-column terminal: the daemon joined it, so the line is complete.
        val t = TermLinks.parse(TermScreen(text = "$long\nfile.tar.gz saved\n", width = 46, joined = true))
        assertEquals(listOf(long), urls(t))
    }

    @Test
    fun punctuationAroundALink_isLeftOut() {
        fun one(s: String) = urls(TermLinks.parse(s, 0)).single()
        assertEquals("https://example.com/x", one("See https://example.com/x."))
        assertEquals("https://example.com/x", one("See https://example.com/x, then go on"))
        assertEquals("https://example.com/y", one("<https://example.com/y>"))
        assertEquals("https://example.com/y", one("\"https://example.com/y\""))
        assertEquals("https://en.wikipedia.org/wiki/Tmux_(software)", one("(https://en.wikipedia.org/wiki/Tmux_(software))."))
        assertEquals("https://example.com/a?b=1&c=2#top", one("link: https://example.com/a?b=1&c=2#top!"))
        assertEquals("http://localhost:3000/", one("Local:   http://localhost:3000/"))
    }

    // ---- hyperlinks in general ----

    @Test
    fun aHyperlinkWithOtherVisibleText_usesItsTarget() {
        val raw = "Read the ${e}]8;;https://example.com/guide${e}\\setup guide${e}]8;;${e}\\ first. Also https://example.com/plain\n"
        val t = TermLinks.parse(raw, 80)
        assertEquals(listOf("https://example.com/guide", "https://example.com/plain"), urls(t))
        assertEquals("setup guide", shown(t, t.links[0]))
        assertEquals("Read the setup guide first. Also https://example.com/plain", t.plain)
    }

    @Test
    fun hyperlinkSequencesEndedByBel_andLinksToFiles() {
        val raw = "${e}]8;;file:///home/me/notes.txt\u0007notes.txt${e}]8;;\u0007 and ${e}]8;;https://example.com/z\u0007site${e}]8;;\u0007\n"
        val t = TermLinks.parse(raw, 80)
        assertEquals("only web links are offered", listOf("https://example.com/z"), urls(t))
        assertEquals("notes.txt and site", t.plain)
    }

    @Test
    fun aHyperlinkLeftOpenAtTheEndOfARow_continuesOnTheNext() {
        val raw = "${e}]8;;https://example.com/long${e}\\first part   \nsecond part${e}]8;;${e}\\ after\n"
        val t = TermLinks.parse(raw, 80)
        val link = t.links.single()
        assertEquals("https://example.com/long", link.url)
        assertEquals(listOf("first part", "second part"), link.ranges.map { t.plain.substring(it.first, it.last + 1) })
    }

    // ---- the list shown to the user ----

    @Test
    fun newestFirst_listsEachAddressOnce_latestOutputFirst() {
        val t = TermLinks.parse("https://example.com/1\nhttps://example.com/2\nhttps://example.com/1\nhttps://example.com/3\n", 80)
        assertEquals(listOf("https://example.com/3", "https://example.com/1", "https://example.com/2"), TermLinks.newestFirst(t.links).map { it.url })
    }

    @Test
    fun coloursAndCursorCodes_areRemovedFromTheText() {
        val raw = "$e[1;32muser@host$e[0m:$e[34m~/proj$e[0m$ ls$e[K\r\n$e(Bfile.txt$e[?25h   \n\n"
        assertEquals("user@host:~/proj$ ls\nfile.txt", TermLinks.parse(raw, 80).plain)
    }

    @Test
    fun displayWidth_countsWideCharactersAsTwoColumns() {
        assertEquals(5, TermLinks.displayWidth("hello"))
        assertEquals(4, TermLinks.displayWidth("日本"))
        assertEquals(1, TermLinks.displayWidth("é"))
    }
}
