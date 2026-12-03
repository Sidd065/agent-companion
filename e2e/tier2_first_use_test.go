package e2e_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// The first thing a new user does is start a session, and the app opens its
// folder picker from what fs.home answers. On a daemon with no sessions yet
// "recent" was null instead of an empty list; the phone expected a list and
// showed an empty picker with no folder chosen.
func TestTier2_FU_01_HomeInfoOnADaemonWithNoSessions(t *testing.T) {
	td := StartIsolatedDaemon(t, DaemonOpts{EnableFakeACP: true})
	ctx := context.Background()

	_, link, err := td.Unix.Pair(ctx, td.HTTPBase, 300)
	if err != nil {
		t.Fatalf("Unix.Pair: %v", err)
	}
	devKey, _ := GenerateDeviceKeypair()
	if _, err := PairDeviceOverNoiseWS(ctx, link, devKey, "FirstUse", "android", nil); err != nil {
		t.Fatalf("PairDeviceOverNoiseWS: %v", err)
	}
	cli, err := ConnectNoiseRPCClient(ctx, td.WSBase, link.DaemonPub, devKey, "FirstUse", "android", nil)
	if err != nil {
		t.Fatalf("ConnectNoiseRPCClient: %v", err)
	}
	defer cli.Close()

	var info map[string]json.RawMessage
	if err := cli.Call(ctx, "fs.home", map[string]any{}, &info); err != nil {
		t.Fatalf("fs.home: %v", err)
	}
	if got := strings.TrimSpace(string(info["recent"])); got != "[]" {
		t.Fatalf("recent on a daemon with no sessions = %s, want []", got)
	}
	var home string
	if err := json.Unmarshal(info["home"], &home); err != nil || home == "" {
		t.Fatalf("home = %s (%v), want the home folder", info["home"], err)
	}

	// With a session, its folder is offered first.
	repo := newTempGitRepo(t, nil)
	if err := cli.Call(ctx, "session.create", map[string]any{"agent": "fakeacp", "cwd": repo, "title": "First"}, nil); err != nil {
		t.Fatalf("session.create: %v", err)
	}
	info = nil
	if err := cli.Call(ctx, "fs.home", map[string]any{}, &info); err != nil {
		t.Fatalf("fs.home: %v", err)
	}
	var recent []string
	if err := json.Unmarshal(info["recent"], &recent); err != nil || len(recent) != 1 || recent[0] != repo {
		t.Fatalf("recent with one session = %s (%v), want [%q]", info["recent"], err, repo)
	}
}
