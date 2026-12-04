package io.github.sidd065.agentcompanion.ui.sessions

import io.github.sidd065.agentcompanion.core.SearchHit
import io.github.sidd065.agentcompanion.core.SessionSummary
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/**
 * The order search results are shown in: the name first, then what was said, then the rest, then what stands
 * on the row; within each the best match and then the newest. (The same cases as the laptop app's
 * searchRank.test.ts.)
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SearchRankTest {

    private data class Note(val text: String)

    private fun session(id: String, title: String, updatedAt: Long, cwd: String = "/work", branch: String? = null, lastText: String? = null, archived: Boolean = false) =
        SessionSummary(id = id, title = title, updatedAt = updatedAt, cwd = cwd, branch = branch, lastText = lastText, archived = archived)

    /** A hit as a daemon that ranks sends it. */
    private fun hit(sessionId: String, tier: Int, updatedAt: Long = 0, weak: Int = 0, snippet: String? = null, matchKind: String? = null, title: String = sessionId) = SearchHit(
        kind = if (tier == 1) "session" else "message", sessionId = sessionId, title = title,
        matchKind = matchKind ?: when (tier) { 1 -> "title"; 2 -> "user"; else -> "tool" },
        tier = tier, weak = weak, updatedAt = updatedAt, snippet = snippet,
    )

    /** A hit as a daemon from before it ranked sends it. */
    private fun olderHit(sessionId: String, kind: String, matchKind: String, updatedAt: Long) =
        SearchHit(kind = kind, sessionId = sessionId, title = sessionId, matchKind = matchKind, updatedAt = updatedAt, snippet = "geocoding")

    private fun rank(
        query: String,
        sessions: List<Pair<String, SessionSummary>>,
        hits: List<Pair<String, SearchHit>>,
        notes: Map<String, String> = emptyMap(),
    ) = rankSessions(
        query = query, sessions = sessions, hostId = { it },
        local = { h, s, terms ->
            if (s.archived) null
            else localMatch(terms, LocalFields(title = s.title, note = notes[s.id], lastText = s.lastText, cwd = s.cwd, branch = s.branch, hostName = h, agent = s.agent))
        },
        hits = hits,
    )

    private fun List<RankedSession<String>>.ids() = map { it.session.id }

    @Test
    fun theNameFirst_thenWhatWasSaid_thenTheRest_thenWhatStandsOnTheRow_whateverIsNewest() {
        val sessions = listOf(
            "laptop" to session("named", "Geocoding results", 100),
            "laptop" to session("said", "Monday", 2000),
            "laptop" to session("tool", "Tuesday", 9000),
            "laptop" to session("folder", "Wednesday", 9500, cwd = "/home/me/geocoding"),
        )
        val hits = listOf(
            "laptop" to hit("tool", 3, 9000, snippet = "geocoding.csv"),
            "laptop" to hit("said", 2, 2000, snippet = "is the geocoding run finished?"),
            "laptop" to hit("named", 1, 100),
        )
        val rows = rank("geocoding", sessions, hits)
        assertEquals(listOf("named", "said", "tool", "folder"), rows.ids())
        assertEquals(listOf(1, 2, 3, 4), rows.map { it.tier })
        assertEquals("folder", rows[3].kind)
        assertEquals("/home/me/geocoding", rows[3].snippet)
    }

    @Test
    fun itGoesByWhenTheWordsWereSaid_notByWhenTheSessionWasLastWorkedIn() {
        val sessions = listOf("laptop" to session("long-running", "A", 9000), "laptop" to session("about-it", "B", 5000))
        val hits = listOf(
            "laptop" to hit("long-running", 2, 100, snippet = "a word about geocoding in passing"),
            "laptop" to hit("about-it", 2, 5000, snippet = "geocoding: the answer"),
        )
        val rows = rank("geocoding", sessions, hits)
        assertEquals(listOf("about-it", "long-running"), rows.ids())
        assertEquals(100L, rows[1].time)
        assertEquals(100L, rows[1].saidAt)
    }

    @Test
    fun aWeakerMatchComesAfterABetterOneOfTheSameGroup_howeverNew() {
        val sessions = listOf("laptop" to session("report", "A", 9000), "laptop" to session("portable", "B", 8000), "laptop" to session("port", "C", 100))
        val hits = listOf("laptop" to hit("report", 2, 9000, weak = 4), "laptop" to hit("portable", 2, 8000, weak = 1), "laptop" to hit("port", 2, 100))
        assertEquals(listOf("port", "portable", "report"), rank("port", sessions, hits).ids())
    }

    @Test
    fun theResultsOfTwoComputersAreOrderedTogether_alsoWhenOneOfThemDoesNotRankYet() {
        val sessions = listOf(
            "laptop" to session("new-name", "Geocoding", 10),
            "pi" to session("old-name", "Geocoding too", 20),
            "pi" to session("old-said", "X", 30),
            "laptop" to session("new-tool", "Y", 9000),
            "pi" to session("old-thought", "Z", 9500),
        )
        val hits = listOf(
            // The computer that does not rank sends the newest first.
            "pi" to olderHit("old-thought", "message", "thought", 9500),
            "pi" to olderHit("old-said", "message", "agent", 30),
            "pi" to olderHit("old-name", "session", "title", 20),
            "laptop" to hit("new-name", 1, 10),
            "laptop" to hit("new-tool", 3, 9000, snippet = "geocoding.csv"),
        )
        val rows = rank("geocoding", sessions, hits)
        assertEquals(listOf("old-name", "new-name", "old-said", "old-thought", "new-tool"), rows.ids())
        assertEquals(listOf(1, 1, 2, 3, 3), rows.map { it.tier })
    }

    @Test
    fun aSessionIsShownOnce_forItsName_withThePlaceTheWordsAreAlsoSaidIn() {
        val rows = rank(
            "geocoding", listOf("laptop" to session("both", "Geocoding fix", 100)),
            listOf("laptop" to hit("both", 1, 100, snippet = "All done."), "laptop" to hit("both", 2, 90, matchKind = "agent", snippet = "The geocoding fix is in.")),
        )
        assertEquals(1, rows.size)
        assertEquals(1, rows[0].tier)
        assertEquals(100L, rows[0].time)
        assertEquals("agent", rows[0].kind)
        assertEquals("The geocoding fix is in.", rows[0].snippet)
        assertEquals(90L, rows[0].saidAt)
    }

    @Test
    fun aSessionTheAppKnowsNothingAbout_isShownFromWhatTheSearchSays() {
        val rows = rank("geocoding", emptyList(), listOf("laptop" to hit("history-1", 2, 50, title = "An older one", snippet = "geocoding")))
        assertEquals(1, rows.size)
        assertEquals("history-1", rows[0].session.id)
        assertEquals("An older one", rows[0].session.title)
        assertEquals("history", rows[0].session.state)
    }

    @Test
    fun anArchivedSessionIsShownOnlyWhenTheSearchOnItsComputerFoundIt() {
        val archived = "laptop" to session("gone", "Geocoding archive", 100, archived = true)
        assertTrue(rank("geocoding", listOf(archived), emptyList()).isEmpty())
        assertEquals(listOf("gone"), rank("geocoding", listOf(archived), listOf("laptop" to hit("gone", 1, 100))).ids())
    }

    @Test
    fun theAppFindsByItselfWhatOnlyItKnows_andWhatItCanSeeBeforeAComputerHasAnswered() {
        val sessions = listOf(
            "laptop" to session("by-name", "Geocoding", 10),
            "laptop" to session("by-note", "A", 20),
            "laptop" to session("by-last-message", "B", 30, lastText = "The geocoding is done."),
            "laptop" to session("by-branch", "C", 40, branch = "feat/geocoding"),
            "laptop" to session("not-at-all", "D", 50),
        )
        val rows = rank("geocoding", sessions, emptyList(), notes = mapOf("by-note" to "next: ask about the geocoding quota"))
        assertEquals(
            listOf(Triple("by-name", 1, "title"), Triple("by-last-message", 2, "agent"), Triple("by-note", 2, "note"), Triple("by-branch", 4, "branch")),
            rows.map { Triple(it.session.id, it.tier, it.kind) },
        )
        assertEquals("next: ask about the geocoding quota", rows[2].snippet)
    }

    @Test
    fun whatTheComputerFoundIsTakenOverWhatTheAppSawOfTheSameMessage_itKnowsWhenItWasSaid() {
        val rows = rank(
            "geocoding", listOf("laptop" to session("s", "A", 9000, lastText = "The geocoding is done.")),
            listOf("laptop" to hit("s", 2, 4000, matchKind = "agent", snippet = "The geocoding is done.")),
        )
        assertEquals(2, rows[0].tier)
        assertEquals(4000L, rows[0].time)
        assertEquals(4000L, rows[0].saidAt)
    }

    @Test
    fun aSessionFoundByWordsInDifferentPlaces_countsForTheWeakestOfThem() {
        val sessions = listOf("pi" to session("s", "Release notes", 10, cwd = "/work/app"))
        val computer = rank("notes pi", sessions, emptyList())
        assertEquals(4, computer[0].tier)
        assertEquals("computer", computer[0].kind)
        assertEquals(1, rank("release notes", sessions, emptyList())[0].tier)
        assertTrue(rank("notes nowhere", sessions, emptyList()).isEmpty())
    }

    @Test
    fun equallyGoodResultsAlwaysComeInTheSameOrder_andAnEmptySearchHasNone() {
        val sessions = listOf("laptop" to session("c", "T", 5), "laptop" to session("a", "T", 5), "laptop" to session("b", "T", 5))
        val hits = listOf("b", "c", "a").map { "laptop" to hit(it, 2, 5) }
        assertEquals(listOf("a", "b", "c"), rank("x", sessions, hits).ids())
        assertTrue(rank("   ", sessions, hits).isEmpty())
    }

    @Test
    fun whatAHitCountsFor_isWhatTheDaemonSays_orFollowsFromWhereTheWordsWereFound() {
        assertEquals(2, hitTier(SearchHit(kind = "message", matchKind = "plan", tier = 2)))
        assertEquals(3, hitTier(SearchHit(kind = "message", matchKind = "history", tier = 3)))
        assertEquals(1, hitTier(SearchHit(kind = "session", matchKind = "title")))
        for (k in listOf("user", "agent", "aside")) assertEquals(2, hitTier(SearchHit(kind = "message", matchKind = k)))
        for (k in listOf("thought", "tool", "plan", "perm", "notice", "history", "")) assertEquals(3, hitTier(SearchHit(kind = "message", matchKind = k)))
    }

    @Test
    fun theLineUnderAResultSaysWhoSaidIt() {
        assertEquals("You", matchLabel("user"))
        assertEquals("", matchLabel("agent"))
        assertEquals("", matchLabel(null))
        assertEquals("Tool call", matchLabel("tool"))
        assertEquals("Thinking", matchLabel("thought"))
        assertEquals("something-new", matchLabel("something-new"))
        assertEquals("In the name", tierLabel(1))
        assertEquals("In messages", tierLabel(2))
        assertEquals("In thinking and tool calls", tierLabel(3))
        assertEquals("In the folder, branch or computer", tierLabel(4))
    }

    @Test
    fun aPieceIsCutAroundTheFirstWordFound() {
        val text = "Start. " + "Nothing here. ".repeat(20) + "The geocoding quota is used up. " + "More text. ".repeat(20)
        val cut = excerpt(text, parseClientSearchTerms("geocoding"))
        assertTrue(cut, cut.contains("The geocoding quota is used up."))
        assertTrue(cut.startsWith("…") && cut.endsWith("…"))
        assertTrue(cut.length < 160)
        assertEquals("short text", excerpt("short text", parseClientSearchTerms("short")))
        assertNull(localMatch(parseClientSearchTerms("absent"), LocalFields(title = "short text")))
    }

    @Test
    fun whatWasFoundForTheWordsAMomentAgo_isKeptWhileMoreIsTyped_andDroppedForOtherWords() {
        assertTrue(stillAnswers("geo", "geocoding"))
        assertTrue(stillAnswers("geocoding", "geo"))
        assertTrue(stillAnswers("geocoding", "geocoding"))
        assertTrue(!stillAnswers("geocoding", "release"))
        assertTrue(!stillAnswers("", "geo"))
    }
}
