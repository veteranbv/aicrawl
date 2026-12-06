package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsurePrivateDirDoesNotChmodExistingParent(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatalf("chmod parent: %v", err)
	}
	child := filepath.Join(parent, "aicrawl")
	if err := ensurePrivateDir(child); err != nil {
		t.Fatalf("ensurePrivateDir: %v", err)
	}
	parentInfo, err := os.Stat(parent)
	if err != nil {
		t.Fatalf("stat parent: %v", err)
	}
	if got := parentInfo.Mode().Perm(); got != 0o755 {
		t.Fatalf("parent mode = %o, want 0755", got)
	}
	childInfo, err := os.Stat(child)
	if err != nil {
		t.Fatalf("stat child: %v", err)
	}
	if got := childInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("child mode = %o, want 0700", got)
	}
}

func TestEnsurePrivateRuntimeDoesNotChmodExistingConfiguredDir(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatalf("mkdir shared: %v", err)
	}
	if err := os.Chmod(shared, 0o755); err != nil {
		t.Fatalf("chmod shared: %v", err)
	}
	rt := runtime{
		ConfigPath: filepath.Join(shared, "aicrawl.toml"),
		DBPath:     filepath.Join(shared, "aicrawl.db"),
		CacheDir:   filepath.Join(shared, "cache"),
		LogDir:     filepath.Join(shared, "logs"),
		ShareDir:   filepath.Join(shared, "share"),
	}
	if err := ensurePrivateRuntime(rt); err != nil {
		t.Fatalf("ensurePrivateRuntime: %v", err)
	}
	info, err := os.Stat(shared)
	if err != nil {
		t.Fatalf("stat shared: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("shared mode = %o, want 0755", got)
	}
}

func TestDefaultLogDirIgnoresStateHome(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, "cache")
	state := filepath.Join(home, "state")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("XDG_STATE_HOME", state)

	cfg, err := defaultRuntimeConfig(crawlkitApp())
	if err != nil {
		t.Fatalf("defaultRuntimeConfig: %v", err)
	}
	want := filepath.Join(cache, "aicrawl", "logs")
	if cfg.LogDir != want {
		t.Fatalf("log dir = %q, want %q", cfg.LogDir, want)
	}
	if strings.HasPrefix(cfg.LogDir, state) {
		t.Fatalf("log dir %q is inside XDG_STATE_HOME %q", cfg.LogDir, state)
	}
}
