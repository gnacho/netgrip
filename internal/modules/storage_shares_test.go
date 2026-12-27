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
			if got := shareNames(sambaShareOps(tc.paths, true)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("shares = %v\nwant     %v", got, tc.want)
			}
		})
	}
}

// Without repeats the names are the ones already in use on the network: a
// change here renames the shares people have mapped.
func TestSambaShareOpsKeepsPlainNames(t *testing.T) {
	fakeStorageUCI(t, "samba4", "")
	got := shareNames(sambaShareOps([]string{
		"/mnt/sda", "/mnt/sda/Music", "/mnt/sda1/My.Docs", "/mnt/sda1/tv-shows", "/mnt/sda1/Media_2", "/mnt/sda1/_x_", "/mnt/sda1/...",
	}, true))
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
		ops := sambaShareOps(paths, true)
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
