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
	if k == len(nextU) {
		// Everything in next already appears at the end of prev.
		return prev
	}
	if k == len(prevU) {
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
