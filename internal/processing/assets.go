package processing

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed assets
var assets embed.FS

func Extract(directory string) error {
	expected := map[string]bool{}
	err := fs.WalkDir(assets, "assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		raw, err := assets.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(directory, strings.TrimPrefix(path, "assets/"))
		expected[target] = true
		if old, e := os.ReadFile(target); e == nil && bytes.Equal(old, raw) {
			return nil
		}
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(target+".tmp", raw, 0600); err != nil {
			return err
		}
		return os.Rename(target+".tmp", target)
	})
	if err != nil {
		return err
	}
	return filepath.WalkDir(directory, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !expected[path] {
			return os.Remove(path)
		}
		return nil
	})
}

type Process struct{ Directory, DataDir, Archive, Python, Runtimes, CollectorsDir string }

func executable(configured, name string, candidates ...string) string {
	if configured != "" {
		return configured
	}
	for _, path := range candidates {
		if stat, err := os.Stat(path); err == nil && !stat.IsDir() {
			return path
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	return name
}
func NewProcess(dataDir, archive string) (*Process, error) {
	directory := filepath.Join(dataDir, "workers")
	if err := Extract(directory); err != nil {
		return nil, err
	}
	var configured struct{ Python, Runtimes string }
	if raw, e := os.ReadFile(filepath.Join(dataDir, "worker-runtime.json")); e == nil {
		if e = json.Unmarshal(raw, &configured); e != nil {
			return nil, e
		}
	}
	p := &Process{Directory: directory, DataDir: dataDir, Archive: archive, Runtimes: os.Getenv("OSL_RUNTIME_PATH"), CollectorsDir: CollectorDir(dataDir)}
	if p.Runtimes == "" {
		p.Runtimes = configured.Runtimes
		if p.Runtimes == "" {
			p.Runtimes = filepath.Join(dataDir, "runtimes")
		}
	}
	arch := runtime.GOARCH
	if runtime.GOOS == "linux" && arch == "arm64" {
		arch = "aarch64"
	}
	if arch == "amd64" {
		arch = "x86_64"
	}
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	python := os.Getenv("OSL_PYTHON")
	if python == "" {
		python = configured.Python
	}
	p.Python = executable(python, "python3", filepath.Join(p.Runtimes, platform+"-"+arch, "python/bin/python3"))
	return p, nil
}

type boundedOutput struct {
	bytes.Buffer
	Limit int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.Limit {
		return 0, fmt.Errorf("worker output exceeds limit")
	}
	return b.Buffer.Write(p)
}
func (p *Process) Call(ctx context.Context, operation string, checkpoint json.RawMessage, config any) (Result, error) {
	return p.CallWithEnv(ctx, operation, checkpoint, config, nil)
}

func (p *Process) CallWithEnv(ctx context.Context, operation string, checkpoint json.RawMessage, config any, extraEnv map[string]string) (Result, error) {
	input, _ := json.Marshal(map[string]any{"operation": operation, "checkpoint": checkpoint, "config": config})
	raw, err := p.CommandWithEnv(ctx, p.Python, []string{"-B", filepath.Join(p.Directory, "python/runner.py")}, input, extraEnv)
	if err != nil {
		return Result{}, err
	}
	var result Result
	err = json.Unmarshal(raw, &result)
	return result, err
}

func (p *Process) Command(ctx context.Context, executable string, args []string, input []byte) ([]byte, error) {
	return p.CommandWithEnv(ctx, executable, args, input, nil)
}

func (p *Process) CommandWithEnv(ctx context.Context, executable string, args []string, input []byte, extraEnv map[string]string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = p.Directory
	env := append(os.Environ(), "OSL_ARCHIVE_PATH="+p.Archive, "OSL_DATA_DIR="+p.DataDir, "OSL_COLLECTORS_DIR="+p.CollectorsDir, "DATA_ROOT="+filepath.Join(p.Archive, "Data"), "OSL_RUNTIME_PATH="+p.Runtimes, "PYTHONDONTWRITEBYTECODE=1", "PYTHONPATH="+filepath.Join(p.Runtimes, runtimePlatform(), "packages")+string(os.PathListSeparator)+os.Getenv("PYTHONPATH"))
	for k, v := range extraEnv {
		if k != "" && !strings.ContainsAny(k, "=\x00\n\r") {
			env = append(env, k+"="+v)
		}
	}
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(input)
	output := &boundedOutput{Limit: 16 << 20}
	diagnostic := &boundedOutput{Limit: 256 << 10}
	cmd.Stdout = output
	cmd.Stderr = diagnostic
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var processMu sync.Mutex
	active := true
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			pid := cmd.Process.Pid
			time.AfterFunc(10*time.Second, func() {
				processMu.Lock()
				defer processMu.Unlock()
				if active {
					syscall.Kill(-pid, syscall.SIGKILL)
				}
			})
			return syscall.Kill(-pid, syscall.SIGTERM)
		}
		return nil
	}
	cmd.WaitDelay = 15 * time.Second
	err := cmd.Run()
	processMu.Lock()
	active = false
	processMu.Unlock()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s worker unavailable or stopped", filepath.Base(executable))
	}
	return output.Bytes(), nil
}
func runtimePlatform() string {
	platform, arch := runtime.GOOS, runtime.GOARCH
	if platform == "darwin" {
		platform = "macos"
	}
	if arch == "amd64" {
		arch = "x86_64"
	}
	if platform == "linux" && arch == "arm64" {
		arch = "aarch64"
	}
	return platform + "-" + arch
}
