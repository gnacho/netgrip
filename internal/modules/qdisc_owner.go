package modules

import (
	"fmt"
	"regexp"
	"strings"
)

// Who put a queue on a device. The kernel gives the queues it creates itself
// the handle "0:", whatever their kind (noqueue, mq, fq_codel...). One added
// with tc always has another: the one asked for, or 8001: and up. So the
// handle tells a factory queue from one somebody set, and only the first kind
// can be replaced without losing anything: deleting ours brings it back.

// isFilterHook reports whether a `tc qdisc show` line is the ingress or
// clsact hook, which holds filters and queues nothing.
func isFilterHook(fields []string) bool {
	return fields[1] == "ingress" || fields[1] == "clsact"
}

// qdiscLines returns the fields of each queue in a `tc qdisc show dev <dev>`,
// hooks aside.
func qdiscLines(show string) [][]string {
	var lines [][]string
	for _, line := range strings.Split(show, "\n") {
		if f := strings.Fields(line); len(f) >= 4 && f[0] == "qdisc" && !isFilterHook(f) {
			lines = append(lines, f)
		}
	}
	return lines
}

// rootQdisc returns the fields of the root queue, nil without one.
func rootQdisc(show string) []string {
	for _, f := range qdiscLines(show) {
		for _, word := range f[3:] {
			if word == "root" {
				return f
			}
		}
	}
	return nil
}

// factoryRoot reports whether every queue of the device is one the kernel put
// there. An mq with a child set by hand is not: the child would be lost. A
// noqueue holds nothing, so its handle does not matter.
func factoryRoot(show string) bool {
	root := rootQdisc(show)
	if root == nil {
		return false
	}
	if root[1] == "noqueue" {
		return true
	}
	for _, f := range qdiscLines(show) {
		if f[2] != "0:" {
			return false
		}
	}
	return true
}

// tc prints back the burst and the latency rounded: 32k at 9.9 Gbit/s reads
// "32709b". netgrip-restore-rules has the same two patterns.
var (
	reEgressBurst = regexp.MustCompile(`^32(Kb|[0-9][0-9][0-9]b)`)
	reEgressLat   = regexp.MustCompile(`^(99|100)([.][0-9]+)?ms$`)
)

// ourEgressRoot reports whether the root queue is the upload limit of
// applyRatePort: a tbf with its handle, burst and latency.
func ourEgressRoot(show string) bool {
	root := rootQdisc(show)
	if root == nil || root[1] != "tbf" || root[2] != "1:" {
		return false
	}
	burst, lat := false, false
	for i := 3; i+1 < len(root); i++ {
		switch root[i] {
		case "burst":
			burst = reEgressBurst.MatchString(root[i+1])
		case "lat":
			lat = reEgressLat.MatchString(root[i+1])
		}
	}
	return burst && lat
}

// foreignRootError says which queue is in the way.
func foreignRootError(dev, show string) error {
	root := rootQdisc(show)
	if root == nil {
		return fmt.Errorf("cannot read the traffic queue of %s", dev)
	}
	return fmt.Errorf("%s already has a traffic queue that NetGrip did not set (%s %s): remove it first", dev, root[1], root[2])
}
