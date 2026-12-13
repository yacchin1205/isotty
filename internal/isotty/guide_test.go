package isotty

import (
	"regexp"
	"strings"
	"testing"

	readme "github.com/yazawa/isotty"
	"github.com/yazawa/isotty/internal/isotty/host/guide"
)

// The agents are given the README and the usage as they are, so what they
// tell the human is what this isotty does.
func TestGuideGivesTheAgentsTheReadmeAndTheUsage(t *testing.T) {
	usage := usageText()
	if !strings.Contains(usage, "isotty [--debug] up ") || !strings.Contains(readme.Text, "## Quick Start") {
		t.Fatalf("usage:\n%s", usage)
	}
	command := guide.SetupCommand([]string{"claude"}, readme.Text, usage)
	for _, want := range []string{guide.ReadmePath, guide.UsagePath, `"$HOME"/.claude/skills/isotty/SKILL.md`} {
		if !strings.Contains(command, want) {
			t.Errorf("the setup lacks %s", want)
		}
	}
	skill := guide.Skill()
	if !strings.Contains(skill, guide.ReadmePath) || !strings.Contains(skill, guide.UsagePath) || strings.Contains(skill, "__ISOTTY") {
		t.Fatalf("skill:\n%s", skill)
	}
}

// The skill says how to read the README and the usage, and names no
// command itself: a command written there would be a second account of
// how isotty is used, to keep true beside the README.
func TestGuideSkillNamesNoCommand(t *testing.T) {
	commands := map[string]bool{}
	for _, m := range regexp.MustCompile(`isotty \[--debug\] ([a-z-]+)`).FindAllStringSubmatch(usageText(), -1) {
		commands[m[1]] = true
	}
	if len(commands) < 10 {
		t.Fatalf("commands of the usage: %v", commands)
	}
	for _, m := range regexp.MustCompile("isotty ([a-z-]+)").FindAllStringSubmatch(guide.Skill(), -1) {
		if commands[m[1]] {
			t.Errorf("the skill names the command `isotty %s`; the README and the usage are where commands are told", m[1])
		}
	}
}
