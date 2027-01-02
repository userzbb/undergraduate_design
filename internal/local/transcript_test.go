package local

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/client"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

func TestMergeTranscriptChinese(t *testing.T) {
	cases := []struct {
		name, prev, next, want string
	}{
		{"identical", "今天天气不错。", "今天天气不错。", "今天天气不错。"},
		{"overlap with punctuation change", "今天天气不错，我们开始播放测试音频。", "我们开始播放测试音频！人声提取已经开启。", "今天天气不错，我们开始播放测试音频。人声提取已经开启。"},
		{"next fully contained", "我们开始播放测试音频。人声提取已经开启。", "人声提取已经开启。", "我们开始播放测试音频。人声提取已经开启。"},
		{"prefix extension prefers newer", "你好，世界", "你好，世界。今天天气不错。", "你好，世界。今天天气不错。"},
		{"no overlap appends", "今天天气不错。", "我们开始播放。", "今天天气不错。我们开始播放。"},
		{"empty next", "今天天气不错。", "   ", "今天天气不错。"},
		{"empty prev", "", "今天天气不错。", "今天天气不错。"},
		{"whitespace and comma noise", "我们 开始 播放，测试音频", "开始播放测试音频！很好", "我们 开始 播放，测试音频！很好"},
		{"fuzzy overlap one differing char", "深夜都闭不了眼睛为何你明明懂了情。却又不敢靠近", "为何你明明懂了情却又不赶靠近。我就这一颗心", "深夜都闭不了眼睛为何你明明懂了情。却又不敢靠近。我就这一颗心"},
		{"fuzzy overlap two differing chars", "第一段歌词我们开始播放测试音频", "我们开始播放测式音屏！新的内容", "第一段歌词我们开始播放测试音频！新的内容"},
		{"repeated loop inside one window", "", "却又不敢靠近却又不敢靠近却又不敢靠近。", "却又不敢靠近。"},
		{"repeated loop after previous text", "你好。", "我就这一颗心我就这一颗心。", "你好。我就这一颗心。"},
		{"repeated loop keeps trailing punctuation", "", "我就这一颗心，我就这一颗心。", "我就这一颗心。"},
		{"short repeats preserved", "", "哈哈哈，非常非常开心", "哈哈哈，非常非常开心"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MergeTranscript(tc.prev, tc.next); got != tc.want {
				t.Fatalf("MergeTranscript(%q, %q) = %q, want %q", tc.prev, tc.next, got, tc.want)
			}
		})
	}
}

func TestMergeTranscriptEnglish(t *testing.T) {
	cases := []struct {
		name, prev, next, want string
	}{
		{"exact duplicate", "Hello world.", "hello world", "Hello world."},
		{"case and punctuation overlap", "hello world.", "Hello, world! how are you", "Hello, world! how are you"},
		{"partial word overlap", "the quick brown fox jumps", "brown fox jumps over the lazy dog", "the quick brown fox jumps over the lazy dog"},
		{"partial words do not match", "the cat", "caterpillar runs", "the cat caterpillar runs"},
		{"next contained", "one two three four", "three four", "one two three four"},
		{"no overlap appends with space", "Hello world.", "How are you?", "Hello world. How are you?"},
		{"word case in overlap", "Hello World", "WORLD peace", "Hello World peace"},
		{"fuzzy overlap one differing word", "hello there the quick brown fox jumps over the lazy dog", "the quick brown fox jumps over a lazy dog and runs away", "hello there the quick brown fox jumps over the lazy dog and runs away"},
		{"fuzzy overlap two differing words", "baby we love to sing along with every song tonight", "we love to sing along with every sound tonight and dance", "baby we love to sing along with every song tonight and dance"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MergeTranscript(tc.prev, tc.next); got != tc.want {
				t.Fatalf("MergeTranscript(%q, %q) = %q, want %q", tc.prev, tc.next, got, tc.want)
			}
		})
	}
}

func TestSplitSentences(t *testing.T) {
	sentences, tail, start := SplitSentences("第一句。第二句！第三句")
	if len(sentences) != 2 || sentences[0] != "第一句。" || sentences[1] != "第二句！" || tail != "第三句" {
		t.Fatalf("zh split = %q tail %q", sentences, tail)
	}
	if got := "第一句。第二句！第三句"[start:]; got != "第三句" {
		t.Fatalf("tailStart points at %q", got)
	}

	sentences, tail, _ = SplitSentences("Hello world. How are you? I am fine")
	if len(sentences) != 2 || sentences[0] != "Hello world." || sentences[1] != "How are you?" || tail != "I am fine" {
		t.Fatalf("en split = %q tail %q", sentences, tail)
	}

	sentences, tail, _ = SplitSentences("Pi is 3.14 today. Done.")
	if len(sentences) != 2 || sentences[0] != "Pi is 3.14 today." || tail != "" {
		t.Fatalf("decimal split = %q tail %q", sentences, tail)
	}

	sentences, tail, _ = SplitSentences("他说：“你好。”然后离开")
	if len(sentences) != 1 || sentences[0] != "他说：“你好。”" || tail != "然后离开" {
		t.Fatalf("quote split = %q tail %q", sentences, tail)
	}
}

func TestCapLiveTail(t *testing.T) {
	long := strings.Repeat("字", 120)
	head, rest := CapLiveTail(long, 96)
	if runeCount(head) != 96 || runeCount(rest) != 24 {
		t.Fatalf("cap without punctuation = %d + %d runes", runeCount(head), runeCount(rest))
	}

	withCommas := strings.Repeat("这是一段很长的语音，", 12)
	head, rest = CapLiveTail(withCommas, 40)
	if head == "" || rest == "" || runeCount(head) > 40 {
		t.Fatalf("cap with commas = %d + %d runes", runeCount(head), runeCount(rest))
	}
	if !strings.HasSuffix(head, "，") {
		t.Fatalf("expected split after a comma, head = %q", head)
	}

	if head, rest := CapLiveTail("短句", 96); head != "" || rest != "短句" {
		t.Fatalf("short tail changed: %q / %q", head, rest)
	}
}

func TestCaptionNearDuplicate(t *testing.T) {
	if !captionsNearDuplicate(captionKey("深夜都闭不了眼睛为何你明明懂了情。"), captionKey("深夜都闭不了眼睛为何你明明懂了清")) {
		t.Fatal("one-character variation should be a near duplicate")
	}
	if !captionsNearDuplicate(captionKey("为何你明明懂了情却又不敢靠近"), captionKey("你明明懂了情却又不敢靠近")) {
		t.Fatal("contained shorter sentence should be a near duplicate")
	}
	if captionsNearDuplicate(captionKey("今天天气不错"), captionKey("我们开始播放")) {
		t.Fatal("unrelated sentences must not be near duplicates")
	}
	if captionsNearDuplicate(captionKey("你好"), captionKey("你好啊")) {
		t.Fatal("short captions must match exactly to dedupe")
	}
}

func TestFinalSentenceNearDuplicateSuppressed(t *testing.T) {
	eng := newEngine(t, nil)
	eng.mu.Lock()
	defer eng.mu.Unlock()
	base := client.ASRRecord{Language: "zh"}
	eng.appendFinalSentenceLocked(base, "深夜都闭不了眼睛为何你明明懂了情。", 0, 10000)
	eng.appendFinalSentenceLocked(base, "深夜都闭不了眼睛为何你明明懂了清。", 2000, 12000)
	eng.appendFinalSentenceLocked(base, "却又不敢靠近。", 2000, 12000)
	if len(eng.asrHistory) != 2 {
		t.Fatalf("history = %d records, want 2 (near duplicate dropped): %+v", len(eng.asrHistory), eng.asrHistory)
	}
	if eng.asrHistory[0].Text != "深夜都闭不了眼睛为何你明明懂了情。" || eng.asrHistory[1].Text != "却又不敢靠近。" {
		t.Fatalf("unexpected history texts: %+v", eng.asrHistory)
	}
}

func TestPendingTranscript(t *testing.T) {
	if got := PendingTranscript("Hello world.", "Hello world. How are you?"); got != " How are you?" {
		t.Fatalf("exact prefix pending = %q", got)
	}
	// Punctuation/case changed in the overlap: align by tokens.
	if got := PendingTranscript("你好，世界。", "你好世界。更多内容"); got != "更多内容" {
		t.Fatalf("token-aligned pending = %q", got)
	}
	if got := PendingTranscript("Hello world.", "hello, WORLD!"); got != "" {
		t.Fatalf("contained pending = %q, want empty", got)
	}
	if got := PendingTranscript("", "fresh"); got != "fresh" {
		t.Fatalf("empty emitted pending = %q", got)
	}
}

func TestRollingCaptionEngineChinese(t *testing.T) {
	runRollingScenario(t, rollingScenario{
		s1:   "今天天气不错。",
		s2:   "我们开始播放测试音频。",
		tail: "而且还有",
		join: func(prev, next string) string { return prev + next },
		lang: "zh",
	})
}

func TestRollingCaptionEngineEnglish(t *testing.T) {
	runRollingScenario(t, rollingScenario{
		s1:   "The weather is nice today.",
		s2:   "Let's begin the playback test.",
		tail: "and the next part",
		join: func(prev, next string) string { return prev + " " + next },
		lang: "en",
	})
}

type rollingScenario struct {
	s1, s2, tail string
	join         func(prev, next string) string
	lang         string
}

// runRollingScenario drives 16 s of audio through four overlapping 10 s
// windows (2 s hop) whose results overlap by one sentence plus a growing
// incomplete tail, and asserts that the caption rolls forward without
// duplicating already-finalized sentences.
func runRollingScenario(t *testing.T, sc rollingScenario) {
	t.Helper()
	var eng *Engine
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := r.URL.Query().Get("start_ms")
		w.Header().Set("Content-Type", "application/json")
		snap := eng.Snapshot()
		text := sc.s1
		switch {
		case start == "0":
			// first sentence
		case start == "2000":
			for snap.ASR.ResultSeq == 0 && snap.ASR.Text != sc.s1 {
				time.Sleep(time.Millisecond)
				snap = eng.Snapshot()
			}
			text = sc.join(sc.s1, sc.s2)
		case start == "4000":
			for len(snap.ASRHistory) < 2 {
				time.Sleep(time.Millisecond)
				snap = eng.Snapshot()
			}
			text = sc.join(sc.s2, sc.tail)
		default:
			for snap.ASR.Text != sc.tail {
				time.Sleep(time.Millisecond)
				snap = eng.Snapshot()
			}
			text = sc.join(sc.s2, sc.tail)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 0, "text": text, "language": sc.lang})
	}))
	defer srv.Close()

	ac, err := asr.NewClient(srv.URL, "auto", 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	eng = newEngine(t, nil)
	eng.SetASR(ac, true)
	if err := eng.Start(sineBlocks(3200, 440, 8000)); err != nil { // 16 s -> windows at 10/12/14/16 s
		t.Fatalf("Start: %v", err)
	}
	cfg := protocol.DefaultConfig()
	cfg.ASREnabled = true
	if _, err := eng.ApplyConfig(cfg); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	waitFor(t, "rolling caption to reach the trailing fragment", func() bool {
		return eng.Snapshot().ASR.Text == sc.tail
	})
	waitFor(t, "engine finished", func() bool {
		return eng.Snapshot().Phase == client.PhaseFinished
	})
	st := eng.Snapshot()
	hist := st.ASRHistory
	if len(hist) != 3 {
		t.Fatalf("history = %d records, want 3 (s1, s2, live tail): %+v", len(hist), hist)
	}
	wantTexts := []string{sc.s1, sc.s2, sc.tail}
	for i, want := range wantTexts {
		if hist[i].Text != want {
			t.Fatalf("history[%d].Text = %q, want %q", i, hist[i].Text, want)
		}
		if hist[i].Status != protocol.ASRStatusOK || hist[i].Language != sc.lang {
			t.Fatalf("history[%d] = %+v", i, hist[i])
		}
	}
	if st.ASR.Text != sc.tail {
		t.Fatalf("latest ASR text = %q, want %q", st.ASR.Text, sc.tail)
	}
	// The first two records are finalized sentences; the last is the live tail.
	if hist[0].WindowStartMs != 0 || hist[0].WindowEndMs != 10000 {
		t.Fatalf("s1 window = %d..%d, want 0..10000", hist[0].WindowStartMs, hist[0].WindowEndMs)
	}
	if hist[1].WindowStartMs != 2000 || hist[1].WindowEndMs != 12000 {
		t.Fatalf("s2 window = %d..%d, want 2000..12000", hist[1].WindowStartMs, hist[1].WindowEndMs)
	}
	if hist[2].WindowEndMs < 14000 {
		t.Fatalf("live window end = %d, want >= 14000", hist[2].WindowEndMs)
	}
}
