package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agentc/internal/claude"
	"agentc/internal/codex"
)

const (
	searchMaxLineBytes     = 16 << 20 // 16 MiB safety cap per JSONL line
	searchMaxExtractedRunes = 64 * 1024
)

var (
	agyUserReqOpenRe   = regexp.MustCompile(`(?s)^\s*<USER_REQUEST>\s*`)
	agyUserReqCloseRe  = regexp.MustCompile(`(?s)\s*</USER_REQUEST>.*$`)
	agyMetaStripRe     = regexp.MustCompile(`(?s)<(ADDITIONAL_METADATA|USER_SETTINGS_CHANGE|SYSTEM_MESSAGE)>.*?</(ADDITIONAL_METADATA|USER_SETTINGS_CHANGE|SYSTEM_MESSAGE)>`)
)

// cleanAgyUserText strips internal <USER_REQUEST> / <ADDITIONAL_METADATA> wrappers
// from agy transcript.jsonl USER_INPUT entries so search matches and snippets only
// reflect real user text.
func cleanAgyUserText(s string) string {
	t := strings.TrimSpace(s)
	if strings.Contains(t, "<USER_REQUEST>") {
		t = agyUserReqOpenRe.ReplaceAllString(t, "")
		t = agyUserReqCloseRe.ReplaceAllString(t, "")
	}
	if strings.Contains(t, "<ADDITIONAL_METADATA>") || strings.Contains(t, "<USER_SETTINGS_CHANGE>") {
		t = agyMetaStripRe.ReplaceAllString(t, "")
	}
	return strings.TrimSpace(t)
}

// extractJSONTextStrings walks an arbitrary JSON payload and joins human-readable
// string leaves (skipping base64/binary-like giant tokens) for full-text search.
func extractJSONTextStrings(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var sb strings.Builder
	var walk func(any)
	walk = func(x any) {
		if sb.Len() >= searchMaxExtractedRunes {
			return
		}
		switch val := x.(type) {
		case string:
			t := strings.TrimSpace(val)
			if t == "" {
				return
			}
			// Skip huge base64 image/data blobs without spaces.
			if len(t) > 2048 && !strings.ContainsAny(t[:256], " \n\t") {
				return
			}
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			remain := searchMaxExtractedRunes - sb.Len()
			if len(t) > remain {
				t = truncateUTF8(t, remain)
			}
			sb.WriteString(t)
		case []any:
			for _, elem := range val {
				walk(elem)
				if sb.Len() >= searchMaxExtractedRunes {
					return
				}
			}
		case map[string]any:
			// Deterministic priority for common text keys first.
			for _, k := range []string{"text", "content", "command", "output", "stdout", "stderr", "path", "file_path", "newText", "oldText", "new_string", "old_string", "question", "plan", "message", "summary", "thinking", "reason"} {
				if sub, ok := val[k]; ok {
					walk(sub)
				}
			}
			for k, sub := range val {
				switch k {
				case "text", "content", "command", "output", "stdout", "stderr", "path", "file_path", "newText", "oldText", "new_string", "old_string", "question", "plan", "message", "summary", "thinking", "reason", "data", "signature":
					continue
				}
				walk(sub)
				if sb.Len() >= searchMaxExtractedRunes {
					return
				}
			}
		}
	}
	walk(v)
	return sb.String()
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// itemSearchFragments returns labeled text fragments for one in-memory Transcript Item.
func itemSearchFragments(it *Item) []searchFragment {
	if it == nil {
		return nil
	}
	var out []searchFragment
	add := func(kind, text string, priority int) {
		if strings.TrimSpace(text) != "" {
			out = append(out, searchFragment{kind: kind, text: text, ts: it.Ts, priority: priority})
		}
	}
	switch it.Kind {
	case "user":
		add("user", it.Text, 3)
		for _, b := range it.Blocks {
			add("user", strings.TrimSpace(b.Name+" "+b.Text+" "+b.URI), 2)
		}
	case "agent":
		add("agent", it.Text, 3)
	case "thought":
		add("thought", it.Text, 2)
	case "notice":
		add("notice", it.Text, 1)
	case "plan":
		add("plan", extractJSONTextStrings(it.Plan), 2)
	case "perm":
		if it.Perm != nil {
			head := strings.TrimSpace(strings.Join([]string{it.Perm.Title, it.Perm.Tool, it.Perm.Reason, it.Perm.BlockedPath}, " "))
			add("perm", head, 2)
			add("perm", extractJSONTextStrings(it.Perm.Input), 1)
			add("perm", extractJSONTextStrings(it.Perm.Answer), 1)
		}
	case "tool":
		if it.Tool != nil {
			head := strings.TrimSpace(it.Tool.Name + " " + it.Tool.Title)
			add("tool", head, 2)
			add("tool", extractJSONTextStrings(it.Tool.Input), 1)
			add("tool", extractJSONTextStrings(it.Tool.Output), 1)
			add("tool", extractJSONTextStrings(it.Tool.Content), 1)
		}
	}
	return out
}

type searchFragment struct {
	kind     string
	text     string
	ts       int64
	priority int // 3=user/agent, 2=thought/tool-title/aside/plan/perm, 1=tool-io/notice
}

// rawLineMayContainAnyTerm performs a very fast byte-level prefilter before JSON
// parsing. It never drops a true match: if the line contains a JSON \uXXXX escape
// or any term has non-ASCII / 'i' folding ambiguity against non-ASCII bytes, it
// conservatively returns true.
func rawLineMayContainAnyTerm(line []byte, terms []string, asciiTerms [][]byte, hasIOrNonASCII bool) bool {
	if bytes.Contains(line, []byte(`\u`)) {
		return true
	}
	if hasIOrNonASCII {
		for _, b := range line {
			if b >= 0x80 {
				return true
			}
		}
	}
	// Pure ASCII fast path: case-insensitive scan without allocations.
	for _, needle := range asciiTerms {
		if containsASCIIFold(line, needle) {
			return true
		}
	}
	return false
}

func containsASCIIFold(haystack, lowerNeedle []byte) bool {
	nLen := len(lowerNeedle)
	if nLen == 0 {
		return true
	}
	if len(haystack) < nLen {
		return false
	}
	first := lowerNeedle[0]
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - 32
	}
	limit := len(haystack) - nLen
	for i := 0; i <= limit; i++ {
		c := haystack[i]
		if c != first && c != firstUpper {
			continue
		}
		matched := true
		for j := 1; j < nLen; j++ {
			hc := haystack[i+j]
			if hc >= 'A' && hc <= 'Z' {
				hc += 32
			}
			if hc != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func buildPrefilter(terms []string) ([][]byte, bool) {
	ascii := make([][]byte, 0, len(terms))
	hasIOrNonASCII := false
	for _, t := range terms {
		isASCII := true
		for i := 0; i < len(t); i++ {
			if t[i] >= 0x80 {
				isASCII = false
				hasIOrNonASCII = true
				break
			}
			if t[i] == 'i' {
				hasIOrNonASCII = true
			}
		}
		if isASCII {
			ascii = append(ascii, []byte(t))
		}
	}
	return ascii, hasIOrNonASCII
}

// sessionMatchAccum tracks single-fragment AND cross-fragment multi-term matches
// for one session.
type sessionMatchAccum struct {
	terms         []string
	bestExactHit  *searchFragmentHit
	seenTerms     []bool
	seenCount     int
	fallbackHit   *searchFragmentHit
}

type searchFragmentHit struct {
	snippet  string
	kind     string
	ts       int64
	priority int
}

func newSessionMatchAccum(terms []string) *sessionMatchAccum {
	return &sessionMatchAccum{
		terms:     terms,
		seenTerms: make([]bool, len(terms)),
	}
}

func (a *sessionMatchAccum) consider(frag searchFragment) {
	if strings.TrimSpace(frag.text) == "" {
		return
	}
	// First check if ALL terms match inside this single fragment (best relevance).
	if snip, ok := caseFoldTermsSnippet(frag.text, a.terms, 45, 95); ok {
		cand := &searchFragmentHit{snippet: snip, kind: frag.kind, ts: frag.ts, priority: frag.priority}
		if a.bestExactHit == nil || cand.priority > a.bestExactHit.priority || (cand.priority == a.bestExactHit.priority && cand.ts > a.bestExactHit.ts) {
			a.bestExactHit = cand
		}
		return
	}
	// For multi-term unquoted queries, track cross-fragment coverage too.
	if len(a.terms) <= 1 || a.bestExactHit != nil {
		return
	}
	folded := foldSearchText(frag.text)
	matchedAny := false
	for idx, t := range a.terms {
		if strings.Contains(folded, t) {
			matchedAny = true
			if !a.seenTerms[idx] {
				a.seenTerms[idx] = true
				a.seenCount++
			}
		}
	}
	if matchedAny {
		// Keep highest-priority snippet containing at least one term.
		if a.fallbackHit == nil || frag.priority > a.fallbackHit.priority || (frag.priority == a.fallbackHit.priority && frag.ts > a.fallbackHit.ts) {
			for _, t := range a.terms {
				if snip, ok := caseFoldTermsSnippet(frag.text, []string{t}, 45, 95); ok {
					a.fallbackHit = &searchFragmentHit{snippet: snip, kind: frag.kind, ts: frag.ts, priority: frag.priority}
					break
				}
			}
		}
	}
}

func (a *sessionMatchAccum) result() *searchFragmentHit {
	if a.bestExactHit != nil {
		return a.bestExactHit
	}
	if len(a.terms) > 1 && a.seenCount == len(a.terms) && a.fallbackHit != nil {
		return a.fallbackHit
	}
	return nil
}

// searchDiskTranscript streams a native on-disk agent transcript (agy/claude/codex)
// and updates accum with matching fragments.
func searchDiskTranscript(ctx context.Context, path, agent string, terms []string, asciiTerms [][]byte, hasIOrNonASCII bool, accum *sessionMatchAccum) {
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, 128*1024)
	for {
		if ctx.Err() != nil {
			return
		}
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && len(line) <= searchMaxLineBytes {
			if rawLineMayContainAnyTerm(line, terms, asciiTerms, hasIOrNonASCII) {
				switch agent {
				case "claude":
					extractClaudeJSONLLine(line, accum)
				case "codex":
					extractCodexJSONLLine(line, accum)
				default:
					extractAgyJSONLLine(line, accum)
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			break
		}
	}
}

func parseRFC3339Millis(s string) int64 {
	if s == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UnixMilli()
	}
	return 0
}

func extractAgyJSONLLine(line []byte, accum *sessionMatchAccum) {
	var rec struct {
		Type      string          `json:"type"`
		CreatedAt string          `json:"created_at"`
		Content   json.RawMessage `json:"content"`
	}
	if json.Unmarshal(line, &rec) != nil {
		return
	}
	// Skip internal system reminders/notices so they don't pollute full-text search.
	if rec.Type == "SYSTEM_MESSAGE" {
		return
	}
	ts := parseRFC3339Millis(rec.CreatedAt)
	var text string
	if json.Unmarshal(rec.Content, &text) != nil {
		text = extractJSONTextStrings(rec.Content)
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	switch rec.Type {
	case "USER_INPUT":
		text = cleanAgyUserText(text)
		accum.consider(searchFragment{kind: "user", text: text, ts: ts, priority: 3})
	case "PLANNER_RESPONSE":
		accum.consider(searchFragment{kind: "agent", text: text, ts: ts, priority: 3})
	case "CHECKPOINT":
		accum.consider(searchFragment{kind: "history", text: text, ts: ts, priority: 2})
	default:
		accum.consider(searchFragment{kind: "tool", text: text, ts: ts, priority: 1})
	}
}

func extractClaudeJSONLLine(line []byte, accum *sessionMatchAccum) {
	var rec struct {
		Type      string          `json:"type"`
		Timestamp string          `json:"timestamp"`
		Summary   string          `json:"summary"`
		Title     string          `json:"aiTitle"`
		Message   json.RawMessage `json:"message"`
		Content   json.RawMessage `json:"content"`
	}
	if json.Unmarshal(line, &rec) != nil {
		return
	}
	switch rec.Type {
	case "user", "assistant", "summary", "ai-title", "last-prompt", "queue-operation":
	default:
		return
	}
	ts := parseRFC3339Millis(rec.Timestamp)
	if rec.Summary != "" {
		accum.consider(searchFragment{kind: "history", text: rec.Summary, ts: ts, priority: 2})
	}
	if rec.Title != "" {
		accum.consider(searchFragment{kind: "title", text: rec.Title, ts: ts, priority: 2})
	}
	if len(rec.Message) > 0 {
		var msg struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(rec.Message, &msg) == nil && len(msg.Content) > 0 {
			extractClaudeMessageContent(msg.Role, rec.Type, msg.Content, ts, accum)
			return
		}
	}
	if len(rec.Content) > 0 {
		extractClaudeMessageContent("", rec.Type, rec.Content, ts, accum)
	}
}

func extractClaudeMessageContent(role, recType string, raw json.RawMessage, ts int64, accum *sessionMatchAccum) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		kind := "user"
		if role == "assistant" || recType == "assistant" {
			kind = "agent"
		}
		accum.consider(searchFragment{kind: kind, text: s, ts: ts, priority: 3})
		return
	}
	var blocks []struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		Thinking string          `json:"thinking"`
		Name     string          `json:"name"`
		Input    json.RawMessage `json:"input"`
		Content  json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			kind := "user"
			if role == "assistant" || recType == "assistant" {
				kind = "agent"
			}
			accum.consider(searchFragment{kind: kind, text: b.Text, ts: ts, priority: 3})
		case "thinking":
			accum.consider(searchFragment{kind: "thought", text: b.Thinking, ts: ts, priority: 2})
		case "tool_use":
			accum.consider(searchFragment{kind: "tool", text: strings.TrimSpace(b.Name + " " + extractJSONTextStrings(b.Input)), ts: ts, priority: 1})
		case "tool_result":
			accum.consider(searchFragment{kind: "tool", text: extractJSONTextStrings(b.Content), ts: ts, priority: 1})
		}
	}
}

func extractCodexJSONLLine(line []byte, accum *sessionMatchAccum) {
	var rec struct {
		Type      string          `json:"type"`
		Timestamp string          `json:"timestamp"`
		Payload   json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &rec) != nil || len(rec.Payload) == 0 {
		return
	}
	ts := parseRFC3339Millis(rec.Timestamp)
	switch rec.Type {
	case "event_msg":
		var ev struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Text    string `json:"text"`
		}
		if json.Unmarshal(rec.Payload, &ev) != nil {
			return
		}
		switch ev.Type {
		case "user_message":
			accum.consider(searchFragment{kind: "user", text: ev.Message, ts: ts, priority: 3})
		case "agent_message":
			accum.consider(searchFragment{kind: "agent", text: firstNonEmpty(ev.Message, ev.Text), ts: ts, priority: 3})
		case "agent_reasoning", "reasoning":
			accum.consider(searchFragment{kind: "thought", text: firstNonEmpty(ev.Text, ev.Message), ts: ts, priority: 2})
		}
	case "response_item":
		var ri struct {
			Type      string          `json:"type"`
			Role      string          `json:"role"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			Output    string          `json:"output"`
			Content   []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Summary []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"summary"`
		}
		if json.Unmarshal(rec.Payload, &ri) != nil {
			return
		}
		for _, c := range ri.Content {
			t := strings.TrimSpace(c.Text)
			if t == "" || strings.HasPrefix(t, "<environment_context>") || strings.HasPrefix(t, "# AGENTS.md") {
				continue
			}
			kind := "agent"
			if ri.Role == "user" {
				kind = "user"
			}
			accum.consider(searchFragment{kind: kind, text: t, ts: ts, priority: 3})
		}
		for _, s := range ri.Summary {
			accum.consider(searchFragment{kind: "thought", text: s.Text, ts: ts, priority: 2})
		}
		if ri.Arguments != "" {
			accum.consider(searchFragment{kind: "tool", text: strings.TrimSpace(ri.Name + " " + ri.Arguments), ts: ts, priority: 1})
		}
		if ri.Output != "" {
			accum.consider(searchFragment{kind: "tool", text: ri.Output, ts: ts, priority: 1})
		}
	}
}

func pathMatchesProject(cwd, projectPath string) bool {
	if cwd == "" || projectPath == "" {
		return false
	}
	c := filepath.Clean(cwd)
	p := filepath.Clean(projectPath)
	if c == p {
		return true
	}
	return strings.HasPrefix(c, p+string(filepath.Separator))
}

type searchCandidate struct {
	sessionID string
	projectID string
	agent     string
	title     string
	branch    string
	cwd       string
	lastText  string
	draft     string
	updatedAt int64
	items     []*Item
	asides    []Aside
	diskPath  string
}

// GlobalSearch searches across ALL text in EVERY session — titles, branches,
// live & saved transcripts (user, agent, thinking, tool calls/outputs/diffs,
// plans, permissions, notices, side questions), AND unopened on-disk session
// histories across agy, Claude Code, and Codex.
func (m *Manager) GlobalSearch(ctx context.Context, query, projectID string, limit int) []SearchHit {
	terms := parseSearchTerms(query)
	if len(terms) == 0 {
		return []SearchHit{}
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}

	projectPath := ""
	if projectID != "" && m.Projects != nil {
		if pr, ok := m.Projects.Get(projectID); ok {
			projectPath = pr.Path
		}
	}

	// Build native disk path indexes once (cheap stat/readdir).
	claudePaths := map[string]string{}
	if _, err := os.Stat(m.claudeDir()); err == nil {
		for _, cs := range claude.ListSessions(m.claudeDir()) {
			if cs.ID != "" && cs.Path != "" {
				claudePaths[cs.ID] = cs.Path
			}
		}
	}
	codexPaths := map[string]string{}
	for _, r := range codex.ScanRolloutThreads(m.CodexHomes()...) {
		if r.ID != "" && r.Path != "" {
			codexPaths[r.ID] = r.Path
		}
	}
	agyTranscriptPath := func(id string) string {
		if m.cfg.AgyDataDir == "" || id == "" {
			return ""
		}
		p := filepath.Join(m.cfg.AgyDataDir, "brain", id, ".system_generated", "logs", "transcript.jsonl")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
		return ""
	}

	var candidates []searchCandidate
	seenIDs := map[string]bool{}

	// 1. Daemon-managed sessions (in-memory + StateDir/sessions/*.json loaded at startup).
	for _, s := range m.all() {
		s.mu.Lock()
		meta := s.meta
		items := append([]*Item(nil), s.tr.Items...)
		asides := append([]Aside(nil), s.meta.Asides...)
		s.mu.Unlock()
		if meta.ID == "" {
			continue
		}
		seenIDs[meta.ID] = true
		if meta.CodexThreadID != "" {
			seenIDs[meta.CodexThreadID] = true
		}
		if projectID != "" {
			if meta.ProjectID != projectID && !pathMatchesProject(meta.Cwd, projectPath) {
				continue
			}
		}
		agent := firstNonEmpty(meta.Agent, "agy")
		diskPath := ""
		switch agent {
		case "claude":
			diskPath = claudePaths[meta.ID]
		case "codex":
			diskPath = codexPaths[firstNonEmpty(meta.CodexThreadID, meta.ID)]
		case "agy":
			diskPath = agyTranscriptPath(meta.ID)
		}
		candidates = append(candidates, searchCandidate{
			sessionID: meta.ID,
			projectID: meta.ProjectID,
			agent:     agent,
			title:     meta.Title,
			branch:    meta.Branch,
			cwd:       meta.Cwd,
			lastText:  meta.LastText,
			draft:     meta.Draft,
			updatedAt: meta.UpdatedAt,
			items:     items,
			asides:    asides,
			diskPath:  diskPath,
		})
	}

	// 2. Unopened on-disk history sessions (agy, claude, codex).
	for _, h := range m.History(ctx, false) {
		if h.ID == "" || seenIDs[h.ID] {
			continue
		}
		seenIDs[h.ID] = true
		if projectID != "" && !pathMatchesProject(h.Cwd, projectPath) {
			continue
		}
		agent := firstNonEmpty(h.Agent, "agy")
		diskPath := ""
		switch agent {
		case "claude":
			diskPath = claudePaths[h.ID]
		case "codex":
			diskPath = codexPaths[h.ID]
		case "agy":
			diskPath = agyTranscriptPath(h.ID)
		}
		candidates = append(candidates, searchCandidate{
			sessionID: h.ID,
			agent:     agent,
			title:     firstNonEmpty(h.Title, "Untitled conversation"),
			cwd:       h.Cwd,
			updatedAt: h.UpdatedAt,
			diskPath:  diskPath,
		})
	}

	// Deterministic newest-first ordering.
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].updatedAt > candidates[j].updatedAt
	})

	asciiTerms, hasIOrNonASCII := buildPrefilter(terms)

	type scoredHit struct {
		hit      SearchHit
		priority int
	}

	numWorkers := 4
	if len(candidates) < numWorkers {
		numWorkers = max(1, len(candidates))
	}
	ch := make(chan int, len(candidates))
	for i := range candidates {
		ch <- i
	}
	close(ch)

	var (
		mu   sync.Mutex
		hits []scoredHit
		wg   sync.WaitGroup
	)

	for range numWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range ch {
				if ctx.Err() != nil {
					return
				}
				c := candidates[idx]
				var local []scoredHit

				// Metadata / title check.
				metaText := strings.TrimSpace(c.title + " " + c.branch)
				if matchAllTerms(foldSearchText(metaText), terms) {
					local = append(local, scoredHit{
						hit: SearchHit{
							Kind:      "session",
							SessionID: c.sessionID,
							ProjectID: c.projectID,
							Agent:     c.agent,
							MatchKind: "title",
							Title:     c.title,
							Snippet:   c.lastText,
							Path:      c.cwd,
							UpdatedAt: c.updatedAt,
						},
						priority: 4,
					})
				}

				accum := newSessionMatchAccum(terms)
				// Include title/branch/cwd/draft in cross-fragment term accumulator.
				accum.consider(searchFragment{kind: "title", text: metaText, ts: c.updatedAt, priority: 2})
				if c.draft != "" {
					accum.consider(searchFragment{kind: "user", text: c.draft, ts: c.updatedAt, priority: 2})
				}

				// In-memory items (newest first).
				for i := len(c.items) - 1; i >= 0; i-- {
					for _, frag := range itemSearchFragments(c.items[i]) {
						accum.consider(frag)
					}
				}
				// Side questions / asides.
				for i := len(c.asides) - 1; i >= 0; i-- {
					as := c.asides[i]
					if as.Question != "" {
						accum.consider(searchFragment{kind: "aside", text: as.Question, ts: as.Ts, priority: 2})
					}
					if as.Answer != "" {
						accum.consider(searchFragment{kind: "aside", text: as.Answer, ts: firstNonZero(as.DoneTs, as.Ts), priority: 2})
					}
				}
				// On-disk native transcript (for history or empty-in-memory sessions).
				if c.diskPath != "" && accum.bestExactHit == nil {
					searchDiskTranscript(ctx, c.diskPath, c.agent, terms, asciiTerms, hasIOrNonASCII, accum)
				}

				if best := accum.result(); best != nil {
					// Avoid duplicate hit if the ONLY match was the title already emitted as kind="session".
					alreadyTitleOnly := len(local) > 0 && best.kind == "title"
					if !alreadyTitleOnly {
						hitTs := best.ts
						if hitTs <= 0 {
							hitTs = c.updatedAt
						}
						local = append(local, scoredHit{
							hit: SearchHit{
								Kind:      "message",
								SessionID: c.sessionID,
								ProjectID: c.projectID,
								Agent:     c.agent,
								MatchKind: best.kind,
								Title:     c.title,
								Snippet:   best.snippet,
								Path:      c.cwd,
								UpdatedAt: hitTs,
							},
							priority: best.priority,
						})
					}
				}

				if len(local) > 0 {
					mu.Lock()
					hits = append(hits, local...)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].hit.UpdatedAt != hits[j].hit.UpdatedAt {
			return hits[i].hit.UpdatedAt > hits[j].hit.UpdatedAt
		}
		return hits[i].priority > hits[j].priority
	})

	out := make([]SearchHit, 0, min(len(hits), limit))
	for _, sh := range hits {
		if len(out) >= limit {
			break
		}
		out = append(out, sh.hit)
	}
	return out
}

func firstNonZero(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}
