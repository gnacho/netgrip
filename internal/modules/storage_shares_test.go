package modules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// fakeStorageUCI puts a uci on PATH that keeps state for one config, in the
// format of `uci show`: the committed file and, next to it, a staged copy. It
// returns a reader for each, so a test asserts the end state and not the calls.
func fakeStorageUCI(t *testing.T, config, initial string) (committed, staged func() string) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, config)
	if err := os.WriteFile(file, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
F='` + file + `'; S="$F.staged"
[ "$1" = -q ] && shift
view() { if [ -f "$S" ]; then cat "$S"; else cat "$F"; fi; }
stage() { view > "$S.new"; mv "$S.new" "$S"; }
missing() { echo 'uci: Entry not found' >&2; exit 1; }
key="${2%%=*}"; val="${2#*=}"
case "$1" in
  show|export) view ;;
  get) view | grep -q "^$key=" || missing
       view | sed -n "s/^$key=//p" | tr -d "'" ;;
  set) case "$key" in *.*.*) view | grep -q "^${key%.*}=" || missing; val="'$val'" ;; esac
       stage; { grep -v "^$key=" "$S"; echo "$key=$val"; } > "$S.new"; mv "$S.new" "$S" ;;
  add_list) stage; echo "$key='$val'" >> "$S" ;;
  delete) view | grep -q "^$key=" || missing
          stage; grep -v "^$key[.=]" "$S" > "$S.new"; mv "$S.new" "$S" ;;
  commit) if [ -f "$S" ]; then mv "$S" "$F"; fi ;;
  revert) rm -f "$S" ;;
  import) cat > "$F" ;;
  *) echo "uci: unknown command $1" >&2; exit 1 ;;
esac
`
	for name, body := range map[string]string{"uci": script, "pidof": "#!/bin/sh\nexit 1\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	read := func(path string) func() string {
		return func() string {
			b, _ := os.ReadFile(path)
			return string(b)
		}
	}
	return read(file), read(file + ".staged")
}

// shareNames reads, from the ops, the section and the share name of each path.
func shareNames(ops []executor.Op) map[string][2]string {
	name := map[string]string{}
	out := map[string][2]string{}
	for _, op := range ops {
		if op.Kind != "uci_set" {
			continue
		}
		if sec, ok := strings.CutSuffix(op.Args[0], ".name"); ok {
			name[sec] = op.Args[1]
		}
		if sec, ok := strings.CutSuffix(op.Args[0], ".path"); ok {
			out[op.Args[1]] = [2]string{strings.TrimPrefix(sec, "samba4."), name[sec]}
		}
	}
	return out
}

func TestSambaShareOpsUniqueNames(t *testing.T) {
	fakeStorageUCI(t, "samba4", "")
	for _, tc := range []struct {
		name  string
		paths []string
		want  map[string][2]string
	}{
		{"same folder name on two disks", []string{"/mnt/sda1/Media", "/mnt/sdb1/Media"}, map[string][2]string{
			"/mnt/sda1/Media": {"netgrip_media", "Media"},
			"/mnt/sdb1/Media": {"netgrip_media_2", "Media_2"},
		}},
		{"only the case differs", []string{"/mnt/sda1/Media", "/mnt/sda1/media"}, map[string][2]string{
			"/mnt/sda1/Media": {"netgrip_media", "Media"},
			"/mnt/sda1/media": {"netgrip_media_2", "media_2"},
		}},
		{"only the punctuation differs", []string{"/mnt/sda1/My.Docs", "/mnt/sda1/my_docs"}, map[string][2]string{
			"/mnt/sda1/My.Docs": {"netgrip_my_docs", "My.Docs"},
			"/mnt/sda1/my_docs": {"netgrip_my_docs_2", "my_docs_2"},
		}},
		{"the suffix is another folder's name", []string{"/mnt/a/Media", "/mnt/b/Media", "/mnt/c/Media", "/mnt/a/media_2"}, map[string][2]string{
			"/mnt/a/Media":   {"netgrip_media", "Media"},
			"/mnt/b/Media":   {"netgrip_media_3", "Media_3"},
			"/mnt/c/Media":   {"netgrip_media_4", "Media_4"},
			"/mnt/a/media_2": {"netgrip_media_2", "media_2"},
		}},
		{"the same folder twice is one share", []string{"/mnt/sda1/Media", "/mnt/sda1/Media"}, map[string][2]string{
			"/mnt/sda1/Media": {"netgrip_media", "Media"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shareNames(mustOps(t)(sambaShareOps(tc.paths))); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("shares = %v\nwant     %v", got, tc.want)
			}
		})
	}
}

// Without repeats the names are the ones already in use on the network: a
// change here renames the shares people have mapped.
func TestSambaShareOpsKeepsPlainNames(t *testing.T) {
	fakeStorageUCI(t, "samba4", "")
	got := shareNames(mustOps(t)(sambaShareOps([]string{
		"/mnt/sda", "/mnt/sda/Music", "/mnt/sda1/My.Docs", "/mnt/sda1/tv-shows", "/mnt/sda1/Media_2", "/mnt/sda1/_x_", "/mnt/sda1/...",
	})))
	want := map[string][2]string{
		"/mnt/sda":           {"netgrip_sda", "sda"},
		"/mnt/sda/Music":     {"netgrip_music", "Music"},
		"/mnt/sda1/My.Docs":  {"netgrip_my_docs", "My.Docs"},
		"/mnt/sda1/tv-shows": {"netgrip_tv_shows", "tv-shows"},
		"/mnt/sda1/Media_2":  {"netgrip_media_2", "Media_2"},
		"/mnt/sda1/_x_":      {"netgrip_x", "_x_"},
		"/mnt/sda1/...":      {"netgrip_share", "..."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("shares = %v\nwant     %v", got, want)
	}
}

// A share with a suffix is listed like any other, and saving a list without it
// removes it.
func TestSambaSuffixedShareReadsBackAndGoes(t *testing.T) {
	committed, _ := fakeStorageUCI(t, "samba4", "samba4.byhand=sambashare\nsamba4.byhand.path='/mnt/hand'\n")
	save := func(paths ...string) {
		t.Helper()
		ops := mustOps(t)(sambaShareOps(paths))
		if err := executor.Apply(ops[:len(ops)-1], nil); err != nil { // all but the restart
			t.Fatal(err)
		}
		if got := storageServicePaths("samba4"); !reflect.DeepEqual(got, paths) {
			t.Fatalf("storageServicePaths = %v, want %v", got, paths)
		}
	}
	save("/mnt/sda1/Media", "/mnt/sdb1/Media")
	save("/mnt/sda1/Media")
	if got := committed(); strings.Contains(got, "netgrip_media_2") || !strings.Contains(got, "samba4.byhand.path='/mnt/hand'") {
		t.Fatalf("only the suffixed share should be gone:\n%s", got)
	}
}

// saveSambaShares saves the list and reads the config back: section and share
// name of each folder. Everything runs but the restart.
func saveSambaShares(t *testing.T, paths ...string) map[string][2]string {
	t.Helper()
	ops := mustOps(t)(sambaShareOps(paths))
	if err := executor.Apply(ops[:len(ops)-1], nil); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]string{}
	for _, sec := range sambaNetgripSections() {
		got[uciGet("samba4."+sec+".path")] = [2]string{sec, uciGet("samba4." + sec + ".name")}
	}
	return got
}

// oldSambaShare is a share the way the panel has always written it.
func oldSambaShare(section, name, path string) string {
	s := "samba4." + section
	return s + "=sambashare\n" + s + ".name='" + name + "'\n" + s + ".path='" + path + "'\n" +
		s + ".browseable='yes'\n" + s + ".guest_ok='yes'\n" + s + ".read_only='no'\n" +
		s + ".create_mask='0666'\n" + s + ".dir_mask='0777'\n"
}

// The page sends a folder that is unticked and ticked again at the end of the
// list. The shares are writable, so a name that moves to the other disk sends
// the files of whoever had it mapped there.
func TestSambaShareNamesDoNotMove(t *testing.T) {
	const a, b = "/mnt/sda1/Media", "/mnt/sdb1/Media"
	first, second := [2]string{"netgrip_media", "Media"}, [2]string{"netgrip_media_2", "Media_2"}
	fakeStorageUCI(t, "samba4", "")
	for i, step := range []struct {
		paths []string
		want  map[string][2]string
	}{
		{[]string{a}, map[string][2]string{a: first}},
		{[]string{a, b}, map[string][2]string{a: first, b: second}},
		{[]string{b}, map[string][2]string{b: second}},
		{[]string{b, a}, map[string][2]string{a: first, b: second}},
		{[]string{b, a}, map[string][2]string{a: first, b: second}},
		{[]string{a, b}, map[string][2]string{a: first, b: second}},
	} {
		if got := saveSambaShares(t, step.paths...); !reflect.DeepEqual(got, step.want) {
			t.Errorf("step %d, %v: shares = %v\nwant %v", i+1, step.paths, got, step.want)
		}
	}
}

// Three folders with one name coming and going: a share that stays keeps its
// name and no two shares have the same one.
func TestSambaShareNamesWithThreeFolders(t *testing.T) {
	const a, b, c = "/mnt/a/Media", "/mnt/b/media", "/mnt/c/Media"
	fakeStorageUCI(t, "samba4", "")
	before := map[string][2]string{}
	for _, paths := range [][]string{
		{c, a, b}, {b, c}, {b, a}, {a, c, b}, {c}, {b, c, a}, {a, b}, {c, b, a}, {b}, {a, b, c},
	} {
		got := saveSambaShares(t, paths...)
		if len(got) != len(paths) {
			t.Errorf("%v: %d shares: %v", paths, len(got), got)
		}
		names := map[string]string{}
		for path, share := range got {
			if old, ok := before[path]; ok && old != share {
				t.Errorf("%v: %s was %v and is now %v", paths, path, old, share)
			}
			key := strings.ToLower(share[1])
			if other, dup := names[key]; dup {
				t.Errorf("%v: %s and %s are both %q", paths, path, other, share[1])
			}
			names[key] = path
		}
		before = got
	}
}

// Saving the same list over a config from an earlier version writes the same
// config, also when a hand-made share already had the name.
func TestSambaShareOpsKeepsOldConfig(t *testing.T) {
	before := "samba4.byhand=sambashare\nsamba4.byhand.name='Media'\nsamba4.byhand.path='/mnt/hand'\n" +
		oldSambaShare("netgrip_my_docs", "My.Docs", "/mnt/sda1/My.Docs") +
		oldSambaShare("netgrip_media", "Media", "/mnt/sdb1/Media") +
		oldSambaShare("netgrip_media_2", "Media_2", "/mnt/sda1/Media_2")
	committed, staged := fakeStorageUCI(t, "samba4", before)
	saveSambaShares(t, storageServicePaths("samba4")...)
	if committed() != before || staged() != "" {
		t.Errorf("committed:\n%s\nwant:\n%s\nstaged:\n%s", committed(), before, staged())
	}
}

// smbd serves one of two shares with the same name, so a new folder must not
// take the name of a share made by hand, in whatever case it is written.
func TestSambaShareOpsAvoidsHandMadeNames(t *testing.T) {
	hand := "samba4.films=sambashare\nsamba4.films.name='MEDIA'\nsamba4.films.path='/mnt/hand'\n" +
		"samba4.@sambashare[1]=sambashare\nsamba4.@sambashare[1].name='Media_2'\nsamba4.@sambashare[1].path='/mnt/anon'\n"
	committed, _ := fakeStorageUCI(t, "samba4", hand)
	want := map[string][2]string{
		"/mnt/sda1/Media": {"netgrip_media_3", "Media_3"},
		"/mnt/sda1/Music": {"netgrip_music", "Music"},
	}
	for range 2 {
		if got := saveSambaShares(t, "/mnt/sda1/Media", "/mnt/sda1/Music"); !reflect.DeepEqual(got, want) {
			t.Errorf("shares = %v\nwant     %v", got, want)
		}
	}
	if !strings.HasPrefix(committed(), hand) {
		t.Errorf("hand-made shares changed:\n%s", committed())
	}
}

// A share of the panel renamed by hand keeps that name, unless it is one the
// executor rejects or another share already has.
func TestSambaShareOpsKeepsEditedNames(t *testing.T) {
	fakeStorageUCI(t, "samba4", oldSambaShare("netgrip_media", "Family films", "/mnt/a/Media")+
		oldSambaShare("netgrip_music", "family FILMS", "/mnt/a/Music")+
		oldSambaShare("netgrip_docs", "a;b", "/mnt/a/Docs")+
		oldSambaShare("netgrip_tv", "", "/mnt/a/tv")+
		oldSambaShare("netgrip_photos", "Pho\rtos", "/mnt/a/Photos"))
	want := map[string][2]string{
		"/mnt/a/Media":  {"netgrip_media", "Family films"},
		"/mnt/a/Music":  {"netgrip_music", "Music"},
		"/mnt/a/Docs":   {"netgrip_docs", "Docs"},
		"/mnt/a/tv":     {"netgrip_tv", "tv"},
		"/mnt/a/Photos": {"netgrip_photos", "Photos"},
		"/mnt/b/Media":  {"netgrip_media_2", "Media_2"},
	}
	if got := saveSambaShares(t, "/mnt/b/Media", "/mnt/a/Media", "/mnt/a/Music", "/mnt/a/Docs", "/mnt/a/tv", "/mnt/a/Photos"); !reflect.DeepEqual(got, want) {
		t.Errorf("shares = %v\nwant     %v", got, want)
	}
}

func TestSambaShareOpsSameFolderTwice(t *testing.T) {
	const a, b = "/mnt/sda1/Media", "/mnt/sdb1/Media"
	fakeStorageUCI(t, "samba4", "")
	want := map[string][2]string{a: {"netgrip_media", "Media"}, b: {"netgrip_media_2", "Media_2"}}
	for _, paths := range [][]string{{a, b, a, b}, {b, b, a, a}} {
		if got := saveSambaShares(t, paths...); !reflect.DeepEqual(got, want) {
			t.Errorf("%v: shares = %v\nwant %v", paths, got, want)
		}
	}
	if got := saveSambaShares(t, b, b); !reflect.DeepEqual(got, map[string][2]string{b: want[b]}) {
		t.Errorf("shares = %v, want only %s with its name", got, b)
	}
}

// mustOps fails the test when the ops could not be planned.
func mustOps(t *testing.T) func([]executor.Op, error) []executor.Op {
	return func(ops []executor.Op, err error) []executor.Op {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return ops
	}
}
