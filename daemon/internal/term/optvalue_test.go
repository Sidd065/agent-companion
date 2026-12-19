package term

import (
	"strings"
	"testing"
)

// tmux prints option values raw: a newline or a tab in one would break the
// line List reads the terminal from, and the terminal would vanish.
func TestOptValue_KeepsATerminalOnOneLine(t *testing.T) {
	got := optValue("Done.\n\nChanged two files:\r\n- a.go\t(ok)")
	if strings.ContainsAny(got, "\r\n\t") {
		t.Fatalf("optValue kept a line break or tab: %q", got)
	}
	if got != "Done.  Changed two files: - a.go (ok)" {
		t.Fatalf("optValue = %q", got)
	}
	if c := clipRunes("héllo wörld", 4); c != "héll" {
		t.Fatalf("clipRunes = %q", c)
	}
}
