package io.github.sidd065.agentcompanion.ui.chat

import io.github.sidd065.agentcompanion.core.Item
import io.github.sidd065.agentcompanion.core.Perm
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class UnansweredRefusalTest {
    private fun perm(state: String, chosen: String?, answer: String? = null) = Item(
        id = "p1",
        kind = "perm",
        state = state,
        perm = Perm(reqId = "r1", tool = "Bash", chosen = chosen, answer = answer?.let { Json.parseToJsonElement(it) }),
    )

    @Test
    fun saysHowLongTheComputerWaited() {
        assertEquals("no answer in 2 min", unansweredRefusal(perm("resolved", "deny", """{"unanswered":true,"afterMs":120000}""")))
        assertEquals("no answer in 30 s", unansweredRefusal(perm("resolved", "deny", """{"unanswered":true,"afterMs":30000}""")))
        assertEquals("no answer", unansweredRefusal(perm("resolved", "deny", """{"unanswered":true}""")))
    }

    @Test
    fun isNullWhenSomeoneAnswered() {
        assertNull(unansweredRefusal(perm("resolved", "deny")))
        assertNull(unansweredRefusal(perm("resolved", "deny", """{"message":"not now"}""")))
        assertNull(unansweredRefusal(perm("resolved", "allow")))
        assertNull(unansweredRefusal(perm("pending", null, """{"unanswered":true,"afterMs":120000}""")))
    }
}
