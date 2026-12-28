package server

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// windowedRoutes reads, from the source of this package, every route whose
// handler ends up arming a confirm window. http.ServeMux cannot list what was
// registered on it, and a list written by hand is the thing that went stale:
// four routes armed a window for weeks without the gate (#1597).
func windowedRoutes(t *testing.T) []string {
	t.Helper()
	routes, problems := scanWindowedRoutes(".")
	for _, p := range problems {
		t.Error(p)
	}
	return routes
}

// scanWindowedRoutes scans the package source in dir. A route registration
// whose handler cannot be read as s.<member> is reported as a problem instead
// of being skipped: a skipped registration could arm a confirm window without
// the gate and the test would still pass (#1683).
func scanWindowedRoutes(dir string) (routes []string, problems []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, []string{fmt.Sprintf("%s: %v", dir, err)}
	}
	fset := token.NewFileSet()
	calls := map[string][]string{}        // function -> functions it calls
	registered := map[string][]ast.Expr{} // handler -> patterns
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok &&
					(sel.Sel.Name == "HandleFunc" || sel.Sel.Name == "Handle") && len(call.Args) == 2 {
					// The handler sits inside its guards: s.requireAuth(s.handleX).
					found := false
					ast.Inspect(call.Args[1], func(n ast.Node) bool {
						if h := serverMember(n); h != "" {
							registered[h] = append(registered[h], call.Args[0])
							found = true
						}
						return true
					})
					if !found && !externalHandler(call.Args[1]) {
						problems = append(problems, fmt.Sprintf("%s: cannot read the handler registered for %s",
							fset.Position(call.Pos()), fset.Position(call.Args[0].Pos())))
					}
					return false
				}
				if callee := serverMember(call.Fun); callee != "" {
					calls[fn.Name.Name] = append(calls[fn.Name.Name], callee)
				} else if id, ok := call.Fun.(*ast.Ident); ok {
					calls[fn.Name.Name] = append(calls[fn.Name.Name], id.Name)
				}
				return true
			})
		}
	}

	var arms func(fn string, seen map[string]bool) bool
	arms = func(fn string, seen map[string]bool) bool {
		if fn == "armConfirmEntry" {
			return true
		}
		if seen[fn] {
			return false
		}
		seen[fn] = true
		for _, callee := range calls[fn] {
			if arms(callee, seen) {
				return true
			}
		}
		return false
	}

	for fn := range calls {
		if !strings.HasPrefix(fn, "handle") || !arms(fn, map[string]bool{}) {
			continue
		}
		if len(registered[fn]) == 0 {
			problems = append(problems, fmt.Sprintf("%s arms a confirm window but no route for it was found", fn))
		}
		for _, p := range registered[fn] {
			lit, ok := p.(*ast.BasicLit)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: the pattern of %s is not a literal, this test cannot check it",
					fset.Position(p.Pos()), fn))
				continue
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", fset.Position(lit.Pos()), err))
				continue
			}
			routes = append(routes, pattern)
		}
	}
	sort.Strings(routes)
	return routes, problems
}

// A route registered in a way this scan cannot read was skipped silently, so
// a windowed handler registered that way would never be checked (#1683).
func TestScanWindowedRoutesFailsOnARegistrationItCannotRead(t *testing.T) {
	dir := t.TempDir()
	src := `package server

import "net/http"

func wire(s *Server) {
	h := s.handleHidden
	s.mux.HandleFunc("GET /api/hidden", h)
}

func (s *Server) handleHidden(w http.ResponseWriter, r *http.Request) {}
`
	if err := os.WriteFile(filepath.Join(dir, "hidden.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	routes, problems := scanWindowedRoutes(dir)
	if len(routes) != 0 || len(problems) != 1 || !strings.Contains(problems[0], "cannot read the handler registered") {
		t.Fatalf("routes = %v, problems = %v; want the unreadable registration reported", routes, problems)
	}
	if _, realProblems := scanWindowedRoutes("."); len(realProblems) != 0 {
		t.Fatalf("the real package has unreadable registrations: %v", realProblems)
	}
}

// externalHandler reports a handler built by another object, such as
// mcpServer.Handler(). It cannot arm a confirm window of this package, so the
// scan does not need to read into it.
func externalHandler(n ast.Expr) bool {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name != "s"
}

// serverMember returns X for an expression s.X, and "" for anything else.
func serverMember(n ast.Node) string {
	sel, ok := n.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "s" {
		return ""
	}
	return sel.Sel.Name
}

func shortApplyGateWait(t *testing.T) {
	t.Helper()
	old := applyGateWait
	applyGateWait = 50 * time.Millisecond
	t.Cleanup(func() { applyGateWait = old })
}

// holdApplyGate takes the gate as an apply in flight would, and returns how to
// let go of it. Every wait here has a deadline: a handler that releases a gate
// it never took empties the channel, and a plain receive would then hang until
// the package times out instead of saying what went wrong.
func holdApplyGate(t *testing.T, s *Server) (release func()) {
	t.Helper()
	select {
	case s.applyGate <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("the apply gate was never released")
	}
	return func() {
		t.Helper()
		select {
		case <-s.applyGate:
		default:
			t.Error("a handler released the apply gate while another change held it")
		}
	}
}

func wantGateRefusal(t *testing.T, code int, body string) {
	t.Helper()
	var out map[string]string
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("answer = %d %q, want the 409 of the apply gate", code, body)
	}
	if code != http.StatusConflict || len(out) != 1 ||
		out["error"] != "another change is being applied, try again in a moment" {
		t.Fatalf("answer = %d %s, want the 409 of the apply gate", code, body)
	}
}

// stubSetMode replaces the module call and forgets any earlier mode change.
func stubSetMode(t *testing.T, fn func(string) (*modules.ModeProbe, bool, error)) {
	t.Helper()
	old := setModeFn
	setModeFn = fn
	modeApply = modeApplyTracker{}
	t.Cleanup(func() {
		setModeFn = old
		modeApply = modeApplyTracker{}
	})
}

func TestEveryWindowedApplyTakesTheGate(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	shortApplyGateWait(t)
	stubSetMode(t, func(target string) (*modules.ModeProbe, bool, error) {
		return &modules.ModeProbe{Mode: target}, false, nil
	})
	s := newTokenServer(t)
	t.Cleanup(holdApplyGate(t, s))

	// A route wrapped in oneApplyAtATime refuses before reading the body, so
	// a broken one is enough and changes nothing when the gate is missing. A
	// handler that takes the gate itself needs a body it accepts.
	bodies := map[string]string{
		"POST /api/mode/apply": `{"target":"ap","confirm":true}`,
	}
	routes := windowedRoutes(t)
	if len(routes) == 0 {
		t.Fatal("no route arms a confirm window: the test no longer checks what it claims to")
	}
	t.Logf("%d routes arm a confirm window", len(routes))
	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			method, path, ok := strings.Cut(route, " ")
			if !ok {
				t.Fatalf("route %q has no method", route)
			}
			body := bodies[route]
			if body == "" {
				body = "{"
			}
			rec := doAs(t, s, method, path, body, "")
			wantGateRefusal(t, rec.Code, rec.Body.String())
		})
	}
}

// The asynchronous mode change answers before it is done, so the job is what
// has to hold the gate: until the window is armed, not until the 202.
func TestModeApplyHoldsTheGateUntilTheWindowIsArmed(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	shortApplyGateWait(t)
	started, release := make(chan struct{}), make(chan struct{})
	stubSetMode(t, func(target string) (*modules.ModeProbe, bool, error) {
		close(started)
		<-release
		return &modules.ModeProbe{Mode: target}, false, nil
	})
	s := newTokenServer(t)

	rec := doAs(t, s, http.MethodPost, "/api/mode/apply", `{"target":"ap","confirm":true}`, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("mode apply = %d: %s", rec.Code, rec.Body.String())
	}
	<-started
	second := doAs(t, s, http.MethodPost, "/api/wifi", "{", "")
	close(release)

	holdApplyGate(t, s)()
	if _, _, pending := s.confirmStatus(); !pending {
		t.Fatal("the gate was free before the window was armed")
	}
	wantGateRefusal(t, second.Code, second.Body.String())
}

// A job that cannot get the gate has to be closed, or the tracker stays
// "running" and refuses every later mode change.
func TestModeApplyRefusedByTheGateCanBeRetried(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	shortApplyGateWait(t)
	ran := make(chan string, 2)
	stubSetMode(t, func(target string) (*modules.ModeProbe, bool, error) {
		ran <- target
		return &modules.ModeProbe{Mode: target}, false, nil
	})
	s := newTokenServer(t)

	letGo := holdApplyGate(t, s)
	rec := doAs(t, s, http.MethodPost, "/api/mode/apply", `{"target":"ap","confirm":true}`, "")
	letGo()
	wantGateRefusal(t, rec.Code, rec.Body.String())
	if len(ran) != 0 {
		t.Fatal("the mode was changed with another change in flight")
	}
	if st := modeApply.snapshot(); st.Running || st.Status != "failed" || st.Error == "" {
		t.Fatalf("state after the refusal = %+v, want a closed failure", st)
	}

	rec = doAs(t, s, http.MethodPost, "/api/mode/apply", `{"target":"router","confirm":true}`, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("retry = %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case got := <-ran:
		if got != "router" {
			t.Fatalf("the retry applied %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the retry was accepted but never ran")
	}
	holdApplyGate(t, s)() // the job is over once this gets in
}

// A snapshot that cannot be taken ends the job before the goroutine exists,
// so nothing else would give the gate back.
func TestModeApplyReleasesTheGateWhenTheSnapshotFails(t *testing.T) {
	pendingTestbed(t)
	stubSetMode(t, func(string) (*modules.ModeProbe, bool, error) {
		t.Error("the mode was changed without a snapshot")
		return nil, false, nil
	})
	configDirWith(t, "network", "dhcp", "firewall")
	uciThatFailsFor(t, "network")
	s := newTokenServer(t)

	rec := doAs(t, s, http.MethodPost, "/api/mode/apply", `{"target":"ap","confirm":true}`, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("mode apply = %d: %s", rec.Code, rec.Body.String())
	}
	if len(s.applyGate) != 0 {
		t.Fatal("the gate is still held after the snapshot failed")
	}
}

// The gate has to be held while the window is armed, not only while the mode
// changes: a change let in between the two would chain its snapshots the
// wrong way round. Arming is stopped at its last step to look at the gate.
func TestModeApplyStillHoldsTheGateWhileArming(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	shortApplyGateWait(t)
	stubSetMode(t, func(target string) (*modules.ModeProbe, bool, error) {
		return &modules.ModeProbe{Mode: target}, false, nil
	})
	arming, letArm := make(chan struct{}), make(chan struct{})
	armApplyWatchdog = func(*applyPending) { // restored by pendingTestbed
		close(arming)
		<-letArm
	}
	s := newTokenServer(t)

	rec := doAs(t, s, http.MethodPost, "/api/mode/apply", `{"target":"ap","confirm":true}`, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("mode apply = %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case <-arming:
	case <-time.After(5 * time.Second):
		t.Fatal("the window was never armed")
	}
	second := doAs(t, s, http.MethodPost, "/api/wifi", "{", "")
	close(letArm)
	wantGateRefusal(t, second.Code, second.Body.String())
	holdApplyGate(t, s)()
}
