package io.github.sidd065.agentcompanion.ui.components

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class MarkdownFolderLinksTest {
    @Test fun relativeLinksLeadToTheFilesNextToTheMarkdownFile() {
        assertEquals("/home/me/proj/docs/guide.md", resolveMarkdownLink("docs/guide.md", "/home/me/proj"))
        assertEquals("/home/me/README.md#L3", resolveMarkdownLink("../README.md#L3", "/home/me/proj"))
        assertEquals("/home/me/proj/My Notes.md", resolveMarkdownLink("./My%20Notes.md", "/home/me/proj"))
        assertEquals("/top.md", resolveMarkdownLink("top.md", "/"))
    }

    @Test fun otherLinksStayAsTheyAre() {
        val others = listOf(
            "https://example.com/a", "file:///home/me/a%20b.md", "/etc/hosts", "#setup",
            "mailto:me@example.com", "me@example.com", "www.example.com",
        )
        for (l in others) assertEquals(l, resolveMarkdownLink(l, "/home/me/proj"))
        // Markdown that isn't a file (a message) has no folder to resolve against.
        assertEquals("docs/guide.md", resolveMarkdownLink("docs/guide.md", ""))
    }

    @Test fun picturesOfAFileAreFoundNextToItAndFileUrlsAreDecoded() {
        val md = "Intro\n\n![arch](img/arch%201.png)\n\n![shot](file:///tmp/Screen%20Shot.png)"
        val media = splitRichMarkdownSegments(md, "/home/me/proj").filterIsInstance<RichMarkdownSegment.Media>()
        assertEquals(listOf("/home/me/proj/img/arch 1.png", "/tmp/Screen Shot.png"), media.map { it.path })
        // In a message a relative picture has no folder; it stays with the Markdown.
        assertTrue(splitRichMarkdownSegments("![arch](img/arch.png)").none { it is RichMarkdownSegment.Media })
    }
}
