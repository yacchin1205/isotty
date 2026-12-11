// Package forwardrequest lets the agent in the VM ask for a port of the VM
// to be forwarded to the host. The request waits for the human in
// `isotty review`, where they approve it with the port on the host, or one
// left free, or decline it; an approved forward is written to the
// project's forward.yaml and held at once. See docs/FORWARD.md.
package forwardrequest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host"
	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

// wait is how long a request is held open for the human, as a reviewed
// read is.
const wait = 10 * time.Minute

// Request is what the agent asks for.
type Request struct {
	RemotePort int    `json:"remote_port"`
	Name       string `json:"name"`
	Reason     string `json:"reason"`
}

// Forward is a forward of the project, as the VM is told of it.
type Forward struct {
	Name       string `json:"name"`
	LocalPort  int    `json:"local_port"`
	RemotePort int    `json:"remote_port"`
}

// Event is a request the human decided: approved with the port on the
// host, or declined.
type Event struct {
	Request   Request
	LocalPort int
	Result    string
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Handler serves the project's forwards and the agent's requests for more.
// The forwards are read from the host's copy of the project; reload has
// the daemon hold them again once one is added.
func Handler(projectPath string, reviews *review.Queue, reload func(), record func(Event) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, req *http.Request) {
		forwards, err := list(projectPath)
		if err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		gateway.WriteJSON(w, http.StatusOK, forwards)
	})
	mux.HandleFunc("POST /requests", func(w http.ResponseWriter, req *http.Request) {
		var r Request
		if err := json.NewDecoder(req.Body).Decode(&r); err != nil {
			gateway.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if r.RemotePort < 1 || r.RemotePort > 65535 {
			gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("%d is not a port", r.RemotePort))
			return
		}
		if r.Name == "" {
			r.Name = "port-" + strconv.Itoa(r.RemotePort)
		}
		if !namePattern.MatchString(r.Name) {
			gateway.WriteError(w, http.StatusBadRequest, "a forward's name is lowercase letters, digits and '-', at most 40")
			return
		}
		forwards, err := list(projectPath)
		if err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, f := range forwards {
			if f.RemotePort == r.RemotePort {
				gateway.WriteJSON(w, http.StatusOK, f)
				return
			}
			if f.Name == r.Name {
				gateway.WriteError(w, http.StatusConflict, fmt.Sprintf("a forward named %s already carries port %d; ask under another name", r.Name, f.RemotePort))
				return
			}
		}
		render := func([]string) (review.Rendered, error) {
			text := fmt.Sprintf("The agent asks to forward port %d of the VM to this host's loopback, as %q.\n", r.RemotePort, r.Name)
			if r.Reason != "" {
				text += "\nIts reason, as it wrote it:\n\n" + r.Reason + "\n"
			}
			text += "\nApprove with a, then give the port on this host, or Enter for a free one.\nThe forward is written to .isotty/forward.yaml; `isotty host forward remove " + r.Name + "` takes it away.\n"
			return review.Rendered{Display: text, Ask: review.AskPort}, nil
		}
		final, outcome, id, err := reviews.Wait(req.Context(), fmt.Sprintf("forward %s %d", r.Name, r.RemotePort), render, wait)
		if err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		switch outcome {
		case review.Approved:
			forward, err := add(projectPath, r, final.Answer)
			if err != nil {
				gateway.WriteError(w, http.StatusBadGateway, err.Error())
				return
			}
			// A forward is held only once it is recorded.
			if err := record(Event{Request: r, LocalPort: forward.LocalPort, Result: fmt.Sprintf("approved on port %d", forward.LocalPort)}); err != nil {
				err = fmt.Errorf("the forward is not held, since its audit record could not be written: %w", err)
				if removeErr := host.RemoveForward(projectPath, r.Name); removeErr != nil {
					err = errors.Join(err, fmt.Errorf("and it stays in forward.yaml: %w", removeErr))
				}
				gateway.WriteError(w, http.StatusBadGateway, err.Error())
				return
			}
			reload()
			gateway.WriteJSON(w, http.StatusOK, forward)
		case review.Withheld:
			if err := record(Event{Request: r, Result: "declined"}); err != nil {
				gateway.WriteError(w, http.StatusBadGateway, "the audit record of the refusal could not be written: "+err.Error())
				return
			}
			gateway.WriteError(w, http.StatusForbidden, "the human declined to forward this port")
		default:
			gateway.WriteError(w, http.StatusConflict, fmt.Sprintf("the request waits for the human (#%d); ask the human to run `isotty review` in the project on the host, and ask again once they have", id))
		}
	})
	return mux
}

func list(projectPath string) ([]Forward, error) {
	cfg, err := host.LoadForwardConfig(projectPath)
	if err != nil {
		return nil, err
	}
	forwards := []Forward{}
	for _, name := range host.SortedForwardNames(cfg) {
		f := cfg.Forwards[name]
		forwards = append(forwards, Forward{Name: name, LocalPort: f.LocalPort, RemotePort: f.RemotePort})
	}
	return forwards, nil
}

// add writes the approved forward, on the port the human gave or on one
// free now.
func add(projectPath string, r Request, answer string) (Forward, error) {
	local := 0
	if answer = strings.TrimSpace(answer); answer != "" {
		port, err := strconv.Atoi(answer)
		if err != nil {
			return Forward{}, fmt.Errorf("the human's answer %q is not a port", answer)
		}
		local = port
	} else {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return Forward{}, fmt.Errorf("find a free port: %w", err)
		}
		local = l.Addr().(*net.TCPAddr).Port
		if err := l.Close(); err != nil {
			return Forward{}, err
		}
	}
	forward := Forward{Name: r.Name, LocalPort: local, RemotePort: r.RemotePort}
	if err := host.AddForward(projectPath, r.Name, host.Forward{LocalPort: local, RemotePort: r.RemotePort}); err != nil {
		return forward, err
	}
	return forward, nil
}
