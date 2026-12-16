# P2R ![build](https://github.com/triole/p2r/actions/workflows/build.yaml/badge.svg) ![test](https://github.com/triole/p2r/actions/workflows/test.yaml/badge.svg)

<!-- toc -->
- [Synopsis](#synopsis)
- [Config example](#config-example)
- [Variables](#variables)
- [Sync step hooks](#sync-step-hooks)
- [Help](#help)
<!-- /toc -->

## Synopsis

A very simple and basic tool helping to synchronise and push files to remote machines utilising command line tools. These commands, the local and the remote target are configured inside a yaml file. If executed p2r looks for a config file in the current directory that should be named `p2r.yaml`. Other config file can be specified using the `-f` flag.

## Config example

```go mdox-exec="tail -n +2 examples/p2r.yaml"
vars:
  # Var names are case-sensitive: HOST and host are different variables.
  HOST: remote_machine
  TIMESTAMP:
    sh: date +%Y-%m-%d
sync_steps:
  - cmd:
      - rsync
      - -av
      - --delete
      - --chown=jim:jim
      - --exclude=/.bash*
      - --exclude=/.docker/
      - --exclude=/vol/
      - --exclude=/conf.toml
    sources:
      - "{{.HOME}}/"
      - "{{.CONFDIR}}/"
    targets:
      - "{{.HOST}}:/etc/target1/"
      - "{{.HOST}}:/etc/target2/"
      - "{{.HOST}}:/etc/target3/"
    precmd:
      run_on: push
      cmds:
        - pre_sync
        - status
    postcmd:
      run_on: always
      cmds:
        - post_sync
  - cmd: ["scp", "-rp"]
    sources:
      - "{{.CONFDIR}}/"
    targets:
      - "{{.HOST}}:/etc/whatever/"

commands:
  pre_sync:
    - ["echo", "starting sync"]
  post_sync:
    - ["echo", "sync finished on {{.TIMESTAMP}}"]
  update:
    - ["scp", "{{.HOME}}/whatever/file", "{{.HOST}}:/etc/whatever/"]
  ls:
    - ["ls", "lah"]
  status:
    - ["ssh", "{{.HOST}}", "df", "-h"]
```

## Variables

Top-level `vars` define values that can be referenced throughout the config
using `{{.NAME}}`:

```yaml
vars:
  HOST: remote_machine
  TIMESTAMP:
    sh: date +%Y-%m-%d
```

Scalar values are used as strings. A map value with `sh` runs the shell command
and uses its trimmed stdout. Variable names are case-sensitive: `HOST` and
`host` are distinct variables.

## Sync step hooks

Each sync step can define `precmd` and `postcmd` hooks. Both are maps with a
`run_on` field and a list of command names in `cmds`:

```yaml
precmd:
  run_on: push
  cmds:
    - pre_sync
postcmd:
  run_on: always
  cmds:
    - post_sync
```

`run_on` accepts `push`, `pull`, or `always`, and is required when `cmds` is
set. Named commands are resolved from the top-level `commands:` section and run
in listed order.

Execution for each step is `precmd` -> sync commands -> `postcmd`. The
`postcmd` hook is finally-like: it runs even when `precmd` or a sync command
fails, but later sync steps are skipped. After `postcmd` finishes, the first
failure is returned. Commands within each phase stop at the first failure.

## Help

```go mdox-exec="sh/display_help.sh"

push or pull remote file systems

Flags:
  -h, --help                      Show context-sensitive help.
  -c, --config="$(pwd)/p2r.yaml"
                                  config file
  -p, --print-only                log commands instead of executing them
  -n, --rsync-dry-run             enable rsync dry runs
      --log-file="/dev/stdout"    log file
      --log-level="info"          log level, can be:
                                  [trace,debug,info,warn,error,fatal]
      --log-no-colors             disable output colours, print plain text

Commands:
  pull       list files matching the criteria
  push       list files matching the criteria
  cmd        run a command defined in the config yaml
  init       init a config template to customise
  version    display version

Run "p2r <command> --help" for more information on a command.
```
