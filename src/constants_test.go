package main

import (
	"reflect"
	"strings"
	"testing"

	"p2r/src/logger"
)

// TestLogLevelEnumMatchesCLITag pins the two level lists together: the kong
// enum tag drives validation and help, LogLevelEnum drives the help variable.
func TestLogLevelEnumMatchesCLITag(t *testing.T) {
	field, ok := reflect.TypeOf(cli).FieldByName("LogLevel")
	if !ok {
		t.Fatal("cli.LogLevel field not found")
	}
	if got := field.Tag.Get("enum"); got != LogLevelEnum {
		t.Fatalf("kong enum %q does not match LogLevelEnum %q", got, LogLevelEnum)
	}
}

// TestLogLevelEnumAcceptedByLogger verifies every advertised level is one the
// logger actually understands.
func TestLogLevelEnumAcceptedByLogger(t *testing.T) {
	for _, level := range strings.Split(LogLevelEnum, ",") {
		lg, err := logger.NewLogger(level, "stdout", false, "never")
		if err != nil {
			t.Fatalf("logger rejected advertised level %q: %v", level, err)
		}
		if err := lg.Close(); err != nil {
			t.Fatalf("close logger for level %q: %v", level, err)
		}
	}
}
