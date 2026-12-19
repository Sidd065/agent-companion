package io.github.sidd065.agentcompanion.ui.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class ComposerStateTest {
    @Test fun quoteGoesAfterTheDraftWithRoomToReply() {
        val c = ComposerState()
        c.setText("Please do this:  ")
        c.appendQuote("Use a mutex.\n\n```go\nmu.Lock()\n```", heading = "Side answer to: How to fix the race?")
        assertEquals(
            "Please do this:\n\n> Side answer to: How to fix the race?\n>\n> Use a mutex.\n>\n> ```go\n> mu.Lock()\n> ```\n\n",
            c.value.text,
        )
        assertEquals(c.value.text.length, c.value.selection.start) // cursor ready below the quote
    }

    @Test fun quoteIntoAnEmptyDraft() {
        val c = ComposerState()
        c.appendQuote("One line")
        assertEquals("> One line\n\n", c.value.text)
    }

    @Test fun insertedTextGoesAfterTheDraft() {
        val c = ComposerState()
        c.appendText("- [ ] a note")
        assertEquals("- [ ] a note", c.value.text)
        c.setText("My draft  \n")
        c.appendText("- [ ] a note")
        assertEquals("My draft\n- [ ] a note", c.value.text)
    }

    @Test fun aMessageThatCouldNotBeSentComesBackWithItsAttachments() {
        val c = ComposerState()
        val file = Pending(type = "path", name = "notes.md", path = "/home/me/notes.md")
        c.restore("Look at this", listOf(file))
        assertEquals("Look at this", c.value.text)
        assertEquals(listOf(file), c.attachments.toList())
        // What was typed meanwhile stays, and an attachment still there isn't added twice.
        c.setText("something new")
        c.restore("Look at this", listOf(file))
        assertEquals("something new", c.value.text)
        assertEquals(1, c.attachments.size)
    }

    @Test fun draftsArePerHostAndSession() {
        val a = Drafts.of("h1", "s1")
        a.setText("draft")
        assertSame(a, Drafts.of("h1", "s1"))
        assertEquals("", Drafts.of("h2", "s1").value.text)
    }

    @Test fun expandButtonVisibilityRules() {
        assertFalse(shouldShowComposerExpandButton(""))
        assertFalse(shouldShowComposerExpandButton("Quick reply"))
        assertTrue(shouldShowComposerExpandButton("This\nIs a\nMulti\nLine"))
        assertTrue(shouldShowComposerExpandButton("A single longer prompt line that crosses forty-five chars easily"))
        assertTrue(shouldShowComposerExpandButton("Short wrapped", visualLineCount = 2))
    }
}
