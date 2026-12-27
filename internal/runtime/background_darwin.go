//go:build darwin

package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Compare the packaged and installed service without keeping two executables
// in the desktop heap. Replace the installed file only after a complete copy.
func installService(binary, target string) (bool, error) {
	src, err := os.Open(binary)
	if err != nil {
		return false, err
	}
	defer src.Close()
	if current, err := os.Open(target); err == nil {
		defer current.Close()
		packaged, installed := sha256.New(), sha256.New()
		if _, err := io.Copy(packaged, src); err != nil {
			return false, err
		}
		if _, err := io.Copy(installed, current); err != nil {
			return false, err
		}
		if bytes.Equal(packaged.Sum(nil), installed.Sum(nil)) {
			return false, nil
		}
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return false, err
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".osl-")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if _, err = io.Copy(tmp, src); err == nil {
		err = tmp.Chmod(0700)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	err = os.Rename(tmp.Name(), target)
	return err == nil, err
}

// The native window is a client of a launchd service, not its process owner.
func EnsureBackground(dataDir, archive, binary string) (string, error) {
	target := filepath.Join(dataDir, "bin/open-source-life")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return "", err
	}
	updated, err := installService(binary, target)
	if err != nil {
		return "", err
	}
	home, _ := os.UserHomeDir()
	agentDir := filepath.Join(home, "Library/LaunchAgents")
	if err = os.MkdirAll(agentDir, 0700); err != nil {
		return "", err
	}
	label := "com.open-source-life.service"
	domain := "gui/" + strconv.Itoa(os.Getuid())
	plist := filepath.Join(agentDir, label+".plist")
	escape := func(s string) string { var b bytes.Buffer; xml.EscapeText(&b, []byte(s)); return b.String() }
	listen, err := backgroundListenAddress(dataDir)
	if err != nil {
		return "", err
	}
	args := []string{target, "serve", "--data-dir", dataDir, "--listen", listen, "--workers"}
	if archive != "" {
		args = append(args, "--archive", archive)
	}
	var argv strings.Builder
	for _, arg := range args {
		argv.WriteString("<string>" + escape(arg) + "</string>")
	}
	config := []byte(`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>Label</key><string>` + label + `</string><key>ProgramArguments</key><array>` + argv.String() + `</array><key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>ThrottleInterval</key><integer>10</integer><key>ExitTimeOut</key><integer>30</integer><key>StandardOutPath</key><string>` + escape(filepath.Join(dataDir, "service.log")) + `</string><key>StandardErrorPath</key><string>` + escape(filepath.Join(dataDir, "service-error.log")) + `</string></dict></plist>`)
	old, _ := os.ReadFile(plist)
	if !bytes.Equal(old, config) {
		if err = os.WriteFile(plist, config, 0600); err != nil {
			return "", err
		}
		updated = true
	}
	if updated {
		exec.Command("launchctl", "bootout", domain+"/"+label).Run()
		// launchd can acknowledge bootout before the old registration disappears.
		for i := 0; i < 150; i++ {
			if exec.Command("launchctl", "print", domain+"/"+label).Run() != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	errLogPath := filepath.Join(dataDir, "service-error.log")
	errLogOffset := fileSize(errLogPath)
	serviceTarget := domain + "/" + label
	if err = exec.Command("launchctl", "print", serviceTarget).Run(); err != nil {
		var output []byte
		var startErr error
		for i := 0; i < 50; i++ {
			output, startErr = exec.Command("launchctl", "bootstrap", domain, plist).CombinedOutput()
			if startErr == nil || exec.Command("launchctl", "print", serviceTarget).Run() == nil {
				startErr = nil
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if startErr != nil {
			return "", fmt.Errorf("start background service: %s", strings.TrimSpace(string(output)))
		}
	} else if !updated {
		if out, err := exec.Command("launchctl", "print", serviceTarget).CombinedOutput(); err == nil {
			if _, crashed := parseLaunchctlCrash(string(out)); crashed {
				// Retry once immediately instead of sitting through ThrottleInterval.
				_ = exec.Command("launchctl", "kickstart", serviceTarget).Run()
			}
		}
	}
	// The web view requests bootstrap once. A readiness probe must not wait on
	// the archive or launch a second snapshot while collectors are starting.
	base := "http://" + listen
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	waitStart := time.Now()
	const readyTimeout = 3 * time.Minute
	lastCrashCheck := time.Time{}
	for deadline := waitStart.Add(readyTimeout); time.Now().Before(deadline); {
		raw, e := os.ReadFile(filepath.Join(dataDir, "private", "local-capability"))
		capability := strings.TrimSpace(string(raw))
		if e == nil && capability != "" && desktopReady(client, base, capability) {
			return base + "/auth/local?capability=" + url.QueryEscape(capability), nil
		}
		if time.Since(lastCrashCheck) >= 500*time.Millisecond && (fileSize(errLogPath) > errLogOffset || time.Since(waitStart) >= 2*time.Second) {
			lastCrashCheck = time.Now()
			if out, err := exec.Command("launchctl", "print", serviceTarget).CombinedOutput(); err == nil {
				if code, crashed := parseLaunchctlCrash(string(out)); crashed {
					if detail := lastLogLineAfter(errLogPath, errLogOffset); detail != "" {
						return "", fmt.Errorf("background service failed to start (exit %d): %s\n\nSee %s", code, detail, errLogPath)
					}
					return "", fmt.Errorf("background service failed to start (exit %d); see %s", code, errLogPath)
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if detail := lastLogLineAfter(errLogPath, errLogOffset); detail != "" {
		return "", fmt.Errorf("background service did not become ready: %s\n\nSee %s", detail, errLogPath)
	}
	return "", fmt.Errorf("background service did not become ready at %s within %s; see %s", base, readyTimeout, errLogPath)
}

func fileSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}

func lastLogLine(path string) string {
	return lastLogLineAfter(path, 0)
}

func lastLogLineAfter(path string, offset int64) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if offset > 0 && offset <= int64(len(raw)) {
		raw = raw[offset:]
	}
	lines := strings.Split(string(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// parseLaunchctlCrash detects a launchd agent sitting in spawn-scheduled
// throttle after exiting with a non-zero status code.
func parseLaunchctlCrash(output string) (int, bool) {
	var state string
	var runs int
	var exitCode int
	var hasExit bool
	for _, line := range strings.Split(output, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "state":
			state = v
		case "runs":
			if n, err := strconv.Atoi(v); err == nil {
				runs = n
			}
		case "last exit code":
			if n, err := strconv.Atoi(v); err == nil {
				exitCode = n
				hasExit = true
			}
		}
	}
	if state == "spawn scheduled" && runs > 0 && hasExit && exitCode != 0 {
		return exitCode, true
	}
	return 0, false
}

func desktopReady(client *http.Client, base, capability string) bool {
	res, err := client.Head(base + "/auth/local")
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusNoContent && res.Header.Get("X-OSL-Instance") == fmt.Sprintf("%x", sha256.Sum256([]byte(capability)))
}

// Browser storage belongs to an origin, including its port. Keep the last
// loopback port across upgrades so recording checkpoints remain recoverable.
func backgroundListenAddress(dataDir string) (string, error) {
	if raw, err := os.ReadFile(filepath.Join(dataDir, "service-url")); err == nil {
		u, err := url.Parse(strings.TrimSpace(string(raw)))
		if err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1" {
			if port, err := strconv.Atoi(u.Port()); err == nil && port > 0 && port <= 65535 {
				return net.JoinHostPort("127.0.0.1", u.Port()), nil
			}
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	address := listener.Addr().String()
	return address, listener.Close()
}
