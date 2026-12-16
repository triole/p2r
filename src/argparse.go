package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/alecthomas/kong"
)

var (
	BUILDTAGS string
)

// cliOptions is the parsed command line. parseArgs zeroes it before every
// parse, so repeated parses do not inherit values from earlier ones.
type cliOptions struct {
	Action      string `kong:"-"`
	Config      string `help:"config file" default:"${configFile}" short:"c"`
	PrintOnly   bool   `help:"log commands instead of executing them" short:"p"`
	RsyncDryRun bool   `help:"enable rsync dry runs" short:"n"`
	LogFile     string `help:"log file" default:"/dev/stdout"`
	LogLevel    string `help:"log level, can be: [${enum}]" default:"info" enum:"trace,debug,info,warn,error,fatal"`
	LogNoColors bool   `help:"disable output colours, print plain text"`

	Pull struct {
	} `cmd:"" help:"list files matching the criteria"`

	Push struct {
	} `cmd:"" help:"list files matching the criteria"`

	Cmd struct {
		Command string `help:"run a command defined in the config yaml" optional:"" arg:""`
		List    bool   `help:"list available commands" short:"l"`
	} `cmd:"" help:"run a command defined in the config yaml"`

	Init struct {
		Print bool `help:"print the config template to stdout instead of writing a file"`
	} `cmd:"" help:"init a config template to customise" short:"i"`

	Version struct{} `cmd:"" help:"display version"`
}

var cli cliOptions

// kongExit carries an exit status from kong through a panic so parseArgs can
// return it instead of terminating the process. It also stops help parsing
// before any command runs.
type kongExit int

// parseArgs parses args into cli. It reports stop=true with an exit status when
// the process should terminate (version, help or a usage error); run returns
// that status instead of exiting.
func parseArgs(args []string) (stop bool, code int) {
	curdir := pwd()
	cli = cliOptions{}
	parser, err := kong.New(&cli,
		kong.Name(AppName),
		kong.Description(AppDescription),
		kong.UsageOnError(),
		kong.ConfigureHelp(kong.HelpOptions{
			Compact:      true,
			Summary:      true,
			NoAppSummary: true,
			FlagsLast:    false,
		}),
		kong.Vars{
			"configFile": filepath.Join(curdir, DefaultConfig),
			"enum":       LogLevelEnum,
		},
		// Kong reports help and usage errors through this callback; panicking
		// unwinds to the deferred recover below so the caller owns the exit.
		kong.Exit(func(c int) { panic(kongExit(c)) }),
	)
	if err != nil {
		// The grammar is static, so a failure here is a programming error.
		panic(err)
	}

	defer func() {
		if r := recover(); r != nil {
			exit, ok := r.(kongExit)
			if !ok {
				panic(r)
			}
			stop, code = true, int(exit)
		}
	}()

	ctx, err := parser.Parse(args)
	if err != nil {
		parser.FatalIfErrorf(err)
		return false, 0
	}
	// Commands have no Run methods; execution is dispatched in run.
	cli.Action = strings.Split(ctx.Command(), " ")[0]
	if cli.Action == ActionVersion {
		printBuildTags(BUILDTAGS)
		return true, 0
	}
	return false, 0
}

func printBuildTags(buildtags string) {
	if strings.TrimSpace(buildtags) == "" {
		// Untagged development builds still report something useful.
		fmt.Printf("%s %s\n", AppName, AppVersion)
		return
	}
	regexp, _ := regexp.Compile(`({|}|,)`)
	s := regexp.ReplaceAllString(buildtags, "\n")
	s = strings.Replace(s, "_subversion: ", "Version: "+AppVersion+".", -1)
	fmt.Printf("%s\n", s)
}

func pwd() string {
	pwd, err := os.Getwd()
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	return pwd
}
