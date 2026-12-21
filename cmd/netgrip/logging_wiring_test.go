package main

import (
	"os"
	"strings"
	"testing"
)

// The wiring itself cannot be exercised: main() is not callable from a test,
// and the routing is already covered over the real global path in
// internal/logx. What is left to pin is that main actually installs it, and
// that it does so BEFORE the maintenance subcommands, which log too and used
// to run with the default unset. Reading the source for it is crude; shipping
// a severity fix that one reordered line silently undoes is worse, and this
// repo already asserts over files it ships (deploy/openwrt/install_test.go).
func TestMainInstallsLogSeverityBeforeAnythingLogs(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	body := string(src)
	start := strings.Index(body, "func main() {")
	if start < 0 {
		t.Fatal("func main not found")
	}
	body = body[start:]

	install := strings.Index(body, "logx.SetDefault()")
	if install < 0 {
		t.Fatal("main does not install the log severity split: library INFO lines would go back to daemon.err (#1424)")
	}
	sub := strings.Index(body, "subcommand(os.Args[1:])")
	if sub < 0 {
		t.Fatal("subcommand dispatch not found in main")
	}
	if install > sub {
		t.Fatalf("logx.SetDefault() runs after the subcommand dispatch, so maintenance subcommands still log with the default unset")
	}
}
