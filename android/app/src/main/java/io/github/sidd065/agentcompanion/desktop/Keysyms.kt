package io.github.sidd065.agentcompanion.desktop

import android.view.KeyEvent

/**
 * Keys as the remote desktop protocol names them: by what they mean ("keysyms", the names X11 gave them),
 * not by where they sit on a keyboard. So what is typed here, on whatever keyboard and in whatever layout, is
 * what appears there.
 */
object Keysym {
    const val BackSpace = 0xff08
    const val Tab = 0xff09
    const val Return = 0xff0d
    const val Escape = 0xff1b
    const val Delete = 0xffff
    const val Home = 0xff50
    const val Left = 0xff51
    const val Up = 0xff52
    const val Right = 0xff53
    const val Down = 0xff54
    const val PageUp = 0xff55
    const val PageDown = 0xff56
    const val End = 0xff57
    const val Insert = 0xff63
    const val Menu = 0xff67
    const val F1 = 0xffbe
    const val ShiftL = 0xffe1
    const val ShiftR = 0xffe2
    const val ControlL = 0xffe3
    const val ControlR = 0xffe4
    const val CapsLock = 0xffe5
    const val AltL = 0xffe9
    const val AltR = 0xffea
    const val AltGr = 0xfe03 // ISO_Level3_Shift
    const val SuperL = 0xffeb
    const val SuperR = 0xffec
    const val Print = 0xff61
    const val ScrollLock = 0xff14
    const val Pause = 0xff13
    const val NumLock = 0xff7f

    fun f(n: Int): Int = F1 + n - 1

    /**
     * The keysym of a character. Latin-1 characters are their own keysym; everything else is the character's
     * Unicode number with a mark on it, which every server of this century takes.
     */
    fun ofChar(codePoint: Int): Int = when {
        codePoint == '\n'.code || codePoint == '\r'.code -> Return
        codePoint == '\t'.code -> Tab
        codePoint == 8 -> BackSpace
        codePoint == 27 -> Escape
        codePoint == 127 -> Delete
        codePoint < 0x20 -> 0
        codePoint in 0x20..0x7e || codePoint in 0xa0..0xff -> codePoint
        else -> 0x01000000 or codePoint
    }

    /** Keys that are not characters, by Android's key code. */
    private val special: Map<Int, Int> = buildMap {
        put(KeyEvent.KEYCODE_ENTER, Return)
        put(KeyEvent.KEYCODE_NUMPAD_ENTER, 0xff8d)
        put(KeyEvent.KEYCODE_DEL, BackSpace)
        put(KeyEvent.KEYCODE_FORWARD_DEL, Delete)
        put(KeyEvent.KEYCODE_TAB, Tab)
        put(KeyEvent.KEYCODE_ESCAPE, Escape)
        put(KeyEvent.KEYCODE_DPAD_LEFT, Left)
        put(KeyEvent.KEYCODE_DPAD_RIGHT, Right)
        put(KeyEvent.KEYCODE_DPAD_UP, Up)
        put(KeyEvent.KEYCODE_DPAD_DOWN, Down)
        put(KeyEvent.KEYCODE_MOVE_HOME, Home)
        put(KeyEvent.KEYCODE_MOVE_END, End)
        put(KeyEvent.KEYCODE_PAGE_UP, PageUp)
        put(KeyEvent.KEYCODE_PAGE_DOWN, PageDown)
        put(KeyEvent.KEYCODE_INSERT, Insert)
        put(KeyEvent.KEYCODE_MENU, Menu)
        put(KeyEvent.KEYCODE_SHIFT_LEFT, ShiftL)
        put(KeyEvent.KEYCODE_SHIFT_RIGHT, ShiftR)
        put(KeyEvent.KEYCODE_CTRL_LEFT, ControlL)
        put(KeyEvent.KEYCODE_CTRL_RIGHT, ControlR)
        put(KeyEvent.KEYCODE_ALT_LEFT, AltL)
        put(KeyEvent.KEYCODE_ALT_RIGHT, AltGr)
        put(KeyEvent.KEYCODE_META_LEFT, SuperL)
        put(KeyEvent.KEYCODE_META_RIGHT, SuperR)
        put(KeyEvent.KEYCODE_CAPS_LOCK, CapsLock)
        put(KeyEvent.KEYCODE_NUM_LOCK, NumLock)
        put(KeyEvent.KEYCODE_SCROLL_LOCK, ScrollLock)
        put(KeyEvent.KEYCODE_BREAK, Pause)
        put(KeyEvent.KEYCODE_SYSRQ, Print)
        for (i in 0 until 12) put(KeyEvent.KEYCODE_F1 + i, F1 + i)
        // The number pad, where the lock for it is off (with it on, the keys are characters).
        put(KeyEvent.KEYCODE_NUMPAD_DIVIDE, 0xffaf)
        put(KeyEvent.KEYCODE_NUMPAD_MULTIPLY, 0xffaa)
        put(KeyEvent.KEYCODE_NUMPAD_SUBTRACT, 0xffad)
        put(KeyEvent.KEYCODE_NUMPAD_ADD, 0xffab)
        // Keys for sound and music go to the desktop too: it is the one being used.
        put(KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, 0x1008ff14)
        put(KeyEvent.KEYCODE_MEDIA_STOP, 0x1008ff15)
        put(KeyEvent.KEYCODE_MEDIA_PREVIOUS, 0x1008ff16)
        put(KeyEvent.KEYCODE_MEDIA_NEXT, 0x1008ff17)
    }

    /** Whether a key code is one of the keys that change what other keys mean. */
    fun isModifier(keyCode: Int): Boolean = KeyEvent.isModifierKey(keyCode)

    /**
     * The keysym for a key of a real keyboard (USB, Bluetooth), or 0 for keys that are none of the desktop's
     * business (volume, back, power).
     *
     * A character key is sent as the character it types with Shift, Caps Lock and AltGr as they are, and
     * without Ctrl, Alt and the Windows key: those were sent as keys of their own when they went down, and
     * "Ctrl+C" is Ctrl held and a plain c.
     */
    fun ofKeyEvent(event: KeyEvent): Int {
        special[event.keyCode]?.let { return it }
        when (event.keyCode) {
            KeyEvent.KEYCODE_BACK, KeyEvent.KEYCODE_HOME, KeyEvent.KEYCODE_APP_SWITCH, KeyEvent.KEYCODE_POWER,
            KeyEvent.KEYCODE_VOLUME_UP, KeyEvent.KEYCODE_VOLUME_DOWN, KeyEvent.KEYCODE_VOLUME_MUTE,
            KeyEvent.KEYCODE_SLEEP, KeyEvent.KEYCODE_WAKEUP, KeyEvent.KEYCODE_BRIGHTNESS_UP, KeyEvent.KEYCODE_BRIGHTNESS_DOWN,
            -> return 0
        }
        val meta = event.metaState and (KeyEvent.META_SHIFT_MASK or KeyEvent.META_CAPS_LOCK_ON or KeyEvent.META_NUM_LOCK_ON or KeyEvent.META_ALT_RIGHT_ON)
        var c = event.getUnicodeChar(meta)
        if (c == 0 && meta and KeyEvent.META_ALT_RIGHT_ON != 0) {
            // A layout without a third level for this key: AltGr is then only Alt.
            c = event.getUnicodeChar(meta and KeyEvent.META_ALT_RIGHT_ON.inv())
        }
        if (c and android.view.KeyCharacterMap.COMBINING_ACCENT != 0) {
            // A key that puts an accent on the next letter. The desktop has such keys too ("dead keys").
            return dead[c and android.view.KeyCharacterMap.COMBINING_ACCENT_MASK] ?: 0
        }
        return if (c > 0) ofChar(c) else 0
    }

    private val dead = mapOf(
        '`'.code to 0xfe50, 0x00b4 to 0xfe51, '^'.code to 0xfe52, '~'.code to 0xfe53, 0x00a8 to 0xfe57, 0x02c6 to 0xfe52, 0x02dc to 0xfe53,
        0x00b8 to 0xfe5b, 0x02da to 0xfe58, 0x00af to 0xfe54,
    )
}

/** A key combination the app offers as a button: the keys are pressed in order and let go in reverse. */
data class KeyCombo(val id: String, val label: String, val keys: List<Int>)

val KEY_COMBOS: List<KeyCombo> = listOf(
    KeyCombo("super", "Super (Activities)", listOf(Keysym.SuperL)),
    KeyCombo("alt-tab", "Alt+Tab", listOf(Keysym.AltL, Keysym.Tab)),
    KeyCombo("alt-f4", "Alt+F4", listOf(Keysym.AltL, Keysym.f(4))),
    KeyCombo("ctrl-alt-del", "Ctrl+Alt+Del", listOf(Keysym.ControlL, Keysym.AltL, Keysym.Delete)),
    KeyCombo("ctrl-alt-t", "Ctrl+Alt+T (terminal)", listOf(Keysym.ControlL, Keysym.AltL, 't'.code)),
    KeyCombo("print", "Print Screen", listOf(Keysym.Print)),
    KeyCombo("menu", "Menu key", listOf(Keysym.Menu)),
)
