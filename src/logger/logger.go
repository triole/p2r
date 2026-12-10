// Package logger provides a minimal, zero-dependency logging implementation
// using Go's standard library. It supports log levels, text and JSON lines,
// file output, and notices for the logger's own I/O failures.
//
// Filtering policy: a message is written when its severity is at or above the
// configured level, so the levels behave as the usual severity thresholds:
//
//	trace: trace, debug, info, warn, error, fatal
//	debug: debug, info, warn, error, fatal
//	info:  info, warn, error, fatal
//	warn:  warn, error, fatal
//	error: error, fatal
//	fatal: fatal only
//
// A warning is therefore visible at the default info level, and errors stay
// visible at warn.
//
// Text records use a fixed layout with an unambiguous timestamp. Fields are
// rendered consistently in both formats where possible: errors and durations
// become strings, values with JSON or text encoders use those encodings,
// Stringer-only values use String, and other composites use their compact JSON
// form. Text field values are not tokenized and may contain spaces. Invalid
// UTF-8 is replaced with U+FFFD in both formats.
//
// Write failures are reported once on the notice stream (stderr by default)
// when they happen and again by Close as a *WriteError. The zero value is not
// usable for logging; create a logger with NewLogger.

package logger

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Level represents log severity
type Level int

const (
	TraceLevel Level = iota
	DebugLevel
	InfoLevel
	WarnLevel
	ErrorLevel
	FatalLevel
)

// Logger writes level-filtered, timestamped log lines. It is safe for
// concurrent use, but must not be copied after first use. The zero value is
// not usable; create a logger with NewLogger. SetOutput only redirects an
// existing logger.
type Logger struct {
	mu         sync.Mutex
	level      Level
	out        io.Writer
	file       *os.File // file handle for cleanup, nil if stdout/stderr
	colors     bool
	colorMode  string // requested color mode, reapplied by SetOutput
	jsonOutput bool
	closed     bool // track if already closed
	format     string
	writeErr   error     // first write failure, reported once at detection
	errOut     io.Writer // destination for internal notices, nil means stderr
	exit       func(int) // exit function, nil means os.Exit
}

// NewLogger creates a logger with the given level and output. An unknown level
// and a log file that cannot be opened are returned as errors, so the caller
// decides how to report them instead of the process dying inside the
// constructor.
func NewLogger(levelStr string, logFile string, jsonOutput bool, colorMode string) (*Logger, error) {
	level, err := parseLevel(levelStr)
	if err != nil {
		return nil, err
	}

	// Set output destination. The standard streams are used directly, so no
	// file has to exist; any other name is opened for appending. A single dash
	// means stdout, as usual for command line tools.
	output := os.Stdout
	file := (*os.File)(nil)
	switch logFile {
	case "", "-", "stdout", "/dev/stdout":
	case "stderr", "/dev/stderr":
		output = os.Stderr
	default:
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return nil, fmt.Errorf("open log file: %w", err)
		}
		output = f
		file = f // store file handle for later cleanup
	}

	colors := colorsEnabled(colorMode, isTerminal(output))
	format := logFormat(colors)

	lg := &Logger{
		level:      level,
		out:        output,
		file:       file,
		colors:     colors,
		colorMode:  colorMode,
		jsonOutput: jsonOutput,
		format:     format,
	}
	return lg, nil
}

// parseLevel maps a level name to its severity. The empty string selects the
// default level, so callers that do not expose a level still get info.
func parseLevel(s string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return InfoLevel, nil
	case "trace":
		return TraceLevel, nil
	case "debug":
		return DebugLevel, nil
	case "warn":
		return WarnLevel, nil
	case "error":
		return ErrorLevel, nil
	case "fatal":
		return FatalLevel, nil
	default:
		return InfoLevel, fmt.Errorf(
			"unknown log level %q, use trace, debug, info, warn, error or fatal", s,
		)
	}
}

// colorsEnabled reports whether ANSI colors should be emitted. "always" and
// "never" override detection; "auto" honors NO_COLOR and terminal detection.
func colorsEnabled(mode string, tty bool) bool {
	switch strings.ToLower(mode) {
	case "always":
		return true
	case "never":
		return false
	}
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	return tty
}

// logFormat returns the text layout matching the color setting.
func logFormat(colors bool) string {
	if colors {
		return "%-14s %s %-32s %s"
	}
	return "%-5s %s %-32s %s"
}

// isTerminal reports whether w is a terminal.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return isTerminalFile(f)
}

// formatTime returns the timestamp string for t, including the numeric UTC
// offset so text logs are unambiguous across zones and DST changes.
func formatTime(t time.Time) string {
	return t.Format("[2006-01-02 15:04:05.000 -07:00]")
}

// levelColors maps a log level to its ANSI colour code.
var levelColors = map[string]string{
	"TRACE": "\033[37mTRACE\033[0m", // grey
	"DEBUG": "\033[36mDEBUG\033[0m", // cyan
	"INFO":  "\033[32mINFO\033[0m",  // green
	"WARN":  "\033[33mWARN\033[0m",  // yellow
	"ERROR": "\033[31mERROR\033[0m", // red
	"FATAL": "\033[31mFATAL\033[0m", // red
}

const (
	ansiReset   = "\033[0m"
	ansiDim     = "\033[2m"
	ansiRed     = "\033[31m"
	ansiGreen   = "\033[32m"
	ansiYellow  = "\033[33m"
	ansiCyan    = "\033[36m"
	ansiMagenta = "\033[35m"
)

// paint wraps s in an ANSI colour code when colors are enabled.
func paint(colors bool, code, s string) string {
	if !colors {
		return s
	}
	return code + s + ansiReset
}

// formatFields converts key-value pairs to string. Keys are sorted, so the
// same fields always produce the same line, and escaped so spaces and '='
// cannot break the key=value layout. Values are styled by type when colors are
// enabled. Composite values use their compact JSON form; field values are not
// tokenized and may contain spaces.
func formatFields(colors bool, fields map[string]any) string {
	if len(fields) == 0 {
		return ""
	}

	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		key := escapeKey(k) + "="
		if colors {
			key = ansiDim + key + ansiReset
		}
		parts = append(parts, key+styleValue(colors, fields[k]))
	}
	return strings.Join(parts, " ")
}

// escapeKey makes a field key unambiguous in the key=value text format.
func escapeKey(s string) string {
	s = escapeText(s)
	s = strings.ReplaceAll(s, "=", `\x3d`)
	return strings.ReplaceAll(s, " ", `\x20`)
}

// styleValue colours a field value according to its type. A panic from a
// caller's String or Error method is contained and rendered as text.
func styleValue(colors bool, v any) (s string) {
	defer func() {
		if r := recover(); r != nil {
			s = escapeText(fmt.Sprintf("<panic: %v>", r))
		}
	}()
	switch x := v.(type) {
	case error:
		return paint(colors, ansiRed, escapeText(x.Error()))
	case string:
		return paint(colors, ansiGreen, escapeText(x))
	case time.Duration:
		return paint(colors, ansiCyan, x.String())
	case time.Time:
		return paint(colors, ansiDim, x.Format(time.RFC3339Nano))
	case bool:
		return paint(colors, ansiMagenta, fmt.Sprint(x))
	case int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return paint(colors, ansiYellow, fmt.Sprint(x))
	default:
		nv := normalizeValue(x)
		if s, ok := nv.(string); ok {
			return escapeText(s)
		}
		if by, err := marshalJSON(nv); err == nil {
			return escapeText(string(by))
		}
		return escapeText(fmt.Sprint(nv))
	}
}

// normalizeValue applies the encoding preference shared by text and JSON:
// dedicated encoders are left for json.Marshal, a Stringer-only value becomes
// its String, and everything else is left for JSON encoding.
func normalizeValue(v any) any {
	if hasEncoding(v) {
		return v
	}
	if s, ok := v.(fmt.Stringer); ok {
		return s.String()
	}
	return v
}

// hasEncoding reports whether x has a dedicated JSON or text encoding.
func hasEncoding(x any) bool {
	if _, ok := x.(json.Marshaler); ok {
		return true
	}
	_, ok := x.(encoding.TextMarshaler)
	return ok
}

// escapeText prevents field values from injecting control characters or ANSI
// sequences into the text log. Unicode line separators and bidi controls are
// escaped too, so a value cannot reorder or split displayed lines. Invalid
// UTF-8 is replaced with U+FFFD, matching encoding/json.
func escapeText(s string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		var repl string
		switch {
		case r == utf8.RuneError && size == 1:
			repl = string(utf8.RuneError)
		case r == '\n':
			repl = `\n`
		case r == '\r':
			repl = `\r`
		case r == '\t':
			repl = `\t`
		case isControl(r):
			repl = fmt.Sprintf(`\x%02x`, r)
		case needsUnicodeEscape(r):
			repl = fmt.Sprintf(`\u%04x`, r)
		}
		if repl != "" {
			if b.Len() == 0 {
				b.Grow(len(s) + 8)
			}
			b.WriteString(s[last:i])
			b.WriteString(repl)
			last = i + size
		}
		i += size
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// needsUnicodeEscape reports whether r is a line separator or bidi control that
// must be escaped. Ordinary non-ASCII text is left untouched.
func needsUnicodeEscape(r rune) bool {
	switch r {
	case '\u2028', '\u2029', '\u200b', '\u2060', '\ufeff':
		return true
	}
	return isBidiControl(r)
}

// isBidiControl reports whether r is a Unicode bidirectional control.
func isBidiControl(r rune) bool {
	switch {
	case r >= 0x202A && r <= 0x202E:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x061C || r == 0x200E || r == 0x200F:
		return true
	}
	return false
}

func isControl(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}

// colorPrefix returns ANSI color codes if colors are enabled.
func colorPrefix(colors bool, level string) string {
	if !colors {
		return level
	}

	if c, ok := levelColors[level]; ok {
		return c
	}
	return "[" + level + "]"
}

// snapshotRecord captures the presentation settings and destination into a
// record. The bool is false when the logger is closed or has no destination.
// The caller must not hold l.mu.
func (l *Logger) snapshotRecord() (rec record, writable bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec = record{out: l.out, colors: l.colors, format: l.format}
	if rec.format == "" {
		rec.format = logFormat(rec.colors)
	}
	return rec, !l.closed && l.out != nil
}

// write emits one log line in the configured format.
func (l *Logger) write(level string, msg string, fields map[string]any) {
	rec, writable := l.snapshotRecord()
	if !writable {
		return
	}

	rec = l.buildRecord(rec, level, msg, fields)

	l.mu.Lock()
	var noticeMsg string
	if !l.closed {
		noticeMsg = l.writeLocked(rec, rec.render(time.Now()))
	}
	l.mu.Unlock()
	l.report(noticeMsg)
}

// writeLocked writes one rendered line to the destination captured in the
// record. It returns a notice message for the caller to emit after releasing
// the lock. The caller must hold l.mu.
func (l *Logger) writeLocked(rec record, line string) string {
	if rec.out == nil {
		return ""
	}
	if _, err := fmt.Fprintln(rec.out, line); err != nil && l.writeErr == nil {
		l.writeErr = err
		return fmt.Sprintf("logger write failed: %v", err)
	}
	return ""
}

// report emits a failure notice outside the logger lock.
func (l *Logger) report(msg string) {
	if msg != "" {
		l.notice("%s", msg)
	}
}

// noticeState returns the notice destination and JSON mode. The caller must
// not hold l.mu.
func (l *Logger) noticeState() (io.Writer, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.errOut
	if w == nil {
		w = os.Stderr
	}
	return w, l.jsonOutput
}

// noticeRecord is the JSON shape of an internal failure notice.
type noticeRecord struct {
	Time  string `json:"time"`
	Level string `json:"level"`
	Msg   string `json:"msg"`
}

// notice writes one notice line to errOut or stderr. All notices are errors.
// In JSON mode the notice is an error record so merged streams stay parseable.
// Writes to the notice stream are best effort; their errors are ignored.
func (l *Logger) notice(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	w, jsonOutput := l.noticeState()
	if jsonOutput {
		line, _ := marshalJSON(noticeRecord{
			Time:  time.Now().Format(time.RFC3339Nano),
			Level: "error",
			Msg:   msg,
		})
		fmt.Fprintln(w, string(line))
		return
	}
	fmt.Fprintln(w, escapeText(msg))
}

// noticeLine writes an already rendered record unchanged (for example a fatal
// line after the logger was closed).
func (l *Logger) noticeLine(line string) {
	w, _ := l.noticeState()
	fmt.Fprintln(w, line)
}

// SetErrorOutput redirects internal failure notices (write and close errors,
// plus a fatal record when the destination is gone) from stderr to w.
// A nil writer restores stderr. Notices are always emitted, regardless of the
// log level or the configured log destination, and remain effective after Close.
func (l *Logger) SetErrorOutput(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.errOut = w
}

// record holds the destination and pre-rendered parts of one log entry. User
// code (String, MarshalJSON) runs while it is built, outside the lock; the
// timestamp is added when the record is written.
type record struct {
	out    io.Writer
	entry  map[string]json.RawMessage
	level  string
	msg    string
	fields string
	format string
	colors bool
	isJSON bool
}

// buildRecord prepares a record without holding the lock, so user code may log
// again.
func (l *Logger) buildRecord(rec record, level string, msg string, fields map[string]any) record {
	if l.jsonOutput {
		rec.entry = l.jsonEntry(level, msg, fields)
		rec.isJSON = true
		return rec
	}
	rec.level = colorPrefix(rec.colors, level)
	rec.msg = escapeText(msg)
	rec.fields = formatFields(rec.colors, fields)
	return rec
}

// render assembles the final line from a timestamp.
func (r record) render(ts time.Time) string {
	if r.isJSON {
		r.entry["time"] = jsonValue(ts.Format(time.RFC3339Nano))
		by, _ := marshalJSON(r.entry)
		return string(by)
	}
	tsStr := formatTime(ts)
	if r.colors {
		tsStr = ansiDim + tsStr + ansiReset
	}
	return fmt.Sprintf(r.format, r.level, tsStr, r.msg, r.fields)
}

// jsonEntry encodes the caller's fields and metadata except the timestamp.
// Caller fields that collide with the reserved metadata keys are renamed with a
// field_ prefix.
func (l *Logger) jsonEntry(level string, msg string, fields map[string]any) map[string]json.RawMessage {
	entry := make(map[string]json.RawMessage, len(fields)+3)
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	// The pre-sort makes collision renaming deterministic; json.Marshal sorts
	// map keys for the output anyway.
	sort.Strings(keys)
	for _, k := range keys {
		name := k
		switch name {
		case "time", "level", "msg":
			name = "field_" + name
		}
		for {
			if _, exists := entry[name]; !exists {
				break
			}
			name = "field_" + name
		}
		entry[name] = jsonValue(fields[k])
	}
	entry["level"] = jsonValue(strings.ToLower(level))
	entry["msg"] = jsonValue(msg)
	return entry
}

// marshalJSON encodes v without HTML escaping, so characters such as '<', '>'
// and '&' stay readable in log records instead of becoming \u003c escapes.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// jsonValue encodes one field value. Errors and durations become strings, and
// a value with a String method but no JSON or text marshaler is rendered the
// same way as in the text log. Values that encoding/json cannot represent fall
// back to fmt.Sprint, and panics from caller code are contained. The result is
// embedded as json.RawMessage so the outer marshal does not invoke custom
// marshalers a second time.
func jsonValue(v any) (raw json.RawMessage) {
	defer func() {
		if r := recover(); r != nil {
			raw, _ = marshalJSON(escapeText(fmt.Sprintf("<panic: %v>", r)))
		}
	}()
	if err, ok := v.(error); ok {
		v = err.Error()
	}
	if d, ok := v.(time.Duration); ok {
		v = d.String()
	}
	nv := normalizeValue(v)
	by, err := marshalJSON(nv)
	if err != nil {
		by, _ = marshalJSON(fmt.Sprint(nv))
	}
	return json.RawMessage(by)
}

// shows reports whether a message of severity msg is enabled at the
// configured level: severities at or above the level are written.
func (l *Logger) shows(msg Level) bool {
	return msg >= l.level
}

// SetOutput redirects log output, mainly for tests. The logger keeps ownership
// of a file opened by NewLogger: Close still syncs and closes that file, while a
// writer installed here is not closed. Colors and layout are re-detected. A
// write failure recorded before the switch is still reported by Close. After
// Close, SetOutput has no effect. The writer must not call back into the
// logger: output writes run while the logger is locked.
func (l *Logger) SetOutput(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.out = w
	l.colors = colorsEnabled(l.colorMode, isTerminal(w))
	l.format = logFormat(l.colors)
}

// ChildOutputs returns the destinations for a child process's standard output
// and standard error. Both are ordinary descriptors, so the child writes to them
// directly: nothing is piped through this process, and a descendant that outlives
// the child cannot keep a pipe open or make the run wait for it.
//
// Text logs leave the streams alone. JSON records must stay parseable, so child
// output is moved off whichever standard stream carries the log: with JSON on
// stdout both child streams go to stderr, and with JSON on stderr both go to
// stdout. If the streams cannot be identified, stderr is used so stdout stays
// clean. The destinations are snapshotted under the lock.
func (l *Logger) ChildOutputs() (stdout, stderr *os.File) {
	l.mu.Lock()
	f, ok := l.out.(*os.File)
	jsonOutput := l.jsonOutput
	l.mu.Unlock()

	if !ok || !jsonOutput {
		return os.Stdout, os.Stderr
	}

	fi, err := f.Stat()
	if err != nil {
		return os.Stderr, os.Stderr
	}
	outInfo, err := os.Stdout.Stat()
	if err != nil {
		return os.Stderr, os.Stderr
	}
	errInfo, err := os.Stderr.Stat()
	if err != nil {
		return os.Stderr, os.Stderr
	}
	switch {
	case sameFileInfo(fi, outInfo):
		// JSON on stdout: both child streams move to stderr to keep it valid.
		return os.Stderr, os.Stderr
	case sameFileInfo(fi, errInfo):
		// JSON on stderr: stdout is free.
		return os.Stdout, os.Stdout
	}
	// JSON goes to a file: both standard streams are free.
	return os.Stdout, os.Stderr
}

// sameFileInfo reports whether a and b refer to the same file, pipe or device.
func sameFileInfo(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b)
}

// log writes msg when the configured level enables it.
func (l *Logger) log(level Level, name, msg string, fields map[string]any) {
	if l.shows(level) {
		l.write(name, msg, fields)
	}
}

// Trace logs a message at trace level
func (l *Logger) Trace(msg string, fields map[string]any) {
	l.log(TraceLevel, "TRACE", msg, fields)
}

// Debug logs a message at debug level
func (l *Logger) Debug(msg string, fields map[string]any) {
	l.log(DebugLevel, "DEBUG", msg, fields)
}

// Info logs a message at info level
func (l *Logger) Info(msg string, fields map[string]any) {
	l.log(InfoLevel, "INFO", msg, fields)
}

// Warn logs a message at warn level
func (l *Logger) Warn(msg string, fields map[string]any) {
	l.log(WarnLevel, "WARN", msg, fields)
}

// Error logs a message at error level
func (l *Logger) Error(msg string, fields map[string]any) {
	l.log(ErrorLevel, "ERROR", msg, fields)
}

// detachLocked marks the logger closed and returns the log file, if one was
// opened. The caller must hold l.mu.
func (l *Logger) detachLocked() *os.File {
	if l.closed {
		return nil
	}
	l.closed = true
	return l.file
}

// syncClose flushes and closes the log file opened by NewLogger. It never
// touches standard streams: fsync on a pipe, terminal or device fails with
// EINVAL and would be reported as a bogus close error. Non-regular files
// (FIFOs, devices) are closed without syncing. It is called without l.mu held.
func syncClose(file *os.File) error {
	if file == nil {
		return nil
	}
	var errs []error
	info, err := file.Stat()
	switch {
	case errors.Is(err, os.ErrClosed):
		// Close below reports the closed handle once.
	case err != nil:
		errs = append(errs, fmt.Errorf("stat: %w", err))
	case info.Mode().IsRegular():
		if err := file.Sync(); err != nil {
			errs = append(errs, err)
		}
	}
	if err := file.Close(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// WriteError reports records that could not be written. CloseErr is set when
// closing the log file also failed.
type WriteError struct {
	Err      error
	CloseErr error
}

func (e *WriteError) Error() string {
	switch {
	case e == nil || (e.Err == nil && e.CloseErr == nil):
		return "log write failed"
	case e.Err == nil:
		return "close failed: " + e.CloseErr.Error()
	case e.CloseErr == nil:
		return e.Err.Error()
	default:
		return e.Err.Error() + "; close failed: " + e.CloseErr.Error()
	}
}

func (e *WriteError) Unwrap() []error {
	return e.errors()
}

// errors returns the non-nil components in reporting order.
func (e *WriteError) errors() []error {
	if e == nil {
		return nil
	}
	var errs []error
	if e.Err != nil {
		errs = append(errs, e.Err)
	}
	if e.CloseErr != nil {
		errs = append(errs, e.CloseErr)
	}
	return errs
}

// Close closes the file opened by NewLogger and reports the first write failure
// once as a *WriteError; a repeated Close returns nil. A writer installed with
// SetOutput is not closed. The write error survives SetOutput calls and refers
// to the destination that failed. The failure is also reported when it happens,
// so callers that print Close errors can skip *WriteError unless CloseErr is
// set.
func (l *Logger) Close() error {
	l.mu.Lock()
	file := l.detachLocked()
	writeErr := l.writeErr
	l.writeErr = nil
	l.mu.Unlock()

	closeErr := syncClose(file)
	if writeErr == nil {
		return closeErr
	}
	return &WriteError{Err: writeErr, CloseErr: closeErr}
}

// Fatal logs a message at fatal level, flushes, and exits with status 1. It
// does not run deferred functions.
func (l *Logger) Fatal(msg string, fields map[string]any) {
	l.FatalCode(1, msg, fields)
}

// FatalRecord logs a message at fatal level, flushes, and closes the log
// without exiting. Callers that own the process exit can report a fatal
// failure and then return their own status.
func (l *Logger) FatalRecord(msg string, fields map[string]any) {
	show := l.shows(FatalLevel)
	var rec record
	if show {
		rec, _ = l.snapshotRecord()
		rec = l.buildRecord(rec, "FATAL", msg, fields)
	}

	l.mu.Lock()
	var (
		noticeMsg string
		line      string
		printLine bool
	)
	if show {
		if l.closed || rec.out == nil {
			line = rec.render(time.Now())
			printLine = true
		} else {
			noticeMsg = l.writeLocked(rec, rec.render(time.Now()))
		}
	}
	file := l.detachLocked()
	l.mu.Unlock()

	if printLine {
		l.noticeLine(line)
	}
	l.report(noticeMsg)
	if err := syncClose(file); err != nil {
		l.notice("logger close failed: %v", err)
	}
}

// FatalCode logs a message at fatal level, flushes, and exits with code. The
// exit happens even when the fatal level would be filtered out. The code is
// passed to os.Exit; on Unix it is truncated to 0-255.
func (l *Logger) FatalCode(code int, msg string, fields map[string]any) {
	l.FatalRecord(msg, fields)
	l.exitFunc()(code)
}

// exitFunc returns the process exit function, overridable in tests.
func (l *Logger) exitFunc() func(int) {
	if l.exit != nil {
		return l.exit
	}
	return os.Exit
}
