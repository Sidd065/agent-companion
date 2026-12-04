package io.github.sidd065.agentcompanion.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.Chat
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationRail
import androidx.compose.material3.NavigationRailItem
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.navigation.NavGraph.Companion.findStartDestination
import androidx.navigation.NavHostController
import androidx.navigation.compose.currentBackStackEntryAsState
import io.github.sidd065.agentcompanion.ui.files.FilesScreen
import io.github.sidd065.agentcompanion.ui.sessions.SessionsScreen
import io.github.sidd065.agentcompanion.ui.terminal.TerminalsScreen

/**
 * How the app lays itself out, by the room its window has.
 *
 * A phone held upright has room for one thing at a time: a list, or what was picked from it, with the four
 * sections along the bottom. A tablet (or a window that wide) has room to keep things in view:
 *
 *  - [rail]: the four sections are a rail down the left edge, where a thumb holding a tablet is, and the
 *    bottom of the screen is the content's;
 *  - [twoPane]: a list stays where it is and what is picked from it opens beside it. The list shows which
 *    one is open, picking another one replaces it, and Back closes it.
 *
 * A phone on its side is as wide as a small tablet and a third as tall: it stays a phone.
 */
data class AppLayout(val rail: Boolean = false, val twoPane: Boolean = false) {
    companion object {
        fun of(width: Dp, height: Dp): AppLayout {
            val tall = height >= 480.dp
            return AppLayout(rail = tall && width >= 600.dp, twoPane = tall && width >= 760.dp)
        }
    }
}

val LocalAppLayout = staticCompositionLocalOf { AppLayout() }

/** The layout in use, for code that navigates from outside a composition (a click handler). */
object AppLayoutNow {
    @Volatile var value = AppLayout()
}

/** What is open beside the list, so that the list can show it. */
data class OpenDetail(val route: String = "", val host: String = "", val sessionId: String = "", val termId: String = "", val path: String = "")

val LocalOpenDetail = staticCompositionLocalOf { OpenDetail() }

internal val listTabs = setOf(Routes.SESSIONS, Routes.FILES, Routes.TERMS)

/** The section the app is in: the last of the four that was opened, whatever is open on top of it. */
internal fun currentTab(nav: NavHostController): String =
    listOf(Routes.FILES, Routes.TERMS, Routes.MANAGE).firstOrNull { r -> runCatching { nav.getBackStackEntry(r) }.isSuccess } ?: Routes.SESSIONS

/**
 * Opens something that was picked from a list. Beside the list, where there is room for both, in place of
 * whatever was picked before (so that Back closes it instead of walking through everything that was looked
 * at); over the list on a phone.
 */
fun NavHostController.openFromList(route: String) {
    if (!AppLayoutNow.value.twoPane) {
        navigate(route)
        return
    }
    val tab = currentTab(this)
    navigate(route) {
        popUpTo(tab) { inclusive = false }
        launchSingleTop = true
    }
}

internal data class Section(val route: String, val label: String, val icon: ImageVector)

internal val sections = listOf(
    Section(Routes.SESSIONS, "Sessions", Icons.AutoMirrored.Outlined.Chat),
    Section(Routes.FILES, "Files", Icons.Outlined.Folder),
    Section(Routes.TERMS, "Terminals", Icons.Outlined.Terminal),
    Section(Routes.MANAGE, "Host", Icons.Outlined.Tune),
)

internal fun NavHostController.openSection(route: String) {
    navigate(route) {
        popUpTo(graph.findStartDestination().id) { saveState = true }
        launchSingleTop = true
        restoreState = true
    }
}

/** The four sections down the left edge, and the app's settings at its foot. */
@Composable
internal fun AppRail(nav: NavHostController, tab: String) {
    NavigationRail(containerColor = MaterialTheme.colorScheme.surfaceContainer, modifier = Modifier.testTag("app-rail")) {
        Spacer(Modifier.height(8.dp))
        sections.forEach { s ->
            NavigationRailItem(
                selected = tab == s.route,
                onClick = { if (tab != s.route || nav.currentDestination?.route != s.route) nav.openSection(s.route) },
                icon = { Icon(s.icon, null) },
                label = { Text(s.label) },
                modifier = Modifier.testTag("rail-${s.route}"),
            )
        }
        Spacer(Modifier.weight(1f))
        IconButton(onClick = { nav.navigate("settings") { launchSingleTop = true } }, modifier = Modifier.testTag("rail-settings")) {
            Icon(Icons.Outlined.Settings, "Settings")
        }
        Spacer(Modifier.height(12.dp))
    }
}

/** A list as the left of two panes. Each section's list keeps its place while another section is looked at. */
@Composable
internal fun ListPane(tab: String) {
    val holder = rememberSaveableStateHolder()
    holder.SaveableStateProvider(tab) {
        when (tab) {
            Routes.SESSIONS -> SessionsScreen()
            Routes.FILES -> HostScope(null) { FilesScreen(initialPath = "") }
            Routes.TERMS -> TerminalsScreen()
        }
    }
}

/** What the right pane says while nothing is open in it. */
@Composable
internal fun DetailPlaceholder(tab: String) {
    val (icon, title, body) = when (tab) {
        Routes.FILES -> Triple(Icons.Outlined.Folder, "No file open", "Pick a file from the list to read or edit it here.")
        Routes.TERMS -> Triple(Icons.Outlined.Terminal, "No terminal open", "Pick a terminal or a desktop from the list, or start a new terminal.")
        else -> Triple(Icons.AutoMirrored.Outlined.Chat, "No session open", "Pick a session from the list, or start a new one.")
    }
    Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background).testTag("detail-placeholder"), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(32.dp).widthIn(max = 360.dp)) {
            Icon(icon, null, Modifier.size(44.dp), tint = MaterialTheme.colorScheme.outline)
            Text(title, style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text(body, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.outline, textAlign = TextAlign.Center)
        }
    }
}

/**
 * The line between the two panes. Dragged, it gives the list more room or less; dragged all the way to the
 * left, or tapped, it puts the list away, and what is open has the whole width (a terminal, a wide diff).
 * Tapped again, the list is back.
 */
@Composable
private fun PaneDivider(collapsed: Boolean, onToggle: () -> Unit, onDrag: (Float) -> Unit, onDragEnd: () -> Unit) {
    val drag = rememberDraggableState { onDrag(it) }
    Box(
        Modifier.fillMaxHeight().width(14.dp).background(MaterialTheme.colorScheme.surfaceContainerLow)
            .draggable(drag, Orientation.Horizontal, onDragStopped = { onDragEnd() })
            .clickable(onClick = onToggle)
            .semantics {
                contentDescription = if (collapsed) "Show the list" else "Hide the list"
                stateDescription = if (collapsed) "list hidden" else "list shown"
            }
            .testTag("pane-divider"),
        contentAlignment = Alignment.Center,
    ) {
        Box(Modifier.size(width = 4.dp, height = 44.dp).background(MaterialTheme.colorScheme.outlineVariant, RoundedCornerShape(2.dp)))
    }
}

/**
 * The app on a wide screen: the rail, the list of the section that is open (where it has one), and beside it
 * whatever [host] shows, which is the same navigation the phone layout fills its whole screen with.
 */
@Composable
internal fun WideShell(nav: NavHostController, layout: AppLayout, totalWidth: Dp, host: @Composable () -> Unit) {
    val entry by nav.currentBackStackEntryAsState()
    val route = entry?.destination?.route.orEmpty()
    val tab = remember(entry) { currentTab(nav) }
    // A desktop is a whole screen of its own: it gets the window.
    val immersive = route.startsWith("desktop")
    val density = LocalDensity.current
    var listWidth by rememberSaveable { mutableFloatStateOf(0f) }
    var collapsed by rememberSaveable { mutableStateOf(false) }
    val standard = if (totalWidth >= 1100.dp) 380.dp else 320.dp
    val width = if (listWidth > 0f) listWidth.dp else standard
    val open = remember(entry) {
        val a = entry?.arguments
        OpenDetail(
            route = route, host = a?.getString("h").orEmpty(), sessionId = a?.getString("sid").orEmpty(),
            termId = a?.getString("tid").orEmpty(), path = a?.getString("path").orEmpty(),
        )
    }
    val two = layout.twoPane && tab in listTabs && !immersive
    SideEffect { AppLayoutNow.value = layout }
    CompositionLocalProvider(LocalOpenDetail provides open) {
        Row(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background)) {
            if (!immersive) AppRail(nav, tab)
            if (two) {
                if (!collapsed) {
                    Surface(Modifier.width(width).fillMaxHeight().testTag("list-pane"), color = MaterialTheme.colorScheme.background) { ListPane(tab) }
                }
                PaneDivider(
                    collapsed = collapsed,
                    onToggle = { collapsed = !collapsed },
                    onDrag = { px ->
                        val next = (if (collapsed) 0f else width.value) + px / density.density
                        if (collapsed) {
                            if (next > 60f) {
                                collapsed = false
                                listWidth = 280f
                            }
                        } else {
                            listWidth = next.coerceIn(120f, minOf(520f, totalWidth.value * 0.5f))
                        }
                    },
                    onDragEnd = {
                        // Too narrow to be a list: away with it. Otherwise no narrower than a list can be read.
                        if (!collapsed && listWidth > 0f && listWidth < 220f) {
                            collapsed = true
                            listWidth = 0f
                        } else if (listWidth in 220f..280f) {
                            listWidth = 280f
                        }
                    },
                )
            }
            Box(Modifier.weight(1f).fillMaxHeight().testTag("detail-pane")) { host() }
        }
    }
}

/**
 * Keeps what is read line by line (a conversation, a form, settings) from growing wider than is comfortable
 * to read, in the middle of a wide pane. On a phone it changes nothing.
 */
@Composable
fun ReadableWidth(modifier: Modifier = Modifier, max: Dp = 840.dp, content: @Composable () -> Unit) {
    Box(modifier.fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
        Box(Modifier.widthIn(max = max).fillMaxWidth()) { content() }
    }
}

/**
 * For the body of a page that is read from top to bottom (a form, settings): at most [max] wide, in the
 * middle of the pane. Put it after the page's scrolling, so that the whole width of the pane scrolls it.
 */
fun Modifier.readable(max: Dp = 720.dp): Modifier = this.wrapContentWidth(Alignment.CenterHorizontally).widthIn(max = max).fillMaxWidth()

/** Padding that keeps a list's rows within [max] in the middle of a pane of [available] width, while the whole width scrolls. */
fun readablePadding(available: Dp, max: Dp = 840.dp, top: Dp = 0.dp, bottom: Dp = 0.dp): PaddingValues {
    val side = ((available - max) / 2).coerceAtLeast(0.dp)
    return PaddingValues(start = side, end = side, top = top, bottom = bottom)
}
