package open

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

func TestSetupCommand(t *testing.T) {
	command := SetupCommand([]string{"claude", "codex"})
	for _, want := range []string{
		"set -euo pipefail",
		"sudo tee " + ClientPath,
		"sudo chmod 755 " + ClientPath,
		".claude/skills/" + SkillName + "/SKILL.md",
		".codex/skills/" + SkillName + "/SKILL.md",
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("SetupCommand() missing %q:\n%s", want, command)
		}
	}
	if strings.Contains(SetupCommand(nil), "SKILL.md") {
		t.Fatal("SetupCommand() should not install the skill without an agent")
	}
	// The skill says of the viewer what annone says of itself.
	for _, want := range []string{"> A file viewer where a person can point at a place in a file", "| `pdf` |"} {
		if !strings.Contains(skill, want) {
			t.Fatalf("the skill lacks %q:\n%s", want, skill)
		}
	}
	if strings.Contains(skill, "{{") {
		t.Fatalf("the skill has a place left unfilled:\n%s", skill)
	}
	rendered := gateway.AtPort(clientScript)
	if !strings.Contains(rendered, "http://127.0.0.1:61001") || strings.Contains(rendered, "__ISOTTY_") {
		t.Fatalf("rendered client script not substituted:\n%s", rendered)
	}
}

// `isotty-open reviews` in the VM reads the comments the sync carried over,
// names the place of each, tells when the file changed since, and leaves
// resolved ones out unless asked.
func TestClientListsTheReviewsOfTheWorkspace(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	workspace := t.TempDir()
	for name, content := range map[string]string{
		"docs/report.md": "# Report\n\nIntro.\n\nAll good.\n",
		"figs/plot.png":  "png",
		"paper.pdf":      "pdf",
		".isotty/reviews/docs/report.md.jsonl": `{"id":"a1","at":"2026-11-08T10:00:00Z","anchor":{"lines":[3,3]},"body":"Is it, though?\nShow the numbers.","file_sha256":"sha256:old","resolved":false}` + "\n" +
			`{"id":"a2","at":"2026-11-08T10:01:00Z","anchor":{},"body":"Nice report.","file_sha256":"sha256:old","resolved":true}` + "\n",
		".isotty/reviews/paper.pdf.jsonl":     `{"id":"c1","at":"2026-11-08T10:03:00Z","anchor":{"page":3,"rect":[0.4,0.2,0.3,0.05],"quote":"the main result"},"body":"Cite the source.","file_sha256":"sha256:y","resolved":false}` + "\n",
		".isotty/reviews/figs/plot.png.jsonl": `{"id":"b1","at":"2026-11-08T10:02:00Z","anchor":{"point":[0.25,0.5]},"body":"What is this spike?","file_sha256":"sha256:x","resolved":false}` + "\n",
		"work.ipynb":                          "{}",
		".isotty/reviews/work.ipynb.jsonl": `{"id":"d1","at":"2026-11-08T10:04:00Z","anchor":{"cell":3,"part":"source","lines":[2,2]},"body":"Why 2?","file_sha256":"sha256:z","resolved":false}` + "\n" +
			`{"id":"d2","at":"2026-11-08T10:05:00Z","anchor":{"cell":3,"part":"output","output":1,"lines":[4,5]},"body":"Not what I expected.","file_sha256":"sha256:z","resolved":false}` + "\n" +
			`{"id":"d3","at":"2026-11-08T10:06:00Z","anchor":{"cell":3,"part":"output","output":2},"body":"Label the axes.","file_sha256":"sha256:z","resolved":false}` + "\n",
		// What the human wrote by hand: on a file they also commented on,
		// and on one they did not.
		".isotty/handwriting/figs/plot.png.jsonl":  `{"id":"e1","at":"2026-11-08T10:07:00Z","file_sha256":"sha256:x"}` + "\n",
		".isotty/handwriting/figs/plot.png/e1.jpg": "jpeg",
		"sketch.md": "# Sketch\n",
		".isotty/handwriting/sketch.md.jsonl": `{"id":"f1","at":"2026-11-08T10:08:00Z","file_sha256":"sha256:a3fc5b2be80ba5b0fd4b9d0f9a3d8d5c3d3a4b5b0f3b0a2f8c7f1c0a5b0a0000"}` + "\n" +
			`{"id":"f2","at":"2026-11-08T10:09:00Z","file_sha256":"sha256:w"}` + "\n",
		".isotty/handwriting/sketch.md/f1.jpg": "jpeg",
		".isotty/handwriting/sketch.md/f2.jpg": "jpeg",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(workspace, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(t.TempDir(), "isotty-open")
	if err := os.WriteFile(script, []byte(gateway.AtPort(clientScript)), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		cmd := exec.Command("python3", append([]string{script, "reviews"}, args...)...)
		cmd.Dir = filepath.Join(workspace, "docs")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("reviews %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	out := run()
	for _, want := range []string{
		"docs/report.md\n",
		"  L3  2026-11-08T10:00:00Z  [file changed since]\n",
		"    Is it, though?\n    Show the numbers.\n",
		"figs/plot.png\n",
		"  (25%, 50%)  2026-11-08T10:02:00Z  [file changed since]\n    What is this spike?\n",
		"paper.pdf\n",
		`  page 3 area (40%, 20%) 30%x5%  2026-11-08T10:03:00Z  "the main result"  [file changed since]` + "\n    Cite the source.\n",
		"work.ipynb\n",
		"  cell 3 L2  2026-11-08T10:04:00Z  [file changed since]\n    Why 2?\n",
		"  cell 3 output 1 L4-5  2026-11-08T10:05:00Z  [file changed since]\n    Not what I expected.\n",
		"  cell 3 output 2  2026-11-08T10:06:00Z  [file changed since]\n    Label the axes.\n",
		// What was written by hand is listed with its file, as the picture
		// to read.
		"  written by hand  2026-11-08T10:07:00Z  [file changed since]\n    " + filepath.Join(workspace, ".isotty", "handwriting", "figs", "plot.png", "e1.jpg") + "\n",
		"sketch.md\n  written by hand  2026-11-08T10:08:00Z  [file changed since]\n    " + filepath.Join(workspace, ".isotty", "handwriting", "sketch.md", "f1.jpg") + "\n",
		"6 comments; 3 pictures written by hand; 1 resolved not shown (--all shows them)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("reviews lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Nice report.") {
		t.Fatalf("a resolved comment was shown:\n%s", out)
	}
	if out := run("--all", filepath.Join(workspace, "docs", "report.md")); !strings.Contains(out, "  whole file  2026-11-08T10:01:00Z  [resolved; file changed since]\n    Nice report.") || strings.Contains(out, "plot.png") {
		t.Fatalf("reviews --all of one file:\n%s", out)
	}
}
