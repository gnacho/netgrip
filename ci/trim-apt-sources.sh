#!/bin/sh
# Drops the apt sources the runner image ships and nothing here installs from.
#
# `apt-get update` fails as a whole when a single source answers badly, so any
# job that reaches apt - directly or through `playwright install --with-deps` -
# depends on repositories it never reads a package from. On 21 Dec 2026 the
# Microsoft prod repo, which the image adds for dotnet and Edge, answered 403
# and failed the smoke job of a PR that only deleted translations (#1379):
#
#   Err:6 https://packages.microsoft.com/ubuntu/24.04/prod noble InRelease
#     403  Forbidden [IP: 13.107.213.70 443]
#   E: The repository '...' is no longer signed.
#   Failed to install browsers
#
# Only sources we never install from are dropped, and the ones that stay are
# printed, so a change in the runner image shows up in the log instead of
# quietly widening what this removes. Finding nothing to drop is a pass: the
# point is that the job no longer depends on them, not that they are there.
set -eu

dir="${APT_SOURCES_DIR:-/etc/apt/sources.list.d}"
# sudo on a runner, nothing when the directory is already writable, which is
# how this gets exercised locally against a copy.
sudo=""
[ -w "$dir" ] || sudo="sudo"

if [ ! -d "$dir" ]; then
  echo "no $dir, nothing to trim"
  exit 0
fi

dropped=0
for pattern in 'microsoft*.list' 'microsoft*.sources'; do
  for file in "$dir"/$pattern; do
    [ -e "$file" ] || continue
    $sudo rm -f "$file"
    echo "dropped $(basename "$file")"
    dropped=$((dropped + 1))
  done
done

echo "sources dropped: $dropped"

left=""
for file in "$dir"/*; do
  [ -e "$file" ] || continue
  left="$left $(basename "$file")"
done
echo "sources left:$left"
