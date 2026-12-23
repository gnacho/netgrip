package modules

import (
	"crypto/ed25519"
	"fmt"
	"os"
)

// VerifyReleaseFile checks a downloaded release asset against the two
// sidecars the release workflow publishes beside it (deploy/sign-release.go):
// <path>.sha256 holds the hex digest and <path>.sha256.sig its ed25519
// signature, made with the key whose public half is embedded in this binary.
//
// It is the same check the self-update runs before installing (#561), exposed
// for the shell helpers that install packages on their own: the heal script
// reinstalls a release .apk/.ipk after an attended sysupgrade, and until #1478
// it handed whatever it downloaded straight to the package manager.
//
// Fail-closed: a missing sidecar is an error, never a pass.
func VerifyReleaseFile(path string) error {
	pub, err := releasePubKey()
	if err != nil {
		return err
	}
	return verifyReleaseFileWithKey(pub, path)
}

func verifyReleaseFileWithKey(pub ed25519.PublicKey, path string) error {
	digest, err := os.ReadFile(path + ".sha256")
	if err != nil {
		return fmt.Errorf("read digest: %w", err)
	}
	sig, err := os.ReadFile(path + ".sha256.sig")
	if err != nil {
		return fmt.Errorf("read signature: %w", err)
	}
	return verifyDigestWithKey(pub, path, digest, sig)
}
