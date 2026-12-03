package io.github.sidd065.agentcompanion.net

import io.github.sidd065.agentcompanion.ui.sessions.reconnectingText
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.EOFException
import java.io.IOException
import java.net.ConnectException
import java.net.SocketException
import java.net.SocketTimeoutException
import java.net.UnknownHostException

/**
 * What the phone says while it cannot reach a computer. The network stack's own words ("unexpected end of
 * stream on http://127.0.0.1:19573/...") used to be shown as they were.
 */
class ConnectionWordsTest {
    private fun why(t: Throwable) = SecureSocket.failureReason(t, null)

    @Test
    fun aConnectionThatWentAway_isSaidPlainly() {
        for (t in listOf(
            IOException("unexpected end of stream on http://127.0.0.1:19573/..."),
            SocketException("Connection reset"),
            SocketException("Software caused connection abort"),
            SocketException("Broken pipe"),
            SocketException("Socket closed"),
            IOException("stream was reset: CANCEL"),
            IOException("Canceled"),
            EOFException(),
        )) {
            assertEquals(t.toString(), "The connection dropped.", why(t))
        }
    }

    @Test
    fun nothingListening_isSaidPlainly_withWhatIsUsuallyBehindIt() {
        val w = why(ConnectException("Failed to connect to /127.0.0.1:19573"))
        assertTrue(w, w.startsWith("Nothing answered at the host's address."))
        assertTrue(w, "restarting" in w)
        assertFalse("no address or port in it", "127.0.0.1" in w)
    }

    @Test
    fun theReasonsThatWereAlreadyPlain_stay() {
        assertTrue(why(UnknownHostException("x.trycloudflare.com")).startsWith("Can't find the host's address"))
        assertEquals("The host didn't respond in time.", why(SocketTimeoutException("timeout")))
        // Something this list does not know is passed on rather than hidden.
        assertEquals("certificate pinning failure", why(IOException("certificate pinning failure")))
    }

    @Test
    fun theBanner_saysConnectingFirst_thenReconnectingWithTheReason() {
        assertEquals("Connecting to dev-box…", reconnectingText("dev-box", 1, null))
        assertEquals("Reconnecting to dev-box… The connection dropped.", reconnectingText("dev-box", 2, "The connection dropped."))
        assertEquals("Reconnecting to dev-box…", reconnectingText("dev-box", 2, null))
    }

    @Test
    fun theBanner_addsWhatIsUsuallyWrong_onceTheQuickTriesAreUsedUp() {
        val late = reconnectingText("dev-box", 5, "The connection dropped.")
        assertTrue(late, late.endsWith("The computer may be asleep or offline, or its address may have changed."))
        // Not on top of a reason that already says as much.
        val refused = SecureSocket.failureReason(ConnectException("Failed to connect to /10.0.0.5:8765"), null)
        assertEquals("Reconnecting to dev-box… $refused", reconnectingText("dev-box", 9, refused))
    }
}
