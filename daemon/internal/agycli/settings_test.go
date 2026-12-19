package agycli

import (
	"os"
	"path/filepath"
	"testing"
)

// A settings.json that doesn't read as JSON (a typo saved from the editor) is
// left as it is when a setting is changed: written over with the one setting,
// everything else in it would be gone, and its backup too at the next change.
func TestSetSetting_LeavesASettingsFileItCannotRead(t *testing.T) {
	dir := t.TempDir()
	c := &CLI{DataDir: dir}
	broken := "{\n  \"agentMode\": \"edit\"\n  \"model\": \"x\"\n}\n" // a comma missing
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSetting("agentMode", "plan"); err == nil {
		t.Fatal("SetSetting wrote over a settings.json it could not read")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.json")); string(b) != broken {
		t.Fatalf("settings.json changed to %q", b)
	}

	// An empty or missing file is just empty.
	_ = os.Remove(filepath.Join(dir, "settings.json"))
	if err := c.SetSetting("agentMode", "plan"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.json")); len(b) == 0 {
		t.Fatal("no settings.json written")
	}
}
