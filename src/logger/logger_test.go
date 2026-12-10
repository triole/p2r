package logger

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLevelFiltering(t *testing.T) {
	tests := []struct {
		level string
		want  map[string]bool
	}{
		{
			level: "trace",
			want:  map[string]bool{"trace": true, "debug": true, "info": true, "warn": true, "error": true},
		},
		{
			level: "debug",
			want:  map[string]bool{"trace": false, "debug": true, "info": true, "warn": true, "error": true},
		},
		{
			level: "info",
			want:  map[string]bool{"trace": false, "debug": false, "info": true, "warn": true, "error": true},
		},
		{
			level: "warn",
			want:  map[string]bool{"trace": false, "debug": false, "info": false, "warn": true, "error": true},
		},
		{
			level: "error",
			want:  map[string]bool{"trace": false, "debug": false, "info": false, "warn": false, "error": true},
		},
		{
			level: "fatal",
			want:  map[string]bool{"trace": false, "debug": false, "info": false, "warn": false, "error": false},
		},
	}

	for _, tc := range tests {
		t.Run(tc.level, func(t *testing.T) {
			var buf strings.Builder
			lg, err := NewLogger(tc.level, "", false, "auto")
			if err != nil {
				t.Fatalf("NewLogger: %v", err)
			}
			lg.SetOutput(&buf)
			t.Cleanup(func() { _ = lg.Close() })

			lg.Trace("msg-trace", nil)
			lg.Debug("msg-debug", nil)
			lg.Info("msg-info", nil)
			lg.Warn("msg-warn", nil)
			lg.Error("msg-error", nil)

			got := buf.String()
			for name, want := range tc.want {
				found := strings.Contains(got, "msg-"+name)
				if found != want {
					t.Fatalf("level %s: message %q emitted=%v, want %v\noutput:\n%s",
						tc.level, name, found, want, got)
				}
			}
			// Fatal exits the process, so assert its filter through shows.
			if !lg.shows(FatalLevel) {
				t.Fatalf("level %s: fatal messages must always be enabled", tc.level)
			}
		})
	}
}

func TestUnknownLevelIsRejected(t *testing.T) {
	lg, err := NewLogger("nonsense", "", false, "auto")
	if err == nil {
		t.Fatalf("NewLogger accepted an unknown level: %v", lg)
	}
	if lg != nil {
		t.Fatalf("NewLogger returned a logger with an unknown level: %v", lg)
	}
	if !strings.Contains(err.Error(), "nonsense") {
		t.Fatalf("error %q does not name the level", err)
	}
}

func TestEmptyLevelDefaultsToInfo(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("", "", false, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	t.Cleanup(func() { _ = lg.Close() })

	lg.Debug("msg-debug", nil)
	lg.Info("msg-info", nil)
	lg.Warn("msg-warn", nil)

	got := buf.String()
	if strings.Contains(got, "msg-debug") {
		t.Fatalf("debug message emitted at the default level: %q", got)
	}
	if !strings.Contains(got, "msg-info") || !strings.Contains(got, "msg-warn") {
		t.Fatalf("default level is not info: %q", got)
	}
}

func TestNewLoggerOpensFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plg.log")
	lg, err := NewLogger("info", path, false, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.Info("hello", map[string]any{"target": "10.0.0.1"})
	if err := lg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	got := string(content)
	if !strings.Contains(got, "hello") || !strings.Contains(got, "target=10.0.0.1") {
		t.Fatalf("log file content = %q", got)
	}
	if strings.Contains(got, "\033[") {
		t.Fatalf("file output contains ANSI escapes: %q", got)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Fatalf("log file permissions = %04o, want no group/other access", perm)
		}
	}
}

func TestNewLoggerRejectsUnopenableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "plg.log")

	lg, err := NewLogger("info", path, false, "auto")
	if err == nil {
		t.Fatal("expected an error for a log file in a missing directory")
	}
	if lg != nil {
		t.Fatalf("NewLogger returned a logger despite the error: %v", lg)
	}
	if !strings.Contains(err.Error(), "open log file") {
		t.Fatalf("error = %v, want an open log file message", err)
	}
}

func TestFormatFieldsSorted(t *testing.T) {
	got := formatFields(false, map[string]any{"zeta": 1, "alpha": "x", "mid": true})
	want := "alpha=x mid=true zeta=1"
	if got != want {
		t.Fatalf("formatFields = %q, want %q", got, want)
	}
	if got := formatFields(false, nil); got != "" {
		t.Fatalf("formatFields(nil) = %q, want empty", got)
	}
	if got := formatFields(false, map[string]any{"a b": 1, "c=d": 2}); got != `a\x20b=1 c\x3dd=2` {
		t.Fatalf("formatFields with ambiguous keys = %q", got)
	}
}

func TestFormatFieldsColored(t *testing.T) {
	got := formatFields(true, map[string]any{"alpha": "x", "zeta": 1, "mid": true})
	for _, want := range []string{
		ansiDim + "alpha=" + ansiReset + ansiGreen + "x" + ansiReset,
		ansiDim + "mid=" + ansiReset + ansiMagenta + "true" + ansiReset,
		ansiDim + "zeta=" + ansiReset + ansiYellow + "1" + ansiReset,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatFields = %q, want it to contain %q", got, want)
		}
	}
}

func TestColorPrefix(t *testing.T) {
	if got := colorPrefix(false, "INFO"); got != "INFO" {
		t.Fatalf("colors off: colorPrefix = %q, want INFO", got)
	}
	if got := colorPrefix(true, "WARN"); !strings.Contains(got, "\033[33m") || !strings.Contains(got, "WARN") {
		t.Fatalf("colorPrefix = %q, want the yellow WARN prefix", got)
	}
	if got := colorPrefix(true, "CUSTOM"); got != "[CUSTOM]" {
		t.Fatalf("unknown level: colorPrefix = %q, want [CUSTOM]", got)
	}
}

func TestNewLoggerStreamsNeedNoFile(t *testing.T) {
	for _, name := range []string{"", "-", "stdout", "/dev/stdout"} {
		lg, err := NewLogger("info", name, false, "auto")
		if err != nil {
			t.Fatalf("NewLogger(%q): %v", name, err)
		}
		if lg.file != nil || lg.out != os.Stdout {
			t.Fatalf("NewLogger(%q) did not use stdout: file=%v", name, lg.file)
		}
	}

	for _, name := range []string{"stderr", "/dev/stderr"} {
		lg, err := NewLogger("info", name, false, "auto")
		if err != nil {
			t.Fatalf("NewLogger(%q): %v", name, err)
		}
		if lg.file != nil || lg.out != os.Stderr {
			t.Fatalf("NewLogger(%q) did not use stderr: file=%v", name, lg.file)
		}
	}
}

func TestJSONOutput(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", true, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	t.Cleanup(func() { _ = lg.Close() })

	lg.Info("hello", map[string]any{
		"alpha": "x",
		"zeta":  1,
		"err":   errors.New("boom"),
		"when":  time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		"dur":   90 * time.Minute,
	})

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &entry); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, buf.String())
	}
	if entry["level"] != "info" || entry["msg"] != "hello" {
		t.Fatalf("unexpected level/msg: %#v", entry)
	}
	if entry["alpha"] != "x" || entry["zeta"] != float64(1) || entry["err"] != "boom" {
		t.Fatalf("unexpected fields: %#v", entry)
	}
	if entry["when"] != "2024-01-02T03:04:05Z" {
		t.Fatalf("unexpected time value: %#v", entry["when"])
	}
	if entry["dur"] != "1h30m0s" {
		t.Fatalf("unexpected duration value: %#v", entry["dur"])
	}
	if _, ok := entry["time"].(string); !ok {
		t.Fatalf("time is not a string: %#v", entry["time"])
	}
}

func TestJSONOutputFallsBackForUnsupportedValue(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", true, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	t.Cleanup(func() { _ = lg.Close() })

	lg.Info("weird", map[string]any{"ch": make(chan int), "ok": "yes"})

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &entry); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, buf.String())
	}
	if entry["msg"] != "weird" || entry["ch"] == nil || entry["ok"] != "yes" {
		t.Fatalf("unexpected entry: %#v", entry)
	}
}

type loggingStringer struct{ lg *Logger }

func (s loggingStringer) String() string {
	s.lg.Info("nested", nil)
	return "value"
}

func TestStringerLoggingDoesNotDeadlock(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", false, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)

	done := make(chan struct{})
	go func() {
		lg.Info("outer", map[string]any{"value": loggingStringer{lg}})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock while formatting a Stringer that logs")
	}

	out := buf.String()
	if !strings.Contains(out, `"msg":"nested"`) && !strings.Contains(out, "nested") {
		t.Fatalf("nested log missing: %q", out)
	}
	if !strings.Contains(out, "outer") {
		t.Fatalf("outer log missing: %q", out)
	}
}

type loggingMarshaler struct{ lg *Logger }

func (m loggingMarshaler) MarshalJSON() ([]byte, error) {
	m.lg.Info("nested", nil)
	return []byte(`"value"`), nil
}

func TestMarshalerLoggingDoesNotDeadlock(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", true, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)

	done := make(chan struct{})
	go func() {
		lg.Info("outer", map[string]any{"value": loggingMarshaler{lg}})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock while marshaling a value that logs")
	}

	out := buf.String()
	if !strings.Contains(out, `"msg":"nested"`) {
		t.Fatalf("nested log missing: %q", out)
	}
	if !strings.Contains(out, `"msg":"outer"`) {
		t.Fatalf("outer log missing: %q", out)
	}
}

func TestColorsEnabled(t *testing.T) {
	t.Setenv("NO_COLOR", "")

	if !colorsEnabled("auto", true) {
		t.Fatal("auto colors should be enabled on a terminal")
	}
	if colorsEnabled("auto", false) {
		t.Fatal("auto colors should be disabled for non-terminals")
	}
	if !colorsEnabled("always", false) {
		t.Fatal("always should force colors on non-terminals")
	}
	if colorsEnabled("never", true) {
		t.Fatal("never should disable colors")
	}

	t.Setenv("NO_COLOR", "1")
	if colorsEnabled("auto", true) {
		t.Fatal("NO_COLOR should disable auto colors")
	}
	if !colorsEnabled("always", true) {
		t.Fatal("always should override NO_COLOR")
	}
	if colorsEnabled("never", true) {
		t.Fatal("never should disable colors")
	}
}

func TestIsTerminal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Fatal("regular file reported as terminal")
	}

	var buf strings.Builder
	if isTerminal(&buf) {
		t.Fatal("strings.Builder reported as terminal")
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if isTerminal(r) {
		t.Fatal("pipe reported as terminal")
	}

	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" || runtime.GOOS == "freebsd" {
		null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer null.Close()
		if isTerminal(null) {
			t.Fatal("/dev/null reported as terminal")
		}
	}
}

type countingMarshaler struct{ calls *int }

func (c countingMarshaler) MarshalJSON() ([]byte, error) {
	(*c.calls)++
	return []byte(`"ok"`), nil
}

func TestJSONMarshalerRunsOnce(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", true, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	t.Cleanup(func() { _ = lg.Close() })

	calls := 0
	lg.Info("once", map[string]any{"v": countingMarshaler{calls: &calls}})
	if calls != 1 {
		t.Fatalf("MarshalJSON called %d times, want 1", calls)
	}

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &entry); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, buf.String())
	}
	if entry["v"] != "ok" {
		t.Fatalf("unexpected value: %#v", entry["v"])
	}
}

func TestTextEscapesControlCharacters(t *testing.T) {
	got := formatFields(false, map[string]any{
		"key\n": "value\r\x1b[31mred",
		"err":   errors.New("boom\nfake"),
		"nul":   "a\tb\x00c\u009b",
	})
	if strings.ContainsAny(got, "\n\r\x1b\x00\t") || strings.ContainsRune(got, '\u009b') {
		t.Fatalf("text output contains control characters: %q", got)
	}
	for _, want := range []string{`key\n=`, `value\r\x1b[31mred`, `boom\nfake`, `a\tb\x00c\x9b`} {
		if !strings.Contains(got, want) {
			t.Fatalf("text output %q does not contain %q", got, want)
		}
	}
}

func TestTextMessageEscaped(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", false, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	lg.Info("real\nINFO fake\x1b[31m", nil)

	out := buf.String()
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("message injected a newline: %q", out)
	}
	if !strings.Contains(out, `real\nINFO fake\x1b[31m`) {
		t.Fatalf("message was not escaped: %q", out)
	}
}

func TestTimeFieldUsesRFC3339Nano(t *testing.T) {
	ts := time.Date(2024, 1, 2, 3, 4, 5, 123456789, time.UTC)
	got := formatFields(false, map[string]any{"at": ts})
	if !strings.Contains(got, "2024-01-02T03:04:05.123456789Z") {
		t.Fatalf("time field lost precision: %q", got)
	}
}

func TestJSONReservedFieldNames(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", true, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	t.Cleanup(func() { _ = lg.Close() })

	lg.Info("hello", map[string]any{
		"time":       "caller-time",
		"level":      "caller-level",
		"msg":        "caller-msg",
		"field_time": "existing",
	})

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &entry); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, buf.String())
	}
	if entry["time"] == "caller-time" || entry["level"] != "info" || entry["msg"] != "hello" {
		t.Fatalf("reserved fields overwritten: %#v", entry)
	}
	if entry["field_time"] != "existing" {
		t.Fatalf("existing field_time lost: %#v", entry["field_time"])
	}
	if entry["field_field_time"] != "caller-time" {
		t.Fatalf("colliding time field lost: %#v", entry["field_field_time"])
	}
	if entry["field_level"] != "caller-level" || entry["field_msg"] != "caller-msg" {
		t.Fatalf("colliding level/msg fields lost: %#v", entry)
	}
}

func TestColorModeAlwaysFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "color.log")
	lg, err := NewLogger("info", path, false, "always")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.Info("hello", nil)
	if err := lg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.Contains(string(content), "\033[") {
		t.Fatalf("always mode did not emit colors: %q", content)
	}
}

func TestColorModeNever(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	lg.Info("hello", nil)
	if strings.Contains(buf.String(), "\033[") {
		t.Fatalf("never mode emitted colors: %q", buf.String())
	}
}

func TestWriteAfterCloseIgnored(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	lg.Info("before", nil)
	if err := lg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	lg.Info("after", nil)

	out := buf.String()
	if !strings.Contains(out, "before") {
		t.Fatalf("pre-close message missing: %q", out)
	}
	if strings.Contains(out, "after") {
		t.Fatalf("post-close message was written: %q", out)
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	if err := lg.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := lg.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestCloseReportsFileError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "error.log")
	lg, err := NewLogger("info", path, false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.Info("hello", nil)
	if err := lg.file.Close(); err != nil {
		t.Fatalf("external close: %v", err)
	}
	if err := lg.Close(); err == nil {
		t.Fatal("expected Close to report the already-closed file")
	}
}

func TestChildOutputsAvoidLogStream(t *testing.T) {
	// This test swaps the process standard streams, so it must not run in
	// parallel with other tests.
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	t.Cleanup(func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		_ = outW.Close()
		_ = errW.Close()
		_ = outR.Close()
		_ = errR.Close()
	})

	tests := []struct {
		name    string
		json    bool
		logFile string
		wantOut *os.File
		wantErr *os.File
	}{
		{name: "text keeps both streams", json: false, logFile: "", wantOut: os.Stdout, wantErr: os.Stderr},
		{name: "json moves child off stdout", json: true, logFile: "", wantOut: os.Stderr, wantErr: os.Stderr},
		{name: "json to stderr moves child to stdout", json: true, logFile: "stderr", wantOut: os.Stdout, wantErr: os.Stdout},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lg, err := NewLogger("info", tc.logFile, tc.json, "never")
			if err != nil {
				t.Fatalf("NewLogger: %v", err)
			}
			t.Cleanup(func() { _ = lg.Close() })
			out, errOut := lg.ChildOutputs()
			if out != tc.wantOut || errOut != tc.wantErr {
				t.Fatalf("ChildOutputs() = %v/%v, want %v/%v", out, errOut, tc.wantOut, tc.wantErr)
			}
		})
	}
}

func TestChildOutputsStayStandardWhenLoggingToFile(t *testing.T) {
	lg, err := NewLogger("info", filepath.Join(t.TempDir(), "log.json"), true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	t.Cleanup(func() { _ = lg.Close() })
	out, errOut := lg.ChildOutputs()
	if out != os.Stdout || errOut != os.Stderr {
		t.Fatalf("ChildOutputs() = %v/%v, want stdout/stderr for a file log", out, errOut)
	}
}

type invalidJSONValue struct{}

func (invalidJSONValue) MarshalJSON() ([]byte, error) { return []byte("{"), nil }

func TestJSONDoesNotEscapeHTML(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	lg.Info("html", map[string]any{"cmd": "echo <a> && <b>"})

	line := buf.String()
	if !strings.Contains(line, "<a> && <b>") {
		t.Fatalf("record lost its HTML characters: %q", line)
	}
	if strings.Contains(line, `\u003c`) || strings.Contains(line, `\u0026`) {
		t.Fatalf("record escaped HTML: %q", line)
	}
}

func TestTextDoesNotEscapeHTML(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	lg.Info("exec", map[string]any{"cmd": []string{"sh", "-c", "echo 1>&2"}})

	line := buf.String()
	if !strings.Contains(line, "1>&2") {
		t.Fatalf("text record lost its HTML characters: %q", line)
	}
	if strings.Contains(line, `\u003e`) {
		t.Fatalf("text record escaped HTML: %q", line)
	}
}

func TestJSONOutputAlwaysValid(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	t.Cleanup(func() { _ = lg.Close() })

	lg.Info("unsupported", map[string]any{
		"chan":         make(chan int),
		"func":         func() {},
		"nan":          math.NaN(),
		"complex":      complex(1, 2),
		"int_keys":     map[int]string{1: "one"},
		"invalid_utf8": string([]byte{0xff, 0xfe}),
		"bad_json":     invalidJSONValue{},
	})

	line := strings.TrimSpace(buf.String())
	if !json.Valid([]byte(line)) {
		t.Fatalf("invalid JSON: %s", line)
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(line), &entry); err != nil {
		t.Fatalf("unmarshal: %v\noutput: %s", err, line)
	}
	for _, key := range []string{
		"chan", "func", "nan", "complex", "int_keys", "invalid_utf8", "bad_json",
		"time", "level", "msg",
	} {
		if _, ok := entry[key]; !ok {
			t.Fatalf("field %q missing: %s", key, line)
		}
	}
}

type blockingStringer struct {
	started chan struct{}
	release chan struct{}
}

func (s blockingStringer) String() string {
	close(s.started)
	<-s.release
	return "slow"
}

func TestTimestampsFollowWriteOrder(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	t.Cleanup(func() { _ = lg.Close() })

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		lg.Info("first", map[string]any{
			"v": blockingStringer{started: started, release: release},
		})
	}()
	<-started
	// The text timestamp has millisecond precision; span a few so a
	// timestamp captured before rendering is detectably earlier.
	time.Sleep(10 * time.Millisecond)
	lg.Info("second", nil)
	close(release)
	<-done

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d records: %q", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], "second") {
		t.Fatalf("write order changed: %q", buf.String())
	}
	if later := recordTime(t, lines[1]); later.Before(recordTime(t, lines[0])) {
		t.Fatalf("timestamps out of order:\n%s", buf.String())
	}
}

func recordTime(t *testing.T, line string) time.Time {
	t.Helper()
	start := strings.Index(line, "[")
	end := strings.Index(line, "]")
	if start < 0 || end <= start {
		t.Fatalf("no timestamp in %q", line)
	}
	ts, err := time.Parse("2006-01-02 15:04:05.000 -07:00", line[start+1:end])
	if err != nil {
		t.Fatalf("parse timestamp %q: %v", line[start+1:end], err)
	}
	return ts
}

func TestSyncCloseSkipsNonRegularFiles(t *testing.T) {
	if err := syncClose(nil); err != nil {
		t.Fatalf("syncClose(nil) = %v, want nil", err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := syncClose(w); err != nil {
		t.Fatalf("syncClose(pipe) = %v, want nil", err)
	}
}

type sequenceWriter struct {
	errs []error
	n    int
}

func (w *sequenceWriter) Write([]byte) (int, error) {
	err := w.errs[w.n%len(w.errs)]
	w.n++
	return 0, err
}

func TestWriteErrorReportedOnce(t *testing.T) {
	first := errors.New("first write failed")
	second := errors.New("second write failed")
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	var errBuf strings.Builder
	lg.SetErrorOutput(&errBuf)
	w := &sequenceWriter{errs: []error{first, second}}
	lg.SetOutput(w)

	lg.Info("one", nil)
	lg.Info("two", nil)

	err = lg.Close()
	var writeErr *WriteError
	if !errors.As(err, &writeErr) {
		t.Fatalf("Close = %v, want *WriteError", err)
	}
	if !errors.Is(err, first) {
		t.Fatalf("Close = %v, want the first write error", err)
	}
	if errors.Is(err, second) {
		t.Fatalf("Close reported the later write error: %v", err)
	}
	if err := lg.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
	got := errBuf.String()
	if strings.Count(got, "logger write failed") != 1 {
		t.Fatalf("write failures reported %d times: %q", strings.Count(got, "logger write failed"), got)
	}
	if !strings.Contains(got, "first write failed") {
		t.Fatalf("first write error missing: %q", got)
	}
	if strings.Contains(got, "second write failed") {
		t.Fatalf("later write error reported: %q", got)
	}
	if w.n != 2 {
		t.Fatalf("writer called %d times, want 2", w.n)
	}
}

func TestFatalWritesRecordAndExits(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	var code int
	lg.exit = func(c int) { code = c }

	lg.Fatal("boom", map[string]any{"k": "v"})

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(buf.String(), "FATAL") || !strings.Contains(buf.String(), "boom") {
		t.Fatalf("fatal record missing: %q", buf.String())
	}
}

func TestFatalCodeUsesGivenStatus(t *testing.T) {
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&strings.Builder{})
	var code int
	lg.exit = func(c int) { code = c }

	lg.FatalCode(3, "boom", nil)

	if code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
}

func TestFatalAfterCloseStillReports(t *testing.T) {
	var errBuf strings.Builder
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&strings.Builder{})
	lg.SetErrorOutput(&errBuf)
	var code int
	lg.exit = func(c int) { code = c }

	if err := lg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	lg.Fatal("after close", nil)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errBuf.String(), "after close") {
		t.Fatalf("fatal record missing after Close: %q", errBuf.String())
	}
}

func TestSetOutputRecomputesColors(t *testing.T) {
	lg := &Logger{level: InfoLevel, colors: true, colorMode: "auto", format: "%-14s %s %-32s %s"}
	var buf strings.Builder
	lg.SetOutput(&buf)

	if lg.colors {
		t.Fatal("colors still enabled for a non-terminal writer")
	}
	if lg.format != "%-5s %s %-32s %s" {
		t.Fatalf("format = %q, want the plain layout", lg.format)
	}
	lg.Info("plain", nil)
	if strings.Contains(buf.String(), "\033[") {
		t.Fatalf("redirected output contains ANSI escapes: %q", buf.String())
	}
}

func TestSetOutputKeepsAlwaysColors(t *testing.T) {
	lg := &Logger{level: InfoLevel, colorMode: "always"}
	var buf strings.Builder
	lg.SetOutput(&buf)
	if !lg.colors {
		t.Fatal("always mode lost after SetOutput")
	}
}

type stringerValue struct{ v string }

func (s stringerValue) String() string { return "stringer:" + s.v }

type marshalerStringer struct{}

func (marshalerStringer) String() string               { return "stringer" }
func (marshalerStringer) MarshalJSON() ([]byte, error) { return []byte(`"marshaler"`), nil }

func TestJSONHonorsStringer(t *testing.T) {
	var buf strings.Builder
	lg, err := NewLogger("info", "", true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&buf)
	lg.Info("values", map[string]any{
		"s": stringerValue{v: "x"},
		"m": marshalerStringer{},
	})

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &entry); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, buf.String())
	}
	if entry["s"] != "stringer:x" {
		t.Fatalf("stringer field = %#v, want stringer:x", entry["s"])
	}
	if entry["m"] != "marshaler" {
		t.Fatalf("marshaler field = %#v, want marshaler", entry["m"])
	}
}

type panickingStringer struct{}

func (panickingStringer) String() string { panic("string panic") }

type panickingMarshaler struct{}

func (panickingMarshaler) MarshalJSON() ([]byte, error) { panic("marshal panic") }

func TestValuePanicsAreContained(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		var buf strings.Builder
		lg, err := NewLogger("info", "", false, "never")
		if err != nil {
			t.Fatalf("NewLogger: %v", err)
		}
		lg.SetOutput(&buf)
		lg.Info("panic", map[string]any{"v": panickingStringer{}})
		if !strings.Contains(buf.String(), "<panic: string panic>") {
			t.Fatalf("panic was not contained: %q", buf.String())
		}
	})

	t.Run("json", func(t *testing.T) {
		var buf strings.Builder
		lg, err := NewLogger("info", "", true, "never")
		if err != nil {
			t.Fatalf("NewLogger: %v", err)
		}
		lg.SetOutput(&buf)
		lg.Info("panic", map[string]any{"v": panickingMarshaler{}})

		var entry map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &entry); err != nil {
			t.Fatalf("invalid JSON: %v\noutput: %s", err, buf.String())
		}
		if s, ok := entry["v"].(string); !ok || !strings.Contains(s, "marshal panic") {
			t.Fatalf("panic field = %#v, want a panic description", entry["v"])
		}
	})
}

func TestSameFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	f1, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f1.Close()
	f2, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	fi1, err := f1.Stat()
	if err != nil {
		t.Fatal(err)
	}
	fi2, err := f2.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !sameFileInfo(fi1, fi2) {
		t.Fatal("two handles on the same file reported as different")
	}

	f3, err := os.Create(filepath.Join(dir, "g"))
	if err != nil {
		t.Fatal(err)
	}
	defer f3.Close()
	fi3, err := f3.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if sameFileInfo(fi1, fi3) {
		t.Fatal("different files reported as the same")
	}
	if sameFileInfo(nil, fi1) || sameFileInfo(fi1, nil) {
		t.Fatal("a nil FileInfo was reported as the same")
	}
}

func TestChildOutputRecognizesDuplicatedStdout(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("needs /dev/fd")
	}
	lg, err := NewLogger("info", "/dev/fd/1", true, "never")
	if err != nil {
		t.Skipf("cannot open /dev/fd/1: %v", err)
	}
	t.Cleanup(func() { _ = lg.Close() })
	out, errOut := lg.ChildOutputs()
	if out != os.Stderr || errOut != os.Stderr {
		t.Fatalf("ChildOutputs() = %v/%v, want stderr for a duplicated stdout", out, errOut)
	}
}

func TestSetOutputConcurrentWithLogging(t *testing.T) {
	var a, b strings.Builder
	lg, err := NewLogger("info", "", false, "auto")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&a)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			lg.Info("msg", map[string]any{"i": i})
		}
	}()
	for i := 0; i < 100; i++ {
		lg.SetOutput(&b)
		lg.SetOutput(&a)
	}
	wg.Wait()
}

func TestWriteNoticeEscapesNewlines(t *testing.T) {
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	var errBuf strings.Builder
	lg.SetErrorOutput(&errBuf)
	lg.SetOutput(&sequenceWriter{errs: []error{errors.New("boom\nfake")}})

	lg.Info("lost", nil)
	_ = lg.Close()

	got := errBuf.String()
	if strings.Count(got, "\n") != 1 {
		t.Fatalf("notice contains raw newlines: %q", got)
	}
	if !strings.Contains(got, `boom\nfake`) {
		t.Fatalf("notice not escaped: %q", got)
	}
}

type pair struct {
	Pre  string
	Post string
}

func TestTextCompositeMatchesJSON(t *testing.T) {
	var textBuf strings.Builder
	tlg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	tlg.SetOutput(&textBuf)
	tlg.Info("op", map[string]any{"range": pair{"2m", "4h"}})
	if !strings.Contains(textBuf.String(), `range={"Pre":"2m","Post":"4h"}`) {
		t.Fatalf("text composite = %q, want JSON form", textBuf.String())
	}

	var jsonBuf strings.Builder
	jlg, err := NewLogger("info", "", true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	jlg.SetOutput(&jsonBuf)
	jlg.Info("op", map[string]any{"range": pair{"2m", "4h"}})

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(jsonBuf.String())), &entry); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	r, ok := entry["range"].(map[string]any)
	if !ok || r["Pre"] != "2m" || r["Post"] != "4h" {
		t.Fatalf("JSON composite = %#v", entry["range"])
	}
}

func TestWriteErrorCombinesCloseError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	lg, err := NewLogger("info", path, false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetErrorOutput(&strings.Builder{})

	if err := lg.file.Close(); err != nil {
		t.Fatalf("external close: %v", err)
	}
	lg.Info("lost", nil)

	err = lg.Close()
	var writeErr *WriteError
	if !errors.As(err, &writeErr) {
		t.Fatalf("Close = %v, want *WriteError", err)
	}
	if writeErr.Err == nil {
		t.Fatal("WriteError.Err is nil")
	}
	if writeErr.CloseErr == nil {
		t.Fatal("WriteError.CloseErr is nil, want the close failure")
	}
	if got := writeErr.Error(); !strings.Contains(got, "close failed") {
		t.Fatalf("WriteError.Error() = %q, want a close failure", got)
	}
	if !errors.Is(err, writeErr.Err) {
		t.Fatalf("errors.Is(%v, %v) = false", err, writeErr.Err)
	}
	if err := lg.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
}

func TestFatalWithFailingWriter(t *testing.T) {
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	var errBuf strings.Builder
	lg.SetErrorOutput(&errBuf)
	lg.SetOutput(&sequenceWriter{errs: []error{errors.New("boom")}})
	var code int
	lg.exit = func(c int) { code = c }

	lg.Fatal("fatal", nil)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errBuf.String(), "logger write failed") {
		t.Fatalf("write failure not reported: %q", errBuf.String())
	}
}

func TestFatalCodeExitsWhenFiltered(t *testing.T) {
	lg := &Logger{level: FatalLevel + 1}
	var code int
	lg.exit = func(c int) { code = c }

	lg.FatalCode(7, "ignored", nil)

	if code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}
}

func TestZeroValueLogger(t *testing.T) {
	var lg Logger
	lg.Info("no panic", nil) // must be a no-op without an output

	var errBuf strings.Builder
	lg.SetErrorOutput(&errBuf)
	var code int
	lg.exit = func(c int) { code = c }

	lg.FatalCode(2, "fatal", nil)

	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errBuf.String(), "fatal") {
		t.Fatalf("fatal record missing: %q", errBuf.String())
	}
}

func TestChildOutputUnknownDestination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	lg, err := NewLogger("info", path, true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	if err := lg.file.Close(); err != nil {
		t.Fatalf("external close: %v", err)
	}
	t.Cleanup(func() { _ = lg.Close() })

	out, errOut := lg.ChildOutputs()
	if out != os.Stderr || errOut != os.Stderr {
		t.Fatalf("ChildOutputs() = %v/%v, want stderr when the destination is unknown", out, errOut)
	}
}

func TestWriteErrorNil(t *testing.T) {
	var werr *WriteError
	if werr.Error() != "log write failed" {
		t.Fatalf("nil WriteError.Error() = %q", werr.Error())
	}
	if (&WriteError{}).Error() != "log write failed" {
		t.Fatalf("empty WriteError.Error() = %q", (&WriteError{}).Error())
	}
	if len(werr.Unwrap()) != 0 {
		t.Fatalf("nil WriteError.Unwrap() = %v", werr.Unwrap())
	}
}

func TestNoticeJSONMode(t *testing.T) {
	lg, err := NewLogger("info", "", true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	var errBuf strings.Builder
	lg.SetErrorOutput(&errBuf)
	lg.SetOutput(&sequenceWriter{errs: []error{errors.New("boom\nfake")}})

	lg.Info("lost", nil)
	_ = lg.Close()

	line := strings.TrimSpace(errBuf.String())
	if !json.Valid([]byte(line)) {
		t.Fatalf("notice is not JSON: %q", line)
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(line), &entry); err != nil {
		t.Fatalf("unmarshal notice: %v", err)
	}
	if entry["level"] != "error" {
		t.Fatalf("notice level = %#v", entry["level"])
	}
	msg, _ := entry["msg"].(string)
	if !strings.Contains(msg, "logger write failed") {
		t.Fatalf("notice msg = %q", msg)
	}
}

type textStringer struct{}

func (textStringer) String() string               { return "S" }
func (textStringer) MarshalText() ([]byte, error) { return []byte("T"), nil }

func TestTextHonorsTextMarshaler(t *testing.T) {
	var textBuf strings.Builder
	tlg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	tlg.SetOutput(&textBuf)
	tlg.Info("x", map[string]any{"v": textStringer{}})
	if !strings.Contains(textBuf.String(), `v="T"`) {
		t.Fatalf("text value = %q, want the text encoding", textBuf.String())
	}

	var jsonBuf strings.Builder
	jlg, err := NewLogger("info", "", true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	jlg.SetOutput(&jsonBuf)
	jlg.Info("x", map[string]any{"v": textStringer{}})

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(jsonBuf.String())), &entry); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if entry["v"] != "T" {
		t.Fatalf("JSON value = %#v, want T", entry["v"])
	}
}

func TestTextEscapesUnicodeControls(t *testing.T) {
	got := escapeText("a\u2028b\u2029c\u202ed\u200fe")
	for _, raw := range []string{"\u2028", "\u2029", "\u202e", "\u200f"} {
		if strings.Contains(got, raw) {
			t.Fatalf("text still contains %q: %q", raw, got)
		}
	}
	for _, want := range []string{`\u2028`, `\u2029`, `\u202e`, `\u200f`} {
		if !strings.Contains(got, want) {
			t.Fatalf("text %q does not contain %q", got, want)
		}
	}
}

func TestRecordUsesSnapshotDestination(t *testing.T) {
	var a, b strings.Builder
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&a)

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		lg.Info("first", map[string]any{
			"v": blockingStringer{started: started, release: release},
		})
	}()
	<-started
	lg.SetOutput(&b)
	close(release)
	<-done

	if !strings.Contains(a.String(), "first") {
		t.Fatalf("record was not written to the snapshot destination: a=%q b=%q", a.String(), b.String())
	}
	if strings.Contains(b.String(), "first") {
		t.Fatalf("record leaked to the new destination: %q", b.String())
	}
}

func BenchmarkLoggerText(b *testing.B) {
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		b.Fatal(err)
	}
	lg.SetOutput(io.Discard)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		lg.Info("benchmark", map[string]any{"n": i})
	}
}

func BenchmarkLoggerJSON(b *testing.B) {
	lg, err := NewLogger("info", "", true, "never")
	if err != nil {
		b.Fatal(err)
	}
	lg.SetOutput(io.Discard)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		lg.Info("benchmark", map[string]any{"n": i})
	}
}

func TestTextKeepsNonASCII(t *testing.T) {
	plain := "héllo 日本語 Привет"
	if got := escapeText(plain); got != plain {
		t.Fatalf("escapeText(%q) = %q, want unchanged", plain, got)
	}

	mixed := "héllo 日本語\nnext"
	got := escapeText(mixed)
	if !strings.Contains(got, "héllo 日本語") {
		t.Fatalf("non-ASCII text was escaped: %q", got)
	}
	if !strings.Contains(got, `\n`) {
		t.Fatalf("newline was not escaped: %q", got)
	}
}

func TestFatalUsesSnapshotDestination(t *testing.T) {
	var a, b strings.Builder
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(&a)
	lg.exit = func(int) {}

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		lg.Fatal("fatal", map[string]any{
			"v": blockingStringer{started: started, release: release},
		})
	}()
	<-started
	lg.SetOutput(&b)
	close(release)
	<-done

	if !strings.Contains(a.String(), "fatal") {
		t.Fatalf("fatal record was not written to the snapshot destination: a=%q b=%q", a.String(), b.String())
	}
	if strings.Contains(b.String(), "fatal") {
		t.Fatalf("fatal record leaked to the new destination: %q", b.String())
	}
}

func TestChildOutputClosedStdout(t *testing.T) {
	old := os.Stdout
	f, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdout = f
	t.Cleanup(func() { os.Stdout = old })

	lg, err := NewLogger("info", "", true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	t.Cleanup(func() { _ = lg.Close() })

	out, errOut := lg.ChildOutputs()
	if out != os.Stderr || errOut != os.Stderr {
		t.Fatalf("ChildOutputs() = %v/%v, want stderr when stdout cannot be identified", out, errOut)
	}
}

func TestSyncCloseOnClosedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	err = syncClose(f)
	if err == nil {
		t.Fatal("expected an error")
	}
	if n := strings.Count(err.Error(), "file already closed"); n != 1 {
		t.Fatalf("diagnostic repeated %d times: %v", n, err)
	}
}

type formatterValue struct{ V string }

func (formatterValue) Format(s fmt.State, verb rune) { fmt.Fprint(s, "formatted") }

func TestFormatterValuesMatch(t *testing.T) {
	var textBuf strings.Builder
	tlg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	tlg.SetOutput(&textBuf)
	tlg.Info("x", map[string]any{"v": formatterValue{V: "x"}})
	if !strings.Contains(textBuf.String(), `v={"V":"x"}`) {
		t.Fatalf("text value = %q, want JSON form", textBuf.String())
	}

	var jsonBuf strings.Builder
	jlg, err := NewLogger("info", "", true, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	jlg.SetOutput(&jsonBuf)
	jlg.Info("x", map[string]any{"v": formatterValue{V: "x"}})
	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(jsonBuf.String())), &entry); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	r, ok := entry["v"].(map[string]any)
	if !ok || r["V"] != "x" {
		t.Fatalf("JSON value = %#v", entry["v"])
	}
}

func TestTextEscapesFormatControls(t *testing.T) {
	got := escapeText("a\u200bb\u2060c\ufeffd")
	for _, raw := range []string{"\u200b", "\u2060", "\ufeff"} {
		if strings.Contains(got, raw) {
			t.Fatalf("text still contains %q: %q", raw, got)
		}
	}
	for _, want := range []string{`\u200b`, `\u2060`, `\ufeff`} {
		if !strings.Contains(got, want) {
			t.Fatalf("text %q does not contain %q", got, want)
		}
	}
}

func TestFatalFilteredClosesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	lg, err := NewLogger("info", path, false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.mu.Lock()
	lg.level = FatalLevel + 1
	lg.mu.Unlock()
	lg.exit = func(int) {}

	lg.FatalCode(1, "ignored", nil)

	lg.mu.Lock()
	closed := lg.closed
	lg.mu.Unlock()
	if !closed {
		t.Fatal("logger was not closed")
	}
}

func TestFatalNullSnapshotStillReported(t *testing.T) {
	lg, err := NewLogger("info", "", false, "never")
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	lg.SetOutput(nil)
	var errBuf strings.Builder
	lg.SetErrorOutput(&errBuf)
	lg.exit = func(int) {}

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		lg.Fatal("fatal", map[string]any{
			"v": blockingStringer{started: started, release: release},
		})
	}()
	<-started
	// The record was snapshotted with a nil destination; switching output now
	// must not cause the fatal record to be dropped.
	lg.SetOutput(&strings.Builder{})
	close(release)
	<-done

	if !strings.Contains(errBuf.String(), "fatal") {
		t.Fatalf("fatal record lost after destination change: %q", errBuf.String())
	}
}

func TestTextReplacesInvalidUTF8(t *testing.T) {
	raw := string([]byte{0xff})
	if got := escapeText(raw); got != "\uFFFD" {
		t.Fatalf("escapeText(%q) = %q, want U+FFFD", raw, got)
	}
	mixed := escapeText(raw + "\n")
	if mixed != "\uFFFD\\n" {
		t.Fatalf("escapeText(invalid + newline) = %q, want U+FFFD + \\n", mixed)
	}
}
