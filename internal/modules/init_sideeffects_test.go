package modules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A package init() in this package runs before main's first statement, and
// main's first statement is what installs the severity split for the log
// (logx.SetDefault). Anything an init() has to say therefore leaves on the
// stderr the standard log package defaults to, which procd hands to syslog as
// daemon.err. That is how a successful socket connection was filed as an
// error on a live gateway (#1433):
//
//	daemon.err netgrip[15926]: 2026/12/21 21:13:07 netifyd client: connected to /var/run/netifyd/netifyd.sock
//
// The date in that line is the tell: slog.SetDefault calls log.SetFlags(0),
// so anything printed after it has no date. This one was printed before.
//
// init() is also ahead of the subcommand guard, so work done here runs for
// `netgrip version`, `netgrip doctor` and the restore modes - none of which
// are the panel. That is the bug #1281 was filed over, and it survived in
// init() where the guard could not reach it: three of them were rebuilding an
// nftables table, re-applying tc rules and opening a collector socket on the
// way to printing a version string.
//
// So init() in this package is for wiring that cannot fail: assignments, and
// filling a table from constants. Anything that touches the router, the
// filesystem or the log belongs in the startup sequence in main, where it is
// ordered, skippable and visible.
func TestNoSideEffectsInPackageInit(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name != "init" || fn.Body == nil {
				continue
			}
			checked++
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				t.Errorf(
					"%s: init() calls %s. It runs before main installs the log severity split and before the subcommand guard, so its output lands as daemon.err and its work runs for `netgrip version` too (#1433). Move it to the startup sequence in cmd/netgrip/main.go.",
					fset.Position(call.Pos()), exprString(call.Fun),
				)
				return false
			})
		}
	}
	// A package that lost its init()s entirely would make this test pass by
	// having nothing to check, which is not the same as being right.
	if checked == 0 {
		t.Fatal("no init() found in this package: the test no longer checks what it claims to")
	}
	t.Logf("%d init() functions checked", checked)
}

// exprString names the called function well enough for the message above,
// without pulling in go/printer for a one-line diagnostic.
func exprString(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name + "()"
	case *ast.SelectorExpr:
		return exprString(v.X) + "." + v.Sel.Name + "()"
	default:
		return "a function"
	}
}
