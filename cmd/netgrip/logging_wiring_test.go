package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// mainCalls returns, for each named call, its offset inside func main, or -1
// when main does not make that call.
//
// It is read off the syntax tree rather than the source text. A text search
// finds the call inside `// modules.ApplyQuotaAtBoot()` and reports it as
// present, which is exactly how a boot step gets commented out and keeps a
// green test. Measured: with the call commented out, a strings.Index version
// of these assertions passed.
func mainCalls(t *testing.T, names ...string) map[string]int {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	var body *ast.BlockStmt
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "main" {
			body = fn.Body
		}
	}
	if body == nil {
		t.Fatal("func main not found")
	}

	want := map[string]int{}
	for _, n := range names {
		want[n] = -1
	}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := callName(call.Fun)
		if at, tracked := want[name]; tracked && at < 0 {
			want[name] = fset.Position(call.Pos()).Offset
		}
		return true
	})
	return want
}

// callName spells a call the way the assertions below name it: "logx.SetDefault"
// or "subcommand".
func callName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return callName(v.X) + "." + v.Sel.Name
	default:
		return ""
	}
}

// The wiring itself cannot be exercised: main() is not callable from a test,
// and the routing is already covered over the real global path in
// internal/logx. What is left to pin is that main actually installs it, and
// that it does so BEFORE the maintenance subcommands, which log too and used
// to run with the default unset. Reading the source for it is crude; shipping
// a severity fix that one reordered line silently undoes is worse, and this
// repo already asserts over files it ships (deploy/openwrt/install_test.go).
func TestMainInstallsLogSeverityBeforeAnythingLogs(t *testing.T) {
	at := mainCalls(t, "logx.SetDefault", "subcommand")
	if at["logx.SetDefault"] < 0 {
		t.Fatal("main does not install the log severity split: library INFO lines would go back to daemon.err (#1424)")
	}
	if at["subcommand"] < 0 {
		t.Fatal("subcommand dispatch not found in main")
	}
	if at["logx.SetDefault"] > at["subcommand"] {
		t.Fatal("logx.SetDefault() runs after the subcommand dispatch, so maintenance subcommands still log with the default unset")
	}
}

// The counterpart of TestNoSideEffectsInPackageInit over in internal/modules:
// that test bans the work from init(), this one checks it did not simply
// vanish. Three boot steps used to run as package init() and now have to be
// here, after the subcommand guard, or a router comes back with its traffic
// quotas and per-device limits silently not applied (#1433).
func TestMainRunsTheWorkThatLeftPackageInit(t *testing.T) {
	const (
		limits  = "modules.ApplyClientLimitsAtBoot"
		quota   = "modules.ApplyQuotaAtBoot"
		netifyd = "modules.StartNetifydClientIfRunning"
	)
	at := mainCalls(t, "subcommand", limits, quota, netifyd)
	if at["subcommand"] < 0 {
		t.Fatal("subcommand dispatch not found in main")
	}
	for _, name := range []string{limits, quota, netifyd} {
		switch {
		case at[name] < 0:
			t.Errorf("main does not call %s(): it used to run as a package init() and nothing else calls it, so a router would come back with the persisted setting never re-applied (#1433)", name)
		case at[name] < at["subcommand"]:
			// Before the guard it is an init() again by another name:
			// `netgrip version` would do this work on its way to printing
			// a line.
			t.Errorf("%s() runs before the subcommand dispatch, so `netgrip version` and `netgrip doctor` do this work too (#1281, #1433)", name)
		}
	}
}
