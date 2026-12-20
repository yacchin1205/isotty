package review

import (
	"strings"
	"testing"
)

// The agent is told to come back for the human's decision within the time
// it is kept, which is the queue's own.
func TestSkillTellsHowLongADecisionIsKept(t *testing.T) {
	rendered := RenderSkill("Reads wait.\n\n" + skillMark + "\n\nMore.")
	if strings.Contains(rendered, "__ISOTTY_") || !strings.HasPrefix(rendered, "Reads wait.\n\nTell the human") || !strings.HasSuffix(rendered, "instead.\n\nMore.") {
		t.Fatalf("rendered:\n%s", rendered)
	}
	if Life.Minutes() != 10 || strings.Count(strings.Join(strings.Fields(waiting), " "), "10 minutes") != 4 {
		t.Fatalf("the skill tells of 10 minutes, and the queue keeps a decision for %s", Life)
	}
}
