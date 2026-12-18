package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// A Codex thread that looks at many screenshots (view_image) sends all of them again with each turn; past a
// provider's request limit (Google AI Studio: 20,000,000 bytes) every turn failed with 413 Payload Too Large.

// screenshotRequest is a Codex request whose input has n screenshots of size bytes each, viewed one after the
// other, between a first and a last message.
func screenshotRequest(n, size int) []byte {
	input := []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "Make the sign-in screen look right."}}}}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("call_%02d", i)
		input = append(input,
			map[string]any{"type": "function_call", "name": "view_image", "call_id": id, "arguments": fmt.Sprintf(`{"path":"/tmp/shots/shot-%02d.png"}`, i)},
			map[string]any{"type": "function_call_output", "call_id": id, "output": []any{map[string]any{
				"type": "input_image", "image_url": fmt.Sprintf("data:image/png;base64,%02d", i) + strings.Repeat("A", size), "detail": "high"}}},
		)
	}
	input = append(input, map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "And the next screen."}}})
	b, _ := json.Marshal(map[string]any{"model": "google/gemini-2.5-flash", "input": input})
	return b
}

type seenRequest struct {
	size   int
	images []string // the first characters of each image left in, oldest first
	notes  []string
	items  int
}

func readSeen(raw []byte) seenRequest {
	var body struct {
		Input []map[string]any `json:"input"`
	}
	_ = json.Unmarshal(raw, &body)
	s := seenRequest{size: len(raw), items: len(body.Input)}
	for _, it := range body.Input {
		parts, _ := it["output"].([]any)
		for _, p := range parts {
			m := p.(map[string]any)
			switch m["type"] {
			case "input_image":
				s.images = append(s.images, m["image_url"].(string)[:24])
			case "input_text":
				s.notes = append(s.notes, m["text"].(string))
			}
		}
	}
	return s
}

func bridgeTo(t *testing.T, handler func(n int, raw []byte, w http.ResponseWriter)) (*Bridge, *[]seenRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []seenRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, readSeen(raw))
		n := len(seen)
		mu.Unlock()
		handler(n, raw, w)
	}))
	t.Cleanup(upstream.Close)
	br, err := NewBridge("sk-test", upstream.URL, 8192)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = br.Close() })
	return br, &seen
}

func send(t *testing.T, br *Bridge, body []byte) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, br.BaseURL()+"/responses", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+br.BridgeToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func ok(n int, raw []byte, w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"id":"resp_ok","output":[]}`))
}

func TestBridge_anOversizedRequest_losesItsOldestScreenshots_andKeepsTheNewest(t *testing.T) {
	br, seen := bridgeTo(t, ok)
	br.SetMaxRequestBytes(1_000_000)
	body := screenshotRequest(20, 100_000) // about 2 MB
	if code := send(t, br, body); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	got := (*seen)[0]
	if len(*seen) != 1 || got.size > 1_000_000 {
		t.Fatalf("sent %d request(s), the first of %d bytes", len(*seen), got.size)
	}
	left := 20 - len(got.images)
	if left%imageDropBlock != 0 || left == 20 {
		t.Fatalf("left out %d images: whole blocks of %d, and not all", left, imageDropBlock)
	}
	// The newest are there, in order; the oldest are notes that say which file each was.
	for i, img := range got.images {
		if want := fmt.Sprintf("data:image/png;base64,%02d", left+i); !strings.HasPrefix(img, want) {
			t.Fatalf("image %d: %s, want %s…", i, img, want)
		}
	}
	if len(got.notes) != left || !strings.Contains(got.notes[0], "/tmp/shots/shot-00.png") || !strings.Contains(got.notes[0], "left out") {
		t.Fatalf("notes: %d, first %q", len(got.notes), got.notes)
	}
	if want := readSeen(body).items; got.items != want {
		t.Fatalf("%d input items sent, %d asked for", got.items, want)
	}
}

func TestBridge_aRequestUnderTheLimit_isSentAsItIs(t *testing.T) {
	br, seen := bridgeTo(t, ok)
	body := screenshotRequest(20, 100_000)
	if code := send(t, br, body); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if got := (*seen)[0]; len(got.images) != 20 || len(got.notes) != 0 {
		t.Fatalf("sent %d images and %d notes", len(got.images), len(got.notes))
	}
}

func TestBridge_aProviderWithASmallerLimit_getsTheRequestAgainWithinIt(t *testing.T) {
	// The bridge's own limit is the default (18 MB); the provider takes 1.5 MB and says so as OpenRouter does.
	br, seen := bridgeTo(t, func(n int, raw []byte, w http.ResponseWriter) {
		if len(raw) > 1_500_000 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = fmt.Fprintf(w, `{"error":{"message":"Request body exceeds the provider maximum size: %d bytes exceeds the 1500000 byte limit for Google AI Studio","code":413}}`, len(raw))
			return
		}
		ok(n, raw, w)
	})
	if code := send(t, br, screenshotRequest(20, 100_000)); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if len(*seen) != 2 || (*seen)[0].size <= 1_500_000 || (*seen)[1].size > 1_350_000 {
		t.Fatalf("requests: %+v", *seen)
	}
	if len((*seen)[1].images) == 0 {
		t.Fatal("the newest screenshots went too")
	}
}
