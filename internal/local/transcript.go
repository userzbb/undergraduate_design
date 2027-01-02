package local

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file holds the rolling-transcript helpers used by the local engine.
// Overlapping ASR windows (10 s window, 2 s hop) repeat most of the previous
// text; merging compares text case- and punctuation-insensitively at
// CJK-character / word level so the live caption is updated in place instead
// of flooding the subtitle history with duplicates.

type transcriptUnit struct {
	key   string
	start int // byte offset of the unit's first rune in the source string
	end   int // byte offset just past the unit's last rune in the source string
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// tokenizeTranscript splits text into comparable units: one unit per CJK
// character, one lower-cased word per run of Latin letters/digits. Whitespace
// and punctuation are ignored; unit.start is the byte offset in text.
func tokenizeTranscript(s string) []transcriptUnit {
	units := make([]transcriptUnit, 0, len(s)/2)
	var word strings.Builder
	wordStart := -1
	wordEnd := -1
	flush := func() {
		if word.Len() > 0 {
			units = append(units, transcriptUnit{key: strings.ToLower(word.String()), start: wordStart, end: wordEnd})
			word.Reset()
			wordStart = -1
			wordEnd = -1
		}
	}
	for i, r := range s {
		switch {
		case isCJK(r):
			flush()
			units = append(units, transcriptUnit{key: string(r), start: i, end: i + utf8.RuneLen(r)})
		case isWordRune(r):
			if wordStart < 0 {
				wordStart = i
			}
			wordEnd = i + utf8.RuneLen(r)
			word.WriteRune(unicode.ToLower(r))
		default:
			flush()
		}
	}
	flush()
	return units
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func lastRune(s string) rune {
	var last rune
	for _, r := range s {
		last = r
	}
	return last
}

func needsTranscriptSpace(prevRune, nextRune rune) bool {
	if prevRune == 0 || nextRune == 0 {
		return false
	}
	prevWord := prevRune < 0x80 && (unicode.IsLetter(prevRune) || unicode.IsDigit(prevRune))
	nextWord := nextRune < 0x80 && (unicode.IsLetter(nextRune) || unicode.IsDigit(nextRune))
	if prevWord && nextWord {
		return true
	}
	// After ASCII sentence punctuation a new Latin word needs a space, while
	// CJK text joins directly.
	sentenceEnd := strings.ContainsRune(".!?,;:", prevRune)
	return sentenceEnd && nextWord
}

func endsWithPunctuation(s string) bool {
	last := lastRune(s)
	return last != 0 && unicode.IsPunct(last)
}

func joinTranscript(prev, added string) string {
	prev = strings.TrimRight(prev, " \t")
	added = strings.TrimSpace(added)
	if added == "" {
		return prev
	}
	if prev == "" {
		return added
	}
	// If prev already ends with punctuation, punctuation opening the remainder
	// (e.g. the "！" that followed the overlapped words) would double up.
	if endsWithPunctuation(prev) {
		added = strings.TrimLeftFunc(added, unicode.IsPunct)
		if added == "" {
			return prev
		}
	}
	if needsTranscriptSpace(lastRune(prev), firstRune(added)) {
		return prev + " " + added
	}
	return prev + added
}

func suffixPrefixMatch(prev, next []transcriptUnit, k int) bool {
	offset := len(prev) - k
	for i := range k {
		if prev[offset+i].key != next[i].key {
			return false
		}
	}
	return true
}

const (
	fuzzyMinOverlap      = 4   // fuzzy suffix/prefix matches need at least 4 tokens
	fuzzyMaxIndel        = 2   // aligned prev/next overlap lengths may differ by up to 2 tokens
	fuzzyMaxEdits        = 4   // hard cap on differences tolerated in one overlap
	fuzzyMaxOverlap      = 128 // bound the alignment work for pathological inputs
	minRepeatUnit        = 4   // loop collapse: repeated unit of at least 4 tokens
	maxRepeatUnit        = 64  // loop collapse: cap on unit length to bound work
	minNearDupTokens     = 4   // near-duplicate sentences below this length need exact match
	maxNearDupEditRatio  = 5   // allow at most 1 edit per 5 tokens in near-duplicate check
	maxNearDupEditCap    = 3   // cap on allowed edits in near-duplicate check
	maxNearDupContainGap = 2   // allow up to 2 extra tokens around a contained sentence
)

// overlapEditsAllowed bounds the token edits a fuzzy overlap of overlapLen
// tokens may contain: at most one quarter of the overlap, between 1 and 4.
func overlapEditsAllowed(overlapLen int) int {
	allow := overlapLen / 4
	if allow < 1 {
		allow = 1
	}
	if allow > fuzzyMaxEdits {
		allow = fuzzyMaxEdits
	}
	return allow
}

// tokenEditDistance is the token-level Levenshtein distance between a and b,
// returning limit+1 as soon as the length difference alone exceeds limit.
func tokenEditDistance(a, b []transcriptUnit, limit int) int {
	if diff := len(a) - len(b); diff > limit || diff < -limit {
		return limit + 1
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1].key == b[j-1].key {
				cost = 0
			}
			v := min(prev[j]+1, min(cur[j-1]+1, prev[j-1]+cost))
			cur[j] = v
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// fuzzySuffixPrefixOverlap finds a prefix of next that approximately matches
// a suffix of prev, tolerating a small number of substitutions or indels
// (overlapping windows transcribed with 1-2 differing characters). Among all
// valid overlaps it maximizes b - 2*edits, so an edit that merely swallows an
// extra new token at the boundary never wins over the tighter overlap.
func fuzzySuffixPrefixOverlap(prev, next []transcriptUnit) (nextConsumed, prevUsed, edits int, ok bool) {
	maxB := min(len(prev), len(next), fuzzyMaxOverlap)
	if maxB < fuzzyMinOverlap {
		return 0, 0, 0, false
	}
	bestScore, bestB, bestA, bestEdits := 0, 0, 0, 0
	for b := maxB; b >= fuzzyMinOverlap; b-- {
		aMin := max(1, b-fuzzyMaxIndel)
		aMax := min(len(prev), b+fuzzyMaxIndel)
		for a := aMin; a <= aMax; a++ {
			allowed := overlapEditsAllowed(max(a, b))
			d := tokenEditDistance(prev[len(prev)-a:], next[:b], allowed)
			if d > allowed {
				continue
			}
			score := b - 2*d
			if score > bestScore ||
				(score == bestScore && (d < bestEdits || (d == bestEdits && b > bestB))) {
				bestScore, bestB, bestA, bestEdits = score, b, a, d
			}
		}
	}
	if bestA == 0 {
		return 0, 0, 0, false
	}
	return bestB, bestA, bestEdits, true
}

func unitsEqual(a, b []transcriptUnit) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key != b[i].key {
			return false
		}
	}
	return true
}

// collapseRepeats removes adjacent repeated token sequences produced when
// Whisper loops inside one window. Only clear loops are collapsed: a repeated
// unit of at least minRepeatUnit tokens appearing two or more times in a row.
// Short repeats ("哈哈", "no no", "非常非常") are left alone. The first copy
// is kept verbatim and any trailing punctuation after the last copy survives.
func collapseRepeats(text string) string {
	units := tokenizeTranscript(text)
	if len(units) < 2*minRepeatUnit {
		return text
	}
	var b strings.Builder
	cursor := 0
	for i := 0; i < len(units); {
		collapsed := false
		maxUnit := min(maxRepeatUnit, (len(units)-i)/2)
		for unitLen := minRepeatUnit; unitLen <= maxUnit; unitLen++ {
			copies := 1
			for i+(copies+1)*unitLen <= len(units) &&
				unitsEqual(units[i:i+unitLen], units[i+copies*unitLen:i+(copies+1)*unitLen]) {
				copies++
			}
			if copies < 2 {
				continue
			}
			b.WriteString(text[cursor:units[i+unitLen-1].end])
			end := i + copies*unitLen
			cursor = units[end-1].end
			i = end
			collapsed = true
			break
		}
		if !collapsed {
			i++
		}
	}
	if cursor == 0 {
		return text
	}
	b.WriteString(text[cursor:])
	return b.String()
}

// MergeTranscript merges the new window text into the accumulated transcript:
// the longest suffix of prev that matches a prefix of next is removed from
// next, so overlapping windows extend the text instead of repeating it.
// Punctuation, whitespace and case do not affect the match; the newer text is
// kept verbatim where it is appended, and replaces prev wholesale when prev is
// fully contained in next.
func MergeTranscript(prev, next string) string {
	next = strings.TrimSpace(next)
	if next == "" {
		return prev
	}
	next = collapseRepeats(next)
	prev = strings.TrimSpace(prev)
	if prev == "" {
		return next
	}
	prevU := tokenizeTranscript(prev)
	nextU := tokenizeTranscript(next)
	if len(prevU) == 0 || len(nextU) == 0 {
		return joinTranscript(prev, next)
	}
	maxK := min(len(prevU), len(nextU))
	k := 0
	for cand := maxK; cand >= 1; cand-- {
		if suffixPrefixMatch(prevU, nextU, cand) {
			k = cand
			break
		}
	}
	prevUsed := k
	if k < min(len(prevU), len(nextU), fuzzyMaxOverlap) {
		if b, a, edits, ok := fuzzySuffixPrefixOverlap(prevU, nextU); ok && b > k && b-2*edits >= k {
			k, prevUsed = b, a
		}
	}
	if k == len(nextU) {
		// Everything in next already appears at the end of prev.
		return prev
	}
	if prevUsed == len(prevU) {
		// prev is fully contained at the start of next: next is the newer
		// (possibly better punctuated) spelling of the same text plus more.
		return next
	}
	if k == 0 {
		return joinTranscript(prev, next)
	}
	// Keep whatever punctuation followed the overlapped words in the new
	// window ("测试音频！很好" -> append "！很好", not "很好").
	return joinTranscript(prev, next[nextU[k-1].end:])
}

// PendingTranscript returns the part of merged that follows the text already
// emitted as finalized sentences. It prefers an exact string prefix and falls
// back to a token-level alignment (case/punctuation changes in the overlap).
func PendingTranscript(emitted, merged string) string {
	if emitted == "" {
		return merged
	}
	if strings.HasPrefix(merged, emitted) {
		return merged[len(emitted):]
	}
	emittedU := tokenizeTranscript(emitted)
	mergedU := tokenizeTranscript(merged)
	if len(emittedU) == 0 {
		return merged
	}
	if len(mergedU) <= len(emittedU) {
		for i, u := range mergedU {
			if u.key != emittedU[i].key {
				return merged
			}
		}
		return ""
	}
	for i, u := range emittedU {
		if mergedU[i].key != u.key {
			return merged
		}
	}
	return merged[mergedU[len(emittedU)].start:]
}

func isSentenceTerminator(r rune) bool {
	switch r {
	case '。', '！', '？', '!', '?', ';', '；', '…', '\n':
		return true
	case '.':
		return true
	}
	return false
}

func isClosingPunct(r rune) bool {
	switch r {
	case '”', '’', '"', '\'', ')', '）', ']', '］', '】', '》', '」', '』', '〕':
		return true
	}
	return false
}

// SplitSentences splits text into complete sentences (ending at a sentence
// terminator, including trailing closing quotes/brackets), the trailing
// incomplete fragment, and the byte offset in text where the fragment starts.
// A decimal point between digits ("3.14") and a dotted abbreviation followed
// by a letter ("e.g") do not end a sentence.
func SplitSentences(text string) (sentences []string, tail string, tailStart int) {
	runes := []rune(text)
	start := 0
	byteAt := make([]int, len(runes)+1)
	off := 0
	for i, r := range runes {
		byteAt[i] = off
		off += utf8.RuneLen(r)
	}
	byteAt[len(runes)] = off

	i := 0
	for i < len(runes) {
		r := runes[i]
		if isSentenceTerminator(r) {
			end := i + 1
			for end < len(runes) && isClosingPunct(runes[end]) {
				end++
			}
			if r == '.' && end < len(runes) && (unicode.IsDigit(runes[end]) || unicode.IsLetter(runes[end])) {
				// Decimal or abbreviation such as "3.14" / "e.g".
				i++
				continue
			}
			seg := strings.TrimSpace(string(runes[start:end]))
			if seg != "" {
				sentences = append(sentences, seg)
			}
			start = end
			i = end
			continue
		}
		i++
	}
	// Trim leading whitespace of the trailing fragment.
	ts := start
	for ts < len(runes) && unicode.IsSpace(runes[ts]) {
		ts++
	}
	tail = strings.TrimSpace(string(runes[ts:]))
	tailStart = byteAt[ts]
	return sentences, tail, tailStart
}

// CapLiveTail bounds an unterminated caption so speech without pauses cannot
// grow one live subtitle without limit. It splits at the last comma, semicolon
// or space before maxRunes; head becomes a finalized record and rest the new
// live tail.
func CapLiveTail(tail string, maxRunes int) (head, rest string) {
	runes := []rune(tail)
	if maxRunes <= 0 || len(runes) <= maxRunes {
		return "", tail
	}
	cut := -1
	for i := maxRunes - 1; i > 0; i-- {
		switch runes[i] {
		case '，', ',', '；', ';', '、', ' ', '\t':
			cut = i + 1
		}
		if cut > 0 {
			break
		}
	}
	if cut <= 0 {
		cut = maxRunes
	}
	head = strings.TrimSpace(string(runes[:cut]))
	rest = strings.TrimSpace(string(runes[cut:]))
	return head, rest
}

// captionKey renders the comparable token sequence of text for duplicate
// suppression ("Hello, world!" and "hello world" share a key).
func captionKey(text string) string {
	units := tokenizeTranscript(text)
	var b strings.Builder
	for _, u := range units {
		b.WriteString(u.key)
		b.WriteByte('\x00')
	}
	return b.String()
}

func splitCaptionKey(key string) []string {
	if key == "" {
		return nil
	}
	parts := strings.Split(key, "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func containsTokenRun(long, short []string) bool {
	if len(short) == 0 || len(short) > len(long) {
		return false
	}
	for start := 0; start+len(short) <= len(long); start++ {
		match := true
		for i := range short {
			if long[start+i] != short[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func keyEditDistance(a, b []string, limit int) int {
	if diff := len(a) - len(b); diff > limit || diff < -limit {
		return limit + 1
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, min(cur[j-1]+1, prev[j-1]+cost))
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// captionsNearDuplicate reports whether two caption keys are conservative
// near-duplicates: one token list contains the other with at most two extra
// tokens, or their token edit distance is small relative to their length.
// Short captions require an exact match (handled by the caller or by key
// equality).
func captionsNearDuplicate(a, b string) bool {
	if a == b {
		return true
	}
	ta, tb := splitCaptionKey(a), splitCaptionKey(b)
	if len(ta) > len(tb) {
		ta, tb = tb, ta
	}
	short, long := len(ta), len(tb)
	if short < minNearDupTokens || long == 0 {
		return false
	}
	if long-short <= maxNearDupContainGap && containsTokenRun(tb, ta) {
		return true
	}
	allowed := short / maxNearDupEditRatio
	if allowed < 1 {
		allowed = 1
	}
	if allowed > maxNearDupEditCap {
		allowed = maxNearDupEditCap
	}
	if long-short > allowed {
		return false
	}
	return keyEditDistance(ta, tb, allowed) <= allowed
}

func runeCount(s string) int {
	return len([]rune(s))
}

func trimRunesFromFront(s string, keep int) (kept string, cutBytes int) {
	runes := []rune(s)
	if keep <= 0 || len(runes) <= keep {
		return s, 0
	}
	drop := len(runes) - keep
	return string(runes[drop:]), len(string(runes[:drop]))
}
