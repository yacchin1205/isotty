package isotty

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/term"

	"github.com/yazawa/isotty/internal/isotty/host/review"
)

// runReview shows the human, one by one, what a relay would hand this
// project's VM, and sends back their decision. See docs/REVIEW.md.
func (a *App) runReview(args []string) error {
	if len(args) != 0 {
		return errors.New("review takes no arguments; run it in the project")
	}
	projectPath, err := filepath.Abs(".")
	if err != nil {
		return fmt.Errorf("resolve current directory: %w", err)
	}
	homeDir, err := isottyHome()
	if err != nil {
		return err
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("isotty review needs a terminal")
	}
	client := reviewClient{homeDir: homeDir, project: hashProjectPath(projectPath)}
	pending, err := client.pending()
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		fmt.Fprintln(a.stdout, "Nothing waits for review in this project.")
		return nil
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	fmt.Fprint(a.stdout, "\x1b[?1049h")
	p := &pager{keys: bufio.NewReader(os.Stdin), out: a.stdout, size: func() (int, int) {
		columns, lines, err := term.GetSize(fd)
		if err != nil {
			return 80, 24
		}
		return columns, lines
	}}
	decided, reviewErr := reviewAll(client, p, pending)
	fmt.Fprint(a.stdout, "\x1b[?1049l")
	if err := term.Restore(fd, state); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, decided)
	return reviewErr
}

// reviewAll walks the waiting answers until each is decided or the human
// leaves, and says what was done.
func reviewAll(client reviewer, p *pager, pending []review.Summary) (string, error) {
	return reviewAllWith(client, p, pending, portFree)
}

// reviewAllWith is reviewAll with free telling whether a port on this host
// is free.
func reviewAllWith(client reviewer, p *pager, pending []review.Summary, free func(port int) error) (string, error) {
	approved, withheld := 0, 0
	summary := func() string {
		return fmt.Sprintf("Approved %d, withheld %d, left %d waiting.", approved, withheld, len(pending)-approved-withheld)
	}
	for i, item := range pending {
		top := 0
		for {
			rendered, err := client.show(item.ID)
			if err != nil {
				return summary(), err
			}
			title := fmt.Sprintf("[%d/%d] #%d %s", i+1, len(pending), item.ID, item.Target)
			if rendered.Note != "" {
				title += " (" + rendered.Note + ")"
			}
			action, word, at, err := p.show(title, rendered.Display, rendered.Known, top)
			if err != nil {
				return summary(), err
			}
			top = at
			switch action {
			case pagerQuit:
				return summary(), nil
			case pagerHide:
				if err := client.hide(word); err != nil {
					return summary(), err
				}
				continue
			case pagerApprove, pagerWithhold:
				answer := ""
				if action == pagerApprove && rendered.Ask == review.AskPort {
					port, ok, err := p.askPort(free)
					if err != nil {
						return summary(), err
					}
					if !ok {
						continue
					}
					answer = port
				}
				if err := client.decide(item.ID, action == pagerApprove, answer); err != nil {
					return summary(), err
				}
				if action == pagerApprove {
					approved++
				} else {
					withheld++
				}
			}
			break
		}
	}
	return summary(), nil
}

// reviewer is the daemon as review sees it.
type reviewer interface {
	show(id int) (review.Rendered, error)
	hide(word string) error
	decide(id int, approve bool, answer string) error
}

// portFree tells whether this host can listen on the port of its
// loopback, where a forward binds.
func portFree(port int) error {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	return l.Close()
}

type reviewClient struct {
	homeDir string
	project string
}

func (c reviewClient) call(method, path string, body any, out any) error {
	var in io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		in = bytes.NewReader(data)
	}
	resp, err := daemonCallBody(c.homeDir, method, path+"?project="+c.project, in)
	if err != nil {
		return fmt.Errorf("the isotty daemon is not running: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var refused struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &refused) == nil && refused.Error != "" {
			return errors.New(refused.Error)
		}
		return fmt.Errorf("the daemon answered %s", resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c reviewClient) pending() ([]review.Summary, error) {
	var out []review.Summary
	err := c.call(http.MethodGet, "/reviews", nil, &out)
	return out, err
}

func (c reviewClient) show(id int) (review.Rendered, error) {
	var out review.Rendered
	err := c.call(http.MethodGet, "/reviews/"+strconv.Itoa(id), nil, &out)
	return out, err
}

func (c reviewClient) hide(word string) error {
	return c.call(http.MethodPost, "/reviews/hide", map[string]string{"word": word}, nil)
}

func (c reviewClient) decide(id int, approve bool, answer string) error {
	return c.call(http.MethodPost, "/reviews/"+strconv.Itoa(id)+"/decide", map[string]any{"approve": approve, "answer": answer}, nil)
}
