package desktop

import (
	"strings"
	"testing"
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
