package main

import (
	"errors"
	"fmt"
	"os"

	"p2r/src/conf"
	"p2r/src/logger"
)

var (
	lg *logger.Logger
)

func main() {
	os.Exit(run(os.Args[1:]))
}

// run executes the CLI and returns the process exit status. Fatal failures are
// logged without exiting, so the status can be tested in process; main owns the
// actual exit.
func run(args []string) int {
	if stop, code := parseArgs(args); stop {
		return code
	}

	if cli.Action == ActionInit && cli.Init.Print {
		conf.PrintExample()
		return 0
	}

	// Initialize logger with zero dependencies. Colours follow the terminal
	// (honouring NO_COLOR) unless disabled on the command line.
	colorMode := "auto"
	if cli.LogNoColors {
		colorMode = "never"
	}
	var err error
	lg, err = logger.NewLogger(cli.LogLevel, cli.LogFile, false, colorMode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "can't initialize logger: %v\n", err)
		return 1
	}
	defer lg.Close() // Ensure file handle is closed on exit

	// Build configuration
	cfg := conf.NewConfig(
		cli.Config,
		cli.Action,
		cli.Cmd.Command,
		cli.PrintOnly,
		cli.RsyncDryRun,
		lg,
	)

	// Log startup information
	lg.Info("starting "+AppName, map[string]interface{}{
		"config":     cfg.ConfigFile,
		"action":     cfg.Action,
		"print-only": cli.PrintOnly,
		"log-level":  cli.LogLevel,
	})

	// Handle different command modes
	if cli.Cmd.List {
		if err := cfg.ListAvailableCommands(); err != nil {
			cfg.Lg.FatalRecord("listing commands failed", map[string]interface{}{"error": err})
			return 1
		}
		return 0
	}

	switch cfg.Action {
	case ActionInit:
		if err := conf.InitExample(cli.Config, lg); err != nil {
			cfg.Lg.FatalRecord("init failed", map[string]interface{}{"error": err})
			return 1
		}
		return 0

	default:
		// Execute the action
		if err := executeAction(cfg); err != nil {
			// A failed command keeps its exit status; everything else exits 1.
			code := failureCode(err)
			cfg.Lg.FatalRecord("execution failed", map[string]interface{}{"error": err})
			return code
		}
	}
	return 0
}

// failureCode maps an execution error to the process exit status.
func failureCode(err error) int {
	var cmdErr *conf.CommandError
	if errors.As(err, &cmdErr) && cmdErr.ExitCode > 0 {
		return cmdErr.ExitCode
	}
	return 1
}

// executeAction handles the main execution flow for push/pull/cmd actions.
func executeAction(cfg *conf.Config) error {
	// Load configuration
	configContent, err := cfg.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	cfg.Lg.Debug("config loaded", map[string]interface{}{"config": fmt.Sprintf("%+v", configContent)})

	switch cfg.Action {
	case ActionPull, ActionPush:
		steps, err := buildSyncSteps(configContent, cfg.Action)
		if err != nil {
			return err
		}
		return cfg.Executor.ExecuteSteps(steps, cfg.RsyncDryRun)

	case ActionCmd:
		if cfg.SubAction == "" {
			return fmt.Errorf("no sub-action specified for cmd")
		}
		var commands []conf.ExecCommand
		if cmdList, ok := configContent.Commands[cfg.SubAction]; ok {
			for _, cmd := range cmdList {
				commands = append(commands, conf.ExecCommand{Cmd: cmd, Kind: "cmd"})
			}
		} else {
			return fmt.Errorf("command '%s' not found in config", cfg.SubAction)
		}
		return cfg.Executor.ExecuteCommands(commands, cfg.RsyncDryRun)

	default:
		return fmt.Errorf("unknown action: %s", cfg.Action)
	}
}

// buildSyncSteps builds per-step command plans for pull/push actions. A step's
// precmd runs before its sync commands and its postcmd after them, even when a
// pre or sync command fails.
func buildSyncSteps(configContent conf.ConfigContent, action string) ([]conf.ExecStep, error) {
	var steps []conf.ExecStep

	for i, step := range configContent.SyncSteps {
		pre, err := hookCommands(configContent, step.PreCmd, action, "precmd")
		if err != nil {
			return nil, fmt.Errorf("sync step %d: %w", i, err)
		}

		sources := step.Sources
		targets := step.Targets

		// Swap sources/targets for pull action
		if action == ActionPull {
			sources, targets = targets, sources
		}

		// Build command base
		cmdBase := make([]string, len(step.Cmd))
		copy(cmdBase, step.Cmd)

		var syncCommands []conf.ExecCommand
		// Create cross-product of sources × targets
		for _, source := range sources {
			for _, target := range targets {
				cmd := conf.ExecCommand{
					Cmd:  append(append([]string{}, cmdBase...), source, target),
					Kind: "sync",
				}
				syncCommands = append(syncCommands, cmd)
			}
		}

		post, err := hookCommands(configContent, step.PostCmd, action, "postcmd")
		if err != nil {
			return nil, fmt.Errorf("sync step %d: %w", i, err)
		}

		steps = append(steps, conf.ExecStep{
			Pre:  pre,
			Sync: syncCommands,
			Post: post,
		})
	}

	return steps, nil
}

// buildSyncCommands flattens sync steps into a single command list.
func buildSyncCommands(configContent conf.ConfigContent, action string) ([]conf.ExecCommand, error) {
	steps, err := buildSyncSteps(configContent, action)
	if err != nil {
		return nil, err
	}
	var commands []conf.ExecCommand
	for _, step := range steps {
		commands = append(commands, step.Pre...)
		commands = append(commands, step.Sync...)
		commands = append(commands, step.Post...)
	}
	return commands, nil
}

// hookCommands resolves a precmd/postcmd hook when its run_on applies to the
// current action. A hook with cmds must declare run_on; otherwise it is not run.
func hookCommands(configContent conf.ConfigContent, hook conf.SyncHook, action, field string) ([]conf.ExecCommand, error) {
	if len(hook.Cmds) == 0 && hook.RunOn == "" {
		return nil, nil
	}
	if hook.RunOn == "" {
		return nil, fmt.Errorf("%s run_on is required when cmds are set", field)
	}
	runOn := hook.RunOn
	switch runOn {
	case HookRunOnPush, HookRunOnPull, HookRunOnAlways:
	default:
		return nil, fmt.Errorf("%s run_on %q is invalid, want push, pull or always", field, runOn)
	}
	if runOn != HookRunOnAlways && runOn != action {
		return nil, nil
	}
	var commands []conf.ExecCommand
	for _, name := range hook.Cmds {
		cmd, err := referencedCommands(configContent, name)
		if err != nil {
			return nil, fmt.Errorf("%s %q: %w", field, name, err)
		}
		for i := range cmd {
			cmd[i].Kind = field
		}
		commands = append(commands, cmd...)
	}
	return commands, nil
}

// referencedCommands resolves a named command entry from the config's commands
// section into executable commands.
func referencedCommands(configContent conf.ConfigContent, name string) ([]conf.ExecCommand, error) {
	cmdList, ok := configContent.Commands[name]
	if !ok {
		return nil, fmt.Errorf("command %q not found in config", name)
	}
	commands := make([]conf.ExecCommand, 0, len(cmdList))
	for _, cmd := range cmdList {
		commands = append(commands, conf.ExecCommand{Cmd: cmd})
	}
	return commands, nil
}
