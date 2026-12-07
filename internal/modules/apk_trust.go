package modules

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// apk trust: the keys apk accepts and the world file that decides which
// version of each package is installed (#1083). Both are files, so the panel
// reads them directly: no fork, and nothing to interpret between what is on
// disk and what the user sees.
//
// Writes are limited to the pins (name=version in the world). Adding or
// removing a key is deliberately out of scope here: a key is the trust anchor
// for everything else, and a wrong click there is worse than a wrong pin.
var (
	apkKeysDir   = "/etc/apk/keys"
	apkWorldPath = "/etc/apk/world"
)

// ApkKey is one trusted public key.
type ApkKey struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	// Type is the PEM header, so an RSA key and an EC key are told apart
	// without opening the file.
	Type string `json:"type,omitempty"`
}

// ApkWorldEntry is one line of the world. Version is set only when the entry
// is pinned; Tag is the repository tag the package comes from (`name@tag`).
type ApkWorldEntry struct {
	Name    string `json:"name"`
	Tag     string `json:"tag,omitempty"`
	Version string `json:"version,omitempty"`
	Pinned  bool   `json:"pinned"`
}

type ApkTrustProbe struct {
	// Applicable is false on opkg releases (24.10 and older): there is no
	// world file and no key directory, and the page says so.
	Applicable bool            `json:"applicable"`
	Keys       []ApkKey        `json:"keys"`
	World      []ApkWorldEntry `json:"world"`
	// WorldError explains why the world could not be read, if that happened.
	WorldError string `json:"world_error,omitempty"`
}

var (
	reApkName    = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]*$`)
	reApkVersion = regexp.MustCompile(`^[0-9][0-9A-Za-z.+~_-]*$`)
)

// ProbeApkTrust lists the keys and the world. Read-only.
func ProbeApkTrust() ApkTrustProbe {
	probe := ApkTrustProbe{Keys: []ApkKey{}, World: []ApkWorldEntry{}}
	entries, err := os.ReadDir(apkKeysDir)
	probe.Applicable = err == nil
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		key, err := readApkKey(filepath.Join(apkKeysDir, e.Name()))
		if err != nil {
			continue
		}
		probe.Keys = append(probe.Keys, key)
	}
	sort.Slice(probe.Keys, func(i, j int) bool { return probe.Keys[i].File < probe.Keys[j].File })
	world, err := os.ReadFile(apkWorldPath)
	if err != nil {
		probe.WorldError = err.Error()
		return probe
	}
	probe.World = parseApkWorld(string(world))
	return probe
}

func readApkKey(path string) (ApkKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ApkKey{}, err
	}
	sum := sha256.Sum256(data)
	key := ApkKey{File: filepath.Base(path), SHA256: hex.EncodeToString(sum[:])}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "-----BEGIN ") && strings.HasSuffix(line, "-----") {
			key.Type = strings.TrimSuffix(strings.TrimPrefix(line, "-----BEGIN "), "-----")
			break
		}
	}
	return key, nil
}

// parseApkWorld turns the world file into entries. Comments and blank lines
// are skipped; `!name` (a package excluded on purpose) is kept with its
// leading bang stripped and marked as not pinned, because hiding it would
// make the list disagree with the file.
func parseApkWorld(content string) []ApkWorldEntry {
	entries := []ApkWorldEntry{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "!")
		name, version, pinned := line, "", false
		if i := strings.LastIndex(line, "="); i > 0 {
			name, version, pinned = line[:i], line[i+1:], true
		}
		tag := ""
		if i := strings.LastIndex(name, "@"); i > 0 {
			name, tag = name[:i], name[i+1:]
		}
		entries = append(entries, ApkWorldEntry{Name: name, Tag: tag, Version: version, Pinned: pinned})
	}
	return entries
}

// SetApkPin pins a package to a version, or unpins it when version is empty.
// The world is rewritten atomically and kept beside itself first; the result
// is verified by re-reading the file, and restored if the write did not hold.
func SetApkPin(name, version string) (ApkTrustProbe, bool, error) {
	name = strings.TrimSpace(name)
	version = strings.TrimSpace(version)
	if !reApkName.MatchString(name) {
		return ProbeApkTrust(), false, fmt.Errorf("invalid package name %q", name)
	}
	if version != "" && !reApkVersion.MatchString(version) {
		return ProbeApkTrust(), false, fmt.Errorf("invalid version %q", version)
	}
	raw, err := os.ReadFile(apkWorldPath)
	if err != nil {
		return ProbeApkTrust(), false, fmt.Errorf("read world: %w", err)
	}
	lines := strings.Split(string(raw), "\n")
	found := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		entry := strings.TrimPrefix(trimmed, "!")
		base := entry
		if j := strings.LastIndex(base, "="); j > 0 {
			base = base[:j]
		}
		tag := ""
		if j := strings.LastIndex(base, "@"); j > 0 {
			base, tag = base[:j], base[j:]
		}
		if base != name {
			continue
		}
		found = true
		if version == "" {
			lines[i] = name + tag
		} else {
			lines[i] = name + tag + "=" + version
		}
	}
	if !found {
		return ProbeApkTrust(), false, fmt.Errorf("%s is not in the world", name)
	}
	updated := strings.Join(lines, "\n")
	backup := append([]byte(nil), raw...)
	if err := writeFileAtomic(apkWorldPath, []byte(updated)); err != nil {
		return ProbeApkTrust(), false, fmt.Errorf("write world: %w", err)
	}
	check, err := os.ReadFile(apkWorldPath)
	if err != nil || string(check) != updated {
		_ = writeFileAtomic(apkWorldPath, backup)
		return ProbeApkTrust(), true, fmt.Errorf("world did not keep the change, restored the previous file")
	}
	return ProbeApkTrust(), false, nil
}
