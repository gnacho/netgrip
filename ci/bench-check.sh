#!/bin/sh
# bench-check.sh - prove which device you are about to touch, before you
# touch it (#1228).
#
# A lab bench is a pile of routers on one switch, and their addresses come
# from DHCP: the box answering 192.168.2.1 today may not be the one that was
# there last week. Sending a `sysupgrade`, a `uci commit` or a reboot to the
# wrong one is exactly the class of mistake that does not come back.
#
# So the bench scripts call this first, and it refuses to hand over a device
# it cannot identify. Four checks, all read only:
#
#   1. the route to the address goes out the interface the inventory expects,
#      so the address is reached the way it is supposed to be;
#   2. the SSH host key matches the fingerprint recorded for that device,
#      which is the only thing that survives a DHCP reshuffle;
#   3. the device on the other end of that key reports the model the
#      inventory recorded;
#   4. it reports the target it is supposed to run.
#
# A device it cannot vouch for is a refusal, not a warning: exit non-zero and
# say what was expected and what was found.
#
# Usage:
#   ci/bench-check.sh <alias> [--inventory FILE]
#
# Inventory (default ci/bench-devices.conf) is one pipe-separated row per
# device:
#
#   alias|address|hostkey|model|target|iface
#
# Only alias and address are required. An empty field is a check that is not
# made; a filled one that disagrees is a refusal. Rows starting with # are
# comments.
#
# Exit codes:
#   0  identified
#   1  usage, inventory or tooling problem
#   2  SSH host key does not match the inventory
#   3  device reports a different model or target
#   4  route to the address goes out a different interface

set -eu

prog="bench-check"

die() {
	code=$1
	shift
	printf '%s: %s\n' "$prog" "$*" >&2
	exit "$code"
}

usage() {
	sed -n '2,46p' "$0" | sed 's/^# \{0,1\}//'
}

alias_name=""
inventory=""
while [ "$#" -gt 0 ]; do
	case "$1" in
		-h | --help)
			usage
			exit 0
			;;
		--inventory)
			[ "$#" -ge 2 ] || die 1 "--inventory needs a file"
			inventory=$2
			shift 2
			;;
		-*)
			die 1 "unknown option: $1"
			;;
		*)
			[ -z "$alias_name" ] || die 1 "only one device at a time"
			alias_name=$1
			shift
			;;
	esac
done

[ -n "$alias_name" ] || {
	usage >&2
	exit 1
}

here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
: "${inventory:=$here/bench-devices.conf}"

[ -f "$inventory" ] || die 1 "inventory not found: $inventory"

# Look the alias up. Reading the whole file instead of grepping for the alias
# keeps a commented row from matching, and a duplicate row is an error rather
# than last-one-wins: two rows for one alias means the inventory is wrong.
address=""
hostkey=""
want_model=""
want_target=""
want_iface=""
found=0
while IFS='|' read -r row_alias row_address row_hostkey row_model row_target row_iface; do
	case "$row_alias" in
		'' | '#'*) continue ;;
	esac
	[ "$row_alias" = "$alias_name" ] || continue
	found=$((found + 1))
	address=$row_address
	hostkey=$row_hostkey
	want_model=$row_model
	want_target=$row_target
	want_iface=$row_iface
done <"$inventory"

case "$found" in
	0) die 1 "device '$alias_name' is not in $inventory" ;;
	1) ;;
	*) die 1 "device '$alias_name' appears $found times in $inventory" ;;
esac

[ -n "$address" ] || die 1 "device '$alias_name' has no address in $inventory"

# 1. Route. This is the cheapest check and the one that catches a device that
# took the address over: a lab router reached through the house uplink is not
# on the bench link any more.
iface_actual=""
if command -v ip >/dev/null 2>&1; then
	iface_actual=$(ip route get "$address" 2>/dev/null | sed -n 's/.* dev \([^ ]*\).*/\1/p' | head -n1) || iface_actual=""
fi
if [ -n "$want_iface" ] && [ "$iface_actual" != "$want_iface" ]; then
	die 4 "route to $address goes out '${iface_actual:-unknown}', inventory expects '$want_iface'"
fi

# 2. Host key. ssh-keyscan reads the key without authenticating, so this
# settles identity before any login is attempted.
command -v ssh-keyscan >/dev/null 2>&1 || die 1 "ssh-keyscan not found"
command -v ssh-keygen >/dev/null 2>&1 || die 1 "ssh-keygen not found"

scanned=$(ssh-keyscan -T 10 -t ed25519 "$address" 2>/dev/null) || scanned=""
[ -n "$scanned" ] || die 1 "no SSH host key from $address (is the device up and on this bench?)"

key_material=$(printf '%s\n' "$scanned" | awk '{print $2" "$3}' | sort -u | head -n1)
[ -n "$key_material" ] || die 1 "could not read the key ssh-keyscan returned for $address"

fp_actual=$(printf '%s\n' "$key_material" | ssh-keygen -lf - -E sha256 2>/dev/null | awk '{print $2}') || fp_actual=""
[ -n "$fp_actual" ] || die 1 "could not compute the host key fingerprint for $address"

strip_sha256() {
	printf '%s' "$1" | sed 's/^SHA256://'
}

if [ -n "$hostkey" ]; then
	want_bare=$(strip_sha256 "$hostkey")
	got_bare=$(strip_sha256 "$fp_actual")
	if [ "$want_bare" != "$got_bare" ]; then
		die 2 "host key of $address is SHA256:$got_bare, inventory expects SHA256:$want_bare"
	fi
fi

# 3 and 4. Ask the device to describe itself, over the key just verified. The
# scanned key goes into a throwaway known_hosts so StrictHostKeyChecking=yes
# is checked against exactly the fingerprint verified above, not against
# whatever happens to be in ~/.ssh/known_hosts.
tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT INT TERM
printf '%s\n' "$scanned" | awk -v host="$address" '{print host" "$2" "$3}' >"$tmpdir/known_hosts"

remote_user=${BENCH_USER:-root}

# Read the board description the same way `netgrip doctor` does, and keep the
# command read only: this runs on a device nobody has vouched for yet.
read_board() {
	ssh \
		-o "UserKnownHostsFile=$tmpdir/known_hosts" \
		-o StrictHostKeyChecking=yes \
		-o BatchMode=yes \
		-o ConnectTimeout=10 \
		"$remote_user@$address" \
		'ubus call system board 2>/dev/null | jsonfilter -e @.model -e @.release.target -e @.release.description 2>/dev/null'
}

board=$(read_board 2>/dev/null) ||
	die 1 "could not read the system board from $address over SSH"

got_model=$(printf '%s\n' "$board" | sed -n '1p')
got_target=$(printf '%s\n' "$board" | sed -n '2p')
got_release=$(printf '%s\n' "$board" | sed -n '3p')

if [ -n "$want_model" ] && [ "$got_model" != "$want_model" ]; then
	die 3 "$address reports model '$got_model', inventory expects '$want_model'"
fi
if [ -n "$want_target" ] && [ "$got_target" != "$want_target" ]; then
	die 3 "$address reports target '$got_target', inventory expects '$want_target'"
fi

# One line, fixed order, so it can be pasted into a report or diffed against
# the next run. Empty fields print as 'unknown' rather than vanishing.
printf 'device=%s host=%s iface=%s hostkey=%s model=%s target=%s release=%s bench=ok\n' \
	"$alias_name" \
	"$address" \
	"${iface_actual:-unknown}" \
	"${fp_actual:-unknown}" \
	"${got_model:-unknown}" \
	"${got_target:-unknown}" \
	"${got_release:-unknown}"
