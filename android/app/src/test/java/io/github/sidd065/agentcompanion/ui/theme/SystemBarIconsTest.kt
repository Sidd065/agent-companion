package io.github.sidd065.agentcompanion.ui.theme

import android.view.View
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/**
 * Which status bar icons a screen gets. On a real phone in the light theme the terminal's clock and battery
 * were dark on its dark background.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SystemBarIconsTest {
    private val view get() = View(ApplicationProvider.getApplicationContext())

    @Test
    fun iconsFollowTheAppsTheme_andADarkScreenOverridesALightTheme() {
        SystemBarIcons.themeIs(dark = false, view)
        assertFalse("light theme: dark icons", SystemBarIcons.wantsLightIcons())

        SystemBarIcons.darkScreenShown(view) // the terminal
        assertTrue("a dark screen in a light theme: light icons", SystemBarIcons.wantsLightIcons())
        // The terminal opens its select-text page: the new screen is shown before the old one is gone.
        SystemBarIcons.darkScreenShown(view)
        SystemBarIcons.darkScreenGone(view)
        assertTrue("still on a dark screen", SystemBarIcons.wantsLightIcons())
        SystemBarIcons.darkScreenGone(view)
        assertFalse("back on a light screen", SystemBarIcons.wantsLightIcons())

        SystemBarIcons.themeIs(dark = true, view)
        assertTrue("dark theme: light icons", SystemBarIcons.wantsLightIcons())
        SystemBarIcons.darkScreenGone(view) // one "gone" too many does no harm
        SystemBarIcons.themeIs(dark = false, view)
        assertFalse(SystemBarIcons.wantsLightIcons())
    }
}
