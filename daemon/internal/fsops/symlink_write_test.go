package fsops

import (
	"os"
	"path/filepath"
	"testing"
)

// Saving AGENTS.md when it is a link to CLAUDE.md changes CLAUDE.md; the
// link stays a link.
func TestWrite_ThroughALink_ChangesTheFileItPointsTo(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "CLAUDE.md")
	link := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(real, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("CLAUDE.md", link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if _, err := New(dir).Write(WriteParams{Path: link, Text: "new"}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("AGENTS.md is no longer a link (%v)", err)
	}
	if b, _ := os.ReadFile(real); string(b) != "new" {
		t.Fatalf("CLAUDE.md = %q, want the new text", b)
	}
	if st, _ := os.Stat(real); st.Mode().Perm() != 0o600 {
		t.Fatalf("CLAUDE.md mode %v, want it kept", st.Mode().Perm())
	}
}
