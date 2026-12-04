package io.github.sidd065.agentcompanion.ui.components

import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.remember

/**
 * Keeps a list that rests at its very top there when its content changes.
 *
 * A list whose rows have keys holds on to the row at the top of the screen: when rows are added above it, the
 * list moves along so that the same row stays where it was. That is right for someone reading further down,
 * whose place should not jump. At the very top it is wrong: newer rows arrive above the screen, and what the
 * screen shows is no longer the top of the list.
 *
 * This is how the list of sessions came to show one computer's old sessions while another computer's newer
 * ones sat above them, out of sight: the computers do not answer at the same moment, the first answer fills the
 * screen, and the second one's rows belong above it.
 *
 * [content] is what the rows are made from: a change of any of it is a change of the list. Someone who has
 * scrolled down, or has a finger on the list, is left alone.
 */
@Composable
fun KeepListAtTop(state: LazyListState, vararg content: Any?) {
    val version = remember(*content) { Any() }
    val seen = remember { arrayOfNulls<Any>(1) }
    // After the new rows are known and before they are laid out: where the list "is" is still where it was.
    SideEffect {
        if (seen[0] !== version) {
            val firstTime = seen[0] == null
            seen[0] = version
            if (!firstTime && !state.isScrollInProgress && state.firstVisibleItemIndex == 0 && state.firstVisibleItemScrollOffset == 0) {
                state.requestScrollToItem(0)
            }
        }
    }
}
