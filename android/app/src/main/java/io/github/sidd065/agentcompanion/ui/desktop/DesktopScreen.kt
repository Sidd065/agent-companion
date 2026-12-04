package io.github.sidd065.agentcompanion.ui.desktop

import android.content.ClipboardManager
import android.os.Handler
import android.os.Looper
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.systemBars
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.ContentPaste
import androidx.compose.material.icons.outlined.DesktopWindows
import androidx.compose.material.icons.outlined.ExpandMore
import androidx.compose.material.icons.outlined.FitScreen
import androidx.compose.material.icons.outlined.Fullscreen
import androidx.compose.material.icons.outlined.Keyboard
import androidx.compose.material.icons.outlined.KeyboardCommandKey
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material.icons.outlined.Mouse
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.TouchApp
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import io.github.sidd065.agentcompanion.desktop.DESKTOP_QUALITIES
import io.github.sidd065.agentcompanion.desktop.DesktopPhase
import io.github.sidd065.agentcompanion.desktop.DesktopSession
import io.github.sidd065.agentcompanion.desktop.KEY_COMBOS
import io.github.sidd065.agentcompanion.desktop.Keysym
import io.github.sidd065.agentcompanion.graph
import io.github.sidd065.agentcompanion.ui.LocalNav
import io.github.sidd065.agentcompanion.ui.activeConnection
import io.github.sidd065.agentcompanion.ui.components.AppSheet
import io.github.sidd065.agentcompanion.ui.components.LocalSnack
import io.github.sidd065.agentcompanion.ui.components.copyText
import io.github.sidd065.agentcompanion.ui.theme.DarkScreenStatusBar
import io.github.sidd065.agentcompanion.ui.theme.findActivity
import kotlinx.coroutines.launch

private val screenBg = Color(0xFF0C0D10)
private val onScreen = Color(0xFFE6E8EE)
private val onScreenMuted = Color(0xFF9AA0AE)

/** A key of the bar above the keyboard: one that is pressed, or one that stays down for the next key. */
private data class BarKey(val label: String, val keysym: Int, val latch: Boolean = false)

private val barKeys = listOf(
    BarKey("ESC", Keysym.Escape), BarKey("TAB", Keysym.Tab),
    BarKey("CTRL", Keysym.ControlL, latch = true), BarKey("ALT", Keysym.AltL, latch = true),
    BarKey("SHIFT", Keysym.ShiftL, latch = true), BarKey("SUPER", Keysym.SuperL, latch = true),
    BarKey("←", Keysym.Left), BarKey("↓", Keysym.Down), BarKey("↑", Keysym.Up), BarKey("→", Keysym.Right),
    BarKey("HOME", Keysym.Home), BarKey("END", Keysym.End), BarKey("PGUP", Keysym.PageUp), BarKey("PGDN", Keysym.PageDown),
    BarKey("DEL", Keysym.Delete), BarKey("INS", Keysym.Insert),
) + (1..12).map { BarKey("F$it", Keysym.f(it)) }

/**
 * What the line under the title says while pictures arrive. What tells how well it goes comes first: on a
 * phone held upright the line is short, and its end is what is cut off.
 */
internal fun desktopStatusLine(width: Int, height: Int, encoder: String, fps: Double?, rttMs: Int?): String = listOfNotNull(
    when (encoder) {
        "h264" -> "H.264"
        "vp8" -> "VP8"
        "jpeg" -> "JPEG"
        "" -> null
        else -> encoder
    },
    fps?.takeIf { it > 0 }?.let { "${it.toInt()} fps" },
    rttMs?.takeIf { it > 0 }?.let { "$it ms" },
    if (width > 0) "$width×$height" else null,
).joinToString(" · ")

/**
 * The graphical desktop of a computer, to look at and to use: with fingers, with the keyboard on the screen
 * and a bar of the keys it lacks, or with a real keyboard and mouse attached to the device.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun DesktopScreen() {
    val ctx = LocalContext.current
    val g = ctx.graph
    val nav = LocalNav.current
    val snack = LocalSnack.current
    val scope = rememberCoroutineScope()
    val conn = activeConnection() ?: return
    val settings by g.prefs.flow.collectAsState()
    val shareClipboard by rememberUpdatedState(settings.desktopShareClipboard)
    val main = remember { Handler(Looper.getMainLooper()) }

    val renderer = remember(conn) { DesktopRenderer() }
    val session = remember(conn) {
        DesktopSession(conn, renderer, quality = g.prefs.value.desktopQuality, onClipboard = { text ->
            if (shareClipboard && text.isNotEmpty()) main.post { runCatching { ctx.copyText(text, "desktop") } }
        })
    }
    var view by remember { mutableStateOf<DesktopView?>(null) }
    DisposableEffect(session) {
        renderer.onNeedRefresh = { session.refresh() }
        onDispose {
            view?.releaseKeys()
            session.close()
            renderer.release()
        }
    }
    // Nobody looks while the app is not on the screen.
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) { view?.releaseKeys(); session.pause() }
    LifecycleEventEffect(Lifecycle.Event.ON_START) { session.resume() }

    val phase by session.phase.collectAsState()
    val info by session.info.collectAsState()
    val message by session.message.collectAsState()
    val hint by session.hint.collectAsState()
    val screen by session.screen.collectAsState()
    val encoder by session.encoder.collectAsState()
    val stats by session.stats.collectAsState()
    val quality by session.quality.collectAsState()
    val unlocking by session.unlocking.collectAsState()

    var menu by remember { mutableStateOf(false) }
    var keysSheet by remember { mutableStateOf(false) }
    var fullScreen by remember { mutableStateOf(false) }
    var zoomed by remember { mutableStateOf(false) }
    val latched = remember { mutableStateListOf<Int>() }
    var barHeight by remember { mutableIntStateOf(0) }
    val trackpad = settings.desktopTouchMode == "trackpad"

    DarkScreenStatusBar()
    // Full screen: the system's bars go too, and come back with a swipe from the edge.
    val hostView = LocalView.current
    DisposableEffect(fullScreen) {
        val window = hostView.context.findActivity()?.window
        val controller = window?.let { WindowCompat.getInsetsController(it, hostView) }
        if (fullScreen) {
            controller?.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            controller?.hide(WindowInsetsCompat.Type.systemBars())
        }
        onDispose { controller?.show(WindowInsetsCompat.Type.systemBars()) }
    }

    // Back closes the desktop, except the "back" that Android makes of a mouse's side button: that button was
    // pressed on the desktop (a browser there goes back), and the picture stays.
    androidx.activity.compose.BackHandler {
        if (view?.wasMouseBack() != true) nav.popBackStack()
    }

    val density = LocalDensity.current
    val imeBottom = WindowInsets.ime.getBottom(density)
    val navBottom = WindowInsets.navigationBars.getBottom(density)
    val keyboardUp = imeBottom > navBottom
    val covered = if (keyboardUp) imeBottom - navBottom + barHeight else 0
    LaunchedEffect(view, covered) { view?.coveredBottom = covered }
    LaunchedEffect(view, trackpad) { view?.touchMode = if (trackpad) TouchMode.Trackpad else TouchMode.Touch }
    LaunchedEffect(view, settings.desktopFollowSize) { view?.followSize = settings.desktopFollowSize }

    val hostName = conn.config.label
    val live = phase == DesktopPhase.Live
    // A real keyboard's shortcuts that Android keeps for itself (Alt+Tab, the Windows key, Ctrl+Esc) go to the
    // desktop while its picture is live. Android has had a way to ask for that since 16 QPR2; holding Esc
    // gives the keyboard back to Android, and Home, Overview and Power are always Android's.
    DisposableEffect(live, hostView) {
        val window = hostView.context.findActivity()?.window
        val can = android.os.Build.VERSION.SDK_INT >= 36 && android.os.Build.VERSION.SDK_INT_FULL >= android.os.Build.VERSION_CODES_FULL.BAKLAVA_1
        if (live && can && window != null) {
            runCatching { window.attributes = window.attributes.apply { setKeyboardCaptureEnabled(true) } }
        }
        onDispose {
            if (live && can && window != null) runCatching { window.attributes = window.attributes.apply { setKeyboardCaptureEnabled(false) } }
        }
    }
    val status = when (phase) {
        DesktopPhase.Asking -> "asking…"
        DesktopPhase.Connecting -> "connecting…"
        DesktopPhase.Live -> desktopStatusLine(screen?.width ?: 0, screen?.height ?: 0, encoder, stats?.fps, stats?.rttMs).ifBlank { "live" }
        DesktopPhase.Lost -> "reconnecting…"
        DesktopPhase.Locked -> "locked"
        DesktopPhase.Unavailable -> "not available"
        DesktopPhase.Ended -> "ended"
    }

    fun pressKey(k: BarKey) {
        if (k.latch) {
            if (!latched.remove(k.keysym)) latched += k.keysym
            return
        }
        session.combo(latched.toList() + k.keysym)
        latched.clear()
    }

    fun paste() {
        val text = ctx.getSystemService(ClipboardManager::class.java)?.primaryClip?.getItemAt(0)?.coerceToText(ctx)?.toString().orEmpty()
        if (text.isEmpty()) scope.launch { snack.showSnackbar("There is no text on this device's clipboard.") } else session.paste(text)
    }

    Column(
        Modifier.fillMaxSize().background(screenBg).testTag("desktop-screen").semantics { stateDescription = phase.name },
    ) {
        if (!fullScreen) {
            Row(
                // Room for whatever the system draws along the top: the status bar, or the title bar a window has where apps run in windows.
                Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.systemBars.only(WindowInsetsSides.Top + WindowInsetsSides.Horizontal)).height(52.dp).padding(horizontal = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                IconButton(onClick = { nav.popBackStack() }, modifier = Modifier.testTag("desktop-back-btn")) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back", tint = onScreen) }
                Column(Modifier.weight(1f).padding(horizontal = 4.dp)) {
                    // The computer's name alone: four buttons leave a phone held upright little room, and "desktop" is what is on the screen.
                    Text(hostName, color = onScreen, style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text(status, color = onScreenMuted, style = MaterialTheme.typography.labelSmall, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.testTag("desktop-status"))
                }
                IconButton(enabled = live, onClick = { if (keyboardUp) view?.hideKeyboard() else view?.showKeyboard() }, modifier = Modifier.testTag("desktop-keyboard-btn")) {
                    Icon(Icons.Outlined.Keyboard, "Keyboard", tint = if (live) onScreen else onScreenMuted)
                }
                IconButton(
                    onClick = { scope.launch { g.prefs.update { it.copy(desktopTouchMode = if (trackpad) "touch" else "trackpad") } } },
                    modifier = Modifier.testTag("desktop-mode-btn").semantics { stateDescription = if (trackpad) "trackpad" else "touch" },
                ) {
                    Icon(if (trackpad) Icons.Outlined.Mouse else Icons.Outlined.TouchApp, if (trackpad) "The picture is a touchpad. Tap for touching the screen itself." else "Fingers touch the screen itself. Tap for a touchpad.", tint = onScreen)
                }
                IconButton(enabled = live, onClick = { keysSheet = true }, modifier = Modifier.testTag("desktop-keys-btn")) {
                    Icon(Icons.Outlined.KeyboardCommandKey, "Key combinations", tint = if (live) onScreen else onScreenMuted)
                }
                Box {
                    IconButton(onClick = { menu = true }, modifier = Modifier.testTag("desktop-more-btn")) { Icon(Icons.Outlined.MoreVert, "More", tint = onScreen) }
                    DropdownMenu(menu, { menu = false }) {
                        DropdownMenuItem(text = { Text("Paste this device's clipboard") }, leadingIcon = { Icon(Icons.Outlined.ContentPaste, null) }, enabled = live, onClick = { menu = false; paste() })
                        if (zoomed) DropdownMenuItem(text = { Text("Show the whole screen") }, leadingIcon = { Icon(Icons.Outlined.FitScreen, null) }, onClick = { menu = false; view?.fit() })
                        DropdownMenuItem(text = { Text("Full screen") }, leadingIcon = { Icon(Icons.Outlined.Fullscreen, null) }, onClick = { menu = false; fullScreen = true })
                        HorizontalDivider()
                        DESKTOP_QUALITIES.forEach { (id, label) ->
                            DropdownMenuItem(
                                text = { Text("Picture: $label") },
                                leadingIcon = { if (quality == id) Icon(Icons.Outlined.Check, null) else Spacer(Modifier.size(24.dp)) },
                                onClick = {
                                    menu = false
                                    session.setQuality(id)
                                    scope.launch { g.prefs.update { it.copy(desktopQuality = id) } }
                                },
                                modifier = Modifier.testTag("desktop-quality-$id"),
                            )
                        }
                        HorizontalDivider()
                        DropdownMenuItem(
                            text = { Text("What is copied there is copied here") },
                            leadingIcon = { if (settings.desktopShareClipboard) Icon(Icons.Outlined.Check, null) else Spacer(Modifier.size(24.dp)) },
                            onClick = { menu = false; scope.launch { g.prefs.update { it.copy(desktopShareClipboard = !it.desktopShareClipboard) } } },
                        )
                        if (info?.resizable == true) {
                            DropdownMenuItem(
                                text = { Text("Its screen takes this device's shape") },
                                leadingIcon = { if (settings.desktopFollowSize) Icon(Icons.Outlined.Check, null) else Spacer(Modifier.size(24.dp)) },
                                onClick = {
                                    menu = false
                                    val on = !settings.desktopFollowSize
                                    scope.launch { g.prefs.update { it.copy(desktopFollowSize = on) } }
                                    if (on) view?.wantedSize()?.let { (w, h) -> session.resize(w, h) }
                                },
                            )
                        }
                        DropdownMenuItem(text = { Text("Reconnect") }, leadingIcon = { Icon(Icons.Outlined.Refresh, null) }, onClick = { menu = false; session.retryNow() })
                    }
                }
            }
        }
        Box(Modifier.weight(1f).fillMaxWidth().then(if (fullScreen) Modifier else Modifier.navigationBarsPadding())) {
            AndroidView(
                modifier = Modifier.fillMaxSize().testTag("desktop-picture"),
                factory = { c ->
                    DesktopView(c, renderer).apply {
                        this.session = session
                        this.latched = { latched.toList() }
                        this.onLatchUsed = { latched.clear() }
                        this.onZoom = { zoomed = it }
                        this.onBack = { nav.popBackStack() }
                        this.onLaidOut = { w, h -> session.start(w, h) }
                        view = this
                    }
                },
            )
            if (fullScreen) {
                // The way back out of full screen: small, in a corner, and still there when everything else is gone.
                Surface(
                    onClick = { fullScreen = false },
                    shape = CircleShape, color = Color(0x99202228), contentColor = onScreen,
                    modifier = Modifier.align(Alignment.TopEnd).statusBarsPadding().padding(8.dp).size(36.dp).testTag("desktop-leave-fullscreen-btn"),
                ) { Box(contentAlignment = Alignment.Center) { Icon(Icons.Outlined.ExpandMore, "Leave full screen", Modifier.size(22.dp)) } }
            }
            if (!live) {
                DesktopNotice(
                    phase = phase, hostName = hostName, message = message, hint = hint, hasPicture = renderer.hasPicture,
                    canUnlock = info?.canUnlock == true, unlocking = unlocking,
                    onUnlock = { session.unlock { msg -> scope.launch { snack.showSnackbar(msg) } } },
                    onRetry = { session.retryNow() },
                    modifier = Modifier.align(if (phase == DesktopPhase.Lost && renderer.hasPicture) Alignment.BottomCenter else Alignment.Center),
                )
            }
            if (keyboardUp && live) {
                // The keys a keyboard on a screen lacks, right above it.
                Row(
                    Modifier.align(Alignment.BottomStart).offset { IntOffset(0, -(imeBottom - navBottom).coerceAtLeast(0)) }
                        .fillMaxWidth().background(MaterialTheme.colorScheme.surfaceContainer).onSizeChanged { barHeight = it.height }
                        .horizontalScroll(rememberScrollState()).padding(vertical = 4.dp).testTag("desktop-keys-bar"),
                ) {
                    barKeys.forEach { k ->
                        val active = k.latch && k.keysym in latched
                        Box(
                            Modifier.padding(horizontal = 2.dp).height(38.dp)
                                .background(if (active) MaterialTheme.colorScheme.primary else Color.Transparent, RoundedCornerShape(8.dp))
                                .clickable { pressKey(k) }.padding(horizontal = 12.dp).testTag("desktop-key-${k.label}"),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(k.label, style = MaterialTheme.typography.labelLarge, fontFamily = FontFamily.Monospace,
                                color = if (active) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurface)
                        }
                    }
                }
            }
        }
    }

    if (keysSheet) {
        AppSheet(onDismissRequest = { keysSheet = false }) {
            Column(Modifier.padding(horizontal = 20.dp).padding(bottom = 28.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text("Key combinations", style = MaterialTheme.typography.titleMedium)
                Text("Pressed on $hostName, not on this device.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Spacer(Modifier.height(4.dp))
                KEY_COMBOS.forEach { c ->
                    Row(
                        Modifier.fillMaxWidth().clickable { keysSheet = false; session.combo(c.keys) }.padding(vertical = 12.dp).testTag("desktop-combo-${c.id}"),
                        verticalAlignment = Alignment.CenterVertically,
                    ) { Text(c.label, style = MaterialTheme.typography.bodyLarge) }
                }
            }
        }
    }
}

/** What is said in place of, or over, the picture while there is none to show. */
@Composable
private fun DesktopNotice(
    phase: DesktopPhase, hostName: String, message: String, hint: String, hasPicture: Boolean,
    canUnlock: Boolean, unlocking: Boolean, onUnlock: () -> Unit, onRetry: () -> Unit, modifier: Modifier = Modifier,
) {
    if (phase == DesktopPhase.Lost && hasPicture) {
        // The last picture stays; a line says that it is old.
        Surface(modifier.padding(16.dp).testTag("desktop-notice"), shape = RoundedCornerShape(14.dp), color = MaterialTheme.colorScheme.surfaceContainerHigh) {
            Row(Modifier.padding(horizontal = 14.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(message.ifBlank { "Connection lost." } + " Reconnecting…", style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f, fill = false))
                Spacer(Modifier.width(8.dp))
                androidx.compose.material3.TextButton(onClick = onRetry) { Text("Now") }
            }
        }
        return
    }
    Surface(modifier.padding(24.dp).widthIn(max = 420.dp).testTag("desktop-notice"), shape = RoundedCornerShape(18.dp), color = MaterialTheme.colorScheme.surfaceContainerHigh) {
        Column(Modifier.padding(20.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
            when (phase) {
                DesktopPhase.Asking, DesktopPhase.Connecting -> CircularProgressIndicator(Modifier.size(28.dp), strokeWidth = 3.dp)
                DesktopPhase.Locked -> Icon(Icons.Outlined.Lock, null, Modifier.size(32.dp), tint = MaterialTheme.colorScheme.tertiary)
                else -> Icon(Icons.Outlined.DesktopWindows, null, Modifier.size(32.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Text(
                when (phase) {
                    DesktopPhase.Asking -> "Asking $hostName about its desktop…"
                    DesktopPhase.Connecting -> "Connecting to the desktop of $hostName…"
                    else -> message.ifBlank { "The desktop of $hostName cannot be shown." }
                },
                style = MaterialTheme.typography.bodyMedium, textAlign = TextAlign.Center,
            )
            if (hint.isNotBlank()) Text(hint, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center)
            if (phase == DesktopPhase.Locked && canUnlock) {
                Text(
                    "A locked screen shows nothing to anyone. Unlocking it from here needs no password, because this device is already trusted by $hostName. It is locked again when you leave.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center,
                )
                Button(onClick = onUnlock, enabled = !unlocking, modifier = Modifier.testTag("desktop-unlock-btn")) { Text(if (unlocking) "Unlocking…" else "Unlock and show") }
            }
            if (phase == DesktopPhase.Lost || phase == DesktopPhase.Ended || phase == DesktopPhase.Unavailable || (phase == DesktopPhase.Locked && !canUnlock)) {
                OutlinedButton(onClick = onRetry, modifier = Modifier.testTag("desktop-retry-btn")) { Text(if (phase == DesktopPhase.Lost) "Try now" else "Look again") }
            }
        }
    }
}
