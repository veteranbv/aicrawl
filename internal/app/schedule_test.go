package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/archive"
)

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	cli := New()
	cli.stdout = &stdout
	err := cli.Run(context.Background(), args)
	return stdout.String(), err
}

func scheduleAgent(t *testing.T, args ...string) launchdResult {
	t.Helper()
	out, err := runCLI(t, append([]string{"schedule", "launchd", "--json"}, args...)...)
	if err != nil {
		t.Fatalf("schedule launchd %v: %v", args, err)
	}
	var result launchdResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	return result
}

// runAgent runs an agent the way launchd does: in the root folder, with the home folder and the
// variables of the plist but nothing else from the shell.
func runAgent(t *testing.T, path string) error {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read agent: %v", err)
	}
	t.Chdir("/")
	for _, name := range []string{configEnv, "AICRAWL_BROWSER", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, "")
	}
	_, environment, _ := strings.Cut(string(data), "<key>EnvironmentVariables</key>")
	environment, _, _ = strings.Cut(environment, "</dict>")
	for _, item := range strings.Split(environment, "<key>")[1:] {
		name, value, _ := strings.Cut(item, "</key>")
		_, value, _ = strings.Cut(value, "<string>")
		value, _, _ = strings.Cut(value, "</string>")
		t.Setenv(name, value)
	}
	_, err = runCLI(t, launchdProgramArguments(data)[1:]...)
	return err
}

func archivedConversations(t *testing.T, args ...string) int {
	t.Helper()
	out, err := runCLI(t, append(args, "conversations", "--json")...)
	if err != nil {
		t.Fatalf("list conversations: %v", err)
	}
	var list []json.RawMessage
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatalf("decode conversations: %v", err)
	}
	return len(list)
}

func TestScheduledImportFillsTheArchiveOfTheShellThatScheduledIt(t *testing.T) {
	for name, tc := range map[string]struct {
		environment map[string]string
		flags       []string
	}{
		"default config":              {},
		"XDG folders":                 {environment: map[string]string{"XDG_CONFIG_HOME": "xdg/config", "XDG_DATA_HOME": "xdg/data", "XDG_CACHE_HOME": "xdg/cache", "XDG_STATE_HOME": "xdg/state"}},
		"config from the environment": {environment: map[string]string{configEnv: "other/config.toml"}},
		"config from a flag":          {flags: []string{"--config", "other/config.toml"}},
	} {
		t.Run(name, func(t *testing.T) {
			useTemporaryHome(t)
			home := os.Getenv("HOME")
			for _, variable := range []string{configEnv, "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
				t.Setenv(variable, "")
			}
			for variable, value := range tc.environment {
				if strings.HasPrefix(variable, "XDG_") {
					value = filepath.Join(home, value)
				}
				t.Setenv(variable, value)
			}
			writeSource(t, filepath.Join(home, "work", "sessions", "one.jsonl"), syntheticSession("one"))
			writeSource(t, filepath.Join(home, "work", "other", "config.toml"), "version = 1\ndb_path = \""+filepath.Join(home, "other", "aicrawl.db")+"\"\n")
			t.Chdir(filepath.Join(home, "work"))
			out, err := runCLI(t, append(tc.flags, "schedule", "launchd", "--provider", "claude-code", "--import-path", "./sessions", "--json")...)
			if err != nil {
				t.Fatalf("schedule: %v", err)
			}
			var result launchdResult
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatalf("decode result: %v", err)
			}
			for _, variable := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
				if want := os.Getenv(variable); result.Environment[variable] != want {
					t.Fatalf("%s = %q in the agent, want %q", variable, result.Environment[variable], want)
				}
			}
			t.Run("run by launchd", func(t *testing.T) {
				if err := runAgent(t, result.Path); err != nil {
					t.Fatalf("scheduled import: %v", err)
				}
			})
			if got := archivedConversations(t, tc.flags...); got != 1 {
				t.Fatalf("this shell sees %d conversations after the scheduled import, want 1", got)
			}
		})
	}
}

func TestScheduledAgentHasNoRelativePaths(t *testing.T) {
	useTemporaryHome(t)
	work := filepath.Join(os.Getenv("HOME"), "work")
	program := filepath.Join(work, "bin", "a-browser")
	writeSource(t, program, "#!/bin/sh\n")
	if err := os.Chmod(program, 0o700); err != nil {
		t.Fatalf("make program: %v", err)
	}
	t.Setenv("PATH", filepath.Dir(program))
	t.Chdir(work)
	work, err := os.Getwd()
	if err != nil {
		t.Fatalf("current folder: %v", err)
	}

	result := scheduleAgent(t, "--provider", "chatgpt", "--profile", "profile", "--browser", "bin/a-browser", "--aicrawl-bin", "./aicrawl", "--chatgpt-app-cache", "../cache", "--out", "agents/chatgpt.plist")
	if result.Path != filepath.Join(work, "agents", "chatgpt.plist") {
		t.Fatalf("path = %q, want a full path", result.Path)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatalf("read agent: %v", err)
	}
	args := launchdProgramArguments(data)
	if args[0] != filepath.Join(work, "aicrawl") {
		t.Fatalf("program = %q, want a full path", args[0])
	}
	for option, want := range map[string]string{"--profile": "profile", "--browser": "bin/a-browser", "--chatgpt-app-cache": "../cache"} {
		if got := argumentValue(args, option); got != filepath.Join(work, want) {
			t.Fatalf("%s = %q, want %q", option, got, filepath.Join(work, want))
		}
	}

	// launchd has a short PATH, so a program name is looked up now.
	result = scheduleAgent(t, "--provider", "chatgpt", "--profile", "profile", "--browser", "a-browser", "--aicrawl-bin", "a-browser", "--out", "agents/chatgpt.plist")
	if result.BrowserPath != program || result.ProgramArguments[0] != program {
		t.Fatalf("result = %+v, want programs from PATH", result)
	}
	t.Setenv("AICRAWL_BROWSER", "a-browser")
	if result = scheduleAgent(t, "--provider", "chatgpt", "--profile", "profile", "--out", "agents/chatgpt.plist"); argumentValue(result.ProgramArguments, "--browser") != program {
		t.Fatalf("arguments = %q, want the browser from the environment", result.ProgramArguments)
	}
	t.Setenv("AICRAWL_BROWSER", "not-installed")
	t.Setenv("XDG_STATE_HOME", "relative")
	if result = scheduleAgent(t, "--provider", "claude", "--cdp-url", "http://127.0.0.1:9222", "--out", "agents/attached.plist"); result.BrowserPath != "" || result.Environment["XDG_STATE_HOME"] != "" {
		t.Fatalf("result = %+v, want no browser for a CDP URL and no relative folder", result)
	}
	t.Setenv("AICRAWL_BROWSER", "")
	if _, err := runCLI(t, "schedule", "launchd", "--provider", "claude", "--cdp-url", "127.0.0.1:9222", "--out", "agents/claude.plist"); ExitCode(err) != 2 {
		t.Fatalf("CDP URL without a scheme: %v, want a usage error", err)
	}
	for _, option := range []string{"--browser", "--aicrawl-bin"} {
		if _, err := runCLI(t, "schedule", "launchd", "--provider", "claude", "--profile", "profile", option, "not-installed", "--out", "agents/claude.plist"); ExitCode(err) != 2 || !strings.Contains(err.Error(), "not-installed") {
			t.Fatalf("%s with an unknown program: %v, want a usage error", option, err)
		}
	}
	if _, err := os.Stat("agents/claude.plist"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("agent after an error: %v, want none", err)
	}
}

func TestScheduleKeepsAnAgentThatReadsAnotherSource(t *testing.T) {
	useTemporaryHome(t)
	home := os.Getenv("HOME")
	one, two := filepath.Join(home, "one"), filepath.Join(home, "two")
	first := scheduleAgent(t, "--provider", "claude-code", "--import-path", one)
	before, err := os.ReadFile(first.Path)
	if err != nil {
		t.Fatalf("read agent: %v", err)
	}
	refused := func(args ...string) {
		t.Helper()
		_, err := runCLI(t, append([]string{"schedule", "launchd"}, args...)...)
		if err == nil || !strings.Contains(err.Error(), "--force") || !strings.Contains(err.Error(), "--label") {
			t.Fatalf("schedule %v: %v, want an error that names --label and --force", args, err)
		}
	}

	refused("--provider", "claude-code", "--import-path", two)
	refused("--provider", "codex", "--import-path", one, "--out", first.Path)
	refused("--provider", "chatgpt", "--profile", one, "--out", first.Path)
	if after, err := os.ReadFile(first.Path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the first agent changed: %v\n%s", err, after)
	}

	// The same source again is an update, whatever else changes.
	writeSource(t, filepath.Join(home, "config.toml"), "version = 1\n")
	if again := scheduleAgent(t, "--config", filepath.Join(home, "config.toml"), "--provider", "claude-code", "--import-path", one, "--interval-minutes", "5"); again.IntervalSeconds != 300 {
		t.Fatalf("update = %+v", again)
	}
	scheduleAgent(t, "--provider", "claude-code", "--import-path", one)

	second := scheduleAgent(t, "--provider", "claude-code", "--import-path", two, "--label", "second")
	if second.Path == first.Path || second.LogPath == first.LogPath {
		t.Fatalf("second agent = %+v, want its own file and log", second)
	}
	if forced := scheduleAgent(t, "--provider", "claude-code", "--import-path", two, "--force"); forced.Path != first.Path || forced.ImportPath != two {
		t.Fatalf("forced = %+v, want the first agent replaced", forced)
	}

	web := scheduleAgent(t, "--provider", "chatgpt", "--profile", one)
	refused("--provider", "chatgpt", "--profile", two)
	refused("--provider", "chatgpt", "--cdp-url", "http://127.0.0.1:9222")
	scheduleAgent(t, "--provider", "chatgpt", "--profile", one, "--max-conversations", "5")
	scheduleAgent(t, "--provider", "chatgpt", "--cdp-url", "http://127.0.0.1:9222", "--force")
	refused("--provider", "chatgpt", "--cdp-url", "http://127.0.0.1:9223")

	for _, other := range []string{"not a plist", strings.ReplaceAll(string(before), "<string>import</string>", "<string>status</string>"), strings.ReplaceAll(string(before), "ProgramArguments", "Other")} {
		writeSource(t, web.Path, other)
		refused("--provider", "chatgpt", "--profile", one)
	}
}

func TestScheduleLocalDefaultsKeepsAnAgentThatReadsAnotherSource(t *testing.T) {
	useTemporaryHome(t)
	home := os.Getenv("HOME")
	for _, root := range []string{filepath.Join(home, ".codex", "sessions"), filepath.Join(home, ".hermes")} {
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatalf("make root: %v", err)
		}
	}
	mine := scheduleAgent(t, "--provider", "codex", "--import-path", filepath.Join(home, "mine"))
	schedule := func(args ...string) launchdBatchResult {
		t.Helper()
		out, err := runCLI(t, append([]string{"schedule", "launchd", "--local-defaults", "--json"}, args...)...)
		if err != nil {
			t.Fatalf("schedule local defaults: %v", err)
		}
		var result launchdBatchResult
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatalf("decode result: %v", err)
		}
		return result
	}
	reason := func(result launchdBatchResult) string {
		for _, skipped := range result.Skipped {
			if skipped.Label == mine.Label {
				return skipped.Reason
			}
		}
		return ""
	}
	if result := schedule(); len(result.Results) != 1 || result.Results[0].Provider != "hermes" || reason(result) != "label_in_use" {
		t.Fatalf("result = %+v, want hermes scheduled and codex kept", result)
	}
	out, err := runCLI(t, "schedule", "launchd", "--local-defaults")
	if err != nil || !strings.Contains(out, mine.Label) || !strings.Contains(out, "--force") {
		t.Fatalf("text output = %q, %v, want the agent that was kept", out, err)
	}
	if result := schedule("--force"); len(result.Results) != 2 || reason(result) != "" {
		t.Fatalf("result = %+v, want both scheduled", result)
	}
}

func TestScheduledAgentHasAPrivateErrorLog(t *testing.T) {
	useTemporaryHome(t)
	root := filepath.Join(os.Getenv("HOME"), "sessions")
	result := scheduleAgent(t, "--provider", "codex", "--import-path", root)
	if want := filepath.Join(os.Getenv("HOME"), ".cache", "aicrawl", "logs", result.Label+".log"); result.LogPath != want {
		t.Fatalf("log path = %q, want %q", result.LogPath, want)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil || !strings.Contains(string(data), "<key>StandardErrorPath</key>\n  <string>"+result.LogPath+"</string>") {
		t.Fatalf("agent has no error log: %v\n%s", err, data)
	}
	if err := os.WriteFile(result.LogPath, []byte("an earlier error\n"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}
	// launchd creates a log file that is missing, and lets everyone read it.
	if err := os.Chmod(result.LogPath, 0o644); err != nil {
		t.Fatalf("open up log: %v", err)
	}
	scheduleAgent(t, "--provider", "codex", "--import-path", root)
	if log, err := os.ReadFile(result.LogPath); err != nil || string(log) != "an earlier error\n" {
		t.Fatalf("log = %q, %v, want it kept", log, err)
	}
	for path, want := range map[string]os.FileMode{result.LogPath: 0o600, filepath.Dir(result.LogPath): 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Fatalf("mode of %s = %v, %v, want %v", path, info.Mode().Perm(), err, want)
		}
	}
}

func TestErrorsOfScheduledCommandsAreSafeToLog(t *testing.T) {
	useTemporaryHome(t)
	folder := t.TempDir()
	writeSource(t, filepath.Join(folder, "private-name.jsonl"), "{\"a\":\"private text")
	writeSource(t, filepath.Join(folder, "unreadable-private-name.jsonl"), syntheticSession("one"))
	makeUnreadable(t, filepath.Join(folder, "unreadable-private-name.jsonl"), 0o600)
	store := filepath.Join(t.TempDir(), "private-name.db")
	writeSource(t, store, "synthetic")
	writeSource(t, store+"-wal", "synthetic")
	makeUnreadable(t, store+"-wal", 0o600)
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	for _, args := range [][]string{
		{"import", filepath.Join(folder, "missing-private-name.json"), "--provider", "chatgpt"},
		{"import", filepath.Join(folder, "private-name.jsonl"), "--provider", "codex"},
		{"import", filepath.Join(folder, "unreadable-private-name.jsonl"), "--provider", "claude-code"},
		{"import", store, "--provider", "hermes"},
		{"import", folder, "--provider", "codex"},
		{"sync", "web", "--provider", "chatgpt", "--cdp-url", "ws://user:private-password@" + host + "/devtools/page/x?token=private-token"},
		{"sync", "web", "--provider", "chatgpt", "--cdp-url", "ws://127.0.0.1:1/devtools/page/x?token=private-token"},
		{"sync", "web", "--provider", "chatgpt", "--cdp-url", "http://user:private-password@127.0.0.1:1/?token=private-token"},
	} {
		_, err := runCLI(t, append(args, "--json")...)
		if err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: error = %v, want one without the private part", args[0], err)
		}
	}
	_, err := runCLI(t, "import", filepath.Join(folder, "missing.json"), "--provider", "chatgpt")
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("missing file: %v, want the reason", err)
	}
	other := &os.PathError{Op: "open", Path: "/archive", Err: os.ErrPermission}
	if err := withoutSourceName(other, "/source"); err.Error() != other.Error() {
		t.Fatalf("error about another file = %q, want %q", err, other)
	}
	if _, err := runCLI(t, "import", store, "--provider", "hermes"); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "source-wal: permission denied") {
		t.Fatalf("unreadable write-ahead log: %v, want the reason", err)
	}
	var sourceErr *archive.SourceError
	if _, err := runCLI(t, "import", filepath.Join(folder, "private-name.jsonl"), "--provider", "codex"); !errors.As(err, &sourceErr) {
		t.Fatalf("broken file: %v, want a source error", err)
	}
}

// When a job ends, launchd kills what is left of its process group, unless the agent says otherwise.
func TestAScheduledProfileSyncKeepsItsBrowserOpen(t *testing.T) {
	useTemporaryHome(t)
	home := os.Getenv("HOME")
	for name, test := range map[string]struct {
		args []string
		want bool
	}{
		"profile":         {[]string{"--provider", "claude", "--profile", filepath.Join(home, "profile")}, true},
		"running browser": {[]string{"--provider", "claude", "--cdp-url", "http://127.0.0.1:9222", "--label", "test.running"}, false},
		"import":          {[]string{"--provider", "codex", "--import-path", home}, false},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(scheduleAgent(t, test.args...).Path)
			if err != nil {
				t.Fatalf("read plist: %v", err)
			}
			if got := strings.Contains(string(data), "  <key>AbandonProcessGroup</key>\n  <true/>\n"); got != test.want {
				t.Fatalf("keeps the processes it started = %v, want %v:\n%s", got, test.want, data)
			}
		})
	}
}
