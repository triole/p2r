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

// TestVersionCommand exercises the version path in process. The expected text
// comes from printBuildTags, so tagged test builds compare correctly.
func TestVersionCommand(t *testing.T) {
	var code int
	out := captureStdout(t, func() {
		code = run([]string{"version"})
	})
	if code != 0 {
		t.Fatalf("run(version) = %d, want 0", code)
	}
	want := captureStdout(t, func() { printBuildTags(BUILDTAGS) })
	if out != want {
		t.Fatalf("version output = %q, want %q", out, want)
	}
}

func TestRunUsageErrorReturnsExitCode(t *testing.T) {
	var code int
	captureStdout(t, func() {
		captureStderr(t, func() {
			code = run([]string{"not-a-command"})
		})
	})
	if code != 80 {
		t.Fatalf("run(not-a-command) = %d, want 80", code)
	}
}

func TestHelpDoesNotExecuteCommand(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "p2r.yaml")
	var code int
	captureStdout(t, func() {
		captureStderr(t, func() {
			code = run([]string{"init", "-c", configPath, "--help"})
		})
	})
	if code != 0 {
		t.Fatalf("run(init --help) = %d, want 0", code)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("init created config during --help: %v", err)
	}
}

// captureStream runs fn with a standard stream redirected and returns what it
// wrote.
func captureStream(t *testing.T, stream **os.File, fn func()) string {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatalf("create pipe: %v", err)
	}
	original := *stream
	*stream = write
	t.Cleanup(func() {
		*stream = original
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

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	return captureStream(t, &os.Stdout, fn)
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	return captureStream(t, &os.Stderr, fn)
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

func TestInitPrintDoesNotWriteFile(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "p2r.yaml")
	var code int
	out := captureStdout(t, func() {
		captureStderr(t, func() {
			code = run([]string{"init", "--print", "-c", configPath})
		})
	})
	if code != 0 {
		t.Fatalf("run(init --print) = %d, want 0", code)
	}
	if out == "" || !strings.Contains(out, "sync_steps:") {
		t.Fatalf("init --print output missing config: %q", out)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("init --print created config: %v", err)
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

func TestBuildSyncCommandsPreAndPostOrder(t *testing.T) {
	content := conf.ConfigContent{
		SyncSteps: conf.SyncSteps{
			{
				Cmd:     []string{"rsync", "-av"},
				Sources: []string{"src"},
				Targets: []string{"dst"},
				PreCmd: conf.SyncHook{
					Cmds:  []string{"pre", "pre3"},
					RunOn: HookRunOnPush,
				},
				PostCmd: conf.SyncHook{
					Cmds:  []string{"post"},
					RunOn: HookRunOnAlways,
				},
			},
		},
		Commands: map[string][][]string{
			"pre":  {{"echo", "pre1"}, {"echo", "pre2"}},
			"pre3": {{"echo", "pre3"}},
			"post": {{"echo", "post"}},
		},
	}

	commands, err := buildSyncCommands(content, ActionPush)
	if err != nil {
		t.Fatalf("buildSyncCommands() error: %v", err)
	}
	want := [][]string{
		{"echo", "pre1"},
		{"echo", "pre2"},
		{"echo", "pre3"},
		{"rsync", "-av", "src", "dst"},
		{"echo", "post"},
	}
	if len(commands) != len(want) {
		t.Fatalf("commands = %+v, want %+v", commands, want)
	}
	for i := range want {
		if strings.Join(commands[i].Cmd, " ") != strings.Join(want[i], " ") {
			t.Fatalf("command %d = %v, want %v", i, commands[i].Cmd, want[i])
		}
	}
}

func TestBuildSyncCommandsUnknownReferencedCommand(t *testing.T) {
	for _, field := range []string{"precmd", "postcmd"} {
		step := conf.SyncStep{
			Cmd:     []string{"rsync"},
			Sources: []string{"src"},
			Targets: []string{"dst"},
		}
		if field == "precmd" {
			step.PreCmd = conf.SyncHook{Cmds: []string{"missing"}, RunOn: HookRunOnAlways}
		} else {
			step.PostCmd = conf.SyncHook{Cmds: []string{"missing"}, RunOn: HookRunOnAlways}
		}
		content := conf.ConfigContent{SyncSteps: conf.SyncSteps{step}}
		if _, err := buildSyncCommands(content, ActionPush); err == nil {
			t.Fatalf("buildSyncCommands() with missing %s succeeded", field)
		}
	}
}

func TestRunPushExecutesPreAndPostCommands(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in PATH")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "p2r.yaml")
	orderPath := filepath.Join(dir, "order.txt")
	config := "sync_steps:\n" +
		"  - cmd: [\"" + shell + "\", \"-c\", \"echo sync >> " + orderPath + "\"]\n" +
		"    sources: [src]\n" +
		"    targets: [dst]\n" +
		"    precmd:\n" +
		"      run_on: always\n" +
		"      cmds: [before]\n" +
		"    postcmd:\n" +
		"      run_on: always\n" +
		"      cmds: [after]\n" +
		"commands:\n" +
		"  before:\n" +
		"    - [\"" + shell + "\", \"-c\", \"echo pre >> " + orderPath + "\"]\n" +
		"  after:\n" +
		"    - [\"" + shell + "\", \"-c\", \"echo post >> " + orderPath + "\"]\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	code, logText := runWithArgs(t, "push", "-c", configPath)
	if code != 0 {
		t.Fatalf("run(push) = %d: %s", code, logText)
	}
	for _, kind := range []string{"kind=precmd", "kind=sync", "kind=postcmd"} {
		if !strings.Contains(logText, kind) {
			t.Fatalf("log does not contain %q: %q", kind, logText)
		}
	}
	data, err := os.ReadFile(orderPath)
	if err != nil {
		t.Fatalf("read order file: %v", err)
	}
	if got := strings.Fields(string(data)); strings.Join(got, ",") != "pre,sync,post" {
		t.Fatalf("execution order = %v, want [pre sync post]", got)
	}
}

func TestBuildSyncCommandsHookRunOnFiltering(t *testing.T) {
	content := conf.ConfigContent{
		SyncSteps: conf.SyncSteps{
			{
				Cmd:     []string{"rsync"},
				Sources: []string{"src"},
				Targets: []string{"dst"},
				PreCmd: conf.SyncHook{
					Cmds:  []string{"pre"},
					RunOn: HookRunOnPush,
				},
				PostCmd: conf.SyncHook{
					Cmds:  []string{"post"},
					RunOn: HookRunOnPull,
				},
			},
		},
		Commands: map[string][][]string{
			"pre":  {{"echo", "pre"}},
			"post": {{"echo", "post"}},
		},
	}

	push, err := buildSyncCommands(content, ActionPush)
	if err != nil {
		t.Fatalf("buildSyncCommands(push) error: %v", err)
	}
	if len(push) != 2 || strings.Join(push[0].Cmd, " ") != "echo pre" || strings.Join(push[1].Cmd, " ") != "rsync src dst" {
		t.Fatalf("push commands = %+v, want [pre, sync]", push)
	}

	pull, err := buildSyncCommands(content, ActionPull)
	if err != nil {
		t.Fatalf("buildSyncCommands(pull) error: %v", err)
	}
	if len(pull) != 2 || strings.Join(pull[0].Cmd, " ") != "rsync dst src" || strings.Join(pull[1].Cmd, " ") != "echo post" {
		t.Fatalf("pull commands = %+v, want [sync, post]", pull)
	}
}

func TestBuildSyncCommandsInvalidHookRunOn(t *testing.T) {
	content := conf.ConfigContent{
		SyncSteps: conf.SyncSteps{
			{
				Cmd:     []string{"rsync"},
				Sources: []string{"src"},
				Targets: []string{"dst"},
				PreCmd: conf.SyncHook{
					Cmds:  []string{"pre"},
					RunOn: "sometimes",
				},
			},
		},
		Commands: map[string][][]string{
			"pre": {{"echo", "pre"}},
		},
	}
	if _, err := buildSyncCommands(content, ActionPush); err == nil {
		t.Fatal("buildSyncCommands() with invalid run_on succeeded")
	}
}

func TestBuildSyncCommandsMissingHookRunOn(t *testing.T) {
	tests := []struct {
		name string
		step conf.SyncStep
	}{
		{
			name: "precmd",
			step: conf.SyncStep{
				Cmd:     []string{"rsync"},
				Sources: []string{"src"},
				Targets: []string{"dst"},
				PreCmd:  conf.SyncHook{Cmds: []string{"pre"}},
			},
		},
		{
			name: "postcmd",
			step: conf.SyncStep{
				Cmd:     []string{"rsync"},
				Sources: []string{"src"},
				Targets: []string{"dst"},
				PostCmd: conf.SyncHook{Cmds: []string{"post"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := conf.ConfigContent{
				SyncSteps: conf.SyncSteps{tt.step},
				Commands: map[string][][]string{
					"pre":  {{"echo", "pre"}},
					"post": {{"echo", "post"}},
				},
			}
			_, err := buildSyncCommands(content, ActionPush)
			if err == nil {
				t.Fatal("buildSyncCommands() with missing run_on succeeded")
			}
			if !strings.Contains(err.Error(), "run_on is required") {
				t.Fatalf("error = %q, want missing run_on message", err)
			}
		})
	}
}

func TestRunPushRunsPostCmdAfterSyncFailure(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in PATH")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "p2r.yaml")
	orderPath := filepath.Join(dir, "order.txt")
	config := "sync_steps:\n" +
		"  - cmd: [\"" + shell + "\", \"-c\", \"echo sync >> " + orderPath + "; exit 7\"]\n" +
		"    sources: [src]\n" +
		"    targets: [dst]\n" +
		"    postcmd:\n" +
		"      run_on: always\n" +
		"      cmds: [cleanup]\n" +
		"  - cmd: [\"" + shell + "\", \"-c\", \"echo later >> " + orderPath + "\"]\n" +
		"    sources: [src]\n" +
		"    targets: [dst]\n" +
		"commands:\n" +
		"  cleanup:\n" +
		"    - [\"" + shell + "\", \"-c\", \"echo post >> " + orderPath + "\"]\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	code, logText := runWithArgs(t, "push", "-c", configPath)
	if code != 7 {
		t.Fatalf("run(push) = %d, want 7: %s", code, logText)
	}
	data, err := os.ReadFile(orderPath)
	if err != nil {
		t.Fatalf("read order file: %v", err)
	}
	if got := strings.Fields(string(data)); strings.Join(got, ",") != "sync,post" {
		t.Fatalf("execution order = %v, want [sync post] with later step skipped", got)
	}
}

func TestRunPushRunsPostCmdAfterPreCmdFailure(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in PATH")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "p2r.yaml")
	orderPath := filepath.Join(dir, "order.txt")
	config := "sync_steps:\n" +
		"  - cmd: [\"" + shell + "\", \"-c\", \"echo sync >> " + orderPath + "\"]\n" +
		"    sources: [src]\n" +
		"    targets: [dst]\n" +
		"    precmd:\n" +
		"      run_on: always\n" +
		"      cmds: [failpre]\n" +
		"    postcmd:\n" +
		"      run_on: always\n" +
		"      cmds: [cleanup]\n" +
		"commands:\n" +
		"  failpre:\n" +
		"    - [\"" + shell + "\", \"-c\", \"echo pre >> " + orderPath + "; exit 7\"]\n" +
		"  cleanup:\n" +
		"    - [\"" + shell + "\", \"-c\", \"echo post >> " + orderPath + "\"]\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	code, logText := runWithArgs(t, "push", "-c", configPath)
	if code != 7 {
		t.Fatalf("run(push) = %d, want 7: %s", code, logText)
	}
	data, err := os.ReadFile(orderPath)
	if err != nil {
		t.Fatalf("read order file: %v", err)
	}
	if got := strings.Fields(string(data)); strings.Join(got, ",") != "pre,post" {
		t.Fatalf("execution order = %v, want [pre post] with sync skipped", got)
	}
}
