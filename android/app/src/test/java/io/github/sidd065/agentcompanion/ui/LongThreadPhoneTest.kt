package io.github.sidd065.agentcompanion.ui

import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.performScrollToKey
import io.github.sidd065.agentcompanion.ui.chat.ChatScreen
import kotlinx.serialization.json.addJsonObject
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonObject
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

/**
 * A thread of thousands of items (a long-running project). Sent whole it was more than the phone could read:
 * the app ran out of memory and was closed. The phone now gets its latest part, and the part before when the
 * conversation is scrolled up to it.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class LongThreadPhoneTest : PhoneScreenTestBase() {

    companion object {
        const val ID = "10ab0000-0000-4000-8000-000000003000"
        // Three parts before the latest one: 400, 400 and 100 items.
        const val COUNT = 1300
        private lateinit var shared: TestDaemon

        @JvmStatic
        @BeforeClass
        fun startDaemon() { shared = TestDaemon.start(seed = ::writeLongThread) }

        @JvmStatic
        @AfterClass
        fun stopDaemon() { shared.stop() }

        /** A Claude thread of [COUNT] items: a message every 50, answers, and tool calls with a page of output. */
        private fun writeLongThread(state: File, work: File) {
            val t0 = 1_790_000_000_000L
            val items = buildJsonArray {
                for (i in 0 until COUNT) addJsonObject {
                    put("id", "it-%05d".format(i)); put("seq", i + 1); put("ts", t0 + i * 1000L)
                    when {
                        i % 50 == 0 -> { put("kind", "user"); put("text", "Step %d of the long thread".format(i / 50)) }
                        i % 10 == 1 -> { put("kind", "agent"); put("text", "Answer %05d".format(i)) }
                        else -> {
                            put("kind", "tool")
                            putJsonObject("tool") {
                                put("callId", "call-$i"); put("name", "Bash"); put("kind", "execute"); put("title", "Run step $i")
                                put("status", "completed")
                                putJsonObject("input") { put("command", "echo $i") }
                                putJsonObject("output") { put("stdout", "x".repeat(200)) }
                            }
                        }
                    }
                }
            }
            val file = buildJsonObject {
                putJsonObject("meta") {
                    put("id", ID); put("agent", "claude"); put("cwd", work.absolutePath); put("title", "A long thread")
                    put("skipPermissions", true); put("createdAt", t0); put("updatedAt", t0 + COUNT * 1000L)
                }
                put("seq", COUNT)
                put("items", items)
            }
            File(state, "sessions").apply { mkdirs() }.resolve("$ID.json").writeText(file.toString())
        }
    }

    override val daemon: TestDaemon get() = shared

    @Test
    fun aLongThread_opensWithItsLatestPart_andTheRestComesWhenScrolledUpTo() {
        val conn = connect()
        try {
            val store = conn.store(ID)
            composeRule.setContent { Harness { ChatScreen(sessionId = ID, prefill = "") } }
            waitFor("the latest part of the thread", 30_000) { store.loaded.value && store.items.isNotEmpty() }
            assertEquals("the phone holds the latest 400 items", 400, store.items.size)
            assertEquals("it-%05d".format(COUNT - 1), store.items.last().id)
            assertEquals("and knows how many come before them", COUNT - 400, store.older.value)
            waitFor("the newest answer on screen") { textsOnScreen().contains("Answer 01291") }

            // Scrolling up to the top: the earlier parts come in one after the other, in order, to the start.
            repeat(6) {
                if (store.older.value > 0) {
                    val before = store.older.value
                    composeRule.onNodeWithTag("chat-timeline").performScrollToKey("earlier")
                    waitFor("an earlier part", 20_000) { store.older.value < before }
                }
            }
            waitFor("the whole thread", 20_000) { store.older.value == 0 && store.items.size == COUNT }
            store.items.forEachIndexed { i, it -> assertEquals("in order", "it-%05d".format(i), it.id) }
            // What was on screen stayed put as the parts came in above it; the start is at the top of the list.
            val list = composeRule.onNodeWithTag("chat-timeline")
            waitFor("its first message on screen") {
                settle()
                list.performScrollToIndex(list.fetchSemanticsNode().config[SemanticsProperties.CollectionInfo].rowCount - 1)
                settle()
                textsOnScreen().contains("Step 0 of the long thread")
            }
            assertTrue(composeRule.onAllNodes(hasTestTag("load-earlier")).fetchSemanticsNodes().isEmpty())
        } finally {
            conn.close()
        }
    }
}
