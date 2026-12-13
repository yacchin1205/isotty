package isotty

import (
	"slices"
	"testing"
)

// The steps the user waits for come first in the table, so that an up can
// stop there and let them in; Spec/Acts.lean checks which they are.
func TestStepsTheUserWaitsForComeFirst(t *testing.T) {
	steps := upSteps()
	rest := restFrom(steps)
	if rest == 0 || rest == len(steps) {
		t.Fatalf("the rest starts at %d of %d", rest, len(steps))
	}
	for i, step := range steps {
		if step.first != (i < rest && step.kind != kindPrepare) {
			t.Errorf("%q at %d: first = %v, and the rest starts at %d", step.label, i, step.first, rest)
		}
	}
	// What the agent is told is pending is the rest, by the steps' names.
	names := pending(&upEnv{cfg: Config{}}, steps, rest)
	for _, want := range []string{"apt", "guide", "runtime", "mutagen"} {
		if !slices.Contains(names, want) {
			t.Errorf("pending lacks %q: %v", want, names)
		}
	}
	for _, not := range []string{"idle", "sync", "wake", "auditd", "github", "opeco", "open"} {
		if slices.Contains(names, not) {
			t.Errorf("pending holds %q: %v", not, names)
		}
	}
}
