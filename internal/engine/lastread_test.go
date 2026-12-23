package engine

import (
	"testing"
	"time"
)

// TestLastRead verifies the last read is the newest run that worked in any
// scope, whatever failed since, and unknown when no run has a time.
func TestLastRead(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 21, 18, 2, 0, 0, time.UTC)
	tests := []struct {
		Inv  Invocations
		Want time.Time
	}{{  // Test 0: Nothing recorded.
	}, { // Test 1: Recorded before runs kept times.
		Inv: Invocations{"git": {"repo:a": {Flags: []string{"x"}}}},
	}, { // Test 2: A later failed try does not count.
		Inv: Invocations{"git": {"repo:a": {RanAt: at, AttemptedAt: at.Add(time.Hour), Error: "gone"}}}, Want: at,
	}, { // Test 3: The newest scope of any source wins.
		Inv: Invocations{
			"git":   {"repo:a": {RanAt: at.Add(-time.Hour)}, "repo:b": {RanAt: at}},
			"slack": {"": {RanAt: at.Add(-time.Minute)}},
		}, Want: at,
	}}
	for testNum, test := range tests {
		if got := test.Inv.LastRead(); !got.Equal(test.Want) {
			t.Errorf("test %d: LastRead() = %v, want %v", testNum, got, test.Want)
		}
	}
}
