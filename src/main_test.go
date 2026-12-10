package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"p2r/src/conf"
)

func TestFailureCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"generic error", errors.New("boom"), 1},
		{"command exit", &conf.CommandError{ExitCode: 7}, 7},
		{"zero exit", &conf.CommandError{ExitCode: 0}, 1},
		{"signal exit", &conf.CommandError{ExitCode: -1}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := failureCode(tt.err); got != tt.want {
				t.Fatalf("failureCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestPrintBuildTagsFallback(t *testing.T) {
	out := captureStdout(t, func() { printBuildTags("") })
	if out != AppName+" "+AppVersion+"\n" {
		t.Fatalf("output = %q, want %q", out, AppName+" "+AppVersion+"\n")
	}
}

func TestPrintBuildTagsTagged(t *testing.T) {
	out := captureStdout(t, func() {
		printBuildTags("{_subversion: abc, _date: 2026-12-10}")
	})
	if !strings.Contains(out, "Version: "+AppVersion+".abc") {
		t.Fatalf("output %q does not contain the tagged version", out)
	}
}

// TestVersionCommand runs the version command in a child process because
// parseArgs exits after printing the version.
func TestVersionCommand(t *testing.T) {
	if os.Getenv("P2R_TEST_VERSION") == "1" {
		os.Args = []string{"p2r", "version"}
		main()
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestVersionCommand$")
	cmd.Env = append(os.Environ(), "P2R_TEST_VERSION=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("version command failed: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); !strings.Contains(got, AppName+" "+AppVersion) {
		t.Fatalf("version output = %q, want %q", got, AppName+" "+AppVersion)
	}
}

// captureStdout runs fn with os.Stdout redirected and returns what it wrote.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatalf("create pipe: %v", err)
	}
	original := os.Stdout
	os.Stdout = write
	t.Cleanup(func() {
		os.Stdout = original
		_ = read.Close()
		_ = write.Close()
	})

	fn()

	if err := write.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}
	data, err := io.ReadAll(read)
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	return string(data)
}

// runWithArgs invokes run with argv and returns its status plus the log file.
func runWithArgs(t *testing.T, args ...string) (int, string) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "run.log")
	argv := append([]string{}, args...)
	argv = append(argv, "--log-file", logPath, "--log-no-colors")
	code := run(argv)
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	return code, string(data)
}

func TestRunReturnsCommandExitCode(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in PATH")
	}
	configPath := filepath.Join(t.TempDir(), "p2r.yaml")
	config := "commands:\n  fail:\n    - [\"" + shell + "\", \"-c\", \"exit 7\"]\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	code, logText := runWithArgs(t, "cmd", "fail", "-c", configPath)
	if code != 7 {
		t.Fatalf("run() = %d, want 7", code)
	}
	if !strings.Contains(logText, "FATAL") {
		t.Fatalf("log has no fatal record: %q", logText)
	}
}

func TestRunReturnsOneOnInitFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "p2r.yaml")
	if code, _ := runWithArgs(t, "init", "-c", missing); code != 1 {
		t.Fatalf("run() = %d, want 1", code)
	}
}

func TestRunReturnsOneOnListFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	if code, _ := runWithArgs(t, "cmd", "-l", "-c", missing); code != 1 {
		t.Fatalf("run() = %d, want 1", code)
	}
}
