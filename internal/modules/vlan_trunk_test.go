package modules

import "testing"

func TestPickTrunkPortChoosesTheBusiestPort(t *testing.T) {
	counts := map[string]int{"lan1": 2, "lan2": 12, "lan3": 1}
	port, n := pickTrunkPort(counts, 3)
	if port != "lan2" || n != 12 {
		t.Fatalf("port=%q n=%d", port, n)
	}
}

func TestPickTrunkPortBreaksTiesByName(t *testing.T) {
	counts := map[string]int{"lan3": 8, "lan1": 8}
	port, n := pickTrunkPort(counts, 3)
	if port != "lan1" || n != 8 {
		t.Fatalf("empate mal resuelto: %q %d", port, n)
	}
}

func TestPickTrunkPortRespectsTheThreshold(t *testing.T) {
	counts := map[string]int{"lan1": 1, "lan2": 2}
	if port, n := pickTrunkPort(counts, 3); port != "" || n != 2 {
		t.Fatalf("no deberia sugerir: %q %d", port, n)
	}
}

func TestPickTrunkPortWithoutData(t *testing.T) {
	if port, n := pickTrunkPort(map[string]int{}, 3); port != "" || n != 0 {
		t.Fatalf("sin datos: %q %d", port, n)
	}
}
