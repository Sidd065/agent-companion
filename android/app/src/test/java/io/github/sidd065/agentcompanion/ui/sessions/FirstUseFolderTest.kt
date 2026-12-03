package io.github.sidd065.agentcompanion.ui.sessions

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Test

/** What the new-session page reads out of the daemon's fs.home answer. */
class FirstUseFolderTest {
    private fun info(json: String) = Json.parseToJsonElement(json).jsonObject

    @Test
    fun noRecentFolders_saidAsNull_isNone() {
        // Daemons up to 0.6.8 on a computer with no sessions yet.
        val i = info("""{"home":"/home/u","recent":null}""")
        assertEquals(emptyList<String>(), recentFolders(i))
        assertEquals("/home/u", homeFolder(i))
    }

    @Test
    fun noRecentFolders_saidAsAnEmptyListOrNotAtAll_isNone() {
        assertEquals(emptyList<String>(), recentFolders(info("""{"home":"/home/u","recent":[]}""")))
        assertEquals(emptyList<String>(), recentFolders(info("""{"home":"/home/u"}""")))
    }

    @Test
    fun recentFolders_areReadInOrder_withoutBlanksOrOddEntries() {
        val i = info("""{"home":"/home/u","recent":["/home/u/app","",null,{"x":1},"/srv/site"]}""")
        assertEquals(listOf("/home/u/app", "/srv/site"), recentFolders(i))
    }

    @Test
    fun aMissingHome_isBlank_notAnError() {
        assertEquals("", homeFolder(info("""{"recent":[]}""")))
        assertEquals("", homeFolder(info("""{"home":null}""")))
    }
}
