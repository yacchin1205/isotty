package isotty

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// pagerAction is what the human chose in the pager.
type pagerAction int

const (
	pagerQuit pagerAction = iota
	pagerApprove
	pagerWithhold
	pagerHide
)

// markPattern finds what the filter put in an answer, which the pager
// shows in reverse video so that the human sees what was hidden and, by
// what is not, what was not.
var markPattern = regexp.MustCompile(`\[(?:name|email|phone|secret|hidden)\]|Person-[0-9a-f]{6}|\bMe\b`)

// row is one screen line: its runes and which of them are marks. A dim
// row is one the human need not read.
type row struct {
	runes []rune
	mark  []bool
	dim   bool
}

// fold lays the text out as layout does, with the known lines dim. A run
// of them that holds more than one line that says something is a single
// row telling how many they are, unless open.
func fold(text string, known []bool, open bool, columns int) []row {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	var rows []row
	dim := func(text string) {
		for _, r := range layout(text, columns) {
			r.dim = true
			rows = append(rows, r)
		}
	}
	for i := 0; i < len(lines); {
		if i >= len(known) || !known[i] {
			rows = append(rows, layout(lines[i], columns)...)
			i++
			continue
		}
		end, said := i, 0
		for ; end < len(lines) && end < len(known) && known[end]; end++ {
			if strings.TrimSpace(lines[end]) != "" {
				said++
			}
		}
		if said > 1 && !open {
			dim(fmt.Sprintf("--- %d lines approved before or shown above; o shows them ---", end-i))
		} else {
			for _, line := range lines[i:end] {
				dim(line)
			}
		}
		i = end
	}
	return rows
}

// layout wraps the text to the screen width, counting East Asian wide
// characters as two columns, and keeps the marks.
func layout(text string, columns int) []row {
	if columns < 10 {
		columns = 10
	}
	var rows []row
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		line = visible(strings.ReplaceAll(line, "\t", "    "))
		runes := []rune(line)
		marked := make([]bool, len(runes))
		for _, loc := range markPattern.FindAllStringIndex(line, -1) {
			start := utf8.RuneCountInString(line[:loc[0]])
			end := start + utf8.RuneCountInString(line[loc[0]:loc[1]])
			for i := start; i < end; i++ {
				marked[i] = true
			}
		}
		current := row{}
		used := 0
		for i, r := range runes {
			w := runeWidth(r)
			if used+w > columns {
				rows = append(rows, current)
				current, used = row{}, 0
			}
			current.runes = append(current.runes, r)
			current.mark = append(current.mark, marked[i])
			used += w
		}
		rows = append(rows, current)
	}
	return rows
}

// visible shows the characters a terminal would act on instead of
// printing: the control characters, C0, DEL and C1, as control pictures or
// their code, and the overrides of the text's direction as their code.
// Mail is written by anyone, and in the human's terminal in raw mode they
// could move the cursor, hide text, or have the terminal answer with
// characters the pager would read as keys.
func visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20:
			b.WriteRune(0x2400 + r)
		case r == 0x7f:
			b.WriteRune(0x2421)
		case r >= 0x80 && r <= 0x9f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func runeWidth(r rune) int {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	if r < 0x20 {
		return 0
	}
	return 1
}

func (r row) String() string {
	return string(r.runes)
}

// pager shows one answer for review and reads the human's keys, less-like:
// j k Space b g G and the arrows to move, /word to search, :word to hide a
// word, o to show the known lines or fold them again, a to approve, r to
// withhold, q to leave it waiting.
type pager struct {
	keys *bufio.Reader
	out  io.Writer
	size func() (columns, lines int)
	open bool
}

// show runs until the human chooses; top is the first row shown, kept
// across a hide so the human stays where they were.
func (p *pager) show(title, text string, known []bool, top int) (pagerAction, string, int, error) {
	message := ""
	search := ""
	for {
		columns, lines := p.size()
		rows := fold(text, known, p.open, columns)
		body := lines - 1
		if body < 1 {
			body = 1
		}
		maxTop := len(rows) - body
		if maxTop < 0 {
			maxTop = 0
		}
		top = min(max(top, 0), maxTop)
		p.draw(rows, top, body, columns, title, message)
		message = ""
		key, err := p.key()
		if err != nil {
			return pagerQuit, "", top, err
		}
		switch key {
		case "q", "\x03":
			return pagerQuit, "", top, nil
		case "a":
			return pagerApprove, "", top, nil
		case "r":
			return pagerWithhold, "", top, nil
		case "j", "\r", "\x1b[B":
			top++
		case "k", "\x1b[A":
			top--
		case " ", "f", "\x1b[6~":
			top += body
		case "b", "\x1b[5~":
			top -= body
		case "g":
			top = 0
		case "G":
			top = maxTop
		case "o":
			p.open = !p.open
		case ":":
			word, ok, err := p.prompt(":", columns, lines)
			if err != nil {
				return pagerQuit, "", top, err
			}
			if ok && strings.TrimSpace(word) != "" {
				return pagerHide, word, top, nil
			}
		case "/":
			word, ok, err := p.prompt("/", columns, lines)
			if err != nil {
				return pagerQuit, "", top, err
			}
			if ok && word != "" {
				search = word
				// A search is for the whole answer, the folded lines too.
				if !p.open {
					p.open = true
					rows, top = fold(text, known, true, columns), -1
				}
			}
			fallthrough
		case "n":
			if search == "" {
				continue
			}
			found := -1
			for i := top + 1; i < len(rows); i++ {
				if strings.Contains(strings.ToLower(rows[i].String()), strings.ToLower(search)) {
					found = i
					break
				}
			}
			if found < 0 {
				message = "not found: " + search
			} else {
				top = found
			}
		}
	}
}

func (p *pager) draw(rows []row, top, body, columns int, title, message string) {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	for i := top; i < top+body; i++ {
		if i < len(rows) {
			if rows[i].dim {
				b.WriteString("\x1b[2m")
			}
			inMark := false
			for j, r := range rows[i].runes {
				if rows[i].mark[j] != inMark {
					inMark = rows[i].mark[j]
					if inMark {
						b.WriteString("\x1b[7m")
					} else {
						b.WriteString("\x1b[27m")
					}
				}
				b.WriteRune(r)
			}
			if inMark {
				b.WriteString("\x1b[27m")
			}
			if rows[i].dim {
				b.WriteString("\x1b[22m")
			}
		} else {
			b.WriteString("~")
		}
		b.WriteString("\r\n")
	}
	end := min(top+body, len(rows))
	status := fmt.Sprintf("%s  %d-%d/%d  a:approve r:withhold :hide o:known /search q:later", title, top+1, end, len(rows))
	if message != "" {
		status = message + "  " + status
	}
	b.WriteString("\x1b[7m" + clip(visible(status), columns) + "\x1b[0m")
	fmt.Fprint(p.out, b.String())
}

func clip(s string, columns int) string {
	used := 0
	for i, r := range s {
		used += runeWidth(r)
		if used > columns {
			return s[:i]
		}
	}
	return s
}

// key reads one key: a character, or an escape sequence for an arrow or a
// page key. Escape alone, with nothing after it already sent, is a key of
// its own. A string the terminal sends of itself, DCS, OSC, APC, PM or
// SOS, is read to its end and dropped, so that no part of it is taken for
// a key.
func (p *pager) key() (string, error) {
	r, _, err := p.keys.ReadRune()
	if err != nil {
		return "", err
	}
	if r != 0x1b {
		return string(r), nil
	}
	if p.keys.Buffered() == 0 {
		return "\x1b", nil
	}
	next, _, err := p.keys.ReadRune()
	if err != nil {
		return "\x1b", nil
	}
	switch next {
	case 'P', ']', '_', '^', 'X':
		return "", p.dropString()
	case 'O':
		final, _, err := p.keys.ReadRune()
		if err != nil {
			return "", nil
		}
		return "\x1bO" + string(final), nil
	case '[':
		seq := "\x1b["
		for {
			c, _, err := p.keys.ReadRune()
			if err != nil {
				return "", nil
			}
			seq += string(c)
			if c >= 0x40 && c <= 0x7e {
				return seq, nil
			}
		}
	}
	return "", nil
}

// dropString reads a terminal string to its end, BEL or ESC \.
func (p *pager) dropString() error {
	for {
		r, _, err := p.keys.ReadRune()
		if err != nil {
			return nil
		}
		switch r {
		case 0x07:
			return nil
		case 0x1b:
			if p.keys.Buffered() == 0 {
				return nil
			}
			if r, _, err := p.keys.ReadRune(); err != nil || r == '\\' {
				return nil
			}
		}
	}
}

// prompt reads a line on the status line; Esc or Ctrl-C cancels it.
// askPort asks the human, on approving a forward, for the port on this
// host: a number that free says is free, or nothing for a free one the
// daemon picks. Escape goes back to the request.
func (p *pager) askPort(free func(port int) error) (string, bool, error) {
	lead := "Port on this host (Enter for a free one): "
	for {
		columns, lines := p.size()
		input, ok, err := p.prompt(lead, columns, lines)
		if err != nil || !ok {
			return "", false, err
		}
		input = strings.TrimSpace(input)
		if input == "" {
			return "", true, nil
		}
		port, err := strconv.Atoi(input)
		switch {
		case err != nil || port < 1 || port > 65535:
			lead = input + " is not a port; port (Enter for a free one): "
		case free(port) != nil:
			lead = input + " is in use here; port (Enter for a free one): "
		default:
			return input, true, nil
		}
	}
}

func (p *pager) prompt(lead string, columns, lines int) (string, bool, error) {
	var input []rune
	for {
		fmt.Fprintf(p.out, "\x1b[%d;1H\x1b[2K%s", lines, clip(visible(lead+string(input)), columns))
		key, err := p.key()
		if err != nil {
			return "", false, err
		}
		switch key {
		case "\r", "\n":
			return string(input), true, nil
		case "\x1b", "\x03":
			return "", false, nil
		case "\x7f", "\x08":
			if len(input) > 0 {
				input = input[:len(input)-1]
			}
		default:
			// A sequence, or nothing the terminal sent of itself.
			if r := []rune(key); len(r) == 1 && r[0] >= 0x20 {
				input = append(input, r[0])
			}
		}
	}
}
