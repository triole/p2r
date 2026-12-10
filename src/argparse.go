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
	PrintOnly   bool   `help:"only print commands what would have been executed" short:"p"`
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
	} `cmd:"" help:"init a config template to customise" short:"i"`

	Version struct{} `cmd:"" help:"display version"`
}

var cli cliOptions

func parseArgs(args []string) {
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
	)
	if err != nil {
		// The grammar is static, so a failure here is a programming error.
		panic(err)
	}
	ctx, err := parser.Parse(args)
	parser.FatalIfErrorf(err)
	_ = ctx.Run()
	cli.Action = strings.Split(ctx.Command(), " ")[0]
	if cli.Action == ActionVersion {
		printBuildTags(BUILDTAGS)
		os.Exit(0)
	}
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
