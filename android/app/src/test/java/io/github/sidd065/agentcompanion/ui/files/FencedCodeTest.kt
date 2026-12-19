package io.github.sidd065.agentcompanion.ui.files

import io.github.sidd065.agentcompanion.ui.components.extractFencedCodeContent
import org.intellij.markdown.MarkdownElementTypes
import org.intellij.markdown.MarkdownTokenTypes
import org.intellij.markdown.flavours.gfm.GFMFlavourDescriptor
import org.intellij.markdown.parser.MarkdownParser
import org.junit.Assert.assertEquals
import org.junit.Test

class FencedCodeTest {
    /** The top-level blocks the renderer sees in [md]. */
    private fun blocks(md: String) = MarkdownParser(GFMFlavourDescriptor()).buildMarkdownTreeFromString(md)
        .children.filter { it.type != MarkdownTokenTypes.EOL }

    @Test fun aFenceInsideTheFileDoesNotEndTheCodeBlock() {
        val readme = "# Use\n\n```sh\nmake run\n```\n\nThat's all."
        val md = fencedCode(readme, "markdown")
        assertEquals("````markdown\n$readme\n````", md)
        val b = blocks(md)
        assertEquals(1, b.size)
        assertEquals(MarkdownElementTypes.CODE_FENCE, b[0].type)
        assertEquals("markdown" to readme, extractFencedCodeContent(md))
    }

    @Test fun theFenceIsLongerThanAnyRunOfBackticks() {
        assertEquals("```kotlin\nval x = 1\n```", fencedCode("val x = 1", "kotlin"))
        assertEquals("``````\na ````` b\n``````", fencedCode("a ````` b", null))
    }
}
