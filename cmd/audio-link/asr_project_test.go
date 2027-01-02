//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// makeASRProjectDir creates a temporary folder shaped like the repo's asr/
// project (pyproject.toml + uv.lock + server.py). Never a machine path.
func makeASRProjectDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "my-asr")
	writeFile(t, filepath.Join(dir, "pyproject.toml"), "[project]\nname = \"audio-asr\"\n")
	writeFile(t, filepath.Join(dir, "uv.lock"), "version = 1\n")
	writeFile(t, filepath.Join(dir, "server.py"), "print('asr')\n")
	return dir
}

func TestValidateASRDir(t *testing.T) {
	valid := makeASRProjectDir(t)
	if err := validateASRDir(valid); err != nil {
		t.Fatalf("valid asr dir rejected: %v", err)
	}
	if err := validateASRDir("  " + valid + "  "); err != nil {
		t.Fatalf("padded valid dir rejected: %v", err)
	}
	if err := validateASRDir(""); err == nil || !strings.Contains(err.Error(), "未配置") {
		t.Fatalf("empty dir err = %v", err)
	}
	if err := validateASRDir(filepath.Join(t.TempDir(), "missing")); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("missing dir err = %v", err)
	}

	for _, missing := range []string{"pyproject.toml", "uv.lock", "server.py"} {
		dir := makeASRProjectDir(t)
		if err := os.Remove(filepath.Join(dir, missing)); err != nil {
			t.Fatalf("remove %s: %v", missing, err)
		}
		err := validateASRDir(dir)
		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Fatalf("missing %s err = %v", missing, err)
		}
	}

	fileNotDir := filepath.Join(t.TempDir(), "asr.txt")
	writeFile(t, fileNotDir, "x")
	if err := validateASRDir(fileNotDir); err == nil {
		t.Fatal("file accepted as ASR folder")
	}
}

func TestProjectHasGpuExtraAndBuildArgs(t *testing.T) {
	withoutGPU := []byte("[project]\nname = \"audio-asr\"\n\n[project.optional-dependencies]\ndev = [\"pytest\"]\n")
	if projectHasGpuExtra(withoutGPU) {
		t.Fatal("gpu extra detected without gpu key")
	}
	withGPU := []byte("[project]\nname = \"x\"\n[project.optional-dependencies]\ngpu = [\"onnxruntime-gpu\"]\n")
	if !projectHasGpuExtra(withGPU) {
		t.Fatal("gpu extra not detected")
	}

	dir := makeASRProjectDir(t)
	args := buildASRArgs(dir, "large-v3", asrServiceHost, asrServicePort)
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "--extra gpu") {
		t.Fatalf("repo-like pyproject has no gpu extra, args = %v", args)
	}
	for _, want := range []string{"run", "--project " + dir, "--frozen", filepath.Join(dir, "server.py"), "--model large-v3", "--host 0.0.0.0", "--port 8765"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %v missing %q", args, want)
		}
	}

	writeFile(t, filepath.Join(dir, "pyproject.toml"), string(withGPU))
	args = buildASRArgs(dir, "large-v3-turbo", asrServiceHost, asrServicePort)
	joined = strings.Join(args, " ")
	if !strings.Contains(joined, "--extra gpu") || !strings.Contains(joined, "--model large-v3-turbo") {
		t.Fatalf("args for gpu extra project = %v, want --extra gpu and --model large-v3-turbo", args)
	}
}

func TestNormalizeASRModel(t *testing.T) {
	if got, err := normalizeASRModel(""); err != nil || got != defaultASRModel {
		t.Fatalf("empty model = %q, %v; want default %q", got, err, defaultASRModel)
	}
	for _, model := range []string{"large-v3", "large-v3-turbo", "medium", "small", "base", "tiny"} {
		if got, err := normalizeASRModel(" " + model + " "); err != nil || got != model {
			t.Fatalf("normalizeASRModel(%q) = %q, %v", model, got, err)
		}
	}
	if _, err := normalizeASRModel("huge-99"); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("invalid model err = %v, want clear rejection", err)
	}
}

func TestSuggestASRDirFrom(t *testing.T) {
	root := t.TempDir()
	projectDir := filepath.Join(root, "repo", "asr")
	writeFile(t, filepath.Join(projectDir, "pyproject.toml"), "[project]\n")
	writeFile(t, filepath.Join(projectDir, "uv.lock"), "version = 1\n")
	writeFile(t, filepath.Join(projectDir, "server.py"), "")

	deepExe := filepath.Join(root, "repo", "cmd", "audio-link", "build", "bin")
	writeFile(t, filepath.Join(deepExe, "dummy.exe"), "")
	got := suggestASRDirFrom([]string{deepExe})
	wantAbs, _ := filepath.Abs(projectDir)
	if got != wantAbs {
		t.Fatalf("suggestASRDirFrom = %q, want %q", got, wantAbs)
	}

	// A directory tree without an asr project yields no suggestion.
	empty := filepath.Join(t.TempDir(), "a", "b")
	writeFile(t, filepath.Join(empty, "dummy"), "")
	if got := suggestASRDirFrom([]string{empty}); got != "" {
		t.Fatalf("suggestASRDirFrom on unrelated tree = %q, want empty", got)
	}
}

func TestLANIPv4NeverUnspecified(t *testing.T) {
	for _, board := range []string{defaultBoardAddress, "127.0.0.1:9100", "bad"} {
		got := lanIPv4(board)
		if got == "" || got == "0.0.0.0" {
			t.Fatalf("lanIPv4(%q) = %q", board, got)
		}
	}
}
