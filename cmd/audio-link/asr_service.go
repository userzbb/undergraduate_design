//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	asrStateStopped  = "stopped"
	asrStateStarting = "starting"
	asrStateReady    = "ready"
	asrStateError    = "error"

	asrServicePollInterval = 400 * time.Millisecond
	asrServiceReadyTimeout = 45 * time.Second
	asrServiceProbeTimeout = 1200 * time.Millisecond
	asrServiceStopWait     = 4 * time.Second
	asrLogMaxLines         = 80
	asrLogTailLines        = 12

	createNoWindow = 0x08000000
)

// ASRServiceState reports the PC-local ASR service process to the UI.
// State is one of stopped / starting / ready / error.
type ASRServiceState struct {
	State        string   `json:"state"`
	Message      string   `json:"message"`
	ASRDir       string   `json:"asrDir"`
	Configured   bool     `json:"configured"`
	SuggestedDir string   `json:"suggestedDir"`
	LocalURL     string   `json:"localUrl"`
	BoardURL     string   `json:"boardUrl"`
	Port         int      `json:"port"`
	Model        string   `json:"model"`
	PID          int      `json:"pid"`
	LogTail      []string `json:"logTail"`
}

// asrServiceOptions is injectable for tests (fake process + fake health server).
type asrServiceOptions struct {
	buildCmd     func(dir, model string) (*exec.Cmd, error)
	healthBase   func() string
	pollInterval time.Duration
	readyTimeout time.Duration
	probeTimeout time.Duration
	onChange     func()
}

// asrServiceManager owns the single PC-local ASR service process. It spawns
// `uv run ... server.py --host 0.0.0.0 --port 8765` in the configured asr
// project folder, hides the child console, tracks stdout/stderr in a small
// ring buffer, polls GET /health until ready and kills the whole process tree
// on stop (Windows Job Object with KILL_ON_JOB_CLOSE + TerminateJobObject).
type asrServiceManager struct {
	mu      sync.Mutex
	opts    asrServiceOptions
	state   string
	message string
	pid     int
	runID   int
	cmd     *exec.Cmd
	job     syscall.Handle
	done    chan struct{}
	log     *lineRing
}

func newASRServiceManager(opts asrServiceOptions) *asrServiceManager {
	if opts.pollInterval <= 0 {
		opts.pollInterval = asrServicePollInterval
	}
	if opts.readyTimeout <= 0 {
		opts.readyTimeout = asrServiceReadyTimeout
	}
	if opts.probeTimeout <= 0 {
		opts.probeTimeout = asrServiceProbeTimeout
	}
	return &asrServiceManager{
		opts:    opts,
		state:   asrStateStopped,
		message: "本机 ASR 服务未启动",
		log:     newLineRing(asrLogMaxLines),
	}
}

func (m *asrServiceManager) notify() {
	if m.opts.onChange != nil {
		m.opts.onChange()
	}
}

func (m *asrServiceManager) healthBase(port int) string {
	if m.opts.healthBase != nil {
		return m.opts.healthBase()
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

// defaultASRServiceCommand builds the verified uv invocation for asr/:
// `uv run --project <dir> --frozen [--extra gpu] python <dir>/server.py
// --model <model> --host 0.0.0.0 --port 8765`, run with cwd=<dir>.
func defaultASRServiceCommand(dir, model string) (*exec.Cmd, error) {
	uvPath, err := exec.LookPath("uv")
	if err != nil {
		return nil, errors.New("未找到 uv：请先安装 uv 并加入 PATH（https://docs.astral.sh/uv/），再启动本机 ASR 服务")
	}
	cmd := exec.Command(uvPath, buildASRArgs(dir, model, asrServiceHost, asrServicePort)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PYTHONUNBUFFERED=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | syscall.CREATE_NEW_PROCESS_GROUP}
	return cmd, nil
}

// Snapshot returns the current manager state.
func (m *asrServiceManager) Snapshot() ASRServiceState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return ASRServiceState{
		State:   m.state,
		Message: m.message,
		PID:     m.pid,
		LogTail: m.log.Tail(asrLogTailLines),
	}
}

// Start launches the ASR service for dir using the selected Whisper model and
// begins polling /health. It returns once the process has been spawned (state
// "starting"); readiness is reported asynchronously through Snapshot/onChange.
func (m *asrServiceManager) Start(dir, model string, port int) error {
	m.mu.Lock()
	if m.state == asrStateStarting || m.state == asrStateReady {
		m.mu.Unlock()
		return errors.New("本机 ASR 服务已在运行或正在启动")
	}
	if err := validateASRDir(dir); err != nil {
		m.state = asrStateError
		m.message = err.Error()
		m.pid = 0
		m.mu.Unlock()
		m.notify()
		return err
	}
	build := m.opts.buildCmd
	if build == nil {
		build = defaultASRServiceCommand
	}
	cmd, err := build(dir, model)
	if err != nil {
		m.state = asrStateError
		m.message = err.Error()
		m.pid = 0
		m.mu.Unlock()
		m.notify()
		return err
	}
	if cmd.Dir == "" {
		cmd.Dir = dir
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	}
	m.log = newLineRing(asrLogMaxLines)
	cmd.Stdout = m.log
	cmd.Stderr = m.log
	if err := cmd.Start(); err != nil {
		msg := "无法启动本机 ASR 服务：" + err.Error()
		m.state = asrStateError
		m.message = msg
		m.pid = 0
		m.mu.Unlock()
		m.notify()
		return errors.New(msg)
	}
	job, _ := createKillOnCloseJob()
	if job != 0 {
		_ = assignProcessToJob(job, cmd.Process.Pid)
	}
	m.runID++
	runID := m.runID
	done := make(chan struct{})
	m.cmd = cmd
	m.job = job
	m.done = done
	m.pid = cmd.Process.Pid
	m.state = asrStateStarting
	m.message = fmt.Sprintf("正在启动本机 ASR 服务（模型 %s），首次加载模型可能需要 10–20 秒…", model)
	healthBase := m.healthBase(port)
	pollInterval := m.opts.pollInterval
	readyTimeout := m.opts.readyTimeout
	probeTimeout := m.opts.probeTimeout
	m.mu.Unlock()
	m.notify()
	go m.waitProcess(runID, cmd, job, done)
	go m.pollReady(runID, done, healthBase, readyTimeout, pollInterval, probeTimeout)
	return nil
}

// waitProcess reaps the child and flips starting/ready to error when the
// process exits on its own. It is the sole closer of done.
func (m *asrServiceManager) waitProcess(runID int, cmd *exec.Cmd, job syscall.Handle, done chan struct{}) {
	err := cmd.Wait()
	m.mu.Lock()
	changed := false
	if m.runID == runID && (m.state == asrStateStarting || m.state == asrStateReady) {
		reason := "进程已退出"
		if err != nil {
			reason = "进程已退出：" + err.Error()
		}
		m.state = asrStateError
		m.message = "本机 ASR 服务" + reason + "；请查看服务日志"
		m.pid = 0
		changed = true
	}
	if m.job == job && job != 0 {
		syscall.CloseHandle(job)
		m.job = 0
	}
	if m.cmd == cmd {
		m.cmd = nil
	}
	close(done)
	if m.done == done {
		m.done = nil
	}
	m.mu.Unlock()
	if changed {
		m.notify()
	}
}

// pollReady probes GET /health until the service answers ok:true, the
// ready timeout elapses, or the process exits.
func (m *asrServiceManager) pollReady(runID int, done chan struct{}, healthBase string, readyTimeout, pollInterval, probeTimeout time.Duration) {
	deadline := time.Now().Add(readyTimeout)
	for {
		m.mu.Lock()
		current := m.runID == runID && m.state == asrStateStarting
		m.mu.Unlock()
		if !current {
			return
		}
		if h := probeLocalASR(context.Background(), healthBase, probeTimeout); h.OK {
			m.mu.Lock()
			if m.runID == runID && m.state == asrStateStarting {
				m.state = asrStateReady
				m.message = "本机 ASR 服务已就绪"
				m.mu.Unlock()
				m.notify()
				return
			}
			m.mu.Unlock()
			return
		}
		if time.Now().After(deadline) {
			m.mu.Lock()
			if m.runID == runID && m.state == asrStateStarting {
				cmd := m.cmd
				job := m.job
				m.cmd = nil
				m.job = 0
				m.pid = 0
				m.runID++ // invalidate waitProcess state updates for the dying process
				m.state = asrStateError
				m.message = fmt.Sprintf("等待本机 ASR 服务就绪超时（%s），已终止服务进程；请查看服务日志", readyTimeout.Round(time.Second))
				m.mu.Unlock()
				terminateASRProcess(cmd, job, done)
				m.notify()
				return
			}
			m.mu.Unlock()
			return
		}
		select {
		case <-done:
			return
		case <-time.After(pollInterval):
		}
	}
}

// Stop kills the service process tree and waits for it to be reaped.
func (m *asrServiceManager) Stop() error {
	m.mu.Lock()
	cmd := m.cmd
	job := m.job
	done := m.done
	changed := m.state != asrStateStopped || m.pid != 0
	m.runID++
	m.cmd = nil
	m.job = 0
	m.done = nil
	m.pid = 0
	m.state = asrStateStopped
	m.message = "本机 ASR 服务已停止"
	m.mu.Unlock()
	terminateASRProcess(cmd, job, done)
	if changed {
		m.notify()
	}
	return nil
}

// terminateASRProcess kills the process tree (Job Object) plus the direct
// process, waits for the reaper and closes the job handle.
func terminateASRProcess(cmd *exec.Cmd, job syscall.Handle, done chan struct{}) {
	if job != 0 {
		terminateJob(job)
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(asrServiceStopWait):
		}
	}
	if job != 0 {
		syscall.CloseHandle(job)
	}
}

// lineRing collects the last lines of child stdout/stderr.
type lineRing struct {
	mu      sync.Mutex
	max     int
	lines   []string
	partial strings.Builder
}

func newLineRing(max int) *lineRing {
	if max <= 0 {
		max = 40
	}
	return &lineRing{max: max, lines: []string{}}
}

func (r *lineRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range p {
		switch b {
		case '\n':
			r.flushLocked()
		case '\r':
			// ignore CR from Windows line endings
		default:
			if r.partial.Len() < 400 {
				r.partial.WriteByte(b)
			}
		}
	}
	return len(p), nil
}

func (r *lineRing) flushLocked() {
	line := strings.TrimSpace(r.partial.String())
	r.partial.Reset()
	if line == "" {
		return
	}
	r.lines = append(r.lines, line)
	if len(r.lines) > r.max {
		r.lines = append([]string(nil), r.lines[len(r.lines)-r.max:]...)
	}
}

func (r *lineRing) Tail(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n <= 0 || n > len(r.lines) {
		n = len(r.lines)
	}
	out := make([]string, n)
	copy(out, r.lines[len(r.lines)-n:])
	return out
}

// --- Windows Job Object bindings (KILL_ON_JOB_CLOSE) -----------------------

const (
	jobObjectExtendedLimitInformationClass = 9
	jobObjectLimitKillOnJobClose           = 0x00002000
	processTerminateFlag                   = 0x0001
	processSetQuotaFlag                    = 0x0100
)

var (
	kernel32DLL                  = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32DLL.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32DLL.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32DLL.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32DLL.NewProc("TerminateJobObject")
)

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

func createKillOnCloseJob() (syscall.Handle, error) {
	handle, _, callErr := procCreateJobObjectW.Call(0, 0)
	if handle == 0 {
		return 0, callErr
	}
	job := syscall.Handle(handle)
	info := jobObjectExtendedLimitInformation{}
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	ok, _, setErr := procSetInformationJobObject.Call(
		uintptr(job),
		jobObjectExtendedLimitInformationClass,
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if ok == 0 {
		_ = syscall.CloseHandle(job)
		return 0, setErr
	}
	return job, nil
}

func assignProcessToJob(job syscall.Handle, pid int) error {
	proc, err := syscall.OpenProcess(processSetQuotaFlag|processTerminateFlag, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(proc)
	ok, _, callErr := procAssignProcessToJobObject.Call(uintptr(job), uintptr(proc))
	if ok == 0 {
		return callErr
	}
	return nil
}

func terminateJob(job syscall.Handle) {
	if job != 0 {
		_, _, _ = procTerminateJobObject.Call(uintptr(job), 1)
	}
}
