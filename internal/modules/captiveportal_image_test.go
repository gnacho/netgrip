package modules

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// imageFixture points the image dir, the extension file, the web root and the
// probe at a temp dir and returns whether the portal is active.
func imageFixture(t *testing.T, active bool) {
	t.Helper()
	dir := t.TempDir()
	oldDir, oldExt, oldRoot, oldProbe := cpImageDir, cpImageExt, cpWebRoot, cpProbe
	cpImageDir = filepath.Join(dir, "images")
	cpImageExt = filepath.Join(dir, "nds_image_ext")
	cpWebRoot = filepath.Join(dir, "htdocs")
	cpProbe = func() *CaptivePortalProbe {
		return &CaptivePortalProbe{Applicable: true, Installed: true, Active: active, Title: "Casa", Message: "Hola"}
	}
	t.Cleanup(func() {
		cpImageDir, cpImageExt, cpWebRoot, cpProbe = oldDir, oldExt, oldRoot, oldProbe
	})
	for _, d := range []string{cpImageDir, cpWebRoot} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func imageB64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// A failure while writing the splash page used to leave the new logo and its
// extension in place with the old page pointing to the old image (#1679).
func TestSetCaptivePortalImageRollsBackWhenSplashFails(t *testing.T) {
	imageFixture(t, true)
	logo := filepath.Join(cpImageDir, "logo.png")
	splash := filepath.Join(cpWebRoot, "splash.html")
	if err := os.WriteFile(logo, []byte("old-logo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cpImageExt, []byte("png\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(splash, []byte("old-page"), 0o444); err != nil {
		t.Fatal(err)
	}

	_, err := SetCaptivePortalImage(CaptivePortalImage{DataBase64: imageB64("new-logo"), Ext: "jpg"})
	if err == nil {
		t.Fatal("the page was read-only and the upload reported no error")
	}

	if got, _ := os.ReadFile(cpImageExt); strings.TrimSpace(string(got)) != "png" {
		t.Errorf("extension = %q, want png put back", got)
	}
	if got, _ := os.ReadFile(logo); string(got) != "old-logo" {
		t.Errorf("logo.png = %q, want the old logo", got)
	}
	if _, err := os.Stat(filepath.Join(cpImageDir, "logo.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("logo.jpg was left behind: %v", err)
	}
	if got, _ := os.ReadFile(splash); string(got) != "old-page" {
		t.Errorf("splash.html = %q, want the old page", got)
	}
}

// A failure on the extension file left the new logo next to the old
// extension, so the portal asked for an image that was not there (#1679).
func TestSetCaptivePortalImageRollsBackWhenExtensionFails(t *testing.T) {
	imageFixture(t, false)
	logo := filepath.Join(cpImageDir, "logo.png")
	if err := os.WriteFile(logo, []byte("old-logo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cpImageExt, []byte("png\n"), 0o444); err != nil {
		t.Fatal(err)
	}

	_, err := SetCaptivePortalImage(CaptivePortalImage{DataBase64: imageB64("new-logo"), Ext: "jpg"})
	if err == nil {
		t.Fatal("the extension file was read-only and the upload reported no error")
	}

	if got, _ := os.ReadFile(cpImageExt); strings.TrimSpace(string(got)) != "png" {
		t.Errorf("extension = %q, want png", got)
	}
	if got, _ := os.ReadFile(logo); string(got) != "old-logo" {
		t.Errorf("logo.png = %q, want the old logo", got)
	}
	if _, err := os.Stat(filepath.Join(cpImageDir, "logo.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("logo.jpg was left behind: %v", err)
	}
}
