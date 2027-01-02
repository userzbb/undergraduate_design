//go:build windows

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	asrServiceHost = "0.0.0.0"
	asrServicePort = 8765

	asrProjectDirName = "asr"
	asrSearchDepth    = 6

	// defaultASRModel is the Whisper model used when settings.json has no
	// asrModel yet. All supported models are served by faster-whisper.
	defaultASRModel = "large-v3"
)

// asrModelOptions lists the whisper models offered in the UI, best first.
var asrModelOptions = []string{
	"large-v3",
	"large-v3-turbo",
	"medium",
	"small",
	"base",
	"tiny",
}

// normalizeASRModel validates a model selection. An empty value means the
// default; anything not in asrModelOptions is rejected with a clear message.
func normalizeASRModel(model string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return defaultASRModel, nil
	}
	for _, candidate := range asrModelOptions {
		if m == candidate {
			return m, nil
		}
	}
	return "", fmt.Errorf("不支持的 ASR 模型 %q（可选：%s）", model, strings.Join(asrModelOptions, "、"))
}

// asrProjectRequiredFiles are the files that identify the repository's `asr/`
// project folder. The folder is chosen by the user (settings.json asrDir) or
// discovered next to the executable / working directory as a suggestion —
// never hardcoded to an absolute path.
var asrProjectRequiredFiles = []string{"pyproject.toml", "uv.lock", "server.py"}

// validateASRDir checks that dir is a directory shaped like the repository's
// asr/ project (pyproject.toml + uv.lock + server.py).
func validateASRDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("未配置 ASR 项目文件夹：请选择包含 pyproject.toml、uv.lock 与 server.py 的目录（仓库中的 asr/ 目录）")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("ASR 项目文件夹无效：%s（目录不存在或不是文件夹）", dir)
	}
	missing := make([]string, 0, len(asrProjectRequiredFiles))
	for _, name := range asrProjectRequiredFiles {
		fi, statErr := os.Stat(filepath.Join(dir, name))
		if statErr != nil || fi.IsDir() {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("ASR 项目文件夹缺少 %s：%s（应指向仓库中的 asr/ 目录）", strings.Join(missing, "、"), dir)
	}
	return nil
}

// suggestASRDir looks for an `asr/` project folder at or above the executable
// directory and the current working directory. The result is only a
// suggestion for the UI; startup never applies it automatically.
func suggestASRDir() string {
	starts := make([]string, 0, 2)
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil {
		starts = append(starts, cwd)
	}
	return suggestASRDirFrom(starts)
}

func suggestASRDirFrom(starts []string) string {
	seen := make(map[string]bool)
	for _, start := range starts {
		dir := start
		for range asrSearchDepth {
			if dir == "" {
				break
			}
			cand := filepath.Join(dir, asrProjectDirName)
			if !seen[cand] {
				seen[cand] = true
				if validateASRDir(cand) == nil {
					if abs, err := filepath.Abs(cand); err == nil {
						return abs
					}
					return cand
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

// projectHasGpuExtra reports whether pyproject.toml declares a "gpu" extra
// under [project.optional-dependencies]. Only then is `--extra gpu` passed to
// uv; projects without that extra (like this repository's asr/) run without it.
func projectHasGpuExtra(pyproject []byte) bool {
	inExtraSection := false
	for _, raw := range strings.Split(string(pyproject), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") {
			section := strings.TrimSpace(strings.Trim(line, "[]"))
			inExtraSection = section == "project.optional-dependencies"
			continue
		}
		if !inExtraSection || line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key := line
		if i := strings.IndexAny(key, "= \t"); i >= 0 {
			key = key[:i]
		}
		key = strings.Trim(key, `"'`)
		if key == "gpu" {
			return true
		}
	}
	return false
}

// buildASRArgs builds the uv invocation used to run the ASR service from dir:
//
//	uv run --project <dir> --frozen [--extra gpu] python <dir>/server.py
//	    --model <model> --host 0.0.0.0 --port 8765
//
// `--model` selects the Whisper model at service startup; server.py accepts it
// (CLI flag overrides ASR_MODEL).
func buildASRArgs(dir, model, host string, port int) []string {
	args := []string{"run", "--project", dir, "--frozen"}
	if data, err := os.ReadFile(filepath.Join(dir, "pyproject.toml")); err == nil && projectHasGpuExtra(data) {
		args = append(args, "--extra", "gpu")
	}
	args = append(args,
		"python", filepath.Join(dir, "server.py"),
		"--model", model,
		"--host", host,
		"--port", strconv.Itoa(port),
	)
	return args
}

// lanIPv4 returns the PC's LAN IPv4 address on the route towards board (or
// the first non-loopback IPv4 interface). Used to show the board-mode ASR
// endpoint http://<PC LAN IP>:8765 and never 0.0.0.0.
func lanIPv4(board string) string {
	if host, _, err := net.SplitHostPort(board); err == nil && host != "" {
		if conn, dialErr := net.DialTimeout("udp4", net.JoinHostPort(host, "9"), 200*time.Millisecond); dialErr == nil {
			addr := conn.LocalAddr()
			_ = conn.Close()
			if ua, ok := addr.(*net.UDPAddr); ok && ua.IP != nil && !ua.IP.IsUnspecified() && !ua.IP.IsLoopback() {
				return ua.IP.String()
			}
		}
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if ok && ipn.IP.To4() != nil && !ipn.IP.IsLoopback() && !ipn.IP.IsUnspecified() {
				return ipn.IP.String()
			}
		}
	}
	return "127.0.0.1"
}
