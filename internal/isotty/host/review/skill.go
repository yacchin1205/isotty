package review

import (
	_ "embed"
	"strings"
)

//go:embed assets/waiting.md
var waiting string

// skillMark stands in a relay's skill for how to wait for the human's
// review, which is the same for every relay that asks for one.
const skillMark = "__ISOTTY_REVIEW_WAITING__"

// RenderSkill puts into a relay's skill how the agent waits for the
// human's review.
func RenderSkill(skill string) string {
	return strings.ReplaceAll(skill, skillMark, strings.TrimSpace(waiting))
}
