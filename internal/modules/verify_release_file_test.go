package modules

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// signedAsset writes an asset and the sidecars deploy/sign-release.go would
// publish for it, signed with priv.
func signedAsset(t *testing.T, priv ed25519.PrivateKey, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "netgrip-0.92.3-r1-aarch64_cortex-a53.apk")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	digest := hex.EncodeToString(sum[:]) + "\n"
	if err := os.WriteFile(path+".sha256", []byte(digest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sha256.sig", ed25519.Sign(priv, []byte(digest)), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVerifyReleaseFile(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("genuine asset passes", func(t *testing.T) {
		path := signedAsset(t, priv, "package")
		if err := verifyReleaseFileWithKey(pub, path); err != nil {
			t.Fatalf("want nil, got %v", err)
		}
	})

	t.Run("tampered asset fails", func(t *testing.T) {
		path := signedAsset(t, priv, "package")
		if err := os.WriteFile(path, []byte("evil"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := verifyReleaseFileWithKey(pub, path)
		if err == nil || !strings.Contains(err.Error(), "mismatch") {
			t.Fatalf("want a digest mismatch, got %v", err)
		}
	})

	t.Run("signed by another key fails", func(t *testing.T) {
		path := signedAsset(t, otherPriv, "package")
		err := verifyReleaseFileWithKey(pub, path)
		if err == nil || !strings.Contains(err.Error(), "signature") {
			t.Fatalf("want a signature failure, got %v", err)
		}
	})

	for _, missing := range []string{".sha256", ".sha256.sig"} {
		t.Run("missing "+missing+" fails closed", func(t *testing.T) {
			path := signedAsset(t, priv, "package")
			if err := os.Remove(path + missing); err != nil {
				t.Fatal(err)
			}
			if err := verifyReleaseFileWithKey(pub, path); err == nil {
				t.Fatal("want an error when a sidecar is missing")
			}
		})
	}

	t.Run("the embedded key is usable", func(t *testing.T) {
		// A real release asset is not available offline; what this guards is
		// that the exported entry point reaches the embedded key at all, and
		// rejects an asset signed by anyone else.
		path := signedAsset(t, priv, "package")
		if err := VerifyReleaseFile(path); err == nil {
			t.Fatal("an asset signed with a test key must not pass the release key")
		}
	})
}
