package modules

import "testing"

func TestSysUpdateConfigWindow(t *testing.T) {
	c := SysUpdateConfig{Enabled: true, IntervalH: 168, WindowStart: 3, WindowEnd: 5}
	for h, want := range map[int]bool{2: false, 3: true, 4: true, 5: false, 23: false} {
		if got := c.inWindow(h); got != want {
			t.Errorf("inWindow(%d) = %v, want %v", h, got, want)
		}
	}
	// Ventana que cruza medianoche.
	w := SysUpdateConfig{WindowStart: 23, WindowEnd: 2}
	for h, want := range map[int]bool{22: false, 23: true, 0: true, 1: true, 2: false} {
		if got := w.inWindow(h); got != want {
			t.Errorf("noche inWindow(%d) = %v, want %v", h, got, want)
		}
	}
}

// Un fallo transitorio no debe empujar el siguiente intento una semana
// entera: se reintenta dentro de la misma ventana.
func TestUpdateRetryAtRetriesSoonAfterFailure(t *testing.T) {
	const now = int64(1_800_000_000)
	if got := updateRetryAt(now, false); got != 0 {
		t.Fatalf("successful run: got %d, want 0", got)
	}
	if got := updateRetryAt(now, true); got != now+3600 {
		t.Fatalf("failure: got %d, want %d", got, now+3600)
	}
}

// La decisión es la parte peligrosa: un upgrade de firmware reinicia el
// router, así que solo se aplica cuando owut lo da por seguro.
// answered fills in what owut always reports when it answers at all, so a case
// about what to DO with a check is not accidentally a case about a check that
// never happened (#1801).
func answered(c *UpdateCheck) *UpdateCheck {
	c.OwutPresent = true
	if c.VersionFrom == "" {
		c.VersionFrom = "25.12.1 r2"
	}
	return c
}

func TestSysUpdateAction(t *testing.T) {
	cases := []struct {
		name      string
		check     *UpdateCheck
		action    string
		reinstall bool
	}{
		{"sin datos", nil, "error", false},
		// #1801: estos casos se escribieron con un UpdateCheck que el sistema
		// no puede producir - sin OwutPresent y sin VersionFrom - y asi un
		// chequeo que no habia obtenido respuesta se contaba como "al dia".
		// Llevan los dos campos porque CheckUpdate los trae siempre que owut
		// conteste, y sin ellos el caso no describe nada real.
		{"al dia", answered(&UpdateCheck{Available: false}), "up-to-date", false},
		{"misma version", answered(&UpdateCheck{Available: true, SameVersion: true}), "up-to-date", false},
		{"seguro", answered(&UpdateCheck{Available: true, SafeToProceed: true}), "apply", false},
		{"solo con reinstall", answered(&UpdateCheck{Available: true, SafeWithReinstall: true}), "apply", true},
		{"seguro y reinstall", answered(&UpdateCheck{Available: true, SafeToProceed: true, SafeWithReinstall: true}), "apply", false},
		{"bloqueado", answered(&UpdateCheck{Available: true}), "blocked", false},
		// Y los dos que faltaban: owut que no esta, y owut que contesta sin
		// decir en que version esta el equipo.
		{"sin owut", &UpdateCheck{OwutPresent: false}, "error", false},
		{"owut sin lineas de version", &UpdateCheck{OwutPresent: true}, "error", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, reinstall := sysUpdateAction(tc.check)
			if action != tc.action || reinstall != tc.reinstall {
				t.Fatalf("got (%s, %v), want (%s, %v)", action, reinstall, tc.action, tc.reinstall)
			}
		})
	}
}
