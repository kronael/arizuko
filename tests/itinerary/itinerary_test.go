// Package itinerary runs the Python tests of the itinerary skill's tools.
package itinerary

import (
	"os/exec"
	"testing"
)

func TestItineraryTools(t *testing.T) {
	// -B: an untracked __pycache__ under ant/skills fails make check-skills.
	out, err := exec.Command("python3", "-B", "-m", "unittest", "discover", "-p", "test_*.py").CombinedOutput()
	if err != nil {
		t.Fatalf("itinerary tool tests: %v\n%s", err, out)
	}
}
