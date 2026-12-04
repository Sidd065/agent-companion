package io.github.sidd065.agentcompanion.ui

import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.net.HostConnection
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.AfterClass
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.BeforeClass
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * The app on a tablet: the whole app as it starts, in a window the size of a tablet's screen, against a real
 * daemon. A tablet has room to keep a list in view beside what was picked from it; a phone does not, and a
 * phone on its side is not a tablet.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w1344dp-h807dp-land-xhdpi")
class TabletLayoutTest : PhoneScreenTestBase() {

    companion object {
        private lateinit var box: TestDaemon
        private var trip = ""
        private var groceries = ""

        @JvmStatic
        @BeforeClass
        fun startDaemon() {
            box = TestDaemon.start()
            val c = box.newConnection()
            c.start()
            runBlocking { kotlinx.coroutines.withTimeout(10_000) { c.rpc.state.first { it is io.github.sidd065.agentcompanion.net.ConnState.Connected } } }
            trip = box.startThread(c, "Trip plan", "Where shall we go?")
            groceries = box.startThread(c, "Grocery list", "What do we need?")
            c.close()
        }

        @JvmStatic
        @AfterClass
        fun stopDaemon() {
            runCatching { box.stop() }
        }
    }

    override val daemon: TestDaemon get() = box

    private var conn: HostConnection? = null

    @After
    fun closeConnection() {
        runCatching { conn?.close() }
    }

    private fun shown(text: String) = composeRule.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()
    private fun tagged(tag: String) = composeRule.onAllNodesWithTag(tag).fetchSemanticsNodes().isNotEmpty()
    /** Something that was said in the conversation that is open (the list only quotes the last answer). */
    private fun said(text: String) = composeRule.onAllNodesWithText(text).fetchSemanticsNodes().isNotEmpty()
    private fun widthOf(tag: String) = composeRule.onNodeWithTag(tag).fetchSemanticsNode().boundsInRoot.width
    private fun leftOf(tag: String) = composeRule.onNodeWithTag(tag).fetchSemanticsNode().boundsInRoot.left

    private fun open() {
        conn = box.connect(app)
        composeRule.setContent { AppRoot() }
        waitFor("the sessions") { shown("Trip plan") && shown("Grocery list") }
    }

    private fun back() {
        composeRule.runOnUiThread { composeRule.activity.onBackPressedDispatcher.onBackPressed() }
        settle()
    }

    /** A conversation is open: its message box is there. */
    private fun chatOpen() = shown("Message Fakeacp")

    @Test
    fun theListStaysInView_andWhatIsPickedOpensBesideIt() {
        open()
        assertTrue("the sections are a rail at the side", tagged("app-rail") && tagged("rail-sessions") && tagged("rail-terms"))
        assertTrue("the list and, beside it, room for what is picked", tagged("list-pane") && tagged("detail-pane"))
        waitFor("word that nothing is open yet") { tagged("detail-placeholder") && shown("No session open") }
        assertTrue("the list is the narrower of the two", widthOf("list-pane") < widthOf("detail-pane"))
        assertTrue("and stands to the left", leftOf("list-pane") < leftOf("detail-pane"))
        saveShot("tablet-sessions.png")

        composeRule.onNodeWithText("Trip plan").performClick()
        waitFor("the conversation beside the list") { chatOpen() && said("Where shall we go?") }
        assertTrue("the list is still there", tagged("list-pane") && shown("Grocery list"))
        assertFalse(tagged("detail-placeholder"))
        saveShot("tablet-conversation.png")

        // Picking another one puts it in the first one's place: Back closes it, it does not walk back through
        // everything that was looked at.
        composeRule.onNodeWithText("Grocery list").performClick()
        waitFor("the other conversation") { said("What do we need?") }
        assertFalse("the first one is gone from the pane", said("Where shall we go?"))
        back()
        waitFor("the pane to be empty again") { tagged("detail-placeholder") }
        assertTrue("the list never left", shown("Trip plan") && shown("Grocery list"))
    }

    @Test
    fun everySectionKeepsWhatWasOpenInIt() {
        open()
        composeRule.onNodeWithText("Trip plan").performClick()
        waitFor("the conversation") { chatOpen() }

        composeRule.onNodeWithTag("rail-terms").performClick()
        waitFor("the terminals") { shown("No terminal open") && shown("Terminals") }
        assertFalse(chatOpen())
        // The files have a list too.
        composeRule.onNodeWithTag("rail-files").performClick()
        waitFor("the files") { shown("No file open") && tagged("list-pane") }
        // The host's page has nothing to pick from: it is one page, in the middle.
        composeRule.onNodeWithTag("rail-manage").performClick()
        waitFor("the host's page") { shown("Machine") }
        assertFalse("no list beside the host's page", tagged("list-pane"))
        saveShot("tablet-host.png")

        composeRule.onNodeWithTag("rail-sessions").performClick()
        waitFor("the conversation that was open, open again") { chatOpen() && said("Where shall we go?") }
    }

    @Test
    fun theLineBetweenThePanesPutsTheListAway_andBringsItBack() {
        open()
        composeRule.onNodeWithText("Trip plan").performClick()
        waitFor("the conversation") { chatOpen() }
        val before = widthOf("detail-pane")
        composeRule.onNodeWithTag("pane-divider").performClick()
        waitFor("the list to be gone") { !tagged("list-pane") }
        assertTrue("the conversation has the room", widthOf("detail-pane") > before + 200)
        assertEquals("list hidden", composeRule.onNodeWithTag("pane-divider").fetchSemanticsNode().config.getOrNull(SemanticsProperties.StateDescription))
        assertTrue(chatOpen())
        composeRule.onNodeWithTag("pane-divider").performClick()
        waitFor("the list to be back") { tagged("list-pane") && shown("Grocery list") }
    }

    @Test
    fun aDesktopHasTheWholeWindow() {
        open()
        composeRule.onNodeWithTag("rail-terms").performClick()
        waitFor("the desktop in the list") { tagged("desktop-row-${box.config.id}") }
        composeRule.onNodeWithTag("desktop-row-${box.config.id}").performClick()
        waitFor("the desktop") { tagged("desktop-screen") }
        assertFalse("no rail and no list beside a desktop", tagged("app-rail") || tagged("list-pane"))
        back()
        waitFor("the terminals again") { tagged("app-rail") && tagged("list-pane") && shown("No terminal open") }
    }

    @Test
    @Config(sdk = [34], qualifiers = "w807dp-h1344dp-port-xhdpi")
    fun heldUpright_aTabletStillHasRoomForBoth() {
        open()
        assertTrue(tagged("app-rail") && tagged("list-pane") && tagged("detail-pane"))
        composeRule.onNodeWithText("Trip plan").performClick()
        waitFor("the conversation beside the list") { chatOpen() && shown("Grocery list") }
        saveShot("tablet-upright.png")
    }

    @Test
    @Config(sdk = [34], qualifiers = "w700dp-h1000dp-port-xhdpi")
    fun aNarrowerWindow_hasTheRailAndOneThingAtATime() {
        open()
        assertTrue("the rail", tagged("app-rail"))
        assertFalse("but no second pane", tagged("list-pane"))
        composeRule.onNodeWithText("Trip plan").performClick()
        waitFor("the conversation in the list's place") { chatOpen() }
        assertFalse(shown("Grocery list"))
        back()
        waitFor("the list again") { shown("Grocery list") }
    }

    @Test
    @Config(sdk = [34], qualifiers = "w800dp-h360dp-land-xxhdpi")
    fun aPhoneOnItsSide_isStillAPhone() {
        open()
        assertFalse("no rail", tagged("app-rail"))
        assertFalse("no second pane", tagged("list-pane"))
        assertTrue("the sections are along the bottom", shown("Terminals") && shown("Host"))
    }

    @Test
    @Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
    fun aPhone_isAsItWas() {
        open()
        assertFalse(tagged("app-rail") || tagged("list-pane"))
        composeRule.onNodeWithText("Trip plan").performClick()
        waitFor("the conversation over the list") { chatOpen() }
        assertFalse(shown("Grocery list"))
        // Two conversations opened one after the other: Back walks through them, as it always did on a phone.
        back()
        waitFor("the list again") { shown("Grocery list") && !chatOpen() }
    }

    @Test
    fun theRoomDecidesTheLayout() {
        assertEquals(AppLayout(rail = false, twoPane = false), AppLayout.of(411.dp, 890.dp))
        assertEquals("a phone on its side", AppLayout(rail = false, twoPane = false), AppLayout.of(890.dp, 411.dp))
        assertEquals("a small tablet upright, half a tablet's screen", AppLayout(rail = true, twoPane = false), AppLayout.of(672.dp, 807.dp))
        assertEquals("a tablet upright", AppLayout(rail = true, twoPane = true), AppLayout.of(807.dp, 1344.dp))
        assertEquals("a tablet on its side", AppLayout(rail = true, twoPane = true), AppLayout.of(1344.dp, 807.dp))
    }
}
