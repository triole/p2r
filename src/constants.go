package main

// Application constants.
const (
	AppName        = "p2r"
	AppDescription = "push or pull remote file systems"
	AppVersion     = "0.1"
	DefaultConfig  = "p2r.yaml"
)

// Action constants.
const (
	ActionPull    = "pull"
	ActionPush    = "push"
	ActionCmd     = "cmd"
	ActionInit    = "init"
	ActionVersion = "version"
)

// Hook run_on constants.
const (
	HookRunOnPush   = "push"
	HookRunOnPull   = "pull"
	HookRunOnAlways = "always"
)

// Log level constants.
const (
	LogLevelTrace = "trace"
	LogLevelDebug = "debug"
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"
	LogLevelFatal = "fatal"
)

// Log level validation message.
const LogLevelEnum = LogLevelTrace + "," + LogLevelDebug + "," + LogLevelInfo + "," + LogLevelWarn + "," + LogLevelError + "," + LogLevelFatal
