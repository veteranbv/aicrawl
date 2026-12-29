//go:build unix

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSignalDuringLaunch(t *testing.T) {
	if dir := os.Getenv("AICRAWL_TEST_PENDING_LAUNCH"); dir != "" {
		os.Args = []string{"aicrawl", "sync", "web", "--provider", "chatgpt", "--profile", filepath.Join(dir, "profile"), "--browser", filepath.Join(dir, "browser"), "--remote-debugging-port", "0"}
		main()
		return
	}
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "browser"), []byte("#!/bin/sh\necho $$ > \"$HOME/pid\"\nexec sleep 30\n"), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSignalDuringLaunch$")
			cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_DATA_HOME="+dir, "XDG_CACHE_HOME="+dir, "AICRAWL_TEST_PENDING_LAUNCH="+dir)
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					_ = cmd.Wait()
				}
			}()
			var pid int
			for pid == 0 {
				if ctx.Err() != nil {
					t.Fatal("browser did not start")
				}
				time.Sleep(10 * time.Millisecond)
				data, _ := os.ReadFile(filepath.Join(dir, "pid"))
				pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			err := cmd.Wait()
			if syscall.Kill(pid, 0) != syscall.ESRCH {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Error("pending browser survived CLI")
			}
			if ctx.Err() != nil || err == nil || cmd.ProcessState.ExitCode() < 1 {
				t.Fatalf("expected handled cancellation, got %v", err)
			}
		})
	}
}
