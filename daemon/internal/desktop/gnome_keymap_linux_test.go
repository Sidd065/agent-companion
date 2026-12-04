package desktop

import (
	"strings"
	"testing"
	"time"
)

// A keymap as a compositor writes it out, cut down to what matters here.
const sampleKeymap = `xkb_keymap {
xkb_keycodes "(unnamed)" {
	minimum = 8;
	maximum = 600;
	<ESC>                = 9;
	<AE01>               = 10;
	<AD01>               = 24;
	<I538>               = 538;
	<I569>               = 569;
	<I570>               = 570;
	alias <AC12>         = <BKSL>;
};

xkb_types "(unnamed)" {
	virtual_modifiers NumLock,Alt;
	type "ONE_LEVEL" {
		modifiers= none;
		level_name[1]= "Any";
	};
};

xkb_compatibility "(unnamed)" {
	interpret.useModMapMods= AnyLevel;
};

xkb_symbols "(unnamed)" {
	name[Group1]="English (US)";
	name[Group2]="Russian";

	key <ESC>                {	[          Escape ] };
	key <AE01>               {	[               1,          exclam ] };
	key <AD01>               {
		type[Group1]= "ALPHABETIC",
		symbols[Group1]= [               q,               Q ],
		symbols[Group2]= [ Cyrillic_shorti, Cyrillic_SHORTI ]
	};
	key <I538>               {	[ XF86TouchpadToggle ] };
	key <I570>               {	[       XF86Macro1 ] };
	modifier_map Shift { <LFSH>, <RTSH> };
};

};
`

func TestKeymap_KeysAreAddedWhereTheKeymapHasRoom(t *testing.T) {
	free := freeKeycodes(sampleKeymap)
	if len(free) == 0 || free[0] != 568 {
		t.Fatalf("the first key to spare: %v", free[:min(5, len(free))])
	}
	for _, c := range free {
		if c == 538 || c == 570 {
			t.Errorf("key %d means something in this keymap (a laptop's touchpad switch, a macro key) and is not to spare", c)
		}
	}
	has := func(c int) bool {
		for _, f := range free {
			if f == c {
				return true
			}
		}
		return false
	}
	if !has(569) || !has(571) {
		t.Errorf("a key with a name and no meaning, and one without a name, are to spare")
	}

	// The rupee sign, o with two dots (in its old numbering), a Cyrillic letter by its old name, a face.
	extra := map[uint32]int{0x010020b9: 568, 0xf6: 569, 0x6d6: 571, 0x0101f600: 621}
	out, err := withExtraKeys(sampleKeymap, extra)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\t<I568> = 568;", "\t<I571> = 571;", "\t<I621> = 621;",
		"key <I568> { [ U20B9 ] };", "key <I569> { [ 0xf6 ] };", "key <I571> { [ 0x6d6 ] };", "key <I621> { [ U1F600 ] };",
		"maximum = 622;", // Mutter stops one short of the maximum
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the keymap lacks %q", want)
		}
	}
	if strings.Count(out, "<I569>") != 2 {
		t.Errorf("a key that had a name keeps it and is not named twice:\n%s", out)
	}
	// Everything that was there is still there, in its place.
	for _, keep := range []string{"key <AE01>               {\t[               1,          exclam ] };", "symbols[Group2]= [ Cyrillic_shorti, Cyrillic_SHORTI ]",
		"key <I538>               {\t[ XF86TouchpadToggle ] };", "modifier_map Shift { <LFSH>, <RTSH> };", "alias <AC12>         = <BKSL>;", "xkb_types", "xkb_compatibility"} {
		if !strings.Contains(out, keep) {
			t.Errorf("the keymap lost %q", keep)
		}
	}
	// The new keys stand inside their parts: before each part's end.
	kc, sy := strings.Index(out, "<I568> = 568;"), strings.Index(out, "key <I568>")
	if kc > strings.Index(out, "xkb_types") || sy < strings.Index(out, "xkb_symbols") || sy > strings.LastIndex(out, "\n};\n\n};") {
		t.Errorf("the new keys are not where they belong:\n%s", out)
	}
	if !strings.HasSuffix(strings.TrimSpace(out), "};\n\n};") {
		t.Errorf("the keymap's end changed")
	}

	// A key that meant something and is taken all the same (when nothing else is left) gets our meaning only.
	out, err = withExtraKeys(sampleKeymap, map[uint32]int{0x010020b9: 570})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "XF86Macro1") || !strings.Contains(out, "key <I570> { [ U20B9 ] };") {
		t.Errorf("the key's old meaning is still there:\n%s", out)
	}

	if _, err := withExtraKeys("not a keymap", extra); err == nil {
		t.Error("something that is no keymap was taken for one")
	}
}

func TestKeymap_WhichLayoutIsInUse_AndWhatNeedsAKeyOfItsOwn(t *testing.T) {
	if g := keymapGroup(sampleKeymap, "Russian"); g != 1 {
		t.Errorf("Russian is the second layout, got %d", g)
	}
	if g := keymapGroup(sampleKeymap, "English (US)"); g != 0 {
		t.Errorf("English is the first layout, got %d", g)
	}
	if g := keymapGroup(sampleKeymap, "Klingon"); g != 0 {
		t.Errorf("a layout nobody knows: the first, got %d", g)
	}
	for sym, want := range map[uint32]bool{
		'a': false, '~': false, ' ': false, 0xff0d: false, 0xffe1: false, 0xffbe: false, 0xfe03: false, 0x1008ff14: false, 0xffffff: false,
		0xf6: true, 0xa3: true, 0x20ac: true, 0x6d6: true, 0x010020b9: true, 0x0101f600: true, 0x01000041: false,
	} {
		if got := outsideLayout(sym); got != want {
			t.Errorf("outsideLayout(%#x) = %v", sym, got)
		}
	}
}

// A viewer's keyboard is not the desktop's: what it types that the desktop's
// layout has no key for is typed all the same, and the desktop's own keymap is
// back when the viewer has gone.
func TestGnome_CharactersTheKeyboardLayoutLacks_AreTypedAllTheSame(t *testing.T) {
	r := startGnome(t)
	m := NewManager(Config{Logf: t.Logf})
	t.Cleanup(m.Close)
	t.Setenv("AGENTC_DESKTOP_ENCODER", "jpeg")
	c, done := look(t, m, Request{}, allEncodings...)
	waitFor(t, "the picture of the desktop", func() bool { return near(c.at(12, 12), FakeRed, 22) && near(c.at(1268, 788), FakeYellow, 22) })

	own, err := waylandKeymap(waylandSocket(), 3*time.Second)
	if err != nil {
		t.Fatalf("the session's keymap: %v", err)
	}
	// (A compositor writes a character that has no name of its own as its number: the rupee sign is 0x10020b9.)
	rupee := func(keymap string) bool { return strings.Contains(strings.ToLower(keymap), "20b9") }
	if !strings.Contains(own, "xkb_symbols") || rupee(own) {
		t.Fatalf("the session's own keymap is not what was expected (%d bytes)", len(own))
	}

	// A letter every layout has; o with two dots; the rupee sign; a Cyrillic letter by its old number; a face; a letter.
	for _, k := range []uint32{'a', 0xf6, 0x010020b9, 0x6d6, 0x0101f600, 'b'} {
		c.key(k, true)
		c.key(k, false)
	}
	r.wait(t, "the typed text", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "aö₹ж😀b" })
	// The same characters again need no new keymap; and the keyboard's own keys are what they were.
	for _, k := range []uint32{0x010020b9, 'Z', '!'} {
		c.key(k, true)
		c.key(k, false)
	}
	r.wait(t, "more text", func(e map[string]any) bool { return e["ev"] == "text" && e["text"] == "aö₹ж😀b₹Z!" })

	with, err := waylandKeymap(waylandSocket(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !rupee(with) || !strings.Contains(strings.ToLower(with), "1f600") {
		t.Errorf("the keymap in use does not have the added keys")
	}
	// Every key the session's own keymap has is still there.
	if strings.Count(with, "\n") < strings.Count(own, "\n") {
		t.Errorf("the keymap in use is shorter than the session's own")
	}

	// The viewer leaves, the daemon lets go of the screen: the session's keymap is its own again. (Seen by
	// the next one to look, before it types anything.)
	_ = c.conn.Close()
	<-done
	m.Close()
	m2 := NewManager(Config{Logf: t.Logf})
	t.Cleanup(m2.Close)
	c2, _ := look(t, m2, Request{}, allEncodings...)
	waitFor(t, "the picture again", func() bool { return near(c2.at(12, 12), FakeRed, 22) })
	after, err := waylandKeymap(waylandSocket(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if rupee(after) {
		t.Errorf("the session still has the keymap with the added keys")
	}
}

// The keymap of the daemon's own keyboard in a wlroots session: one key for each character it was asked for.
func TestKeymap_OfTheDaemonsOwnKeyboard_HoldsWhatItWasAskedToType(t *testing.T) {
	text := virtualKeymap([]uint32{0x10020b9, 0xe9, 0x6d6, 0x101f600})
	for _, want := range []string{
		"minimum = 8;", "maximum = 255;",
		"<K0> = 9;", "<K3> = 12;",
		"key <K0> { [ U20B9 ] };", "key <K1> { [ 0xe9 ] };", "key <K2> { [ 0x6d6 ] };", "key <K3> { [ U1F600 ] };",
		`xkb_types "agentc" { include "complete" };`, `xkb_compatibility "agentc" { include "complete" };`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the keymap lacks %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "{") != strings.Count(text, "}") {
		t.Errorf("the keymap's brackets do not match:\n%s", text)
	}
}
