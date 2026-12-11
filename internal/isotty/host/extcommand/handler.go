package extcommand

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

// Upgrade is the protocol the VM's client asks the connection to switch to.
const Upgrade = "isotty-extcommand"

// RunHeader carries the run as JSON, {"args": [...], "dir": "..."}: the
// VM's arguments and the directory the VM ran the command in. JSON keeps
// any byte of them in a header.
const RunHeader = "X-Isotty-Run"

type run struct {
	Args []string `json:"args"`
	Dir  string   `json:"dir"`
}

// Event is a run of a registered command: "start" when it begins, "end"
// with how it ended.
type Event struct {
	Operation string
	Name      string
	Args      []string
	Dir       string
	Seconds   int
	Result    string
}

// Handler serves GET /{name}, upgraded to a run of the registered command.
func Handler(relay *Relay, onEvent func(Event)) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{name}", func(w http.ResponseWriter, req *http.Request) {
		name := req.PathValue("name")
		if _, ok := relay.cfg.Commands[name]; !ok {
			gateway.WriteError(w, http.StatusNotFound, fmt.Sprintf("%s is not a command registered for this project; the human adds one with `isotty host extcommand add` on the host", name))
			return
		}
		if !strings.EqualFold(req.Header.Get("Upgrade"), Upgrade) {
			gateway.WriteError(w, http.StatusBadRequest, "the relay carries a run of the command; use `"+Prefix+name+"`")
			return
		}
		var r run
		if err := json.Unmarshal([]byte(req.Header.Get(RunHeader)), &r); err != nil {
			gateway.WriteError(w, http.StatusBadRequest, RunHeader+` must be {"args": [...], "dir": "..."}: `+err.Error())
			return
		}
		args, dir := r.Args, r.Dir
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			gateway.WriteError(w, http.StatusInternalServerError, "the gateway cannot hand over the connection")
			return
		}
		conn, buffered, err := hijacker.Hijack()
		if err != nil {
			return
		}
		go serve(relay, conn, buffered, name, args, dir, onEvent)
	})
	return mux
}

func serve(relay *Relay, conn net.Conn, buffered *bufio.ReadWriter, name string, args []string, dir string, onEvent func(Event)) {
	defer conn.Close()
	// The server's header deadline would end the run.
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return
	}
	if _, err := io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: "+Upgrade+"\r\n\r\n"); err != nil {
		return
	}
	// Recording goes to the VM over a command of its own and takes seconds;
	// the run does not wait for it, and the end is recorded after it.
	started := time.Now()
	recorded := make(chan struct{})
	go func() {
		onEvent(Event{Operation: "start", Name: name, Args: args, Dir: dir})
		close(recorded)
	}()
	// Bytes the VM sent after its request are already in buffered.
	rw := struct {
		io.Reader
		io.Writer
	}{buffered.Reader, conn}
	// Exec ends the run when the VM's side goes away.
	code, err := relay.Exec(context.Background(), rw, name, args, dir)
	result := "exit " + strconv.Itoa(code)
	var last error
	if err != nil {
		result = err.Error()
		last = writeFrame(conn, FrameFailed, []byte(result))
	} else {
		last = writeFrame(conn, FrameExit, []byte(strconv.Itoa(code)))
	}
	if last != nil {
		result += "; the VM did not receive it: " + last.Error()
	}
	// The run is over for the VM; its end is recorded after.
	conn.Close()
	<-recorded
	onEvent(Event{Operation: "end", Name: name, Args: args, Dir: dir, Seconds: int(time.Since(started).Seconds()), Result: result})
}
