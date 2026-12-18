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
	"unicode"
	"unicode/utf8"

	"agentc/internal/claude"
	"agentc/internal/codex"
)

const (
	searchMaxLineBytes      = 16 << 20 // 16 MiB safety cap per JSONL line
	searchMaxExtractedRunes = 64 * 1024
)

var (
	agyUserReqOpenRe  = regexp.MustCompile(`(?s)^\s*<USER_REQUEST>\s*`)
	agyUserReqCloseRe = regexp.MustCompile(`(?s)\s*</USER_REQUEST>.*$`)
	agyMetaStripRe    = regexp.MustCompile(`(?s)<(ADDITIONAL_METADATA|USER_SETTINGS_CHANGE|SYSTEM_MESSAGE)>.*?</(ADDITIONAL_METADATA|USER_SETTINGS_CHANGE|SYSTEM_MESSAGE)>`)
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

// handoffEndRe matches the end of the summary that a handoff puts in front of
// the user's first message in the new thread: the summary's last sentence
// (BuildHandoff), then the rule the daemon sets between the two.
var handoffEndRe = regexp.MustCompile(`The user's next message follows\.\s*---\s*`)

// splitHandoff separates what the user typed from the summary of an earlier
// thread that a handoff put in front of it. The summary holds much of that
// thread, tool calls and all: it is not something the user said.
func splitHandoff(text string) (summary, typed string) {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, handoffHeader) {
		return "", text
	}
	// The last one: a summary may quote an earlier handoff.
	if all := handoffEndRe.FindAllStringIndex(t, -1); len(all) > 0 {
		end := all[len(all)-1][1]
		return t[:end], t[end:]
	}
	return t, ""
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

// Where the words of a search can be found, strongest first. The apps get the
// number (SearchHit.Tier) and show what was found in this order: the sessions
// that have the words in their name, then those where the user or the assistant
// said them, then those where they only turn up in what happened along the way.
const (
	tierName    = 1 // the session's name
	tierMessage = 2 // a message of the user's or the assistant's, a side question, a question or a plan put to the user, a message not sent yet
	tierOther   = 3 // thinking, tool calls and what they gave back, attachments, permission prompts, notices, summaries
)

// searchFragment is one piece of a session's text: a message, a thought, what
// a tool call was given.
type searchFragment struct {
	kind string // what it is (SearchHit.MatchKind)
	tier int
	text string
	ts   int64
}

// itemSearchFragments returns the pieces of text of one item of a transcript.
func itemSearchFragments(it *Item) []searchFragment {
	if it == nil {
		return nil
	}
	var out []searchFragment
	add := func(kind string, tier int, text string) {
		if strings.TrimSpace(text) != "" {
			out = append(out, searchFragment{kind: kind, tier: tier, text: text, ts: it.Ts})
		}
	}
	switch it.Kind {
	case "user":
		summary, typed := splitHandoff(it.Text)
		add("user", tierMessage, typed)
		add("history", tierOther, summary)
		for _, b := range it.Blocks {
			// What was attached to the message, not what was typed.
			add("attachment", tierOther, strings.TrimSpace(b.Name+" "+b.Text+" "+b.URI))
		}
	case "agent":
		add("agent", tierMessage, it.Text)
	case "thought":
		add("thought", tierOther, it.Text)
	case "notice":
		add("notice", tierOther, it.Text)
	case "plan":
		add("plan", tierOther, extractJSONTextStrings(it.Plan))
	case "perm":
		if p := it.Perm; p != nil {
			add("perm", tierOther, strings.TrimSpace(strings.Join([]string{p.Title, p.Tool, p.Reason, p.BlockedPath}, " ")))
			kind, tier := "perm", tierOther
			switch p.Kind {
			case "question":
				// What the assistant asked the user, and their answer: said, like a message.
				kind, tier = "question", tierMessage
			case "plan":
				// The plan put to the user to approve.
				kind, tier = "plan", tierMessage
			}
			add(kind, tier, extractJSONTextStrings(p.Input))
			add(kind, tier, extractJSONTextStrings(p.Answer))
		}
	case "tool":
		if it.Tool != nil {
			add("tool", tierOther, strings.TrimSpace(it.Tool.Name+" "+it.Tool.Title))
			add("tool", tierOther, extractJSONTextStrings(it.Tool.Input))
			add("tool", tierOther, extractJSONTextStrings(it.Tool.Output))
			add("tool", tierOther, extractJSONTextStrings(it.Tool.Content))
		}
	}
	return out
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

// How a word of the search is found in a piece of text, weakest first.
const (
	wordAbsent uint8 = iota
	wordInside       // only inside longer words: "port" in "report"
	wordStart        // as the start of a longer word: "port" in "portable"
	wordExact        // as a word: "port", "ports", the "port" of "open_port" and of "portNumber"
)

// How well a piece of text matches the search, best first (SearchHit.Weak).
// The same numbers order the sessions of one tier.
const (
	matchExact     = 0 // the words as words; several words next to each other, in the order typed
	matchStart     = 1 // the same, but the last one is the start of a longer word: what is found while typing
	matchTogether  = 2 // several words in one piece, not next to each other
	matchSpread    = 3 // several words in different pieces of the session
	matchInside    = 4 // a word only found inside a longer word
	matchInsideGap = 6 // ... and the words not next to each other
	matchInsideFar = 7 // ... and in different pieces
)

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// findWord looks for a word of the search in a text and says how it is found
// and where: the first place it stands as a word, or else the first place it
// starts one, or else the first place it is found at all. folded is the text
// as foldSearchText gives it; written is the text itself, looked at for
// capitals when the two line up byte for byte.
func findWord(folded, written string, aligned bool, term string) (how uint8, at int) {
	first := strings.Index(folded, term)
	if first < 0 {
		return wordAbsent, -1
	}
	// A search that starts or ends with a sign ("-rerun", ".kt") has no word to tell from a part of one there.
	lead, _ := utf8.DecodeRuneInString(term)
	tail, _ := utf8.DecodeLastRuneInString(term)
	how, at = wordInside, first
	for p := first; ; {
		if !isWordRune(lead) || startsWord(folded, written, aligned, p, lead) {
			if !isWordRune(tail) || endsWord(folded, written, aligned, p+len(term)) {
				return wordExact, p
			}
			if how < wordStart {
				how, at = wordStart, p
			}
		}
		next := strings.Index(folded[p+1:], term)
		if next < 0 {
			return how, at
		}
		p += 1 + next
	}
}

// startsWord reports whether a word starts at byte `at` of a text: nothing or
// no letter stands before it, a number meets letters there ("sha256"), or a
// capital starts a word inside a name ("openPort", "HTTPServer").
func startsWord(folded, written string, aligned bool, at int, lead rune) bool {
	if at == 0 {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(folded[:at])
	if !isWordRune(prev) {
		return true
	}
	if unicode.IsDigit(lead) != unicode.IsDigit(prev) {
		return true
	}
	if !aligned || at >= len(written) {
		return false
	}
	cur, size := utf8.DecodeRuneInString(written[at:])
	if !unicode.IsUpper(cur) {
		return false
	}
	if before, _ := utf8.DecodeLastRuneInString(written[:at]); unicode.IsLower(before) {
		return true
	}
	after, _ := utf8.DecodeRuneInString(written[at+size:])
	return unicode.IsLower(after)
}

// endsWord reports whether a word ends at byte `end` of a text: nothing or no
// letter follows, only the "s" or "es" of a plural does, letters meet a number
// there, or a capital starts the next word of a name ("portNumber").
func endsWord(folded, written string, aligned bool, end int) bool {
	if end >= len(folded) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(folded[end:])
	if !isWordRune(next) {
		return true
	}
	if last, _ := utf8.DecodeLastRuneInString(folded[:end]); unicode.IsDigit(last) != unicode.IsDigit(next) {
		return true
	}
	for _, plural := range [...]string{"s", "es"} {
		if rest, ok := strings.CutPrefix(folded[end:], plural); ok {
			if r, _ := utf8.DecodeRuneInString(rest); rest == "" || !isWordRune(r) {
				return true
			}
		}
	}
	if !aligned || end >= len(written) {
		return false
	}
	cur, _ := utf8.DecodeRuneInString(written[end:])
	before, _ := utf8.DecodeLastRuneInString(written[:end])
	return unicode.IsUpper(cur) && unicode.IsLower(before)
}

// findPhrase looks for the words of the search standing next to each other in
// the order they were typed, with at most a few signs between them: "release
// check" in "release check", "release-check.sh" and "releaseCheck". It says how
// the phrase is found, as findWord does for one word, and where.
func findPhrase(folded, written string, aligned bool, terms []string) (how uint8, at int) {
	lead, _ := utf8.DecodeRuneInString(terms[0])
	tail, _ := utf8.DecodeLastRuneInString(terms[len(terms)-1])
	how, at = wordAbsent, -1
	p := strings.Index(folded, terms[0])
	for p >= 0 {
		if end, ok := phraseAt(folded, written, aligned, p+len(terms[0]), terms[1:]); ok {
			h := wordInside
			if !isWordRune(lead) || startsWord(folded, written, aligned, p, lead) {
				h = wordStart
				if !isWordRune(tail) || endsWord(folded, written, aligned, end) {
					h = wordExact
				}
			}
			if h > how {
				how, at = h, p
			}
			if how == wordExact {
				break
			}
		}
		next := strings.Index(folded[p+1:], terms[0])
		if next < 0 {
			break
		}
		p += 1 + next
	}
	return how, at
}

// phraseAt reports whether the words follow from byte q of a text on, each
// after at most three signs that belong to no word, and where the last ends.
func phraseAt(folded, written string, aligned bool, q int, words []string) (end int, ok bool) {
	for _, term := range words {
		gap := 0
		for gap < 3 && q < len(folded) {
			r, size := utf8.DecodeRuneInString(folded[q:])
			if isWordRune(r) {
				break
			}
			q += size
			gap++
		}
		if !strings.HasPrefix(folded[q:], term) {
			return 0, false
		}
		// Nothing between two words: only where the second starts with a capital ("releaseCheck").
		if lead, _ := utf8.DecodeRuneInString(term); gap == 0 && isWordRune(lead) && !startsWord(folded, written, aligned, q, lead) {
			return 0, false
		}
		q += len(term)
	}
	return q, true
}

// fragmentMatch is a piece of a session that holds words of the search.
type fragmentMatch struct {
	kind  string
	text  string // the piece itself: what is shown of it is cut when it is reported
	ts    int64
	pos   int   // where in the session it stands: of two pieces of the same time, the later one is the newer
	at, n int   // the bytes of the folded text to show: the first of the words, or the phrase
	words int   // how many of the words it holds
	worst uint8 // how the least well found of them is found
	level int   // how well it matches when it holds them all (matchExact...)
}

// newer reports whether m is the one to keep of two pieces that match equally well.
func (m *fragmentMatch) newer(o *fragmentMatch) bool {
	if m.ts != o.ts {
		return m.ts > o.ts
	}
	return m.pos > o.pos
}

func (m *fragmentMatch) snippet() string { return snippetAt(m.text, m.at, m.n, 45, 95) }

// sessionMatchAccum gathers what one session has for a search.
type sessionMatchAccum struct {
	terms []string
	// pos is where in the session the pieces now considered stand. Whoever
	// feeds the pieces sets it: the number of the item, the line of the file.
	pos int
	// whole[t] is the best piece of tier t that holds every word, part[t] the
	// best one that holds at least one.
	whole, part [tierOther + 1]*fragmentMatch
	// found[i][t] is how the i-th word was found in tier t.
	found [][tierOther + 1]uint8
}

func newSessionMatchAccum(terms []string) *sessionMatchAccum {
	return &sessionMatchAccum{
		terms: terms,
		found: make([][tierOther + 1]uint8, len(terms)),
	}
}

func (a *sessionMatchAccum) consider(frag searchFragment) {
	if frag.tier < tierName || frag.tier > tierOther || strings.TrimSpace(frag.text) == "" {
		return
	}
	folded := foldSearchText(frag.text)
	aligned := len(folded) == len(frag.text)
	m := fragmentMatch{kind: frag.kind, text: frag.text, ts: frag.ts, pos: a.pos, at: -1, worst: wordExact}
	for i, term := range a.terms {
		how, at := findWord(folded, frag.text, aligned, term)
		if how == wordAbsent {
			continue
		}
		m.words++
		if how < m.worst {
			m.worst = how
		}
		if m.at < 0 || at < m.at {
			m.at, m.n = at, len(term)
		}
		if how > a.found[i][frag.tier] {
			a.found[i][frag.tier] = how
		}
	}
	if m.words == 0 {
		return
	}
	if m.words == len(a.terms) {
		m.level = a.levelOf(&m, folded, frag.text, aligned)
		if cur := a.whole[frag.tier]; cur == nil || m.level < cur.level || (m.level == cur.level && m.newer(cur)) {
			keep := m
			a.whole[frag.tier] = &keep
		}
	}
	// Of the pieces that hold some of the words: the one with the most, then the one that has them as words, then the newest.
	if cur := a.part[frag.tier]; cur == nil || m.words > cur.words ||
		(m.words == cur.words && (m.worst > cur.worst || (m.worst == cur.worst && m.newer(cur)))) {
		keep := m
		a.part[frag.tier] = &keep
	}
}

// levelOf says how well a piece that holds every word matches the search, and
// moves what is shown of it to the phrase when the words stand together.
func (a *sessionMatchAccum) levelOf(m *fragmentMatch, folded, written string, aligned bool) int {
	if len(a.terms) == 1 {
		switch m.worst {
		case wordExact:
			return matchExact
		case wordStart:
			return matchStart
		}
		return matchInside
	}
	phrase, at := findPhrase(folded, written, aligned, a.terms)
	if phrase != wordAbsent {
		m.at, m.n = at, len(a.terms[0])
	}
	switch {
	case phrase == wordExact:
		return matchExact
	case phrase == wordStart:
		return matchStart
	case m.worst >= wordStart:
		return matchTogether
	case phrase == wordInside:
		return matchInside
	}
	return matchInsideGap
}

// considerTyped considers a message of the user's: what they typed counts as
// said, the summary a handoff put in front of it does not.
func (a *sessionMatchAccum) considerTyped(text string, ts int64) {
	summary, typed := splitHandoff(text)
	if summary != "" {
		a.consider(searchFragment{kind: "history", tier: tierOther, text: summary, ts: ts})
	}
	a.consider(searchFragment{kind: "user", tier: tierMessage, text: typed, ts: ts})
}

// name is the session's name when it holds every word.
func (a *sessionMatchAccum) name() *fragmentMatch { return a.whole[tierName] }

// settled reports that nothing more can be found in the session that would
// count for more than what was: the words themselves, together, in a message.
func (a *sessionMatchAccum) settled() bool {
	w := a.whole[tierMessage]
	return w != nil && w.level == matchExact
}

// transcript is the best the session's own text has for the search: the piece
// to show, the tier it counts in and how weak a match it is there.
func (a *sessionMatchAccum) transcript() (m *fragmentMatch, tier, weak int) {
	better := func(t, w int) bool { return m == nil || t < tier || (t == tier && w < weak) }
	for t := tierMessage; t <= tierOther; t++ {
		if w := a.whole[t]; w != nil && better(t, w.level) {
			m, tier, weak = w, t, w.level
		}
	}
	// The words in different places and nowhere together: the session counts
	// for the weakest place that is needed to find them all.
	if len(a.terms) > 1 {
		if t, level, ok := a.spread(); ok && t >= tierMessage && a.part[t] != nil && better(t, level) {
			m, tier, weak = a.part[t], t, level
		}
	}
	return m, tier, weak
}

// spread looks for each word in the strongest place that has it. It says in
// which tier the last of them is found, and how well the words match when
// they are taken from all the places up to there. ok is false when a word is
// nowhere.
func (a *sessionMatchAccum) spread() (tier, level int, ok bool) {
	for i := range a.terms {
		first := 0
		for t := tierName; t <= tierOther; t++ {
			if a.found[i][t] != wordAbsent {
				first = t
				break
			}
		}
		if first == 0 {
			return 0, 0, false
		}
		if first > tier {
			tier = first
		}
	}
	level = matchSpread
	for i := range a.terms {
		best := wordAbsent
		for t := tierName; t <= tier; t++ {
			if a.found[i][t] > best {
				best = a.found[i][t]
			}
		}
		if best < wordStart {
			level = matchInsideFar
		}
	}
	return tier, level, true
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
		accum.pos++
		if len(line) > 0 && len(line) <= searchMaxLineBytes {
			if agent == "claude" && claudeLineNeverSearched(line) {
				// Not looked at at all: such lines are most of what a transcript weighs.
			} else if rawLineMayContainAnyTerm(line, terms, asciiTerms, hasIOrNonASCII) {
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

// claudeLineNeverSearched reports a line of a Claude Code transcript that holds
// nothing to search: the record of a request to the API and other bookkeeping.
// Those name their type first; what the user and the assistant said does not,
// and is read in full (extractClaudeJSONLLine) to see what it is.
func claudeLineNeverSearched(line []byte) bool {
	const head = `{"type":"`
	if !bytes.HasPrefix(line, []byte(head)) {
		return false
	}
	rest := line[len(head):]
	end := bytes.IndexByte(rest[:min(len(rest), 48)], '"')
	if end < 0 {
		return false
	}
	switch string(rest[:end]) {
	case "user", "assistant", "summary", "ai-title", "last-prompt", "queue-operation":
		return false
	}
	return true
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
		accum.considerTyped(cleanAgyUserText(text), ts)
	case "PLANNER_RESPONSE":
		accum.consider(searchFragment{kind: "agent", tier: tierMessage, text: text, ts: ts})
	case "CHECKPOINT":
		accum.consider(searchFragment{kind: "history", tier: tierOther, text: text, ts: ts})
	default:
		accum.consider(searchFragment{kind: "tool", tier: tierOther, text: text, ts: ts})
	}
}

// injectedTextRe matches text that starts with a tag the way the agents' own
// CLIs wrap what they write in the user's name (<system-reminder>,
// <task-notification>, <user_instructions>, <turn_aborted>).
var injectedTextRe = regexp.MustCompile(`^\s*<[a-z][a-z0-9_-]*>`)

func extractClaudeJSONLLine(line []byte, accum *sessionMatchAccum) {
	var rec struct {
		Type        string          `json:"type"`
		Timestamp   string          `json:"timestamp"`
		Summary     string          `json:"summary"`
		Title       string          `json:"aiTitle"`
		Message     json.RawMessage `json:"message"`
		Content     json.RawMessage `json:"content"`
		IsMeta      bool            `json:"isMeta"`
		IsCompact   bool            `json:"isCompactSummary"`
		IsSidechain bool            `json:"isSidechain"`
		IsAPIError  bool            `json:"isApiErrorMessage"`
		// Who a user record is from, where the CLI says: "human" for what was typed.
		Origin *struct {
			Kind string `json:"kind"`
		} `json:"origin"`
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
		accum.consider(searchFragment{kind: "history", tier: tierOther, text: rec.Summary, ts: ts})
	}
	if rec.Title != "" {
		// A name the session had along the way. The one it has now is searched as its name.
		accum.consider(searchFragment{kind: "history", tier: tierOther, text: rec.Title, ts: ts})
	}
	// Records that are not what the user and the assistant said to each other:
	// a subagent's own exchange is the work of a tool call, the summary of a
	// compacted session stands for what was said before it, and the rest is
	// what the CLI wrote itself or passed on from somewhere else.
	as := ""
	switch {
	case rec.IsSidechain:
		as = "tool"
	case rec.IsCompact:
		as = "history"
	case rec.IsMeta, rec.IsAPIError:
		as = "notice"
	case rec.Origin != nil && rec.Origin.Kind != "" && rec.Origin.Kind != "human":
		// The notice that a task has finished, a message from another session.
		as = "notice"
	}
	if len(rec.Message) > 0 {
		var msg struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(rec.Message, &msg) == nil && len(msg.Content) > 0 {
			extractClaudeMessageContent(msg.Role, rec.Type, msg.Content, ts, as, accum)
			return
		}
	}
	if len(rec.Content) > 0 {
		extractClaudeMessageContent("", rec.Type, rec.Content, ts, as, accum)
	}
}

// extractClaudeMessageContent considers the content of one record of a Claude
// Code transcript. as, when set, is what all of its text counts as instead of
// a message (see extractClaudeJSONLLine).
func extractClaudeMessageContent(role, recType string, raw json.RawMessage, ts int64, as string, accum *sessionMatchAccum) {
	assistant := role == "assistant" || recType == "assistant"
	said := func(text string) {
		switch {
		case as != "":
			accum.consider(searchFragment{kind: as, tier: tierOther, text: text, ts: ts})
		case assistant:
			accum.consider(searchFragment{kind: "agent", tier: tierMessage, text: text, ts: ts})
		default:
			if typed, ok := claude.TypedPrompt(text); ok && !injectedTextRe.MatchString(typed) {
				accum.considerTyped(typed, ts)
			} else {
				// Written by the CLI in the user's name: the output of a command, a reminder.
				accum.consider(searchFragment{kind: "notice", tier: tierOther, text: text, ts: ts})
			}
		}
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		said(s)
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
			said(b.Text)
		case "thinking":
			accum.consider(searchFragment{kind: "thought", tier: tierOther, text: b.Thinking, ts: ts})
		case "tool_use":
			text := extractJSONTextStrings(b.Input)
			switch {
			case as == "" && b.Name == "AskUserQuestion":
				// What the assistant asked the user: said, like a message.
				accum.consider(searchFragment{kind: "question", tier: tierMessage, text: text, ts: ts})
			case as == "" && b.Name == "ExitPlanMode":
				// The plan put to the user to approve.
				accum.consider(searchFragment{kind: "plan", tier: tierMessage, text: text, ts: ts})
			default:
				accum.consider(searchFragment{kind: "tool", tier: tierOther, text: strings.TrimSpace(b.Name + " " + text), ts: ts})
			}
		case "tool_result":
			accum.consider(searchFragment{kind: "tool", tier: tierOther, text: extractJSONTextStrings(b.Content), ts: ts})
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
			accum.considerTyped(ev.Message, ts)
		case "agent_message":
			accum.consider(searchFragment{kind: "agent", tier: tierMessage, text: firstNonEmpty(ev.Message, ev.Text), ts: ts})
		case "agent_reasoning", "reasoning":
			accum.consider(searchFragment{kind: "thought", tier: tierOther, text: firstNonEmpty(ev.Text, ev.Message), ts: ts})
		}
	case "response_item":
		var ri struct {
			Type      string `json:"type"`
			Role      string `json:"role"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Output    string `json:"output"`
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
			// What the system or the developer told the model, and what Codex
			// wrote in the user's name, is not what the two said to each other.
			kind, tier := "notice", tierOther
			switch {
			case ri.Type == "reasoning":
				kind = "thought"
			case ri.Role == "assistant":
				kind, tier = "agent", tierMessage
			case ri.Role == "user" && !injectedTextRe.MatchString(t):
				kind, tier = "user", tierMessage
			}
			if kind == "user" {
				accum.considerTyped(t, ts)
			} else {
				accum.consider(searchFragment{kind: kind, tier: tier, text: t, ts: ts})
			}
		}
		for _, s := range ri.Summary {
			accum.consider(searchFragment{kind: "thought", tier: tierOther, text: s.Text, ts: ts})
		}
		if ri.Arguments != "" {
			accum.consider(searchFragment{kind: "tool", tier: tierOther, text: strings.TrimSpace(ri.Name + " " + ri.Arguments), ts: ts})
		}
		if ri.Output != "" {
			accum.consider(searchFragment{kind: "tool", tier: tierOther, text: ri.Output, ts: ts})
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
	kind      string // the agent's driver: how its transcript is read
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

// GlobalSearch looks for the words of a query in every session: the ones the
// daemon runs or has run, and the ones the agents (agy, Claude Code, Codex)
// keep on disk that were never opened here. It looks at the session's name and
// at all of its text: what the user and the assistant said, thinking, tool
// calls with what they were given and gave back, plans, permission prompts,
// notices, side questions.
//
// A session is reported for its name when that holds the words, and for the
// best piece of its text that does. What is found comes in the order the tiers
// give (SearchHit.Tier): names first, then what was said, then the rest. Within
// a tier the words as words come before parts of longer words, the words
// together before the words in different places, and then the newest first.
// limit is the number of sessions reported.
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
	for _, a := range m.claudeAccountDirs() { // every Claude account's conversations
		if _, err := os.Stat(a.Dir); err != nil {
			continue
		}
		for _, cs := range claude.ListSessions(a.Dir) {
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
		kind := m.driverOf(agent)
		diskPath := ""
		switch kind {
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
			kind:      kind,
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
		kind := m.driverOf(agent)
		diskPath := ""
		switch kind {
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
			kind:      kind,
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

	// What one session has for the search: a hit for its name when that holds
	// the words, a hit for the best piece of its text that does, and what the
	// stronger of the two counts for.
	type found struct {
		id         string
		hits       []SearchHit
		tier, weak int
		at         int64 // what "newest first" goes by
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
		mu      sync.Mutex
		results []found
		wg      sync.WaitGroup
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
				accum := newSessionMatchAccum(terms)
				accum.consider(searchFragment{kind: "title", tier: tierName, text: c.title, ts: c.updatedAt})
				// A message typed and not sent yet.
				if c.draft != "" {
					accum.consider(searchFragment{kind: "draft", tier: tierMessage, text: c.draft, ts: c.updatedAt})
				}
				// The session as the daemon has it, newest first.
				for i := len(c.items) - 1; i >= 0; i-- {
					accum.pos = i
					for _, frag := range itemSearchFragments(c.items[i]) {
						accum.consider(frag)
					}
				}
				accum.pos = len(c.items)
				// Side questions and their answers.
				for i := len(c.asides) - 1; i >= 0; i-- {
					as := c.asides[i]
					if as.Question != "" {
						accum.consider(searchFragment{kind: "aside", tier: tierMessage, text: as.Question, ts: as.Ts})
					}
					if as.Answer != "" {
						accum.consider(searchFragment{kind: "aside", tier: tierMessage, text: as.Answer, ts: firstNonZero(as.DoneTs, as.Ts)})
					}
				}
				// The agent's own record of the session: all there is of one that was
				// never opened here, and more than the daemon holds of one that was
				// taken up part of the way. Not read when nothing in it could count
				// for more than what was found.
				if c.diskPath != "" && !accum.settled() {
					searchDiskTranscript(ctx, c.diskPath, c.kind, terms, asciiTerms, hasIOrNonASCII, accum)
				}

				hit := func(kind, matchKind, snippet string, at int64, tier, weak int) SearchHit {
					return SearchHit{
						Kind:      kind,
						SessionID: c.sessionID,
						ProjectID: c.projectID,
						Agent:     c.agent,
						MatchKind: matchKind,
						Title:     c.title,
						Snippet:   snippet,
						Path:      c.cwd,
						UpdatedAt: at,
						Tier:      tier,
						Weak:      weak,
					}
				}
				var f found
				if accum.name() != nil {
					f = found{tier: tierName, at: c.updatedAt}
					f.hits = append(f.hits, hit("session", "title", c.lastText, c.updatedAt, tierName, 0))
				}
				if m, tier, weak := accum.transcript(); m != nil {
					at := m.ts
					if at <= 0 {
						at = c.updatedAt
					}
					if len(f.hits) == 0 {
						f = found{tier: tier, weak: weak, at: at}
					}
					f.hits = append(f.hits, hit("message", m.kind, m.snippet(), at, tier, weak))
				}
				if len(f.hits) > 0 {
					f.id = c.sessionID
					mu.Lock()
					results = append(results, f)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if a.weak != b.weak {
			return a.weak < b.weak
		}
		if a.at != b.at {
			return a.at > b.at
		}
		return a.id < b.id
	})

	out := []SearchHit{}
	for i, f := range results {
		if i >= limit {
			break
		}
		out = append(out, f.hits...)
	}
	return out
}

func firstNonZero(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}
