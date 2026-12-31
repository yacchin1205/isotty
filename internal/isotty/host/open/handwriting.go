package open

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

// handwritingDir is where a project keeps what the human wrote on its
// files by hand, relative to the project: under .isotty, as the comments
// are, so the agent reads the pictures as files. It is a directory of its
// own: beside the comments, the list of one file's handwriting would have
// the name of the comments of another file.
const handwritingDir = ".isotty/handwriting"

// reviewTool is the service that passes a picture between the viewer page
// and the device the human writes on. It cannot read what it passes, and
// nothing goes to it until the human chooses to write by hand.
const reviewTool = "https://annone.opeco.link/"

// maxPicture is how large a picture the viewer makes at the most.
const maxPicture = 2 << 20

// Handwriting is one picture the human wrote on by hand: a part of the
// file as they saw it then, with what they wrote on it. The hash is of
// the file the page showed, which the picture is of, and says whether the
// file has changed since. The picture is a file of its own, named by the
// id, for the agent to read as an image.
type Handwriting struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	FileSHA256 string    `json:"file_sha256"`
}

// The hash of a file, as fileSHA256 gives it.
var fileHash = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// A JPEG begins with these bytes.
var jpegStart = []byte{0xff, 0xd8, 0xff}

// handwriting answers the viewer about what the human wrote by hand on
// one file: GET lists it, or gives the picture named by ?picture=; POST
// keeps a picture, the body, written on the file of ?file_sha256=; DELETE
// removes the one named by ?id=. The file must be one the server would
// show, located again here.
func (f *Files) handwriting(w http.ResponseWriter, r *http.Request) {
	if r.Host != f.listener.Addr().String() {
		http.NotFound(w, r)
		return
	}
	hostPath, rel, err := f.locate(r.PathValue("path"))
	if err != nil || f.kept(rel) {
		http.NotFound(w, r)
		return
	}
	if info, err := os.Stat(hostPath); err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	project, err := f.realProject()
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	list, err := hostMade(project, path.Join(handwritingDir, rel)+".jsonl")
	if err != nil {
		gateway.WriteError(w, http.StatusForbidden, err.Error())
		return
	}
	written, err := readLines[Handwriting](list)
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, "reading the handwriting failed: "+err.Error())
		return
	}
	// A picture is named by an id that is in the list, and by nothing the
	// request makes up.
	pictureOf := func(id string) (string, bool, error) {
		for _, one := range written {
			if one.ID == id {
				picture, err := hostMade(project, path.Join(handwritingDir, rel, id+".jpg"))
				return picture, true, err
			}
		}
		return "", false, nil
	}

	switch r.Method {
	case http.MethodGet:
		id := r.URL.Query().Get("picture")
		if id == "" {
			gateway.WriteJSON(w, http.StatusOK, map[string]any{"handwritings": written})
			return
		}
		picture, there, err := pictureOf(id)
		if err != nil {
			gateway.WriteError(w, http.StatusForbidden, err.Error())
			return
		}
		if !there {
			gateway.WriteError(w, http.StatusNotFound, "no such handwriting")
			return
		}
		body, err := os.ReadFile(picture)
		if err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, "reading the picture failed: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(body)

	case http.MethodPost:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPicture))
		if err != nil {
			gateway.WriteError(w, http.StatusRequestEntityTooLarge, "the picture could not be read: "+err.Error())
			return
		}
		// The agent is told that what is kept here is a JPEG image.
		if r.Header.Get("Content-Type") != "image/jpeg" || !bytes.HasPrefix(body, jpegStart) {
			gateway.WriteError(w, http.StatusUnsupportedMediaType, "what is written by hand is kept as a JPEG image")
			return
		}
		// The picture took minutes to write, and the agent may have changed
		// the file meanwhile: the hash is of the file the page showed, not
		// of the file as it is now.
		sum := r.URL.Query().Get("file_sha256")
		if !fileHash.MatchString(sum) {
			gateway.WriteError(w, http.StatusBadRequest, "a picture is of a file, named by its sha256")
			return
		}
		id, err := newID()
		if err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		one := Handwriting{ID: id, At: time.Now().UTC().Truncate(time.Second), FileSHA256: sum}
		picture, err := hostMade(project, path.Join(handwritingDir, rel, id+".jpg"))
		if err != nil {
			gateway.WriteError(w, http.StatusForbidden, err.Error())
			return
		}
		// The picture is there before the list names it, so that what the
		// list names is always there.
		if err := os.MkdirAll(filepath.Dir(picture), 0o755); err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, "keeping the picture failed: "+err.Error())
			return
		}
		if err := os.WriteFile(picture, body, 0o644); err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, "keeping the picture failed: "+err.Error())
			return
		}
		if err := writeLines(list, append(written, one)); err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, "keeping the handwriting failed: "+err.Error())
			return
		}
		gateway.WriteJSON(w, http.StatusOK, one)

	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		picture, there, err := pictureOf(id)
		if err != nil {
			gateway.WriteError(w, http.StatusForbidden, err.Error())
			return
		}
		if !there {
			gateway.WriteError(w, http.StatusNotFound, "no such handwriting")
			return
		}
		rest := []Handwriting{}
		for _, one := range written {
			if one.ID != id {
				rest = append(rest, one)
			}
		}
		// The list stops naming the picture before the picture goes.
		if err := writeLines(list, rest); err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, "removing the handwriting failed: "+err.Error())
			return
		}
		if err := os.Remove(picture); err != nil && !errors.Is(err, fs.ErrNotExist) {
			gateway.WriteError(w, http.StatusInternalServerError, "removing the picture failed: "+err.Error())
			return
		}
		// The directory of a file's pictures goes with the last of them.
		if len(rest) == 0 {
			if err := os.Remove(filepath.Dir(picture)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				gateway.WriteError(w, http.StatusInternalServerError, "removing the pictures' directory failed: "+err.Error())
				return
			}
		}
		gateway.WriteJSON(w, http.StatusOK, map[string]any{"id": id})
	}
}
