package conf

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"p2r/src/logger"
)

// newTestLogger returns a JSON logger writing into a buffer, plus that buffer.
func newTestLogger(t *testing.T) (*logger.Logger, *bytes.Buffer) {
	t.Helper()
	lg, err := logger.NewLogger("info", "stdout", true, "never")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	var buf bytes.Buffer
	lg.SetOutput(&buf)
	t.Cleanup(func() { _ = lg.Close() })
	return lg, &buf
}

// previewCommands returns the command field of every "would execute command"
// record in the JSON log buffer.
func previewCommands(t *testing.T, buf *bytes.Buffer) []string {
	t.Helper()
	var commands []string
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var record struct {
			Msg string `json:"msg"`
			Cmd string `json:"cmd"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		if record.Msg == "would execute command" {
			commands = append(commands, record.Cmd)
		}
	}
	return commands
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
	defer func() { os.Stdout = original }()

	fn()

	if err := write.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}
	data, err := io.ReadAll(read)
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	if err := read.Close(); err != nil {
		t.Fatalf("close read pipe: %v", err)
	}
	return string(data)
}

func TestExecuteCommandsPrintOnlyDoesNotExecute(t *testing.T) {
	lg, logs := newTestLogger(t)
	e := NewExecutor(lg, true, "push")

	var err error
	out := captureStdout(t, func() {
		// A missing binary would make the command fail if it were executed.
		err = e.ExecuteCommands([]ExecCommand{{Cmd: []string{"p2r-nonexistent-binary"}}}, false)
	})
	if err != nil {
		t.Fatalf("print-only returned error: %v", err)
	}
	if out != "" {
		t.Fatalf("print-only wrote to stdout: %q", out)
	}
	commands := previewCommands(t, logs)
	if len(commands) != 1 || commands[0] != "[p2r-nonexistent-binary]" {
		t.Fatalf("previewed commands = %q, want one [p2r-nonexistent-binary]", commands)
	}
}

func TestExecuteCommandsRsyncDryRunAddedOnce(t *testing.T) {
	lg, logs := newTestLogger(t)
	e := NewExecutor(lg, true, "push")

	err := e.ExecuteCommands([]ExecCommand{{Cmd: []string{"rsync", "-av", "src", "dst"}}}, true)
	if err != nil {
		t.Fatalf("print-only returned error: %v", err)
	}
	commands := previewCommands(t, logs)
	if len(commands) != 1 {
		t.Fatalf("previewed commands = %q, want exactly one", commands)
	}
	want := "[rsync --dry-run -av src dst]"
	if commands[0] != want {
		t.Fatalf("previewed command = %q, want %q", commands[0], want)
	}
	if got := strings.Count(commands[0], "--dry-run"); got != 1 {
		t.Fatalf("expected one --dry-run, got %d in %q", got, commands[0])
	}
}

func TestExecuteCommandsRsyncDryRunMatchesAbsolutePath(t *testing.T) {
	lg, logs := newTestLogger(t)
	e := NewExecutor(lg, true, "push")

	err := e.ExecuteCommands([]ExecCommand{{Cmd: []string{"/usr/bin/rsync", "-av", "src", "dst"}}}, true)
	if err != nil {
		t.Fatalf("print-only returned error: %v", err)
	}
	commands := previewCommands(t, logs)
	if len(commands) != 1 || commands[0] != "[/usr/bin/rsync --dry-run -av src dst]" {
		t.Fatalf("previewed commands = %q, want [/usr/bin/rsync --dry-run -av src dst]", commands)
	}
}

func TestExecuteCommandsRunsCommand(t *testing.T) {
	echo, err := exec.LookPath("echo")
	if err != nil {
		t.Skip("echo not available in PATH")
	}
	lg, _ := newTestLogger(t)
	e := NewExecutor(lg, false, "push")

	var runErr error
	out := captureStdout(t, func() {
		runErr = e.ExecuteCommands([]ExecCommand{{Cmd: []string{echo, "EXECUTED"}}}, false)
	})
	if runErr != nil {
		t.Fatalf("execution returned error: %v", runErr)
	}
	if !strings.Contains(out, "EXECUTED") {
		t.Fatalf("child output %q does not contain EXECUTED", out)
	}
}

func TestExecuteCommandsPropagatesExitCode(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in PATH")
	}
	lg, _ := newTestLogger(t)
	e := NewExecutor(lg, false, "push")

	runErr := e.ExecuteCommands([]ExecCommand{{Cmd: []string{shell, "-c", "exit 7"}}}, false)
	var cmdErr *CommandError
	if !errors.As(runErr, &cmdErr) {
		t.Fatalf("expected *CommandError, got %T: %v", runErr, runErr)
	}
	if cmdErr.ExitCode != 7 {
		t.Fatalf("exit code = %d, want 7", cmdErr.ExitCode)
	}
}

// TestExecuteCommandsChildOutputAvoidsJSONLogStream verifies the executor uses
// ChildOutputs: with JSON on stdout, child output must go to stderr.
func TestExecuteCommandsChildOutputAvoidsJSONLogStream(t *testing.T) {
	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stdout pipe: %v", err)
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stderr pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = stdoutRead.Close()
		_ = stdoutWrite.Close()
		_ = stderrRead.Close()
		_ = stderrWrite.Close()
	})

	originalStdout, originalStderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutWrite, stderrWrite
	defer func() {
		os.Stdout, os.Stderr = originalStdout, originalStderr
	}()

	lg, err := logger.NewLogger("info", "stdout", true, "never")
	if err != nil {
		t.Fatalf("create JSON logger: %v", err)
	}
	defer func() { _ = lg.Close() }()

	e := NewExecutor(lg, false, "push")
	runErr := e.ExecuteCommands([]ExecCommand{{Cmd: []string{"echo", "CHILD_ON_STDERR"}}}, false)

	if err := stdoutWrite.Close(); err != nil {
		t.Fatalf("close stdout pipe: %v", err)
	}
	if err := stderrWrite.Close(); err != nil {
		t.Fatalf("close stderr pipe: %v", err)
	}
	stdoutData, err := io.ReadAll(stdoutRead)
	if err != nil {
		t.Fatalf("read stdout pipe: %v", err)
	}
	stderrData, err := io.ReadAll(stderrRead)
	if err != nil {
		t.Fatalf("read stderr pipe: %v", err)
	}
	_ = stdoutRead.Close()
	_ = stderrRead.Close()

	if runErr != nil {
		t.Fatalf("execution returned error: %v", runErr)
	}
	if !strings.Contains(string(stderrData), "CHILD_ON_STDERR") {
		t.Fatalf("child output missing from stderr: %q", stderrData)
	}
	// Every stdout line must remain valid JSON; raw child output would break it.
	for _, line := range strings.Split(strings.TrimSpace(string(stdoutData)), "\n") {
		if line == "" {
			continue
		}
		var record map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("stdout line is not valid JSON: %q: %v", line, err)
		}
	}
}
