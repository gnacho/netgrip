#!/bin/sh
# Checks trim-apt-sources.sh against a copy of a source list, since the thing
# it must not do - take a source with it that we do install from - is invisible
# until the day it happens on a release job.
set -eu

here="$(dirname "$0")"
fail=0

check() {
  if [ "$2" = "$3" ]; then
    echo "ok   $1"
  else
    echo "FAIL $1: expected [$3], got [$2]"
    fail=1
  fi
}

# Globs rather than ls, so a name shellcheck would worry about cannot throw
# the count off.
count() {
  n=0
  for f in "$@"; do
    [ -e "$f" ] && n=$((n + 1))
  done
  echo "$n"
}

names() {
  out=""
  for f in "$1"/*; do
    [ -e "$f" ] && out="$out $(basename "$f")"
  done
  echo "${out# }"
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# A list shaped like the runner's: the two Microsoft files, plus sources we do
# install from and must survive.
dir="$work/sources.list.d"
mkdir -p "$dir"
for f in microsoft-prod.list microsoft-prod.sources github_git-core-ubuntu-ppa-noble.list ubuntu.sources; do
  echo "deb https://example.invalid/$f noble main" >"$dir/$f"
done

out="$(APT_SOURCES_DIR="$dir" sh "$here/trim-apt-sources.sh")"
check "drops both Microsoft files" "$(echo "$out" | grep -c '^dropped ')" "2"
check "says how many went" "$(echo "$out" | grep '^sources dropped:')" "sources dropped: 2"
check "the Microsoft list is gone" "$(count "$dir"/microsoft*)" "0"
check "everything else stays" "$(names "$dir")" "github_git-core-ubuntu-ppa-noble.list ubuntu.sources"

# Running twice must be a pass, not an error: the job is fine either way, and a
# failure here would be a broken gate on a day the image ships no such source.
out="$(APT_SOURCES_DIR="$dir" sh "$here/trim-apt-sources.sh")"
check "a second run is a pass" "$(echo "$out" | grep '^sources dropped:')" "sources dropped: 0"

out="$(APT_SOURCES_DIR="$work/absent" sh "$here/trim-apt-sources.sh")"
check "a missing directory is a pass" "$(echo "$out" | head -n1)" "no $work/absent, nothing to trim"

# A name that merely contains the word must not match: the glob is anchored at
# the start on purpose.
echo x >"$dir/not-microsoft-really.list"
APT_SOURCES_DIR="$dir" sh "$here/trim-apt-sources.sh" >/dev/null
check "only matches at the start of the name" "$(count "$dir"/not-microsoft*)" "1"

[ "$fail" = 0 ] || exit 1
echo "all checks passed"
