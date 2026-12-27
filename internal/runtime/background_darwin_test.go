//go:build darwin

package runtime

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"github.com/open-source-life/open-source-life/internal/auth"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordingBackupOriginSurvivesServiceUpgrade(t *testing.T) {
	dir := t.TempDir()
	want, err := backgroundListenAddress(dir)
	if err != nil {
		t.Fatal(err)
	}
	// An already-running service must not cause us to switch to another origin.
	listener, err := net.Listen("tcp", want)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err = os.WriteFile(filepath.Join(dir, "service-url"), []byte("http://"+want+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := backgroundListenAddress(dir)
	if err != nil || got != want {
		t.Fatalf("origin changed: got %q, want %q: %v", got, want, err)
	}
}

func TestBackgroundAddressNeverReusesExternalHost(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "service-url"), []byte("http://192.0.2.1:12345"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := backgroundListenAddress(dir)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(got)
	if err != nil || host != "127.0.0.1" || port == "0" {
		t.Fatalf("unsafe listen address: %q: %v", got, err)
	}
}

func TestDesktopReadyIdentifiesCurrentLocalService(t *testing.T) {
	manager, err := auth.New(auth.Config{Mode: "local", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	manager.Register(mux)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.RequestURI() != "/auth/local" {
			t.Errorf("unexpected readiness probe")
		}
		mux.ServeHTTP(w, r)
		if w.Header().Get("Set-Cookie") != "" {
			t.Errorf("readiness created a session")
		}
	}))
	defer s.Close()
	u, err := url.Parse(manager.BootstrapURL(s.URL))
	if err != nil {
		t.Fatal(err)
	}
	if !desktopReady(s.Client(), s.URL, u.Query().Get("capability")) {
		t.Fatal("local service not recognized")
	}
	if desktopReady(s.Client(), s.URL, "stale") {
		t.Fatal("accepted a different local service")
	}
}

func TestServiceInstallOnlyReplacesChangedBuilds(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "bundle"), filepath.Join(dir, "installed")
	for i, version := range []string{"first", "first", "other"} {
		if err := os.WriteFile(src, []byte(version), 0600); err != nil {
			t.Fatal(err)
		}
		before, _ := os.Stat(dst)
		changed, err := installService(src, dst)
		if err != nil || changed != (i != 1) {
			t.Fatalf("install %d: changed=%t err=%v", i, changed, err)
		}
		after, err := os.Stat(dst)
		if err != nil || after.Mode().Perm() != 0700 {
			t.Fatalf("invalid installed permissions: %v %v", after, err)
		}
		if before != nil && os.SameFile(before, after) == changed {
			t.Fatal("unexpected file replacement")
		}
		if raw, err := os.ReadFile(dst); err != nil || string(raw) != version {
			t.Fatalf("bad copy %q %v", raw, err)
		}
	}
	if _, err := installService(filepath.Join(dir, "missing"), dst); err == nil {
		t.Fatal("accepted missing bundle")
	}
	if raw, err := os.ReadFile(dst); err != nil || string(raw) != "other" {
		t.Fatal("lost installed service on failure")
	}
}

func TestParseLaunchctlCrash(t *testing.T) {
	crashedOut := `
gui/501/com.open-source-life.service = {
	active count = 0
	state = spawn scheduled
	runs = 3
	last exit code = 1
}
`
	if code, crashed := parseLaunchctlCrash(crashedOut); !crashed || code != 1 {
		t.Fatalf("expected crash with exit 1, got code=%d crashed=%v", code, crashed)
	}

	runningOut := `
gui/501/com.open-source-life.service = {
	active count = 1
	state = running
	runs = 3
	last exit code = 1
}
`
	if _, crashed := parseLaunchctlCrash(runningOut); crashed {
		t.Fatal("running service must not be treated as crashed")
	}

	cleanExitOut := `
gui/501/com.open-source-life.service = {
	active count = 0
	state = spawn scheduled
	runs = 1
	last exit code = 0
}
`
	if _, crashed := parseLaunchctlCrash(cleanExitOut); crashed {
		t.Fatal("exit code 0 must not be treated as crashed")
	}
}

func TestLastLogLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "service-error.log")
	if got := lastLogLine(p); got != "" {
		t.Fatalf("expected empty for missing file, got %q", got)
	}
	stale := "first line\n2026/12/27 database schema mismatch\n\n"
	if err := os.WriteFile(p, []byte(stale), 0600); err != nil {
		t.Fatal(err)
	}
	if got := lastLogLine(p); got != "2026/12/27 database schema mismatch" {
		t.Fatalf("unexpected last log line: %q", got)
	}
	// When no new bytes were written since offset, stale errors must not be reported.
	offset := int64(len(stale))
	if got := lastLogLineAfter(p, offset); got != "" {
		t.Fatalf("expected empty when no new lines after offset, got %q", got)
	}
	// New lines written after offset must be returned.
	if err := os.WriteFile(p, []byte(stale+"2026/12/27 listen tcp: address already in use\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := lastLogLineAfter(p, offset); got != "2026/12/27 listen tcp: address already in use" {
		t.Fatalf("unexpected new log line after offset: %q", got)
	}
	// If the log was truncated/rotated below offset, read from start.
	if err := os.WriteFile(p, []byte("rotated error\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := lastLogLineAfter(p, offset); got != "rotated error" {
		t.Fatalf("unexpected rotated log line: %q", got)
	}
}
