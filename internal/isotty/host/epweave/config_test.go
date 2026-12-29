package epweave

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectConfigRoundTrip(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	if _, enabled, err := File.Load(dir); err != nil || enabled {
		t.Fatalf("File.Load() = enabled %v, err %v; want disabled", enabled, err)
	}

	if err := File.Save(dir, "abc", home, ProjectConfig{Prefixes: []string{"isotty", "common"}}); err != nil {
		t.Fatalf("File.Save() error = %v", err)
	}
	cfg, enabled, err := File.Load(dir)
	if err != nil || !enabled {
		t.Fatalf("File.Load() = enabled %v, err %v", enabled, err)
	}
	if strings.Join(cfg.TitlePrefixes(), ",") != "common/,isotty/" {
		t.Fatalf("cfg = %#v", cfg)
	}

	if err := File.Disable(dir, "abc", home); err != nil {
		t.Fatalf("File.Disable() error = %v", err)
	}
	if err := File.Disable(dir, "abc", home); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("second File.Disable() error = %v", err)
	}
}

func TestParseProjectConfig(t *testing.T) {
	// The file before a project could have several prefixes.
	cfg, err := File.Parse([]byte("prefix: demo\n"))
	if err != nil || strings.Join(cfg.Prefixes, ",") != "demo" {
		t.Fatalf("File.Parse() = %#v, %v", cfg, err)
	}
	cfg, err = File.Parse([]byte("prefixes: [demo, common]\n"))
	if err != nil || strings.Join(cfg.Prefixes, ",") != "demo,common" {
		t.Fatalf("File.Parse() = %#v, %v", cfg, err)
	}
	for _, data := range []string{"", "prefix: ''\n", "prefix: a/b\n", "prefix: '#x'\n", "prefix: 'a b'\n", "prefix: ok\nvm_port: 61001\n",
		"prefixes: []\n", "prefixes: [a, a]\n", "prefixes: [a, 'b/c']\n", "prefix: a\nprefixes: [b]\n"} {
		if _, err := File.Parse([]byte(data)); err == nil {
			t.Fatalf("File.Parse(%q) should fail", data)
		}
	}
}

func TestLoadHostConfig(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadHostConfig(dir); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing host config error = %v", err)
	}
	path := HostConfigPath(dir)
	if err := os.WriteFile(path, []byte("url: http://localhost:9001/\nclient_id: cli\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadHostConfig(dir); err == nil || !strings.Contains(err.Error(), "client_secret") {
		t.Fatalf("incomplete host config error = %v", err)
	}
	if err := os.WriteFile(path, []byte("url: http://localhost:9001/\nclient_id: cli\nclient_secret: s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadHostConfig(dir)
	if err != nil {
		t.Fatalf("LoadHostConfig() error = %v", err)
	}
	if cfg.URL != "http://localhost:9001" {
		t.Fatalf("URL = %q", cfg.URL)
	}
	if filepath.Base(path) != "epweave.yaml" {
		t.Fatalf("path = %s", path)
	}
}

func TestMarkdownToHTML(t *testing.T) {
	got := MarkdownToHTML("# Title\n\n- a & b\n* c\n\ntext <x>\n\n### Deep\n")
	want := "<h1>Title</h1><ul><li>a &amp; b</li><li>c</li></ul><p>text &lt;x&gt;</p><h3>Deep</h3>"
	if got != want {
		t.Fatalf("MarkdownToHTML() = %s, want %s", got, want)
	}
}

func TestSetupCommand(t *testing.T) {
	command := SetupCommand(ProjectConfig{Prefixes: []string{"demo", "common"}}, []string{"claude", "codex"})
	for _, want := range []string{"set -euo pipefail", "sudo tee " + ClientPath, "sudo chmod 755 " + ClientPath, "sshd_config.d/00-isotty.conf", "systemctl reload ssh", ".claude/skills/" + SkillName + "/SKILL.md", ".codex/skills/" + SkillName + "/SKILL.md"} {
		if !strings.Contains(command, want) {
			t.Fatalf("SetupCommand() missing %q:\n%s", want, command)
		}
	}
	if strings.Contains(SetupCommand(ProjectConfig{Prefixes: []string{"demo", "common"}}, nil), "SKILL.md") {
		t.Fatal("SetupCommand() should not install the skill without an agent")
	}
	rendered := render(notesClientScript, ProjectConfig{Prefixes: []string{"demo", "common"}})
	if !strings.Contains(rendered, "http://127.0.0.1:61001/epweave") || strings.Contains(rendered, "__ISOTTY_") {
		t.Fatalf("rendered client script not substituted:\n%s", rendered)
	}
	skill := render(notesSkill, ProjectConfig{Prefixes: []string{"demo", "common"}})
	// No prefix is the first: the examples leave it open and name them all.
	if !strings.Contains(skill, "'<prefix><topic>'") || !strings.Contains(skill, "where `<prefix>` is one of\n  `demo/`, `common/`") || strings.Contains(skill, "__ISOTTY_") {
		t.Fatalf("rendered skill not substituted:\n%s", skill)
	}
}

func TestHTMLLines(t *testing.T) {
	doc := "<!DOCTYPE HTML><html><body><h1>t&#x2F;x</h1><br><br><ul class=\"bullet\"><li>a &amp; b</li><li>c</ul><h2>next</h2>#tag<br></body></html>"
	got := htmlLines(doc)
	if strings.Join(got, "|") != "t/x|a & b|c|next|#tag" {
		t.Fatalf("htmlLines() = %q", got)
	}
}
