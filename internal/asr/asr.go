// Package asr implements the board-side HTTP client for the PC local ASR
// service: POST /v1/transcribe with a raw S16LE window and JSON response.
package asr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout is the contract ASR request timeout (30 s; 10 s audio
// windows with larger Whisper models and beam search can take well over 10 s).
const DefaultTimeout = 30 * time.Second

// DefaultWindowMs is the default ASR audio window length sent to the service.
const DefaultWindowMs = 10000

// ErrNotConfigured is returned when no ASR URL is configured.
var ErrNotConfigured = errors.New("asr: service url not configured")

// ValidLanguage reports whether lang is one of auto/zh/en.
func ValidLanguage(lang string) bool {
	return lang == "auto" || lang == "zh" || lang == "en"
}

// Request describes one transcribe call. PCM is raw S16LE audio.
type Request struct {
	StartMs  uint32
	WindowMs uint32
	Rate     int
	Channels int
	PCM      []byte
}

// Response is the JSON body returned by /v1/transcribe.
type Response struct {
	Status        int    `json:"status"`
	Text          string `json:"text"`
	Language      string `json:"language"`
	Error         string `json:"error"`
	WindowStartMs int64  `json:"window_start_ms"`
	WindowEndMs   int64  `json:"window_end_ms"`
}

// Client calls the PC local ASR service.
type Client struct {
	baseURL string
	lang    string
	http    *http.Client
}

// NewClient validates the URL/language and builds a client.
// An empty baseURL yields a valid but unconfigured client (Configured=false).
func NewClient(baseURL, language string, timeout time.Duration) (*Client, error) {
	if language == "" {
		language = "auto"
	}
	if !ValidLanguage(language) {
		return nil, fmt.Errorf("asr: invalid language %q (want auto|zh|en)", language)
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	c := &Client{lang: language, http: &http.Client{Timeout: timeout}}
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return c, nil
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("asr: invalid url %q", baseURL)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("asr: unsupported url scheme %q", u.Scheme)
	}
	c.baseURL = strings.TrimRight(baseURL, "/")
	return c, nil
}

// Configured reports whether a service URL is configured.
func (c *Client) Configured() bool { return c != nil && c.baseURL != "" }

// Language returns the configured request language (auto|zh|en).
func (c *Client) Language() string {
	if c == nil {
		return "auto"
	}
	return c.lang
}

// Timeout is exposed for diagnostics/tests.
func (c *Client) Timeout() time.Duration {
	if c == nil || c.http == nil {
		return DefaultTimeout
	}
	return c.http.Timeout
}

// Transcribe posts one audio window to `${baseURL}/v1/transcribe`.
func (c *Client) Transcribe(ctx context.Context, req Request) (Response, error) {
	var resp Response
	if !c.Configured() {
		return resp, ErrNotConfigured
	}
	if req.Rate == 0 {
		req.Rate = 48000
	}
	if req.WindowMs == 0 {
		req.WindowMs = DefaultWindowMs
	}
	if req.Channels != 1 && req.Channels != 2 {
		return resp, fmt.Errorf("asr: invalid channels %d", req.Channels)
	}
	if req.StartMs > 1<<31 {
		return resp, fmt.Errorf("asr: start_ms out of range")
	}
	u, err := url.Parse(c.baseURL + "/v1/transcribe")
	if err != nil {
		return resp, fmt.Errorf("asr: build url: %w", err)
	}
	q := u.Query()
	q.Set("start_ms", strconv.FormatUint(uint64(req.StartMs), 10))
	q.Set("window_ms", strconv.FormatUint(uint64(req.WindowMs), 10))
	q.Set("rate", strconv.Itoa(req.Rate))
	q.Set("channels", strconv.Itoa(req.Channels))
	q.Set("language", c.lang)
	u.RawQuery = q.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(req.PCM))
	if err != nil {
		return resp, fmt.Errorf("asr: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/octet-stream")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.ContentLength = int64(len(req.PCM))

	r, err := c.http.Do(httpReq)
	if err != nil {
		return resp, fmt.Errorf("asr: request failed: %w", err)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return resp, fmt.Errorf("asr: read response: %w", err)
	}
	if r.StatusCode < 200 || r.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return resp, fmt.Errorf("asr: HTTP %d: %s", r.StatusCode, msg)
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return Response{}, fmt.Errorf("asr: decode response: %w", err)
	}
	return resp, nil
}
