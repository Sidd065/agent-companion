package io.github.sidd065.agentcompanion.ui

import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isEnabled
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import io.github.sidd065.agentcompanion.ui.sessions.NewSessionScreen
import org.junit.After
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

/**
 * The first minutes with a computer nobody has used the app with yet: no sessions, so no recently used folders.
 * Found on a real phone: the new-session page had no folder chosen and its folder picker opened empty, because
 * the daemon answered "recent: null" and the app expected a list.
 */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class FirstUsePhoneTest : PhoneScreenTestBase() {

    private var current: TestDaemon? = null
    override val daemon: TestDaemon get() = current!!

    @After
    fun stopDaemon() { current?.stop(); current = null }

    private fun startsInHome_andThePickerListsIt() {
        val conn = connect()
        try {
            assertTrue("this needs a daemon with no sessions yet", conn.sessions.value.isEmpty())
            composeRule.setContent { Harness { NewSessionScreen(initialCwd = "", initialText = "") } }
            // The home folder is chosen without being asked for.
            waitFor("the home folder to be chosen") { composeRule.onAllNodesWithText("~").fetchSemanticsNodes().isNotEmpty() }
            assertTrue("no folder was left to choose", composeRule.onAllNodesWithText("Choose a directory").fetchSemanticsNodes().isEmpty())

            composeRule.onNodeWithText("Change").performClick()
            waitFor("the picker to list what is in the home folder") { composeRule.onAllNodesWithText("project").fetchSemanticsNodes().isNotEmpty() }
            saveShot("first-use-folder-picker.png")
            println("PICKER SHOWS: ${textsOnScreen()}")
            waitFor("the folder to be usable") {
                composeRule.onAllNodes(hasText("Use this folder") and isEnabled()).fetchSemanticsNodes().isNotEmpty()
            }
            composeRule.onNodeWithText("project").performClick()
            waitFor("the project folder to open") { composeRule.onAllNodesWithText("~/project").fetchSemanticsNodes().isNotEmpty() }
            composeRule.onNodeWithText("Use this folder").performClick()
            waitFor("the picker to close with the folder chosen") {
                composeRule.onAllNodesWithText("Use this folder").fetchSemanticsNodes().isEmpty() &&
                    composeRule.onAllNodesWithText("~/project").fetchSemanticsNodes().isNotEmpty()
            }
        } finally {
            conn.close()
        }
    }

    @Test
    fun newSession_onAComputerWithNoSessionsYet_startsInTheHomeFolder() {
        current = TestDaemon.start()
        startsInHome_andThePickerListsIt()
    }

    /** The daemons already installed answer null for "no recent folders"; the phone is usually updated first. */
    @Test
    fun newSession_onAnOlderDaemonWithNoSessionsYet_startsInTheHomeFolder() {
        val bin = System.getenv("AGENTC_OLD_DAEMON_BIN")?.takeIf { it.isNotBlank() }?.let { File(it.replaceFirst("~", System.getProperty("user.home")!!)) }
        assumeTrue("AGENTC_OLD_DAEMON_BIN does not name the previous release's daemon", bin != null && bin.canExecute())
        current = TestDaemon.start(bin)
        println("OLD DAEMON: ${daemon.version}")
        startsInHome_andThePickerListsIt()
    }
}
