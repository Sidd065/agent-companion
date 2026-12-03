package io.github.sidd065.agentcompanion.ui.terminal

import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.graphics.Typeface
import android.net.Uri
import android.text.SpannableString
import android.text.Spanned
import android.text.style.ClickableSpan
import android.util.TypedValue
import android.view.GestureDetector
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.SelectAll
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import io.github.sidd065.agentcompanion.core.TermLink
import io.github.sidd065.agentcompanion.core.TermLinks
import io.github.sidd065.agentcompanion.core.TermScreen
import io.github.sidd065.agentcompanion.core.TermText
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.ui.LocalNav
import io.github.sidd065.agentcompanion.ui.activeConnection
import io.github.sidd065.agentcompanion.ui.components.AppSheet
import io.github.sidd065.agentcompanion.ui.components.ErrorBox
import io.github.sidd065.agentcompanion.ui.components.LoadingBox
import io.github.sidd065.agentcompanion.ui.components.copyText
import io.github.sidd065.agentcompanion.ui.components.shareText
import io.github.sidd065.agentcompanion.ui.theme.DarkScreenStatusBar
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import io.github.sidd065.agentcompanion.ui.theme.hideKeyboard
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** Rows of history read above the visible screen. */
private const val HISTORY_ROWS = 2000

internal val TerminalBackground = Color(0xFF0C0D10)
internal val TerminalForeground = Color(0xFFE6E8EE)
private val TerminalLink = Color(0xFF8AB4F8)

private sealed interface Capture {
    data object Loading : Capture
    data class Failed(val message: String) : Capture
    data class Ready(val screen: TermScreen, val text: TermText) : Capture
}

/**
 * A capture taken while the terminal was still on screen, for the page that opens next. Leaving the terminal
 * detaches this phone from it, and the terminal may then be resized to another viewer's window: the page should
 * show what was on the phone, not what the terminal turned into a moment later.
 */
internal object PendingCapture {
    private var termId: String? = null
    private var screen: TermScreen? = null
    private var takenAt = 0L

    @Synchronized
    fun put(id: String, s: TermScreen) { termId = id; screen = s; takenAt = System.nanoTime() }

    /** The capture for [id] if one was just taken; it is handed out once. */
    @Synchronized
    fun take(id: String): TermScreen? {
        val s = screen.takeIf { termId == id && System.nanoTime() - takenAt < 15_000_000_000L }
        termId = null; screen = null
        return s
    }
}

/** Reads the terminal now and keeps the result for the select-text page; the page reads it itself if this fails. */
internal suspend fun captureForSelectText(conn: HostConnection, termId: String, knownWidth: Int = 0) {
    runCatching { conn.captureTerm(termId, HISTORY_ROWS, knownWidth) }.onSuccess { PendingCapture.put(termId, it) }
}

/**
 * Reads the terminal's text once per [reload]: a still picture, so nothing moves while it is being used.
 * [first] is used instead of the first read when the caller already has a capture.
 */
@Composable
private fun rememberCapture(conn: HostConnection, termId: String, reload: Int, first: TermScreen? = null, knownWidth: Int = 0): Capture {
    var state by remember(conn, termId) { mutableStateOf<Capture>(Capture.Loading) }
    LaunchedEffect(conn, termId, reload) {
        state = Capture.Loading
        state = runCatching {
            val screen = first.takeIf { reload == 0 } ?: conn.captureTerm(termId, HISTORY_ROWS, knownWidth)
            Capture.Ready(screen, withContext(Dispatchers.Default) { TermLinks.parse(screen) })
        }.getOrElse { Capture.Failed(it.message ?: "Couldn't read the terminal") }
    }
    return state
}

/** Opens a web link in the phone's browser. */
internal fun openWebLink(ctx: Context, url: String): Boolean {
    if (!TermLinks.isWeb(url)) return false
    return runCatching {
        ctx.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        true
    }.getOrElse {
        Toast.makeText(ctx, "No app on this phone can open the link", Toast.LENGTH_SHORT).show()
        false
    }
}

/** "github.com", "localhost:3000": enough to recognise a link before reading all of it. */
internal fun linkHost(url: String): String =
    url.substringAfter("://").substringBefore('/').substringBefore('?').substringBefore('#').substringAfterLast('@').ifBlank { url }

/**
 * Every link in the terminal, newest first. A link that does not fit on one row of a phone-sized terminal is
 * listed whole, which is what makes it possible to open or copy it at all.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TerminalLinksSheet(conn: HostConnection, termId: String, onDismiss: () -> Unit, onSelectText: () -> Unit, knownWidth: Int = 0) {
    val ctx = LocalContext.current
    var reload by remember { mutableIntStateOf(0) }
    val state = rememberCapture(conn, termId, reload, knownWidth = knownWidth)
    AppSheet(onDismissRequest = onDismiss, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)) {
        Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Text("Links", style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
            IconButton(onClick = { reload++ }) { Icon(Icons.Outlined.Refresh, "Look again") }
        }
        when (state) {
            Capture.Loading -> LoadingBox(Modifier.fillMaxWidth().padding(vertical = 28.dp), text = "Reading the terminal…")
            is Capture.Failed -> ErrorBox(state.message, Modifier.padding(horizontal = 20.dp, vertical = 12.dp)) { reload++ }
            is Capture.Ready -> {
                val links = remember(state) { TermLinks.newestFirst(state.text.links) }
                if (links.isEmpty()) {
                    Text(
                        if (state.screen.alt) "No links on the screen right now. This program draws its own screen, so only what is visible in the terminal can be searched."
                        else "No links on the screen or in the output above it.",
                        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(horizontal = 20.dp, vertical = 12.dp).testTag("term-links-empty"),
                    )
                } else {
                    Text(
                        if (links.size == 1) "1 link, tap to open" else "${links.size} links, newest first. Tap to open.",
                        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(horizontal = 20.dp),
                    )
                    LazyColumn(Modifier.weight(1f, fill = false).testTag("term-links")) {
                        items(links, key = { it.url }) { link ->
                            LinkRow(link, onOpen = { if (openWebLink(ctx, link.url)) onDismiss() }, onCopy = { ctx.copyText(link.url, "link") })
                        }
                    }
                }
            }
        }
        TextButton(
            onClick = {
                (state as? Capture.Ready)?.let { PendingCapture.put(termId, it.screen) }
                onDismiss(); onSelectText()
            },
            modifier = Modifier.padding(start = 8.dp, top = 4.dp, bottom = 16.dp).navigationBarsPadding().testTag("term-links-select"),
        ) {
            Icon(Icons.Outlined.SelectAll, null, Modifier.size(18.dp))
            Spacer(Modifier.width(8.dp))
            Text("Select text from this terminal")
        }
    }
}

@Composable
private fun LinkRow(link: TermLink, onOpen: () -> Unit, onCopy: () -> Unit) {
    ListItem(
        leadingContent = { Icon(Icons.AutoMirrored.Outlined.OpenInNew, null, tint = MaterialTheme.colorScheme.primary) },
        headlineContent = { Text(linkHost(link.url), maxLines = 1, overflow = TextOverflow.Ellipsis) },
        supportingContent = {
            Column {
                // An address that was pieced together is shown at greater length, so that it can be checked.
                Text(link.url, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace, maxLines = if (link.exact) 4 else 10, overflow = TextOverflow.Ellipsis)
                if (!link.exact) {
                    Text(
                        "Put together from ${link.ranges.size} rows of the screen. Check it reads right.",
                        style = MaterialTheme.typography.labelSmall, color = LocalExtra.current.warning,
                    )
                }
            }
        },
        trailingContent = { IconButton(onClick = onCopy) { Icon(Icons.Outlined.ContentCopy, "Copy link") } },
        colors = ListItemDefaults.colors(containerColor = Color.Transparent),
        modifier = Modifier.clickable(onClick = onOpen).testTag("term-link"),
    )
}

/**
 * The terminal's text as an ordinary page of selectable text. Selecting in the live terminal is fragile: new
 * output cancels the selection, and a wrapped line is copied with a break in it. Here the text stands still,
 * wrapped lines are whole, and the usual handles, Copy and Share work across as many lines as needed.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TerminalTextScreen(termId: String, fontSp: Int) {
    val ctx = LocalContext.current
    val nav = LocalNav.current
    val conn = activeConnection() ?: return
    val terms by conn.terms.collectAsState()
    val name = terms.firstOrNull { it.id == termId }?.name.orEmpty()
    var reload by remember { mutableIntStateOf(0) }
    val first = remember(termId) { PendingCapture.take(termId) }
    val state = rememberCapture(conn, termId, reload, first)
    val ready = state as? Capture.Ready
    DarkScreenStatusBar()
    // Nothing is typed on this page. A keyboard the terminal left up would cover half of the text, and the
    // terminal cannot always put it away itself: opened from its menu, the menu holds the input focus.
    val view = LocalView.current
    LaunchedEffect(Unit) { hideKeyboard(view) }
    Scaffold(
        containerColor = TerminalBackground,
        topBar = {
            TopAppBar(
                colors = TopAppBarDefaults.topAppBarColors(
                    containerColor = TerminalBackground, titleContentColor = TerminalForeground,
                    navigationIconContentColor = TerminalForeground, actionIconContentColor = TerminalForeground,
                ),
                title = {
                    Column {
                        Text("Select text", style = MaterialTheme.typography.titleMedium)
                        if (name.isNotBlank()) {
                            Text(name, style = MaterialTheme.typography.labelSmall, color = LocalExtra.current.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                },
                navigationIcon = { IconButton(onClick = { nav.popBackStack() }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back") } },
                actions = {
                    IconButton(onClick = { reload++ }) { Icon(Icons.Outlined.Refresh, "Read the terminal again") }
                    IconButton(enabled = ready != null, onClick = { ready?.let { ctx.copyText(it.text.plain, "terminal") } }) { Icon(Icons.Outlined.ContentCopy, "Copy all") }
                    IconButton(enabled = ready != null, onClick = { ready?.let { ctx.shareText(it.text.plain, name) } }) { Icon(Icons.Outlined.Share, "Share") }
                },
            )
        },
    ) { pad ->
        Column(Modifier.padding(pad).fillMaxSize()) {
            Text(
                when {
                    ready?.screen?.alt == true -> "Long-press to select. This program draws its own screen, so only what the terminal shows now is here."
                    else -> "Long-press to select, then drag the handles. Tap a link to open it."
                },
                style = MaterialTheme.typography.labelMedium, color = LocalExtra.current.muted,
                modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 4.dp),
            )
            when (state) {
                Capture.Loading -> LoadingBox(Modifier.fillMaxSize(), text = "Reading the terminal…")
                is Capture.Failed -> ErrorBox(state.message, Modifier.padding(16.dp)) { reload++ }
                is Capture.Ready ->
                    if (state.text.plain.isBlank()) {
                        Text("The terminal is empty.", color = LocalExtra.current.muted, modifier = Modifier.padding(16.dp))
                    } else {
                        // A full-screen program is read from the top; scrolling output is read from its end.
                        SelectableTerminalText(state.text, fontSp, startAtEnd = !state.screen.alt, modifier = Modifier.weight(1f))
                    }
            }
        }
    }
}

/** A link in the selectable text. Screen readers activate it through [onClick]; touches go through [linkAt]. */
internal class TermLinkSpan(val url: String) : ClickableSpan() {
    override fun onClick(widget: View) { openWebLink(widget.context, url) }
}

/** The link under a touch, if the touch is on its text (not in the empty space beside a short row). */
internal fun linkAt(tv: TextView, x: Float, y: Float): String? {
    val layout = tv.layout ?: return null
    val tx = x - tv.totalPaddingLeft + tv.scrollX
    val ty = y - tv.totalPaddingTop + tv.scrollY
    if (ty < 0 || ty > layout.height) return null
    val line = layout.getLineForVertical(ty.toInt())
    if (tx < layout.getLineLeft(line) || tx > layout.getLineRight(line)) return null
    val offset = layout.getOffsetForHorizontal(line, tx)
    val text = tv.text as? Spanned ?: return null
    return text.getSpans(offset, offset, TermLinkSpan::class.java).firstOrNull()?.url
}

@SuppressLint("ClickableViewAccessibility")
@Composable
private fun SelectableTerminalText(text: TermText, fontSp: Int, startAtEnd: Boolean, modifier: Modifier = Modifier) {
    val content = remember(text) {
        SpannableString(text.plain).also { sp ->
            for (link in text.links) for (r in link.ranges) sp.setSpan(TermLinkSpan(link.url), r.first, r.last + 1, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
    }
    AndroidView(
        // Clipped: a view hosted in Compose is not kept inside its box by its parent, and a scrolled page of
        // text would otherwise draw over the hint above it.
        modifier = modifier.fillMaxSize().clipToBounds().testTag("term-text"),
        factory = { c ->
            val d = c.resources.displayMetrics.density
            val tv = TextView(c).apply {
                typeface = Typeface.MONOSPACE
                setTextSize(TypedValue.COMPLEX_UNIT_SP, fontSp.toFloat())
                setTextColor(TerminalForeground.toArgb())
                setLinkTextColor(TerminalLink.toArgb())
                highlightColor = TerminalLink.copy(alpha = 0.4f).toArgb()
                // The same side margin as the live terminal, so a row that fits there fits here.
                setPadding((4 * d).toInt(), (4 * d).toInt(), (4 * d).toInt(), (48 * d).toInt())
                setTextIsSelectable(true)
                val taps = GestureDetector(c, object : GestureDetector.SimpleOnGestureListener() {
                    override fun onSingleTapUp(e: MotionEvent): Boolean {
                        val url = linkAt(this@apply, e.x, e.y) ?: return false
                        return openWebLink(c, url)
                    }
                })
                // Never consumed: selecting, scrolling and the system's own text actions keep working.
                setOnTouchListener { _, ev -> taps.onTouchEvent(ev); false }
            }
            ScrollView(c).apply {
                isFillViewport = true
                addView(tv, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT))
                tag = tv
            }
        },
        update = { sv ->
            val tv = sv.tag as TextView
            if (tv.tag !== content) {
                tv.tag = content
                tv.setText(content, TextView.BufferType.SPANNABLE)
                // The newest output is at the end. Its position is only known once the new text is laid out.
                tv.addOnLayoutChangeListener(object : View.OnLayoutChangeListener {
                    override fun onLayoutChange(v: View, l: Int, top: Int, r: Int, bottom: Int, ol: Int, ot: Int, or: Int, ob: Int) {
                        v.removeOnLayoutChangeListener(this)
                        sv.post { sv.scrollTo(0, if (startAtEnd) bottom - top else 0) }
                    }
                })
            }
        },
    )
}
