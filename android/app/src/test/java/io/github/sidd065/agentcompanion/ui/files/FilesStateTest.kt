package io.github.sidd065.agentcompanion.ui.files

import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.saveable.SaverScope
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class FilesStateTest {
    private val scope = SaverScope { true }

    @Test fun upAFolderFromOneThatCouldNotBeListed() {
        assertEquals("/home/me", parentFolder("/home/me/proj"))
        assertEquals("/home/me", parentFolder("/home/me/proj/"))
        assertEquals("/", parentFolder("/home"))
        assertNull(parentFolder("/"))
        assertNull(parentFolder("~"))
    }

    @Test fun pickedAndCopiedItemsOutliveTheScreen() {
        val clip = "move" to listOf("/a/x.txt", "/a/y.txt")
        val saved = with(ClipboardSaver) { scope.save(clip) }
        assertEquals(clip, ClipboardSaver.restore(saved!!))
        assertNull(with(ClipboardSaver) { scope.save(null) })

        val picked = mutableStateListOf("/a/x.txt", "/a/z")
        val savedPick = with(SelectionSaver) { scope.save(picked) }
        assertEquals(listOf("/a/x.txt", "/a/z"), SelectionSaver.restore(savedPick!!)!!.toList())
    }
}
