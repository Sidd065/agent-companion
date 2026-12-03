package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentc/internal/core"
	"agentc/internal/secure"
	"agentc/internal/term"
)

// The page a phone lands on when it scans the pairing code offers the app. It
// used to offer whatever copy lay beside the daemon, which nothing kept up to
// date; a new phone was handed an old app.
func TestPairingPageOffersTheLatestRelease(t *testing.T) {
	tmp := t.TempDir()
	id, err := secure.LoadOrCreateIdentity(filepath.Join(tmp, "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	devs, err := secure.OpenRegistry(filepath.Join(tmp, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := core.NewManager(core.Config{AgyPath: "nonexistent-agy", ClaudePath: "nonexistent-claude", CodexPath: "nonexistent-codex",
		StateDir: filepath.Join(tmp, "state"), ConfigDir: filepath.Join(tmp, "config"), HomeDir: tmp}, core.NewHub())
	defer mgr.Shutdown()
	srv := &Server{Mgr: mgr, Terms: &term.Manager{Sock: filepath.Join(tmp, "tmux.sock"), Conf: filepath.Join(tmp, "tmux.conf")},
		Identity: id, Devices: devs, Tokens: secure.NewTokens(), Started: time.Now()}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	page := func() (string, string) {
		t.Helper()
		tok, err := srv.Tokens.Create(time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.Get(ts.URL + "/p/" + tok.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("pairing page: %d %s", res.StatusCode, b)
		}
		return tok.ID, string(b)
	}

	// Nothing given: the newest release, straight from where releases are published.
	tokID, html := page()
	want := `href="https://github.com/Sidd065/agent-companion/releases/latest/download/agent-companion.apk"`
	if !strings.Contains(html, want) || !strings.Contains(html, "Download the Android app (latest release)") {
		t.Fatalf("the page does not link to the latest release:\n%s", html)
	}
	if strings.Contains(html, "/app.apk") {
		t.Fatalf("the page offers a local copy that was not given:\n%s", html)
	}
	if res, err := http.Get(ts.URL + "/p/" + tokID + "/app.apk"); err != nil || res.StatusCode != 404 {
		t.Fatalf("no local copy: want 404, got %v %v", res.StatusCode, err)
	}

	// A file given on purpose (a network that cannot reach GitHub) is offered instead, and served.
	apk := filepath.Join(tmp, "agent-companion.apk")
	if err := os.WriteFile(apk, []byte(strings.Repeat("A", 2_500_000)), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.APKPath = apk
	tokID, html = page()
	if !strings.Contains(html, `href="/p/`+tokID+`/app.apk"`) || !strings.Contains(html, "Download the Android app (2.5 MB)") {
		t.Fatalf("the page does not offer the given file:\n%s", html)
	}
	if strings.Contains(html, "github.com") {
		t.Fatalf("with a file given the page should not point elsewhere:\n%s", html)
	}
	res, err := http.Get(ts.URL + "/p/" + tokID + "/app.apk")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	n, _ := io.Copy(io.Discard, res.Body)
	if res.StatusCode != 200 || n != 2_500_000 || res.Header.Get("Content-Type") != "application/vnd.android.package-archive" {
		t.Fatalf("the given file: status %d, %d bytes, type %q", res.StatusCode, n, res.Header.Get("Content-Type"))
	}
}
