package xcode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

const maxRequestBody = 1 << 20

// recorded tells whether an operation changes something outside the
// host's build output, so it is in the VM audit log: an install, an archive,
// its validation and upload, and a build or test that signs, for a device
// or the Mac. A test on a device installs on it, and a signed build lets
// Xcode create profiles and register devices in the human's Apple account.
func recorded(name string, req Request) bool {
	switch name {
	case "install", "archive", "validate", "upload":
		return true
	case "build", "test":
		destination, err := ParseDestination(req.Destination)
		return err == nil && destination.signs()
	}
	return false
}

// stream answers an operation as lines of JSON: {"log": ...} for each line
// xcodebuild and xcrun write while it runs, then {"result": ...}. A build
// takes minutes, and its log is what the agent reads when it fails. A
// request refused before anything ran is answered with an error status
// instead.
type stream struct {
	w       http.ResponseWriter
	mu      sync.Mutex
	started bool
	partial []byte
}

func (s *stream) start() {
	if !s.started {
		s.w.Header().Set("Content-Type", "application/x-ndjson")
		s.w.WriteHeader(http.StatusOK)
		s.started = true
	}
}

func (s *stream) line(v any) {
	s.start()
	data, _ := json.Marshal(v)
	s.w.Write(append(data, '\n'))
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *stream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.partial = append(s.partial, p...)
	for {
		i := bytes.IndexByte(s.partial, '\n')
		if i < 0 {
			break
		}
		s.line(map[string]string{"log": string(s.partial[:i])})
		s.partial = s.partial[i+1:]
	}
	return len(p), nil
}

func (s *stream) finish(result Result, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.partial) > 0 {
		s.line(map[string]string{"log": string(s.partial)})
		s.partial = nil
	}
	var refusal *RefusedError
	if err != nil && !s.started {
		status := http.StatusBadGateway
		if errors.As(err, &refusal) {
			status = http.StatusForbidden
		}
		gateway.WriteError(s.w, status, err.Error())
		return
	}
	if err != nil {
		result.OK = false
		result.Error = err.Error()
	}
	s.line(map[string]any{"result": result})
}

// Handler serves the VM; the host gateway mounts it under /xcode.
func Handler(relay *Relay, onEvent func(Event) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		status, err := relay.Status(r.Context())
		if err != nil {
			gateway.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		gateway.WriteJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("GET /devices", func(w http.ResponseWriter, r *http.Request) {
		devices, err := relay.Devices(r.Context())
		if err != nil {
			gateway.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		gateway.WriteJSON(w, http.StatusOK, map[string]any{"devices": devices})
	})
	mux.HandleFunc("GET /attachments/{run}/{name}", func(w http.ResponseWriter, r *http.Request) {
		p, err := relay.Attachment(r.PathValue("run"), r.PathValue("name"))
		if err != nil {
			gateway.WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		http.ServeFile(w, r, p)
	})
	operation := func(name string, run func(context.Context, io.Writer, Request) (Result, error)) {
		mux.HandleFunc("POST /"+name, func(w http.ResponseWriter, r *http.Request) {
			var req Request
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&req); err != nil {
				gateway.WriteError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
				return
			}
			s := &stream{w: w}
			ctx := r.Context()
			if name == "upload" {
				// An upload the VM stops waiting for is let finish: cut
				// short, App Store Connect may have it all the same, and
				// the record would say it failed.
				ctx = context.WithoutCancel(ctx)
			}
			unlock := relay.lock()
			result, err := run(ctx, s, req)
			unlock()
			if recorded(name, req) {
				if recordErr := onEvent(event(name, req, result, err)); recordErr != nil {
					err = errors.Join(err, fmt.Errorf("recording the audit event failed: %w", recordErr))
				}
			}
			s.finish(result, err)
		})
	}
	operation("build", relay.Build)
	operation("test", relay.Test)
	operation("install", relay.Install)
	operation("archive", relay.Archive)
	operation("validate", func(ctx context.Context, out io.Writer, req Request) (Result, error) {
		return relay.Export(ctx, out, "validate", req)
	})
	operation("upload", func(ctx context.Context, out io.Writer, req Request) (Result, error) {
		return relay.Export(ctx, out, "upload", req)
	})
	return mux
}

func event(operation string, req Request, result Result, err error) Event {
	project := req.Project
	if project == "" {
		project = req.Workspace
	}
	destination := req.Destination
	if req.Device != "" {
		destination = "device " + req.Device
	}
	archive := req.Archive
	if archive == "" {
		archive = result.Archive
	}
	outcome := "ok"
	if err != nil {
		outcome = "failed: " + err.Error()
		var refusal *RefusedError
		if errors.As(err, &refusal) {
			outcome = "refused: " + err.Error()
		}
	}
	return Event{
		Operation: operation, Project: project, Scheme: req.Scheme, Destination: destination,
		Settings: req.Settings, Archive: archive, Bundles: result.Bundles, Result: outcome,
	}
}
