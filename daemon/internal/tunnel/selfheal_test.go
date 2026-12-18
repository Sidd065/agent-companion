package tunnel

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// On 18 Dec 2026 a computer was made to send its traffic through a Tailscale exit node. cloudflared's QUIC
// connections died and never came back (QUIC does not get through the exit node, and cloudflared falls back to
// HTTP/2 only on a first connection), while `agentc status` went on saying the tunnel was up.

func TestManager_aTunnelWithNoConnectionOverQUIC_saysSo_andIsStartedAgainOverHTTP2(t *testing.T) {
	old := []time.Duration{superviseEvery, noConnSay, quicGiveUp}
	superviseEvery, noConnSay, quicGiveUp = 200*time.Millisecond, 400*time.Millisecond, 1500*time.Millisecond
	t.Cleanup(func() { superviseEvery, noConnSay, quicGiveUp = old[0], old[1], old[2] })

	tmp := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	metricsAddr := ln.Addr().String()
	_ = ln.Close()
	launches := filepath.Join(tmp, "launches.txt")
	// The stand-in runs as "cloudflared" (argv[0]), as the real one does: Stop() only ends what it can tell is
	// a cloudflared of agentc's.
	fakeBin := filepath.Join(tmp, "cloudflared")
	fakePy := filepath.Join(tmp, "fake_cloudflared.py")
	// A stand-in that connects only over HTTP/2, as through an exit node.
	script := `import http.server, json, socketserver, sys
args = sys.argv[1:]
with open(LAUNCHES, "a") as f:
    f.write(" ".join(args) + "\n")
http2 = "--protocol" in args and args[args.index("--protocol") + 1] == "http2"
metrics = args[args.index("--metrics") + 1]
host, port = metrics.split(":")
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        if self.path == "/quicktunnel":
            body, code = {"hostname": "selfheal.trycloudflare.com"}, 200
        elif self.path == "/ready":
            n = 2 if http2 else 0
            body, code = {"status": 200 if n else 503, "readyConnections": n}, 200 if n else 503
        else:
            body, code = {}, 404
        self.send_response(code)
        self.end_headers()
        self.wfile.write(json.dumps(body).encode())
class Server(http.server.HTTPServer):
    def server_bind(self):
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = host, int(port)
Server((host, int(port)), H).serve_forever()
`
	script = strings.Replace(script, "LAUNCHES", strconv.Quote(launches), 1)
	if err := os.WriteFile(fakePy, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/bash\nexec -a \"$0\" python3 " + strconv.Quote(fakePy) + " \"$@\"\n"
	if err := os.WriteFile(fakeBin, []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := &Manager{
		Bin:         fakeBin,
		Target:      "http://127.0.0.1:9473",
		MetricsAddr: metricsAddr,
		StateFile:   filepath.Join(tmp, "tunnel.json"),
		TokenFile:   filepath.Join(tmp, "cloudflared.token"),
		LogFile:     filepath.Join(tmp, "cloudflared.log"),
		Mode:        "quick",
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		_ = mgr.Stop()
	}()
	go mgr.Run(ctx)

	wait := func(what string, d time.Duration, cond func(map[string]any) bool) {
		t.Helper()
		deadline := time.Now().Add(d)
		for {
			st := mgr.Status()
			if cond(st) {
				return
			}
			if time.Now().After(deadline) {
				out, _ := os.ReadFile(launches)
				t.Fatalf("gave up waiting for %s; status %+v; launches:\n%s", what, st, out)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	// Over QUIC it has no connection: the status says so, instead of "up".
	wait("the status to say there is no connection", 30*time.Second, func(st map[string]any) bool {
		s, _ := st["status"].(string)
		return strings.HasPrefix(s, "no connection to Cloudflare since ") && st["connections"] == 0
	})
	// Then it is started again over HTTP/2, and connects.
	wait("a tunnel over HTTP/2 with connections", 30*time.Second, func(st map[string]any) bool {
		return st["status"] == "up" && st["connections"] == 2 && st["protocol"] == "http2"
	})
	b, _ := os.ReadFile(launches)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || strings.Contains(lines[0], "--protocol") || !strings.Contains(lines[1], "--protocol http2") {
		t.Fatalf("launches:\n%s", b)
	}
	// And it stays on HTTP/2: no more restarts.
	time.Sleep(4 * quicGiveUp)
	if b2, _ := os.ReadFile(launches); string(b2) != string(b) {
		t.Fatalf("started again:\n%s", b2)
	}
}
