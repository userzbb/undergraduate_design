//go:build windows

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestMain doubles as the fake ASR child process for the service manager
// tests: the test binary re-executes itself with AUDIO_LINK_ASR_HELPER set.
func TestMain(m *testing.M) {
	if mode := os.Getenv("AUDIO_LINK_ASR_HELPER"); mode != "" {
		runASRHelper(mode)
		return
	}
	os.Exit(m.Run())
}

func runASRHelper(mode string) {
	switch mode {
	case "crash":
		fmt.Fprintln(os.Stderr, "boom: fake asr failed to load model")
		os.Exit(3)
	case "child":
		fmt.Fprintln(os.Stderr, "helper child running")
		for {
			time.Sleep(time.Minute)
		}
	default: // "run"
		fmt.Fprintln(os.Stderr, "helper running")
		if pidFile := os.Getenv("AUDIO_LINK_ASR_CHILD_PIDFILE"); pidFile != "" {
			child := exec.Command(os.Args[0])
			child.Env = append(os.Environ(), "AUDIO_LINK_ASR_HELPER=child")
			child.Stdout = os.Stdout
			child.Stderr = os.Stderr
			if err := child.Start(); err == nil {
				_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o644)
			}
		}
		for {
			time.Sleep(time.Minute)
		}
	}
}

func helperCmd(t *testing.T, mode string, extraEnv ...string) func(string, string) (*exec.Cmd, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return func(dir, model string) (*exec.Cmd, error) {
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "AUDIO_LINK_ASR_HELPER="+mode)
		cmd.Env = append(cmd.Env, extraEnv...)
		return cmd, nil
	}
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func testProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	const processQueryLimitedInformation = 0x1000
	proc, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(proc)
	var code uint32
	if err := syscall.GetExitCodeProcess(proc, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

func newTestHealthServer(t *testing.T, healthy *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		if healthy.Load() {
			_, _ = w.Write([]byte(`{"ok":true,"model":"fake-whisper","device":"cpu"}`))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"ok":false,"error":"model loading"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestASRServiceStartReadyStop(t *testing.T) {
	dir := makeASRProjectDir(t)
	healthy := &atomic.Bool{}
	healthy.Store(true)
	srv := newTestHealthServer(t, healthy)
	var changes atomic.Int32
	m := newASRServiceManager(asrServiceOptions{
		buildCmd:     helperCmd(t, "run"),
		healthBase:   func() string { return srv.URL },
		pollInterval: 15 * time.Millisecond,
		readyTimeout: 3 * time.Second,
		probeTimeout: 600 * time.Millisecond,
		onChange:     func() { changes.Add(1) },
	})

	if err := m.Start(dir, "large-v3", 8765); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "ready state", 3*time.Second, func() bool {
		return m.Snapshot().State == asrStateReady
	})
	snap := m.Snapshot()
	if snap.PID <= 0 || !testProcessAlive(snap.PID) {
		t.Fatalf("service pid %d not alive in ready state", snap.PID)
	}
	pid := snap.PID
	waitFor(t, "helper output in log tail", 2*time.Second, func() bool {
		return strings.Contains(strings.Join(m.Snapshot().LogTail, "\n"), "helper running")
	})
	if changes.Load() < 2 {
		t.Fatalf("onChange calls = %d, want >= 2 (starting, ready)", changes.Load())
	}
	// Starting again while running is rejected.
	if err := m.Start(dir, "large-v3", 8765); err == nil {
		t.Fatal("Start while ready succeeded")
	}

	if err := m.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	snap = m.Snapshot()
	if snap.State != asrStateStopped || snap.PID != 0 {
		t.Fatalf("after Stop state=%q pid=%d", snap.State, snap.PID)
	}
	waitFor(t, "helper process exit", 2*time.Second, func() bool { return !testProcessAlive(pid) })

	// A second start/stop cycle proves process resources were released.
	if err := m.Start(dir, "large-v3", 8765); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	waitFor(t, "second ready", 3*time.Second, func() bool { return m.Snapshot().State == asrStateReady })
	if err := m.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

func TestASRServiceStopKillsProcessTree(t *testing.T) {
	dir := makeASRProjectDir(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	healthy := &atomic.Bool{}
	healthy.Store(true)
	srv := newTestHealthServer(t, healthy)
	m := newASRServiceManager(asrServiceOptions{
		buildCmd:     helperCmd(t, "run", "AUDIO_LINK_ASR_CHILD_PIDFILE="+pidFile),
		healthBase:   func() string { return srv.URL },
		pollInterval: 15 * time.Millisecond,
		readyTimeout: 3 * time.Second,
		probeTimeout: 600 * time.Millisecond,
	})
	if err := m.Start(dir, "large-v3", 8765); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "ready", 3*time.Second, func() bool { return m.Snapshot().State == asrStateReady })
	var childPID int
	waitFor(t, "child pid file", 3*time.Second, func() bool {
		data, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, convErr := strconv.Atoi(strings.TrimSpace(string(data)))
		if convErr != nil || pid <= 0 {
			return false
		}
		childPID = pid
		return true
	})
	parentPID := m.Snapshot().PID
	if !testProcessAlive(childPID) {
		t.Fatalf("helper child %d not running before stop", childPID)
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitFor(t, "child killed with tree", 3*time.Second, func() bool { return !testProcessAlive(childPID) })
	waitFor(t, "parent killed", 3*time.Second, func() bool { return !testProcessAlive(parentPID) })
}

func TestASRServiceHealthTimeoutKillsProcess(t *testing.T) {
	dir := makeASRProjectDir(t)
	healthy := &atomic.Bool{} // stays unhealthy
	srv := newTestHealthServer(t, healthy)
	m := newASRServiceManager(asrServiceOptions{
		buildCmd:     helperCmd(t, "run"),
		healthBase:   func() string { return srv.URL },
		pollInterval: 15 * time.Millisecond,
		readyTimeout: 120 * time.Millisecond,
		probeTimeout: 300 * time.Millisecond,
	})
	if err := m.Start(dir, "large-v3", 8765); err != nil {
		t.Fatalf("Start: %v", err)
	}
	pid := m.Snapshot().PID
	if pid <= 0 {
		t.Fatalf("pid after Start = %d, want > 0", pid)
	}
	waitFor(t, "error state", 3*time.Second, func() bool { return m.Snapshot().State == asrStateError })
	snap := m.Snapshot()
	if !strings.Contains(snap.Message, "超时") {
		t.Fatalf("timeout message = %q", snap.Message)
	}
	if snap.PID != 0 {
		t.Fatalf("pid after timeout = %d, want 0", snap.PID)
	}
	waitFor(t, "process killed after timeout", 2*time.Second, func() bool { return !testProcessAlive(pid) })
	// Stop after an error resolves cleanly back to stopped.
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := m.Snapshot().State; got != asrStateStopped {
		t.Fatalf("state after Stop = %q, want stopped", got)
	}
}

func TestASRServiceEarlyExitReportsErrorWithLog(t *testing.T) {
	dir := makeASRProjectDir(t)
	healthy := &atomic.Bool{}
	healthy.Store(true)
	srv := newTestHealthServer(t, healthy)
	m := newASRServiceManager(asrServiceOptions{
		buildCmd:     helperCmd(t, "crash"),
		healthBase:   func() string { return srv.URL },
		pollInterval: 15 * time.Millisecond,
		readyTimeout: 2 * time.Second,
		probeTimeout: 300 * time.Millisecond,
	})
	if err := m.Start(dir, "large-v3", 8765); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "error state from early exit", 3*time.Second, func() bool {
		return m.Snapshot().State == asrStateError
	})
	snap := m.Snapshot()
	if !strings.Contains(snap.Message, "退出") {
		t.Fatalf("early exit message = %q", snap.Message)
	}
	found := false
	for _, line := range snap.LogTail {
		if strings.Contains(line, "boom") {
			found = true
		}
	}
	if !found {
		t.Fatalf("log tail %v missing stderr output", snap.LogTail)
	}
}

func TestASRServiceStartErrors(t *testing.T) {
	healthy := &atomic.Bool{}
	healthy.Store(true)
	srv := newTestHealthServer(t, healthy)

	// Missing/invalid folder is rejected before any process starts.
	m := newASRServiceManager(asrServiceOptions{buildCmd: helperCmd(t, "run")})
	if err := m.Start(t.TempDir(), "large-v3", 8765); err == nil || !strings.Contains(err.Error(), "缺少") {
		t.Fatalf("invalid dir err = %v", err)
	}
	if snap := m.Snapshot(); snap.State != asrStateError || snap.PID != 0 {
		t.Fatalf("state after invalid dir = %+v", snap)
	}

	// A build failure (e.g. uv not on PATH) surfaces as a clear error state.
	dir := makeASRProjectDir(t)
	m2 := newASRServiceManager(asrServiceOptions{
		buildCmd: func(string, string) (*exec.Cmd, error) {
			return nil, fmt.Errorf("未找到 uv：请先安装 uv 并加入 PATH")
		},
		healthBase: func() string { return srv.URL },
	})
	if err := m2.Start(dir, "large-v3", 8765); err == nil || !strings.Contains(err.Error(), "uv") {
		t.Fatalf("missing uv err = %v", err)
	}
	if snap := m2.Snapshot(); snap.State != asrStateError || !strings.Contains(snap.Message, "uv") {
		t.Fatalf("state after build failure = %+v", snap)
	}
}

func TestASRServicePassesSelectedModelToCommand(t *testing.T) {
	healthy := &atomic.Bool{}
	healthy.Store(true)
	health := newTestHealthServer(t, healthy)
	dir := makeASRProjectDir(t)
	base := helperCmd(t, "run")
	var mu sync.Mutex
	var models []string
	m := newASRServiceManager(asrServiceOptions{
		buildCmd: func(d, model string) (*exec.Cmd, error) {
			mu.Lock()
			models = append(models, model)
			mu.Unlock()
			return base(d, model)
		},
		healthBase:   func() string { return health.URL },
		pollInterval: 15 * time.Millisecond,
		readyTimeout: 3 * time.Second,
		probeTimeout: 600 * time.Millisecond,
	})
	t.Cleanup(func() { _ = m.Stop() })

	if err := m.Start(dir, "small", 8765); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "ready with small", 3*time.Second, func() bool { return m.Snapshot().State == asrStateReady })
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := m.Start(dir, "large-v3-turbo", 8765); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	waitFor(t, "ready with turbo", 3*time.Second, func() bool { return m.Snapshot().State == asrStateReady })
	if err := m.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), models...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "small" || got[1] != "large-v3-turbo" {
		t.Fatalf("models passed to command = %v, want [small large-v3-turbo]", got)
	}
}
