package conf

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"syscall"

	"p2r/src/logger"
)

// Executor handles command execution.
type Executor struct {
	Lg        *logger.Logger
	PrintOnly bool
	Action    string
}

// NewExecutor creates a new Executor instance.
func NewExecutor(lg *logger.Logger, printOnly bool, action string) *Executor {
	return &Executor{
		Lg:        lg,
		PrintOnly: printOnly,
		Action:    action,
	}
}

// CommandError reports a command that failed, carrying the child's exit status
// so the caller can propagate it.
type CommandError struct {
	Index    int
	ExitCode int
	Err      error
}

func (e *CommandError) Error() string {
	return fmt.Sprintf("command %d failed: %v", e.Index, e.Err)
}

func (e *CommandError) Unwrap() error {
	return e.Err
}

// ExecuteCommands runs a list of commands, or previews them in print-only mode.
// Returns immediately on the first command failure to fail fast.
func (e *Executor) ExecuteCommands(commands []ExecCommand, rsyncDryRun bool) error {
	if len(commands) == 0 {
		e.Lg.Error("no commands to execute", nil)
		return fmt.Errorf("no commands provided")
	}

	for i, cmd := range commands {
		if err := e.executeCommand(cmd, i, rsyncDryRun); err != nil {
			return err
		}
	}

	return nil
}

// ExecuteSteps runs each step as pre, sync, post. Post commands run even when
// pre or sync commands fail, then the first failure is returned.
func (e *Executor) ExecuteSteps(steps []ExecStep, rsyncDryRun bool) error {
	total := 0
	for _, step := range steps {
		total += len(step.Pre) + len(step.Sync) + len(step.Post)
	}
	if total == 0 {
		e.Lg.Error("no commands to execute", nil)
		return fmt.Errorf("no commands provided")
	}

	index := 0
	run := func(cmds []ExecCommand) error {
		for _, cmd := range cmds {
			err := e.executeCommand(cmd, index, rsyncDryRun)
			index++
			if err != nil {
				return err
			}
		}
		return nil
	}

	for _, step := range steps {
		var stepErr error
		if err := run(step.Pre); err != nil {
			stepErr = err
		} else if err := run(step.Sync); err != nil {
			stepErr = err
		}
		if err := run(step.Post); err != nil && stepErr == nil {
			stepErr = err
		}
		if stepErr != nil {
			return stepErr
		}
	}

	return nil
}

// executeCommand applies dry-run handling and runs one command, reporting
// failures with its plan index and kind.
func (e *Executor) executeCommand(cmd ExecCommand, index int, rsyncDryRun bool) error {
	// Apply dry-run flag for rsync if enabled. It is inserted behind the
	// binary so the rsync options stay in front of the paths, and this is
	// the only place that adds it.
	cmdCopy := make([]string, len(cmd.Cmd))
	copy(cmdCopy, cmd.Cmd)

	if rsyncDryRun && len(cmdCopy) > 0 && filepath.Base(cmdCopy[0]) == "rsync" {
		cmdCopy = append([]string{cmdCopy[0], "--dry-run"}, cmdCopy[1:]...)
	}

	if exitCode, err := e.runCommand(cmdCopy, cmd.Kind); err != nil {
		fields := map[string]interface{}{
			"index":     index,
			"cmd":       fmt.Sprintf("%+v", cmdCopy),
			"exit_code": exitCode,
			"error":     err,
			"action":    e.Action,
		}
		if cmd.Kind != "" {
			fields["kind"] = cmd.Kind
		}
		e.Lg.Error("command execution failed", fields)
		return &CommandError{Index: index, ExitCode: exitCode, Err: err}
	}
	return nil
}

// runCommand executes a single command. In print-only mode it logs the command
// instead of running it. Output streams directly to stdout; no buffering to
// avoid memory issues with large outputs.
func (e *Executor) runCommand(cmdArr []string, kind string) (int, error) {
	if len(cmdArr) == 0 {
		return 0, fmt.Errorf("empty command array")
	}

	infoFields := map[string]interface{}{
		"action": e.Action,
		"cmd":    fmt.Sprintf("%+v", cmdArr),
	}
	if kind != "" {
		infoFields["kind"] = kind
	}

	if e.PrintOnly {
		e.Lg.Info("would execute command", infoFields)
		return 0, nil
	}

	e.Lg.Info("executing command", infoFields)

	cmd := exec.Command(cmdArr[0], cmdArr[1:]...)
	// ChildOutputs keeps stdout parseable when the logger writes JSON there.
	// With text logging it simply returns the standard streams.
	cmd.Stdout, cmd.Stderr = e.Lg.ChildOutputs()

	err := cmd.Run()
	var exitCode int
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			if status, ok := exitErr.Sys().(syscall.WaitStatus); ok {
				exitCode = status.ExitStatus()
			}
		}
		debugFields := map[string]interface{}{
			"action": e.Action,
			"cmd":    fmt.Sprintf("%+v", cmdArr),
			"error":  err,
			"exit":   exitCode,
		}
		if kind != "" {
			debugFields["kind"] = kind
		}
		e.Lg.Debug("command failed", debugFields)
		return exitCode, err
	}

	debugFields := map[string]interface{}{
		"action": e.Action,
		"cmd":    fmt.Sprintf("%+v", cmdArr),
		"exit":   exitCode,
	}
	if kind != "" {
		debugFields["kind"] = kind
	}
	e.Lg.Debug("command completed successfully", debugFields)

	return exitCode, nil
}

// ListCommands displays all available commands from config.
func (e *Executor) ListCommands(configContent ConfigContent) {
	e.Lg.Info("available commands:", nil)
	for key, commands := range configContent.Commands {
		fmt.Printf("%s:\n", key)
		for _, cmd := range commands {
			fmt.Printf("  %v\n", cmd)
		}
	}
}
