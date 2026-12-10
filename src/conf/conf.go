package conf

import (
	"p2r/src/logger"
)

// Config represents the main configuration wrapper.
type Config struct {
	ConfigFile  string
	Action      string
	SubAction   string
	RsyncDryRun bool
	Lg          *logger.Logger
	Parser      *Parser
	Executor    *Executor
}

// NewConfig creates a new configuration instance. Print-only mode reaches the
// executor directly, so no command can run while previewing.
func NewConfig(
	configFile string,
	action string,
	subAction string,
	printOnly bool,
	rsyncDryRun bool,
	logger *logger.Logger,
) *Config {

	parser := NewParser(configFile, logger)
	executor := NewExecutor(logger, printOnly, action)

	return &Config{
		Parser:      parser,
		Executor:    executor,
		ConfigFile:  configFile,
		Action:      action,
		SubAction:   subAction,
		RsyncDryRun: rsyncDryRun,
		Lg:          logger,
	}
}

// Load reads and parses the configuration file.
func (c *Config) Load() (ConfigContent, error) {
	return c.Parser.Parse()
}
