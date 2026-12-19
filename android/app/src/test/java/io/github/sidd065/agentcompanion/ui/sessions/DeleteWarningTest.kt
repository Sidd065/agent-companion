package io.github.sidd065.agentcompanion.ui.sessions

import io.github.sidd065.agentcompanion.core.AgentProfile
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** What the question before deleting a session says, and the words of Recently deleted. */
class DeleteWarningTest {
    private val restorable = "It goes to Recently deleted on dev-box, where it can be restored for 30 days. After that it is deleted for good."

    private fun warn(canRestore: Boolean = true, shares: Int = 0, viewers: Int = 0, note: String? = null) =
        deleteWarning("Claude Code", "dev-box", canRestore, shares, viewers, note)

    @Test fun nothingElseToLose_saysOnlyWhatBecomesOfIt() {
        assertEquals(DeleteWarning(restorable), warn())
        assertEquals(DeleteWarning(restorable), warn(note = "  \n\t "))
        // Without links there is nobody looking through them (the count is of browsers on a link).
        assertEquals(DeleteWarning(restorable), warn(viewers = 2))
    }

    @Test fun aComputerThatKeepsNothing_deletesForGood_asBefore() {
        assertEquals(DeleteWarning("This permanently deletes the conversation from Claude Code on dev-box."), warn(canRestore = false))
        assertEquals("This permanently deletes the conversation from agy on laptop.", deleteWarning("agy", "laptop", false, 0, 0, null).text)
    }

    @Test fun theDaysItIsKept() {
        assertEquals(
            "It goes to Recently deleted on dev-box, where it can be restored for 1 day. After that it is deleted for good.",
            deleteWarning("Codex", "dev-box", true, 0, 0, null, days = 1).text,
        )
    }

    @Test fun aSharedSession_saysItsLinksEnd_andDoNotComeBack() {
        assertEquals(
            "It is shared. Deleting it ends its share link. Restoring it later doesn't bring the link back.",
            warn(shares = 1).shared,
        )
        assertEquals(
            "It is shared. Deleting it ends its 3 share links. Restoring it later doesn't bring the links back.",
            warn(shares = 3).shared,
        )
        val w = warn(shares = 2)
        assertEquals(restorable, w.text)
        assertNull(w.notes)
        assertNull(w.notePreview)
    }

    @Test fun aSharedSessionThatIsOpenNow_saysWhoeverLooksLosesIt() {
        assertEquals(
            "It is shared, and open in 1 browser now. Deleting it ends its share link, and whoever is looking at it loses it. " +
                "Restoring it later doesn't bring the link back.",
            warn(shares = 1, viewers = 1).shared,
        )
        assertEquals(
            "It is shared, and open in 3 browsers now. Deleting it ends its 2 share links, and whoever is looking at it loses it. " +
                "Restoring it later doesn't bring the links back.",
            warn(shares = 2, viewers = 3).shared,
        )
    }

    @Test fun withoutRecentlyDeleted_thereIsNoRestoringToSpeakOf() {
        assertEquals("It is shared. Deleting it ends its 2 share links.", warn(canRestore = false, shares = 2).shared)
        assertEquals(
            "It is shared, and open in 1 browser now. Deleting it ends its share link, and whoever is looking at it loses it.",
            warn(canRestore = false, shares = 1, viewers = 1).shared,
        )
    }

    @Test fun aSessionWithNotes_saysWhereTheyGo_andShowsTheirStart() {
        val kept = warn(note = "- [ ] call the bank\n- [x] pay rent")
        assertEquals("It has notes. They are kept with it in Recently deleted.", kept.notes)
        assertEquals("- [ ] call the bank - [x] pay rent", kept.notePreview)
        assertNull(kept.shared)

        val lost = warn(canRestore = false, note = "the notes that matter")
        assertEquals("It has notes. They are deleted with it.", lost.notes)
        assertEquals("the notes that matter", lost.notePreview)
    }

    @Test fun sharedWithNotes_saysBoth() {
        val w = warn(shares = 1, viewers = 2, note = "Plan:\n\n  ship on Friday")
        assertEquals(restorable, w.text)
        assertEquals(
            "It is shared, and open in 2 browsers now. Deleting it ends its share link, and whoever is looking at it loses it. " +
                "Restoring it later doesn't bring the link back.",
            w.shared,
        )
        assertEquals("It has notes. They are kept with it in Recently deleted.", w.notes)
        assertEquals("Plan: ship on Friday", w.notePreview)
    }

    @Test fun theStartOfLongNotes_onOneLine() {
        val words = (1..80).joinToString(" \n ") { "word$it" }
        val p = notePreview(words)!!
        assertTrue(p, p.endsWith("…"))
        assertEquals(161, p.length)
        assertTrue(p, p.startsWith("word1 word2 word3 "))
        assertTrue("no line breaks or runs of spaces: $p", !p.contains('\n') && !p.contains("  "))
        // Up to the limit nothing is cut; past it, what is cut does not end in a space.
        val exact = "x".repeat(160)
        assertEquals(exact, notePreview(exact))
        assertEquals("a".repeat(159) + "…", notePreview("a".repeat(159) + " " + "b".repeat(10)))
        assertNull(notePreview(null))
        assertNull(notePreview(""))
        assertEquals("short", notePreview("  short  "))
    }

    @Test fun whenItWasDeleted_andWhenItIsDeletedForGood() {
        val now = 1_800_000_000_000L
        val min = 60_000L
        val hour = 60 * min
        val day = 24 * hour
        assertEquals("Deleted just now", deletedAgo(now - 20_000, now))
        assertEquals("Deleted just now", deletedAgo(now + 5_000, now)) // a computer whose clock is ahead
        assertEquals("Deleted 1 minute ago", deletedAgo(now - min, now))
        assertEquals("Deleted 59 minutes ago", deletedAgo(now - 59 * min - 59_000, now))
        assertEquals("Deleted 1 hour ago", deletedAgo(now - hour, now))
        assertEquals("Deleted 5 hours ago", deletedAgo(now - 5 * hour - 10 * min, now))
        assertEquals("Deleted 1 day ago", deletedAgo(now - day - hour, now))
        assertEquals("Deleted 29 days ago", deletedAgo(now - 29 * day - 2 * hour, now))

        // Just deleted: the whole 30 days are ahead.
        assertEquals("Deleted for good in 30 days", deletedForGoodIn(now + 30 * day - 20_000, now))
        assertEquals("Deleted for good in 2 days", deletedForGoodIn(now + 2 * day, now))
        assertEquals("Deleted for good in 1 day", deletedForGoodIn(now + day + 3 * hour, now))
        assertEquals("Deleted for good in 5 hours", deletedForGoodIn(now + 5 * hour - 10 * min, now))
        assertEquals("Deleted for good in 1 hour", deletedForGoodIn(now + hour, now))
        assertEquals("Deleted for good in less than an hour", deletedForGoodIn(now + 59 * min, now))
        assertEquals("Deleted for good soon", deletedForGoodIn(now, now))
        assertEquals("Deleted for good soon", deletedForGoodIn(now - hour, now))
    }

    @Test fun theAgentsName_andAnotherClaudeAccountsOwn() {
        val agents = listOf(
            AgentProfile("claude", "Claude Code", driver = "claude"),
            AgentProfile("claude-work", "Work", driver = "claude", account = "Work"),
            AgentProfile("codex", "Codex", driver = "codex"),
        )
        assertEquals("Claude Code", agentName("claude", agents))
        assertEquals("Claude · Work", agentName("claude-work", agents))
        assertEquals("Codex / OpenRouter", agentName("codex", agents))
        assertEquals("agy", agentName("agy", agents))
        assertEquals("agy", agentName(null, emptyList()))
        // An account removed since then: its id is all there is to go by.
        assertEquals("Claude-old", agentName("claude-old", agents))
    }

    @Test fun emptyingRecentlyDeleted_saysHowManyGo() {
        assertEquals("The 1 session in it is deleted for good. This can't be undone.", emptyTrashText(1))
        assertEquals("The 4 sessions in it are deleted for good. This can't be undone.", emptyTrashText(4))
    }
}
