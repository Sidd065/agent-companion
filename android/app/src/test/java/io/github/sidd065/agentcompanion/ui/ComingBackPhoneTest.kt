package io.github.sidd065.agentcompanion.ui

import io.github.sidd065.agentcompanion.net.ConnState
import kotlinx.coroutines.runBlocking
import org.junit.AfterClass
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/**
 * Switching to another app and back. A phone cuts the network of an app that is not in front (some within
 * seconds), so the connections are often gone by the time someone comes back: they are made again at once, and
 * without a banner while that is quick.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class ComingBackPhoneTest : PhoneScreenTestBase() {

    companion object {
        private lateinit var shared: TestDaemon

        @JvmStatic
        @BeforeClass
        fun startDaemon() { shared = TestDaemon.start() }

        @JvmStatic
        @AfterClass
        fun stopDaemon() { shared.stop() }
    }

    override val daemon: TestDaemon get() = shared

    /** Waits in real time: the connection runs on its own threads, not on the screen's. */
    private fun until(what: String, timeoutMs: Long, cond: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (!cond()) {
            if (System.currentTimeMillis() > deadline) throw AssertionError("gave up waiting for: $what")
            Thread.sleep(25)
        }
    }

    @Test
    fun aConnectionThatDroppedWhileAway_isMadeAgainAtOnceWhenTheAppIsBack_quietlyWhileThatIsQuick() {
        val conn = connect()
        try {
            daemon.goAway()
            until("the app to notice that the computer is gone", 40_000) { conn.rpc.state.value is ConnState.Connecting }
            assertTrue("right after a drop it is not news yet", (conn.rpc.state.value as ConnState.Connecting).quiet)
            // While the app is not in front the tries go on, each after a longer wait than the one before.
            until("several failed tries", 40_000) { ((conn.rpc.state.value as? ConnState.Connecting)?.attempt ?: 0) >= 4 }
            assertFalse("after a while it is news", (conn.rpc.state.value as ConnState.Connecting).quiet)

            daemon.comeBack()
            val back = System.currentTimeMillis()
            conn.rpc.resume() // what the app does when it is in front again
            assertTrue("coming back is quiet at first", (conn.rpc.state.value as? ConnState.Connecting)?.quiet == true)
            until("the connection to be back", 10_000) { conn.rpc.state.value is ConnState.Connected }
            val took = System.currentTimeMillis() - back
            assertTrue("back at once, not after the wait between tries ($took ms)", took < RpcQuiet)
        } finally {
            conn.close()
        }
    }

    @Test
    fun aConnectionThatSeemsToBeThere_butCarriesNothing_isMadeAgainWhenTheAppIsBack() {
        val conn = connect()
        try {
            daemon.pause()
            conn.rpc.resume()
            until("the silent connection to be given up", 10_000) { conn.rpc.state.value !is ConnState.Connected }
            assertTrue("and quietly", (conn.rpc.state.value as ConnState.Connecting).quiet)
            daemon.unpause()
            until("the connection to be back", 40_000) { conn.rpc.state.value is ConnState.Connected }
            runBlocking { conn.rpc.call("ping", timeoutMs = 5_000) }
        } finally {
            runCatching { daemon.unpause() }
            conn.close()
        }
    }

    private val RpcQuiet = io.github.sidd065.agentcompanion.net.RpcClient.QUIET_MS
}
