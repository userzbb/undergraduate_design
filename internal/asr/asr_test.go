package asr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type captured struct {
	mu      sync.Mutex
	method  string
	path    string
	query   map[string]string
	body    []byte
	headers http.Header
	calls   int
}

func (c *captured) record(r *http.Request) []byte {
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.method = r.Method
	c.path = r.URL.Path
	c.query = map[string]string{}
	for k := range r.URL.Query() {
		c.query[k] = r.URL.Query().Get(k)
	}
	c.body = body
	c.headers = r.Header.Clone()
	return body
}

func (c *captured) snapshot() (method, path string, query map[string]string, body []byte, headers http.Header, calls int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := map[string]string{}
	for k, v := range c.query {
		q[k] = v
	}
	return c.method, c.path, q, append([]byte(nil), c.body...), c.headers.Clone(), c.calls
}

func TestTranscribeChinese(t *testing.T) {
	cap := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cap.record(r)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": 0, "text": "你好世界", "language": "zh",
			"window_start_ms": 1000, "window_end_ms": 11000,
		})
	}))
	defer srv.Close()

	cl, err := NewClient(srv.URL+"/", "zh", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !cl.Configured() || cl.Language() != "zh" {
		t.Fatalf("client config wrong")
	}
	pcm := []byte{1, 2, 3, 4, 5, 6}
	resp, err := cl.Transcribe(context.Background(), Request{StartMs: 1000, WindowMs: DefaultWindowMs, Rate: 48000, Channels: 1, PCM: pcm})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 0 || resp.Text != "你好世界" || resp.Language != "zh" {
		t.Fatalf("response = %+v", resp)
	}
	if resp.WindowStartMs != 1000 || resp.WindowEndMs != 11000 {
		t.Fatalf("window = %d..%d", resp.WindowStartMs, resp.WindowEndMs)
	}
	method, path, query, body, headers, calls := cap.snapshot()
	if calls != 1 || method != http.MethodPost || path != "/v1/transcribe" {
		t.Fatalf("request = %s %s calls=%d", method, path, calls)
	}
	wantQuery := map[string]string{
		"start_ms": "1000", "window_ms": "10000", "rate": "48000",
		"channels": "1", "language": "zh",
	}
	for k, v := range wantQuery {
		if query[k] != v {
			t.Errorf("query %s = %q, want %q", k, query[k], v)
		}
	}
	if string(body) != string(pcm) {
		t.Errorf("body = %v, want %v", body, pcm)
	}
	if ct := headers.Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("content-type = %q", ct)
	}
}

func TestTranscribeEnglishAutoStereo(t *testing.T) {
	cap := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cap.record(r)
		w.Write([]byte(`{"status":0,"text":"hello world","language":"en","window_start_ms":0,"window_end_ms":10000}`))
	}))
	defer srv.Close()

	cl, err := NewClient(srv.URL, "auto", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]byte, 32)
	// WindowMs left at zero -> client defaults to 10 s.
	resp, err := cl.Transcribe(context.Background(), Request{StartMs: 0, Channels: 2, PCM: pcm})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "hello world" || resp.Language != "en" {
		t.Fatalf("response = %+v", resp)
	}
	_, _, query, body, _, _ := cap.snapshot()
	if query["language"] != "auto" || query["channels"] != "2" || query["rate"] != "48000" || query["window_ms"] != "10000" {
		t.Fatalf("query = %v", query)
	}
	if len(body) != len(pcm) {
		t.Fatalf("body len = %d", len(body))
	}
}

func TestTranscribeServiceErrors(t *testing.T) {
	// Service-level error (HTTP 200, status != 0) is returned as a Response,
	// not a transport error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":1,"text":"","error":"model not loaded"}`))
	}))
	defer srv.Close()
	cl, _ := NewClient(srv.URL, "auto", time.Second)
	resp, err := cl.Transcribe(context.Background(), Request{PCM: []byte{1, 2}, Channels: 1})
	if err != nil {
		t.Fatalf("unexpected transport error: %v", err)
	}
	if resp.Status != 1 || resp.Error != "model not loaded" {
		t.Fatalf("response = %+v", resp)
	}

	// HTTP error.
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv500.Close()
	cl2, _ := NewClient(srv500.URL, "auto", time.Second)
	if _, err := cl2.Transcribe(context.Background(), Request{PCM: []byte{1, 2}, Channels: 2}); err == nil {
		t.Fatal("HTTP 500 accepted")
	}

	// Malformed JSON.
	srvBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("{not json"))
	}))
	defer srvBad.Close()
	cl3, _ := NewClient(srvBad.URL, "auto", time.Second)
	if _, err := cl3.Transcribe(context.Background(), Request{PCM: []byte{1, 2}, Channels: 2}); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func TestTranscribeTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	cl, err := NewClient(srv.URL, "en", 60*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = cl.Transcribe(context.Background(), Request{PCM: []byte{1, 2}, Channels: 1})
	if err == nil {
		t.Fatal("timeout not reported")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("timeout took %v", elapsed)
	}
	if !strings.Contains(err.Error(), "timeout") && !strings.Contains(err.Error(), "deadline") {
		t.Logf("timeout error text: %v", err)
	}
}

func TestClientValidationAndUnconfigured(t *testing.T) {
	if _, err := NewClient("http://127.0.0.1:8765", "fr", time.Second); err == nil {
		t.Fatal("invalid language accepted")
	}
	if _, err := NewClient("not a url", "auto", time.Second); err == nil {
		t.Fatal("invalid url accepted")
	}
	if _, err := NewClient("ftp://host", "auto", time.Second); err == nil {
		t.Fatal("unsupported scheme accepted")
	}
	cl, err := NewClient("", "auto", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if cl.Configured() {
		t.Fatal("empty url configured")
	}
	if _, err := cl.Transcribe(context.Background(), Request{PCM: []byte{1, 2}, Channels: 1}); err != ErrNotConfigured {
		t.Fatalf("unconfigured error = %v", err)
	}
	if _, err := cl.Transcribe(context.Background(), Request{PCM: []byte{1, 2}, Channels: 3}); err != nil {
		// Configured check happens first; build a configured client to test channels.
		cl2, _ := NewClient("http://127.0.0.1:1", "auto", 50*time.Millisecond)
		if _, err := cl2.Transcribe(context.Background(), Request{PCM: []byte{1, 2}, Channels: 3}); err == nil {
			t.Fatal("channels=3 accepted")
		}
	}
	// Zero timeout falls back to 30 s default (10 s windows + beam search).
	clDefault, _ := NewClient("http://127.0.0.1:1", "auto", 0)
	if clDefault.Timeout() != DefaultTimeout || DefaultTimeout != 30*time.Second {
		t.Fatalf("default timeout = %v, want 30s", clDefault.Timeout())
	}
	if DefaultWindowMs != 10000 {
		t.Fatalf("default window = %d, want 10000", DefaultWindowMs)
	}
}
