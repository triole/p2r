package conf

// ConfigContent represents the parsed YAML configuration.
type ConfigContent struct {
	Vars      map[string]interface{} `yaml:"vars"`
	SyncSteps SyncSteps              `yaml:"sync_steps"`
	Commands  map[string][][]string  `yaml:"commands"`
}

// SyncSteps is a list of synchronization steps.
type SyncSteps []SyncStep

// SyncStep defines a single synchronization step.
type SyncStep struct {
	Cmd     []string `yaml:"cmd"`
	Sources []string `yaml:"sources"`
	Targets []string `yaml:"targets"`
	PreCmd  SyncHook `yaml:"precmd"`
	PostCmd SyncHook `yaml:"postcmd"`
}

// SyncHook defines commands run around a sync step and when they apply.
type SyncHook struct {
	Cmds  []string `yaml:"cmds"`
	RunOn string   `yaml:"run_on"`
}

// ExecCommand represents a command to be executed. Kind identifies whether it
// is a sync step, a precmd or a postcmd in log output.
type ExecCommand struct {
	Cmd  []string
	Kind string
}

// ExecStep groups the commands for one sync step. Post commands run even when
// the pre or sync commands fail.
type ExecStep struct {
	Pre  []ExecCommand
	Sync []ExecCommand
	Post []ExecCommand
}
