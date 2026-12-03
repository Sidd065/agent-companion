package io.github.sidd065.agentcompanion.ui.theme

import android.app.Activity
import android.content.Context
import android.content.ContextWrapper
import android.view.View
import android.view.inputmethod.InputMethodManager
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.ui.platform.LocalView
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat

/** The activity a view lives in, if any. */
internal fun Context.findActivity(): Activity? {
    var c: Context? = this
    while (c is ContextWrapper) {
        if (c is Activity) return c
        c = c.baseContext
    }
    return null
}

/**
 * Keeps the clock and icons of the status bar readable. The app draws under the status bar, and the system
 * picks dark or light icons from its own dark mode alone: with the app's theme set differently, or on the
 * terminal (dark in every theme), they ended up dark on dark.
 */
internal object SystemBarIcons {
    private var themeDark = false
    private var darkScreens = 0

    /** What the icons should be drawn for: true = a dark background, so light icons. */
    internal fun wantsLightIcons(): Boolean = darkScreens > 0 || themeDark

    fun themeIs(dark: Boolean, view: View) { themeDark = dark; apply(view) }
    fun darkScreenShown(view: View) { darkScreens++; apply(view) }
    fun darkScreenGone(view: View) { darkScreens = (darkScreens - 1).coerceAtLeast(0); apply(view) }

    private fun apply(view: View) {
        val window = view.context.findActivity()?.window ?: return
        WindowCompat.getInsetsController(window, view).apply {
            isAppearanceLightStatusBars = !wantsLightIcons()
            // The navigation bar sits on the theme's own surface on every screen.
            isAppearanceLightNavigationBars = !themeDark
        }
    }
}

/** Status bar icons for the app's theme; call once, where the theme is set. */
@Composable
internal fun ThemedSystemBars(dark: Boolean) {
    val view = LocalView.current
    if (view.isInEditMode) return
    DisposableEffect(view, dark) {
        SystemBarIcons.themeIs(dark, view)
        onDispose { }
    }
}

/**
 * For a screen that is dark in every theme (the terminal): light status bar icons for as long as it is shown.
 * Counted, not switched: when one such screen opens another, the new one appears before the old one is gone.
 */
@Composable
fun DarkScreenStatusBar() {
    val view = LocalView.current
    if (view.isInEditMode) return
    DisposableEffect(view) {
        SystemBarIcons.darkScreenShown(view)
        onDispose { SystemBarIcons.darkScreenGone(view) }
    }
}

/**
 * Puts the on-screen keyboard away, whichever view raised it. Asking through the view that raised it is not
 * always possible: it may be gone, or a menu may hold the input focus at that moment.
 */
internal fun hideKeyboard(view: View) {
    view.context.findActivity()?.window?.let { WindowCompat.getInsetsController(it, view).hide(WindowInsetsCompat.Type.ime()) }
    view.context.getSystemService(InputMethodManager::class.java)?.hideSoftInputFromWindow(view.windowToken, 0)
}
