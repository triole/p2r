package conf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parseConfigText(t *testing.T, content string) (ConfigContent, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "p2r.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	lg, _ := newTestLogger(t)
	return NewParser(path, lg).Parse()
}

func TestParseVarsStringAndShell(t *testing.T) {
	config, err := parseConfigText(t, `
vars:
  BASE: /tmp/base
  NAME:
    sh: echo "{{.BASE}}/child"
  LABEL: "pre-{{.NAME}}-post"
sync_steps:
  - cmd: ["echo", {{.LABEL}}]
    sources: ["{{.BASE}}"]
    targets: ["dst"]
commands:
  show:
    - ["echo", "{{.NAME}}", "{{.LABEL}}"]
`)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if got := config.Commands["show"][0]; got[1] != "/tmp/base/child" || got[2] != "pre-/tmp/base/child-post" {
		t.Fatalf("vb var expansion = %v", got)
	}
	step := config.SyncSteps[0]
	if step.Cmd[1] != "pre-/tmp/base/child-post" {
		t.Fatalf("sync step var expansion = %v", step.Cmd)
	}
	if step.Sources[0] != "/tmp/base" {
		t.Fatalf("source var expansion = %v", step.Sources)
	}
}

func TestParseVarsShellFailure(t *testing.T) {
	_, err := parseConfigText(t, `
vars:
  BAD:
    sh: "echo boom >&2; exit 3"
commands:
  show:
    - ["echo", "{{.BAD}}"]
`)
	if err == nil {
		t.Fatal("Parse() with failing sh var succeeded")
	}
	if !strings.Contains(err.Error(), "BAD") {
		t.Fatalf("error %q does not name the failing var", err)
	}
}

func TestParseVarsMapWithoutShFails(t *testing.T) {
	_, err := parseConfigText(t, `
vars:
  BAD:
    other: value
commands:
  show:
    - ["echo", "{{.BAD}}"]
`)
	if err == nil {
		t.Fatal("Parse() with map var missing sh succeeded")
	}
}

func TestParseVarsAreCaseSensitive(t *testing.T) {
	config, err := parseConfigText(t, `
vars:
  HOST: upper-host
  host: lower-host
  DERIVED:
    sh: echo "{{.HOST}}-derived"
commands:
  show:
    - ["echo", "{{.HOST}}", "{{.host}}", "{{.DERIVED}}", '{{ printf "%s" "example.COM" }}']
`)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	got := config.Commands["show"][0]
	want := []string{"echo", "upper-host", "lower-host", "upper-host-derived", "example.COM"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("expanded command = %v, want %v", got, want)
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	tests := map[string]string{
		"unknown hook field": `
sync_steps:
  - cmd: ["rsync"]
    sources: ["src"]
    targets: ["dst"]
    precmd:
      runon: always
      cmds: [pre]
commands:
  pre:
    - ["echo", "pre"]
`,
		"unknown top-level field": `
unknown_top_level: value
commands:
  show:
    - ["echo", "show"]
`,
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := parseConfigText(t, content); err == nil {
				t.Fatal("Parse() with unknown field succeeded")
			}
		})
	}
}

func TestParseVarsShellOutputDoesNotAlterYAML(t *testing.T) {
	config, err := parseConfigText(t, `
vars:
  TRICKY:
    sh: |
      printf 'line1\nline2: "quoted"'
commands:
  show:
    - ["echo", "{{.TRICKY}}", "after"]
sync_steps:
  - cmd: ["echo", "{{.TRICKY}}"]
    sources: ["src"]
    targets: ["dst"]
`)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	want := "line1\nline2: \"quoted\""
	got := config.Commands["show"][0]
	if got[1] != want || got[2] != "after" {
		t.Fatalf("command expansion = %#v, want value %q followed by after", got, want)
	}
	if len(config.SyncSteps) != 1 || config.SyncSteps[0].Cmd[1] != want {
		t.Fatalf("sync step expansion = %+v", config.SyncSteps)
	}
}

func TestParseTemplatesWithQuotedBracesAndPlaceholderText(t *testing.T) {
	config, err := parseConfigText(t, `
vars:
  LABEL: ok
  MULTI: >-
    {{ printf "%s"
       .LABEL }}
commands:
  show:
    - ["echo", '{{ printf "%s}}" "quoted" }}', "{{.MULTI}}", "P2RTEMPLATEPLACEHOLDER0X"]
`)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	got := config.Commands["show"][0]
	want := []string{"echo", "quoted}}", "ok", "P2RTEMPLATEPLACEHOLDER0X"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("expanded command = %v, want %v", got, want)
	}
}

func TestParseRejectsUnclosedTemplateAction(t *testing.T) {
	if _, err := parseConfigText(t, `
commands:
  show:
    - ["echo", "{{ .LABEL "]
`); err == nil {
		t.Fatal("Parse() with unclosed template action succeeded")
	}
}
