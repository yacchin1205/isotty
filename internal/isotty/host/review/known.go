package review

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// lineKey names a line by what it says, so that a line quoted in a reply,
// or indented, is the line it repeats. A line that says nothing has none.
func lineKey(line string) string {
	said := strings.TrimSpace(strings.TrimLeft(line, "> \t"))
	if said == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(said))
	return hex.EncodeToString(sum[:])
}

func (q *Queue) approvedLines() (map[string]bool, error) {
	file, err := os.Open(q.knownPath)
	if os.IsNotExist(err) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", q.knownPath, err)
	}
	defer file.Close()
	approved := map[string]bool{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		approved[scanner.Text()] = true
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", q.knownPath, err)
	}
	return approved, nil
}

// known tells of each line of the display whether the human need not read
// it: one they approved in an earlier answer, one the display holds
// already further up, or one that says nothing. said tells whether any
// line says something: a display that says nothing was approved by no one.
func (q *Queue) known(display string) (known []bool, said bool, err error) {
	seen, err := q.approvedLines()
	if err != nil {
		return nil, false, err
	}
	lines := strings.Split(display, "\n")
	known = make([]bool, len(lines))
	for i, line := range lines {
		key := lineKey(line)
		if key == "" {
			known[i] = true
			continue
		}
		known[i], said = seen[key], true
		seen[key] = true
	}
	return known, said, nil
}

// approve keeps the lines of a display the human approved.
func (q *Queue) approve(display string) error {
	approved, err := q.approvedLines()
	if err != nil {
		return err
	}
	var added strings.Builder
	for _, line := range strings.Split(display, "\n") {
		if key := lineKey(line); key != "" && !approved[key] {
			approved[key] = true
			added.WriteString(key + "\n")
		}
	}
	if err := os.MkdirAll(filepath.Dir(q.knownPath), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(q.knownPath), err)
	}
	file, err := os.OpenFile(q.knownPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("write %s: %w", q.knownPath, err)
	}
	if _, err := file.WriteString(added.String()); err != nil {
		file.Close()
		return fmt.Errorf("write %s: %w", q.knownPath, err)
	}
	return file.Close()
}

// marking has render tell which lines of its display are known.
func (q *Queue) marking(render Render) Render {
	return func(hidden []string) (Rendered, error) {
		rendered, err := render(hidden)
		if err != nil {
			return Rendered{}, err
		}
		rendered.Known, _, err = q.known(rendered.Display)
		return rendered, err
	}
}

// unread is the display as the human reads it folded: `...` stands for
// each run of known lines that says something.
func unread(display string, known []bool) string {
	lines := strings.Split(display, "\n")
	var out []string
	for i := 0; i < len(lines); {
		if !known[i] {
			out = append(out, lines[i])
			i++
			continue
		}
		end, said := i, false
		for ; end < len(lines) && known[end]; end++ {
			said = said || lineKey(lines[end]) != ""
		}
		if said {
			out = append(out, "...")
		} else {
			out = append(out, lines[i:end]...)
		}
		i = end
	}
	return strings.Join(out, "\n")
}
