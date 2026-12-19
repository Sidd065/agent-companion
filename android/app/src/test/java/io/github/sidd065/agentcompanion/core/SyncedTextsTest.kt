package io.github.sidd065.agentcompanion.core

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Test

/** Text that is the same on all of a user's devices: what goes to the computer and when, and what is taken from it. */
@OptIn(ExperimentalCoroutinesApi::class)
class SyncedTextsTest {

    /** A device: its texts, and a computer that can be reached or not. */
    private class Device(scope: TestScope, private val can: Boolean = true) {
        val texts = HashMap<String, SyncedTexts.Local>()
        val pushed = ArrayList<Pair<String, String>>()
        var online = true
        var clock = 1000L
        /** How long the computer takes to take a text. */
        var pushMs = 0L
        private fun get(s: String) = texts[s] ?: SyncedTexts.Local("", 0, null)
        lateinit var sync: SyncedTexts
        private val port = object : SyncedTexts.Port {
            override fun canSync() = can
            override suspend fun push(sessionId: String, text: String) {
                if (!online) throw java.io.IOException("out of reach")
                if (pushMs > 0) kotlinx.coroutines.delay(pushMs)
                pushed += sessionId to text
            }
            override fun read(sessionId: String) = get(sessionId)
            override fun replace(sessionId: String, text: String) {
                texts[sessionId] = get(sessionId).copy(text = text, editedAt = clock)
                sync.edited(sessionId) // as the composer does for every change, whoever made it
            }
            override fun agreed(sessionId: String, text: String) {
                texts[sessionId] = get(sessionId).copy(synced = text)
            }
        }

        init {
            sync = SyncedTexts(scope, port, 600)
        }

        fun text(s: String) = get(s).text

        /** The user types. */
        fun type(s: String, text: String) {
            clock += 10
            texts[s] = get(s).copy(text = text, editedAt = clock)
            sync.edited(s)
        }
    }

    @Test
    fun whatIsTyped_goesToTheComputerAMomentAfterTheLastKeystroke_once() = runTest {
        val d = Device(this)
        d.type("s1", "H")
        d.type("s1", "He")
        advanceTimeBy(500)
        d.type("s1", "Hello")
        runCurrent()
        assertEquals(emptyList<Pair<String, String>>(), d.pushed)
        advanceTimeBy(601)
        assertEquals(listOf("s1" to "Hello"), d.pushed)
        advanceTimeBy(5000)
        assertEquals(1, d.pushed.size)
    }

    @Test
    fun itGoesAtOnceWhenAsked_leavingTheThread_theAppGoingAway() = runTest {
        val d = Device(this)
        d.type("s1", "Leaving now")
        d.type("s2", "And this one")
        d.sync.flush("s1")
        runCurrent()
        assertEquals(listOf("s1" to "Leaving now"), d.pushed)
        d.sync.flush()
        runCurrent()
        assertEquals(listOf("s1", "s2"), d.pushed.map { it.first })
    }

    @Test
    fun beforeAThreadIsDeleted_whatWaitsGoesAtOnce_andSettleReturnsWhenTheComputerHasIt() = runTest {
        val d = Device(this)
        d.type("s1", "Notes written just now")
        d.type("s2", "Another thread's")
        d.sync.settle("s1")
        assertEquals(listOf("s1" to "Notes written just now"), d.pushed)
        assertEquals(false, d.sync.waiting("s1"))
        // The other thread's goes in its own time.
        advanceTimeBy(5000)
        assertEquals(listOf("s1", "s2"), d.pushed.map { it.first })
        // Nothing waiting: nothing is sent, and it returns at once.
        d.sync.settle("s1")
        d.sync.settle("never-written-in")
        assertEquals(2, d.pushed.size)
    }

    @Test
    fun settle_waitsForWhatIsOnItsWay_thenSendsWhatWasTypedMeanwhile() = runTest {
        val d = Device(this)
        d.pushMs = 300
        d.type("s1", "First")
        advanceTimeBy(601) // its sending has begun, and takes a while
        assertEquals(true, d.sync.waiting("s1"))
        d.type("s1", "First, and more")
        d.sync.settle("s1")
        assertEquals(listOf("s1" to "First", "s1" to "First, and more"), d.pushed)
        assertEquals(false, d.sync.waiting("s1"))
        advanceTimeBy(5000)
        assertEquals(2, d.pushed.size)
    }

    @Test
    fun whatAnotherDeviceWrote_isTaken_andNotSentBack() = runTest {
        val d = Device(this)
        d.sync.remote("s1", "From the laptop", 5000)
        assertEquals("From the laptop", d.text("s1"))
        d.sync.remote("s1", "From the laptop, and more", 6000)
        assertEquals("From the laptop, and more", d.text("s1"))
        // Emptied there (it was sent from the laptop): empty here.
        d.sync.remote("s1", "", 7000)
        assertEquals("", d.text("s1"))
        advanceTimeBy(5000)
        assertEquals(emptyList<Pair<String, String>>(), d.pushed)
    }

    @Test
    fun whatIsBeingTypedHere_staysWhenTheComputerSaysSomethingOlder() = runTest {
        val d = Device(this)
        d.type("s1", "Typing he")
        // The computer's word of an earlier state arrives while the newer text waits to be sent.
        d.sync.remote("s1", "Typing", 5000)
        assertEquals("Typing he", d.text("s1"))
        advanceTimeBy(601)
        assertEquals(listOf("s1" to "Typing he"), d.pushed)
        // Its own change coming back changes nothing.
        d.sync.remote("s1", "Typing he", 6000)
        advanceTimeBy(5000)
        assertEquals("Typing he", d.text("s1"))
        assertEquals(1, d.pushed.size)
    }

    @Test
    fun afterBeingOutOfTouch_whicheverWasWrittenLastStays() = runTest {
        val d = Device(this)
        d.online = false
        d.type("s1", "Written on the train")
        advanceTimeBy(700)
        assertEquals(emptyList<Pair<String, String>>(), d.pushed)
        // Back in reach. The computer has something older: ours stays and goes there.
        d.online = true
        d.sync.remote("s1", "Written at home, earlier", d.clock - 500)
        runCurrent()
        assertEquals("Written on the train", d.text("s1"))
        assertEquals(listOf("s1" to "Written on the train"), d.pushed)

        // The other way round: the computer has something newer.
        val e = Device(this)
        e.online = false
        e.type("s1", "Written on the train")
        advanceTimeBy(700)
        e.online = true
        e.sync.remote("s1", "Written at home, later", e.clock + 500)
        assertEquals("Written at home, later", e.text("s1"))
        advanceTimeBy(5000)
        assertEquals(emptyList<Pair<String, String>>(), e.pushed)
    }

    @Test
    fun anAppWithTextOfItsOwn_andAComputerThatHasNone_handsItsTextOver() = runTest {
        val d = Device(this)
        d.online = false
        d.type("s1", "Notes kept on this phone by an older version")
        advanceTimeBy(700)
        d.online = true
        d.sync.remote("s1", "", 0)
        runCurrent()
        assertEquals(listOf("s1" to "Notes kept on this phone by an older version"), d.pushed)
        assertEquals("Notes kept on this phone by an older version", d.text("s1"))
    }

    @Test
    fun aComputerWithAnOlderDaemon_isLeftAlone() = runTest {
        val d = Device(this, can = false)
        d.type("s1", "Stays here")
        d.sync.remote("s1", "A leftover on the computer", 9000)
        advanceTimeBy(5000)
        assertEquals(emptyList<Pair<String, String>>(), d.pushed)
        assertEquals("Stays here", d.text("s1"))
    }
}
