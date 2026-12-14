// Package redact hides contact details, secrets and people's names in the
// text the host relays into the VM, and turns PDFs and images into text
// for it to read. The Redmine and Gmail relays share it; see
// docs/REDMINE.md and docs/GMAIL.md.
package redact

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ikawaha/kagome-dict/ipa"
	"github.com/ikawaha/kagome/v2/tokenizer"
	"github.com/spf13/viper"
	"github.com/zricethezav/gitleaks/v8/config"
	"github.com/zricethezav/gitleaks/v8/detect"
	gitleaksregexp "github.com/zricethezav/gitleaks/v8/regexp"
)

var (
	emailPattern = regexp.MustCompile(`[\w.+-]+@[\w-]+(?:\.[\w-]+)+`)
	// Japanese phone numbers as people write them: three groups split by
	// hyphens, spaces or parentheses (03-1234-5678, 090 1234 5678,
	// 090(1234)5678, (03)1234-5678), ten or eleven digits without
	// separators (0312345678, 09012345678), or the +81 form. The digits
	// around a match are checked by hand, since RE2 has no look-around.
	phonePattern = regexp.MustCompile(
		`\(0\d{1,4}\)[-－ ]?\d{1,4}[-－ ]\d{3,4}` +
			`|0\d{1,4}(?:[-－ ]\(?|\()\d{1,4}(?:\)[-－ ]?|[-－ ])\d{3,4}` +
			`|0\d{9,10}` +
			`|\+81[-－ ]?(?:\(0\))?\d{1,4}[-－ ]?\d{1,4}[-－ ]?\d{3,4}`)
)

// What the filter puts in place of what it hides.
const (
	emailMark  = "[email]"
	phoneMark  = "[phone]"
	secretMark = "[secret]"
	ipMark     = "[ip]"
	domainMark = "[domain]"
	nameMark   = "[name]"
	hiddenMark = "[hidden]"
)

// The rules isotty adds to gitleaks' own: where a machine is and what it
// is called, which the text of a host's files, an issue or a mail gives
// away beside the secrets. As in nblibram's filter.
const (
	ipRule     = "ipv4-address"
	domainRule = "domain-name"
)

func builtinRules() []config.Rule {
	return []config.Rule{
		{
			RuleID:      ipRule,
			Description: "Detects IPv4 addresses",
			Regex:       gitleaksregexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`),
			Allowlists: []*config.Allowlist{{Regexes: []*gitleaksregexp.Regexp{
				gitleaksregexp.MustCompile(`^127\.`),
				gitleaksregexp.MustCompile(`^0\.0\.0\.0$`),
			}}},
		},
		{
			RuleID:      domainRule,
			Description: "Detects domain names",
			// The groups do not capture: gitleaks takes the first capture
			// group as the secret, a fragment of the name.
			Regex: gitleaksregexp.MustCompile(`[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*\.(?:com|org|net|jp|io|dev|local|internal)\b`),
		},
	}
}

// GitleaksConfigPath is the host's own gitleaks configuration, whose rules
// are added to gitleaks' default ones when the file is there.
func GitleaksConfigPath(homeDir string) string {
	return filepath.Join(homeDir, "gitleaks.toml")
}

// newDetector makes gitleaks' detector of its default rules, the rules of
// the file at configPath when there is one, and isotty's own. A file that
// cannot be read or parsed is an error: without its rules the filter would
// let through what the human meant it to hide.
func newDetector(configPath string) (*detect.Detector, error) {
	v := viper.New()
	v.SetConfigType("toml")
	if err := v.ReadConfig(strings.NewReader(config.DefaultConfig)); err != nil {
		return nil, err
	}
	if _, err := os.Stat(configPath); err == nil {
		v.SetConfigFile(configPath)
		if err := v.MergeInConfig(); err != nil {
			return nil, fmt.Errorf("read %s: %w", configPath, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", configPath, err)
	}
	var vc config.ViperConfig
	if err := v.Unmarshal(&vc); err != nil {
		return nil, fmt.Errorf("parse the gitleaks rules: %w", err)
	}
	cfg, err := vc.Translate()
	if err != nil {
		return nil, fmt.Errorf("parse the gitleaks rules: %w", err)
	}
	for _, rule := range builtinRules() {
		if _, exists := cfg.Rules[rule.RuleID]; exists {
			continue
		}
		cfg.Rules[rule.RuleID] = rule
		cfg.OrderedRules = append(cfg.OrderedRules, rule.RuleID)
	}
	return detect.NewDetector(cfg), nil
}

// Mark is one replacement in what the VM receives: the field, as a JSON
// path or a name the caller gives, and the characters of the replacement in its filtered text.
type Mark struct {
	Field string `json:"field"`
	Start int    `json:"start"`
	End   int    `json:"end"`
	Kind  string `json:"kind"`
}

// Addresses are the e-mail addresses in the text, in its order.
func Addresses(text string) []string {
	return emailPattern.FindAllString(text, -1)
}

// Filter hides contact details and secrets by pattern and the names
// morphological analysis finds in text.
type Filter struct {
	tokenizer *tokenizer.Tokenizer
	secrets   *detect.Detector
}

// NewFilter makes the filter of a host: gitleaksConfig is the host's own
// gitleaks configuration, GitleaksConfigPath, which need not be there.
func NewFilter(gitleaksConfig string) (*Filter, error) {
	t, err := tokenizer.New(ipa.Dict(), tokenizer.OmitBosEos())
	if err != nil {
		return nil, fmt.Errorf("load the morphological dictionary: %w", err)
	}
	secrets, err := newDetector(gitleaksConfig)
	if err != nil {
		return nil, fmt.Errorf("load the gitleaks rules: %w", err)
	}
	return &Filter{tokenizer: t, secrets: secrets}, nil
}

// saltSize is the length of the salt pseudonyms are keyed with.
const saltSize = 32

// LoadSalt reads a project's salt, making one the first time. With it, a
// pseudonym leads back to the person, so it stays on the host.
func LoadSalt(path string) ([]byte, error) {
	salt, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		salt = make([]byte, saltSize)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create %s: %w", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, salt, 0o600); err != nil {
			return nil, err
		}
		return salt, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(salt) != saltSize {
		return nil, fmt.Errorf("%s holds %d bytes, not a salt of %d", path, len(salt), saltSize)
	}
	return salt, nil
}

// hit is a range of the text, in bytes, and what is there.
type hit struct {
	start, end int
	kind       string
}

// Text filters one text: contact details and secrets by pattern first,
// then the names morphological analysis finds. The marks have no field.
func (f *Filter) Text(text string) (string, []Mark) {
	return f.TextHiding(text, nil)
}

// TextHiding filters one text as Text does, after hiding the words the
// human listed, wherever they appear, Latin letters in any case: they are
// what the filter itself missed.
func (f *Filter) TextHiding(text string, hidden []string) (string, []Mark) {
	var done []hit
	text, done = replace(text, done, listedHits(text, hidden))
	text, done = replace(text, done, f.contacts(plain(text)))
	text, done = replace(text, done, f.secretHits(plain(text)))
	text, done = replace(text, done, f.names(plain(text)))
	// done is in the text's order, so one walk counts the characters.
	marks := make([]Mark, len(done))
	pos, chars := 0, 0
	for i, h := range done {
		chars += utf8.RuneCountInString(text[pos:h.start])
		start := chars
		chars += utf8.RuneCountInString(text[h.start:h.end])
		pos = h.end
		marks[i] = Mark{Start: start, End: chars, Kind: h.kind}
	}
	return text, marks
}

// ansiEscape matches ANSI CSI sequences, such as the colours of a
// program's output kept in a log.
var ansiEscape = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)

// plain is the text to look for things in: with each ANSI sequence blanked
// to its own length, so that "\x1b[0;33m10.0.0.1" has a word boundary
// before the address and what is found is at the same place in text.
func plain(text string) string {
	return ansiEscape.ReplaceAllStringFunc(text, func(m string) string { return strings.Repeat(" ", len(m)) })
}

func (f *Filter) contacts(text string) []hit {
	var found []hit
	for _, loc := range emailPattern.FindAllStringIndex(text, -1) {
		found = append(found, hit{loc[0], loc[1], "email"})
	}
	for _, loc := range phonePattern.FindAllStringIndex(text, -1) {
		if !digitBefore(text, loc[0]) && !digitAfter(text, loc[1]) {
			found = append(found, hit{loc[0], loc[1], "phone"})
		}
	}
	return found
}

func digitBefore(text string, i int) bool {
	return i > 0 && text[i-1] >= '0' && text[i-1] <= '9'
}

func digitAfter(text string, i int) bool {
	return i < len(text) && text[i] >= '0' && text[i] <= '9'
}

// kindOf is what a finding of a gitleaks rule is marked as.
func kindOf(ruleID string) string {
	switch ruleID {
	case ipRule:
		return "ip"
	case domainRule:
		return "domain"
	}
	return "secret"
}

// secretHits finds every place of each secret gitleaks reports; a secret
// reported more than once is looked for once, and the longer ones first,
// so that 192.168.0.100 is not found as 192.168.0.1 with a 00 after it.
func (f *Filter) secretHits(text string) []hit {
	type secret struct{ value, kind string }
	var secrets []secret
	seen := map[string]bool{}
	for _, finding := range f.secrets.DetectString(text) {
		if finding.Secret == "" || seen[finding.Secret] {
			continue
		}
		seen[finding.Secret] = true
		secrets = append(secrets, secret{finding.Secret, kindOf(finding.RuleID)})
	}
	sort.SliceStable(secrets, func(i, j int) bool { return len(secrets[i].value) > len(secrets[j].value) })
	var found []hit
	for _, s := range secrets {
		for from := 0; ; {
			i := strings.Index(text[from:], s.value)
			if i < 0 {
				break
			}
			found = append(found, hit{from + i, from + i + len(s.value), s.kind})
			from += i + len(s.value)
		}
	}
	return found
}

// names finds the words the IPA dictionary tags as person names.
func (f *Filter) names(text string) []hit {
	var found []hit
	for _, token := range f.tokenizer.Tokenize(text) {
		pos := token.POS()
		if len(pos) > 2 && pos[0] == "名詞" && pos[1] == "固有名詞" && pos[2] == "人名" {
			found = append(found, hit{token.Position, token.Position + len(token.Surface), "name"})
		}
	}
	return found
}

var markOf = map[string]string{"email": emailMark, "phone": phoneMark, "secret": secretMark, "ip": ipMark, "domain": domainMark, "name": nameMark, "hidden": hiddenMark}

// listedHits finds the listed words, the longest first where two overlap.
func listedHits(text string, words []string) []hit {
	if len(words) == 0 {
		return nil
	}
	sorted := slices.Clone(words)
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
	quoted := make([]string, len(sorted))
	for i, w := range sorted {
		quoted[i] = regexp.QuoteMeta(w)
	}
	var found []hit
	for _, loc := range regexp.MustCompile(`(?i)`+strings.Join(quoted, "|")).FindAllStringIndex(text, -1) {
		found = append(found, hit{loc[0], loc[1], "hidden"})
	}
	return found
}

// replace puts each kind's mark in place of the new hits that touch
// neither an earlier replacement nor each other, and returns the text with
// every replacement so far, at its place in that text. done is in the
// text's order and found is sorted into it, so both are walked once.
func replace(text string, done, found []hit) (string, []hit) {
	// Of two that start together the longer is taken.
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].start != found[j].start {
			return found[i].start < found[j].start
		}
		return found[i].end > found[j].end
	})
	var out strings.Builder
	var all []hit
	last, d, next := 0, 0, 0
	for _, h := range found {
		for next < len(done) && done[next].end <= h.start {
			next++
		}
		if h.start < last || next < len(done) && done[next].start < h.end {
			continue
		}
		for ; d < len(done) && done[d].start < h.start; d++ {
			all = append(all, moved(done[d], out.Len()+done[d].start-last))
		}
		out.WriteString(text[last:h.start])
		mark := markOf[h.kind]
		all = append(all, hit{out.Len(), out.Len() + len(mark), h.kind})
		out.WriteString(mark)
		last = h.end
	}
	for ; d < len(done); d++ {
		all = append(all, moved(done[d], out.Len()+done[d].start-last))
	}
	out.WriteString(text[last:])
	return out.String(), all
}

func moved(h hit, start int) hit {
	return hit{start, start + h.end - h.start, h.kind}
}
