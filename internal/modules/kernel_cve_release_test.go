package modules

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeUpstream points the release index, the per-target kernel read and
// /etc/openwrt_release at fixtures, and empties both caches so one test never
// answers another one's question.
func fakeUpstream(t *testing.T, release, target, index string, kernel func(release, target string) (string, error)) {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "openwrt_release")
	body := "DISTRIB_ID='OpenWrt'\nDISTRIB_RELEASE='" + release + "'\nDISTRIB_TARGET='" + target + "'\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	oldPath := openwrtReleasePath
	openwrtReleasePath = path

	oldIndex := releaseIndexFetch
	releaseIndexFetch = func(context.Context) (string, error) { return index, nil }
	oldKernel := targetKernelFetch
	targetKernelFetch = func(_ context.Context, r, tg string) (string, error) { return kernel(r, tg) }

	releaseCacheMu.Lock()
	releaseCacheBody, releaseCacheAt = "", time.Time{}
	releaseCacheMu.Unlock()
	targetKernelMu.Lock()
	targetKernelCache = map[string]string{}
	targetKernelMu.Unlock()

	t.Cleanup(func() {
		openwrtReleasePath = oldPath
		releaseIndexFetch = oldIndex
		targetKernelFetch = oldKernel
		releaseCacheMu.Lock()
		releaseCacheBody, releaseCacheAt = "", time.Time{}
		releaseCacheMu.Unlock()
		targetKernelMu.Lock()
		targetKernelCache = map[string]string{}
		targetKernelMu.Unlock()
	})
}

const indexFixture = `<a href="19.07.10/">19.07.10/</a> <a href="24.10.4/">24.10.4/</a>
<a href="25.12.6/">25.12.6/</a> <a href="25.12.7/">25.12.7/</a>
<a href="26.03.0-rc1/">26.03.0-rc1/</a> <a href="packages/">packages/</a>`

func TestReleaseLessComparesNumbersNotText(t *testing.T) {
	if !releaseLess("9.9", "25.12") {
		t.Fatal("9.9 debe ser anterior a 25.12: se estan comparando como texto")
	}
	if !releaseLess("25.12.6", "25.12.7") {
		t.Fatal("25.12.6 < 25.12.7")
	}
	if !releaseLess("25.12", "25.12.1") {
		t.Fatal("una parte que falta cuenta como cero")
	}
	if releaseLess("25.12.7", "25.12.7") {
		t.Fatal("una version no es anterior a si misma")
	}
	if releaseLess("25.12.7", "24.10.4") {
		t.Fatal("el orden esta invertido")
	}
}

func TestNewestReleaseFromIgnoresPreReleases(t *testing.T) {
	got, ok := newestReleaseFrom(indexFixture)
	if !ok || got != "25.12.7" {
		t.Fatalf("esperaba 25.12.7, salio %q (ok=%v)", got, ok)
	}
}

func TestNewestReleaseFromEmptyIndex(t *testing.T) {
	if _, ok := newestReleaseFrom("<html>nada</html>"); ok {
		t.Fatal("un indice sin releases no puede devolver una")
	}
}

func TestAnnotateFixReleaseNamesTheReleaseThatClosesIt(t *testing.T) {
	fakeUpstream(t, "25.12.6", "qualcommax/ipq807x", indexFixture, func(r, tg string) (string, error) {
		if r != "25.12.7" || tg != "qualcommax/ipq807x" {
			t.Fatalf("pidio el fichero equivocado: %s %s", r, tg)
		}
		return "6.12.122", nil
	})

	out := annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))

	if out.State != KernelCVEExposed {
		t.Fatalf("el estado no se toca: %s", out.State)
	}
	if out.FixState != KernelCVEFixNamed || out.FixRelease != "25.12.7" || out.FixKernel != "6.12.122" {
		t.Fatalf("no nombro la release: %+v", out)
	}
	if len(out.Findings) != 1 || out.Findings[0].FixedRelease != "25.12.7" {
		t.Fatalf("el aviso no quedo anotado: %+v", out.Findings)
	}
}

func TestAnnotateFixReleaseSaysNotYetWhenTheNewestIsStillShort(t *testing.T) {
	// The release exists and is newer, but its kernel is older than the fix:
	// there is nothing to install yet, and promising one would be a lie.
	fakeUpstream(t, "25.12.6", "qualcommax/ipq807x", indexFixture, func(string, string) (string, error) {
		return "6.12.115", nil
	})

	out := annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))

	if out.FixState != KernelCVEFixNotYet {
		t.Fatalf("esperaba not_yet: %+v", out)
	}
	if out.FixRelease != "25.12.7" {
		t.Fatalf("la release examinada se dice igual: %+v", out)
	}
	if out.Findings[0].FixedRelease != "" {
		t.Fatalf("no puede anotar una release que no trae el arreglo: %+v", out.Findings[0])
	}
}

func TestAnnotateFixReleaseSaysNoNewerWhenAlreadyOnTheLatest(t *testing.T) {
	fakeUpstream(t, "25.12.7", "qualcommax/ipq807x", indexFixture, func(string, string) (string, error) {
		t.Fatal("no hay nada mas nuevo: no debe leer la red")
		return "", nil
	})

	out := annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))

	if out.FixState != KernelCVEFixNoNewer {
		t.Fatalf("esperaba no_newer: %+v", out)
	}
}

func TestAnnotateFixReleaseStaysUnknownWhenTheReadFails(t *testing.T) {
	// A target dropped from the newest release answers 404 here.
	fakeUpstream(t, "25.12.6", "ath79/generic", indexFixture, func(string, string) (string, error) {
		return "", errors.New("profiles.json: 404 Not Found")
	})

	out := annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))

	if out.FixState != KernelCVEFixUnknown {
		t.Fatalf("un fallo de lectura es unknown, no otra cosa: %+v", out)
	}
	if out.FixRelease != "" || out.Findings[0].FixedRelease != "" {
		t.Fatalf("no puede nombrar nada que no haya leido: %+v", out)
	}
	if out.State != KernelCVEExposed {
		t.Fatalf("seguir sin saber no deja de estar afectado: %s", out.State)
	}
}

func TestAnnotateFixReleaseReadsNothingWhenTheKernelIsClear(t *testing.T) {
	// The whole point of the state machine: a clear card has nothing to look
	// up, so the router must not talk to the internet at all.
	fakeUpstream(t, "25.12.6", "qualcommax/ipq807x", indexFixture, func(string, string) (string, error) {
		t.Fatal("un kernel al dia no debe provocar ninguna lectura")
		return "", nil
	})
	releaseIndexFetch = func(context.Context) (string, error) {
		t.Fatal("tampoco el indice de releases")
		return "", nil
	}

	out := annotateFixRelease(context.Background(), cveFindingsFor("6.12.122"))

	if out.State != KernelCVEClear {
		t.Fatalf("6.12.122 ya trae el arreglo: %+v", out)
	}
	if out.FixState != "" {
		t.Fatalf("sin consulta no hay estado de consulta: %q", out.FixState)
	}
}

func TestAnnotateFixReleaseWithoutATargetCannotTell(t *testing.T) {
	fakeUpstream(t, "25.12.6", "", indexFixture, func(string, string) (string, error) {
		t.Fatal("sin target no se sabe que fichero pedir")
		return "", nil
	})

	out := annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))

	if out.FixState != KernelCVEFixUnknown {
		t.Fatalf("esperaba unknown: %+v", out)
	}
}

func TestAnnotateFixReleaseOnASnapshotCannotTell(t *testing.T) {
	// A SNAPSHOT has no release to compare against, and guessing one would
	// point the operator at a downgrade.
	fakeUpstream(t, "SNAPSHOT", "qualcommax/ipq807x", indexFixture, func(string, string) (string, error) {
		t.Fatal("un SNAPSHOT no se compara con releases")
		return "", nil
	})

	out := annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))

	if out.FixState != KernelCVEFixUnknown {
		t.Fatalf("esperaba unknown: %+v", out)
	}
}

func TestCachedTargetKernelReadsUpstreamOnce(t *testing.T) {
	calls := 0
	fakeUpstream(t, "25.12.6", "qualcommax/ipq807x", indexFixture, func(string, string) (string, error) {
		calls++
		return "6.12.122", nil
	})

	for i := 0; i < 3; i++ {
		annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))
	}
	if calls != 1 {
		t.Fatalf("el kernel de una release publicada no cambia: %d lecturas", calls)
	}
}

func TestCachedTargetKernelDoesNotPinAFailure(t *testing.T) {
	// A network blip must not freeze the card on "unknown" until the daemon
	// restarts: the next load tries again.
	calls := 0
	fakeUpstream(t, "25.12.6", "qualcommax/ipq807x", indexFixture, func(string, string) (string, error) {
		calls++
		if calls == 1 {
			return "", errors.New("dial tcp: timeout")
		}
		return "6.12.122", nil
	})

	first := annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))
	if first.FixState != KernelCVEFixUnknown {
		t.Fatalf("el primer intento falla: %+v", first)
	}
	second := annotateFixRelease(context.Background(), cveFindingsFor("6.12.112"))
	if second.FixState != KernelCVEFixNamed {
		t.Fatalf("el segundo intento debe volver a preguntar: %+v", second)
	}
}
