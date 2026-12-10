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
	"github.com/zricethezav/gitleaks/v8/detect"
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
	nameMark   = "[name]"
	hiddenMark = "[hidden]"
)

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

func NewFilter() (*Filter, error) {
	t, err := tokenizer.New(ipa.Dict(), tokenizer.OmitBosEos())
	if err != nil {
		return nil, fmt.Errorf("load the morphological dictionary: %w", err)
	}
	secrets, err := detect.NewDetectorDefaultConfig()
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
	text, done = replace(text, done, f.contacts(text))
	text, done = replace(text, done, f.secretHits(text))
	text, done = replace(text, done, f.names(text))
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

// secretHits finds every place of each secret gitleaks reports; a secret
// reported more than once is looked for once.
func (f *Filter) secretHits(text string) []hit {
	var found []hit
	seen := map[string]bool{}
	for _, finding := range f.secrets.DetectString(text) {
		if seen[finding.Secret] {
			continue
		}
		seen[finding.Secret] = true
		for from := 0; ; {
			i := strings.Index(text[from:], finding.Secret)
			if finding.Secret == "" || i < 0 {
				break
			}
			found = append(found, hit{from + i, from + i + len(finding.Secret), "secret"})
			from += i + len(finding.Secret)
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

var markOf = map[string]string{"email": emailMark, "phone": phoneMark, "secret": secretMark, "name": nameMark, "hidden": hiddenMark}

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
	sort.Slice(found, func(i, j int) bool { return found[i].start < found[j].start })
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
