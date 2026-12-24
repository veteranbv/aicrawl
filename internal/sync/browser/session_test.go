package browser

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestBuildSessionPlanReportsLoginRequiredForMissingProfile(t *testing.T) {
	profilePath := filepath.Join(t.TempDir(), "chatgpt-profile")
	plan, err := BuildSessionPlan(SessionOptions{Provider: "chatgpt", ProfilePath: profilePath})
	if err != nil {
		t.Fatalf("BuildSessionPlan: %v", err)
	}
	if plan.SourceKind != "chatgpt_web" {
		t.Fatalf("source kind = %q, want chatgpt_web", plan.SourceKind)
	}
	if plan.AuthState != "login_required" {
		t.Fatalf("auth state = %q, want login_required", plan.AuthState)
	}
	if len(plan.Warnings) == 0 {
		t.Fatalf("warnings are empty, want login guidance")
	}
}

func TestBuildSessionPlanValidatesProviderAndCDPURL(t *testing.T) {
	if _, err := BuildSessionPlan(SessionOptions{Provider: "gemini", ProfilePath: t.TempDir()}); err == nil {
		t.Fatalf("BuildSessionPlan accepted unsupported provider")
	}
	if _, err := BuildSessionPlan(SessionOptions{Provider: "claude", CDPURL: "file:///tmp/browser"}); err == nil {
		t.Fatalf("BuildSessionPlan accepted unsupported CDP URL scheme")
	}
	plan, err := BuildSessionPlan(SessionOptions{Provider: "claude", CDPURL: "http://127.0.0.1:9222"})
	if err != nil {
		t.Fatalf("BuildSessionPlan with CDP URL: %v", err)
	}
	if plan.AuthState != "cdp_attach_configured" {
		t.Fatalf("auth state = %q, want cdp_attach_configured", plan.AuthState)
	}
}

func TestLaunchProfileStartsBrowserWithDedicatedProfile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake browser script uses sh")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"Browser":"fake"}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	_, port, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split server host: %v", err)
	}
	browserPath := filepath.Join(t.TempDir(), "fake-browser")
	script := `#!/bin/sh
profile=""
for arg in "$@"; do
  case "$arg" in
    --user-data-dir=*) profile="${arg#--user-data-dir=}" ;;
  esac
done
mkdir -p "$profile"
printf "%s\n/devtools/browser/fake\n" "$FAKE_CDP_PORT" > "$profile/DevToolsActivePort"
sleep 30
`
	if err := os.WriteFile(browserPath, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake browser: %v", err)
	}
	t.Setenv("FAKE_CDP_PORT", port)
	profilePath := filepath.Join(t.TempDir(), "profile")
	result, err := LaunchProfile(context.Background(), LaunchOptions{
		Provider:    "chatgpt",
		ProfilePath: profilePath,
		BrowserPath: browserPath,
		Wait:        2 * time.Second,
	})
	if err != nil {
		t.Fatalf("LaunchProfile: %v", err)
	}
	defer result.Stop()
	if result.Endpoint != server.URL {
		t.Fatalf("endpoint = %q, want %q", result.Endpoint, server.URL)
	}
	if result.ProfilePath != profilePath {
		t.Fatalf("profile path = %q, want %q", result.ProfilePath, profilePath)
	}
	if result.PID == 0 {
		t.Fatalf("PID is zero")
	}
	if _, err := os.Stat(filepath.Join(profilePath, "DevToolsActivePort")); err != nil {
		t.Fatalf("DevToolsActivePort was not written: %v", err)
	}
}

func TestLaunchProfileReusesExistingProfileEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"Browser":"fake"}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	_, port, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split server host: %v", err)
	}
	profilePath := t.TempDir()
	if err := os.WriteFile(filepath.Join(profilePath, "DevToolsActivePort"), []byte(port+"\n/devtools/browser/existing\n"), 0o600); err != nil {
		t.Fatalf("write DevToolsActivePort: %v", err)
	}
	result, err := LaunchProfile(context.Background(), LaunchOptions{
		Provider:    "chatgpt",
		ProfilePath: profilePath,
		BrowserPath: filepath.Join(t.TempDir(), "missing-browser"),
		Wait:        2 * time.Second,
	})
	if err != nil {
		t.Fatalf("LaunchProfile reuse: %v", err)
	}
	if result.Endpoint != server.URL {
		t.Fatalf("endpoint = %q, want %q", result.Endpoint, server.URL)
	}
	if !result.Reused || result.Launched || result.PID != 0 {
		t.Fatalf("result = %+v, want reused existing endpoint without launch", result)
	}
}

func TestLaunchProfileFailsFastWhenBrowserExitsEarly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake browser script uses sh")
	}
	browserPath := filepath.Join(t.TempDir(), "exiting-browser")
	if err := os.WriteFile(browserPath, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatalf("write exiting browser: %v", err)
	}
	profilePath := filepath.Join(t.TempDir(), "profile")
	started := time.Now()
	_, err := LaunchProfile(context.Background(), LaunchOptions{
		Provider:    "chatgpt",
		ProfilePath: profilePath,
		BrowserPath: browserPath,
		Wait:        5 * time.Second,
	})
	elapsed := time.Since(started)
	if err == nil {
		t.Fatalf("LaunchProfile succeeded for immediately exiting browser")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("LaunchProfile waited %v instead of failing fast when browser exited early", elapsed)
	}
}

func TestLaunchProfileStopsABrowserThatNeverOpensItsPort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake browser script uses sh")
	}
	dir := t.TempDir()
	browserPath, pidPath := filepath.Join(dir, "hanging-browser"), filepath.Join(dir, "pid")
	if err := os.WriteFile(browserPath, []byte("#!/bin/sh\necho $$ > '"+pidPath+"'\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatalf("write hanging browser: %v", err)
	}
	started := time.Now()
	_, err := LaunchProfile(context.Background(), LaunchOptions{
		Provider:    "chatgpt",
		ProfilePath: filepath.Join(dir, "profile"),
		BrowserPath: browserPath,
		Wait:        2 * time.Second,
	})
	elapsed := time.Since(started)
	if err == nil {
		t.Fatalf("LaunchProfile succeeded for a browser that never opened its port")
	}
	data, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatalf("read browser pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("parse browser pid: %v", err)
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatalf("find browser process: %v", err)
	}
	if process.Signal(syscall.Signal(0)) == nil {
		_ = process.Kill()
		t.Fatalf("browser is still running after LaunchProfile gave up")
	}
	// Without the kill, LaunchProfile would return only once the browser exits by itself.
	if elapsed > 15*time.Second {
		t.Fatalf("LaunchProfile returned after %v, want it to stop the browser", elapsed)
	}
}

func TestReadDevToolsPortRejectsOutOfRangePort(t *testing.T) {
	for _, content := range []string{"0\n", "-1\n", "65536\n", "999999\n", "notaport\n", "\n"} {
		path := filepath.Join(t.TempDir(), "DevToolsActivePort")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write port file: %v", err)
		}
		if port, err := readDevToolsPort(path); err == nil {
			t.Fatalf("readDevToolsPort(%q) = %d, want error", content, port)
		}
	}
}
