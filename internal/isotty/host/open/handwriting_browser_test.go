//go:build browser

package open

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// A review tool as the viewer finds it, standing in for annone's: it
// keeps what the viewer leaves and gives what the device left, and here
// the test is the device, which reaches into it directly.
type standInReviewTool struct {
	mu       sync.Mutex
	asked    int
	pairings map[string]*standInPairing
}

type standInPairing struct {
	device   map[string]string
	pictures map[string][]byte
}

func (tool *standInReviewTool) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "authorization, content-type")
	w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, POST, DELETE, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	tool.mu.Lock()
	defer tool.mu.Unlock()
	tool.asked++
	steps := strings.Split(strings.TrimPrefix(r.URL.Path, "/review/pairings/"), "/")
	id := steps[0]
	if len(steps) == 1 && r.Method == http.MethodPut {
		if tool.pairings[id] == nil {
			tool.pairings[id] = &standInPairing{pictures: map[string][]byte{}}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	pairing := tool.pairings[id]
	if pairing == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch {
	case len(steps) == 1 && r.Method == http.MethodDelete:
		delete(tool.pairings, id)
		w.WriteHeader(http.StatusNoContent)
	case len(steps) == 2 && steps[1] == "device" && pairing.device != nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(pairing.device)
	case len(steps) == 3 && r.Method == http.MethodPut:
		pairing.pictures[steps[2]], _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	case len(steps) == 3 && pairing.pictures[steps[2]] != nil:
		_, _ = w.Write(pairing.pictures[steps[2]])
		delete(pairing.pictures, steps[2])
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// What the viewer and the device seal pictures with, as annone does it.
var unpadded = base64.RawURLEncoding

func sealingKey(t *testing.T, shared []byte, pairing, way string) cipher.AEAD {
	t.Helper()
	key, err := hkdf.Key(sha256.New, shared, []byte(pairing), "annone review tool 1 "+way, 32)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return sealer
}

// The human writes on a file by hand, on a device of theirs: the page
// asks nothing of the review tool until they choose to, hands the device
// a picture of the file once they say the device is theirs, and what
// comes back is kept beside the project as a picture for the agent to
// read, until they remove it. All of it under the page's policy.
func TestWhatTheHumanWritesByHandIsKeptForTheVM(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "notes.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := &standInReviewTool{pairings: map[string]*standInPairing{}}
	served := httptest.NewServer(tool)
	defer served.Close()
	files := &Files{Workspace: "/workspace", Project: project, Flush: func() error { return nil }, reviewTool: served.URL + "/"}
	if err := files.Serve(); err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	ctx, said, stop := startBrowser(t)
	defer stop()
	do := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(ctx, actions...); err != nil {
			t.Fatalf("%v; the browser said %q", err, said())
		}
	}
	locked := func(read func()) {
		tool.mu.Lock()
		defer tool.mu.Unlock()
		read()
	}
	eventually := func(what string, so func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var is bool
			locked(func() { is = so() })
			if is {
				return
			}
		}
		t.Fatalf("%s did not come; the browser said %q", what, said())
	}
	button := func(label string) string {
		return `[...document.querySelectorAll('.annone button')].find((b) => b.textContent === ` + "`" + label + "`" + `)`
	}

	do(chromedp.Navigate(files.url("notes.txt")), until(`document.querySelector('[aria-label="Line 3"]') !== null`), until(button("Write by hand")+` !== undefined`))
	locked(func() {
		if tool.asked != 0 {
			t.Fatalf("the review tool was asked %d times before the human chose to write by hand", tool.asked)
		}
	})

	// The human chooses to write by hand; the device reads the code.
	do(chromedp.Evaluate[chromedp.Void](button("Write by hand")+`.click()`), until(`document.querySelector('aside.hand a') !== null`))
	address, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector('aside.hand a').href`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(address, served.URL+"/write#") {
		t.Fatalf("the code names %s", address)
	}
	read, err := url.ParseQuery(address[strings.Index(address, "#")+1:])
	if err != nil {
		t.Fatal(err)
	}
	id := read.Get("s")
	auth, err := unpadded.DecodeString(read.Get("a"))
	if err != nil {
		t.Fatal(err)
	}
	viewKey, err := unpadded.DecodeString(read.Get("k"))
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := ecdh.P256().NewPublicKey(viewKey)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	proof := hmac.New(sha256.New, auth)
	proof.Write(mine.PublicKey().Bytes())
	locked(func() {
		tool.pairings[id].device = map[string]string{"key": unpadded.EncodeToString(mine.PublicKey().Bytes()), "proof": unpadded.EncodeToString(proof.Sum(nil))}
	})

	// The device has nothing until the human says it is theirs.
	do(until(button("Send to this device") + ` !== undefined`))
	locked(func() {
		if tool.pairings[id].pictures["device"] != nil {
			t.Fatal("a picture was handed before the human said the device is theirs")
		}
	})
	do(chromedp.Evaluate[chromedp.Void](button("Send to this device") + `.click()`))
	var handed []byte
	eventually("the picture for the device", func() bool {
		handed = tool.pairings[id].pictures["device"]
		return handed != nil
	})
	shared, err := mine.ECDH(theirs)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := sealingKey(t, shared, id, "device").Open(nil, handed[:12], handed[12:], []byte(id+" device"))
	if err != nil {
		t.Fatalf("the picture for the device does not open: %v", err)
	}
	if kind := string(opened[1 : 1+opened[0]]); kind != "image/png" || !bytes.HasPrefix(opened[1+opened[0]:], []byte("\x89PNG")) {
		t.Fatalf("the device was handed %s", kind)
	}

	// The human writes on it, and the device sends it back.
	var written bytes.Buffer
	drawn := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := range drawn.Pix {
		drawn.Pix[i] = 0xff
	}
	drawn.Set(5, 5, color.RGBA{0xff, 0, 0, 0xff})
	if err := jpeg.Encode(&written, drawn, nil); err != nil {
		t.Fatal(err)
	}
	plain := append(append([]byte{byte(len("image/jpeg"))}, "image/jpeg"...), written.Bytes()...)
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	locked(func() {
		tool.pairings[id].pictures["view"] = append(nonce, sealingKey(t, shared, id, "view").Seal(nil, nonce, plain, []byte(id+" view"))...)
	})

	// It is on the page, and beside the project for the agent to read.
	do(until(`document.querySelector('aside.hand .written canvas')?.width === 40`))
	kept, err := readLines[Handwriting](filepath.Join(project, handwritingDir, "notes.txt.jsonl"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("the kept handwriting = %v, %v", kept, err)
	}
	picture := filepath.Join(project, handwritingDir, "notes.txt", kept[0].ID+".jpg")
	if got, err := os.ReadFile(picture); err != nil || !bytes.Equal(got, written.Bytes()) {
		t.Fatalf("the kept picture is not what the device sent: %v", err)
	}

	// It is there when the page is opened again, and gone once removed.
	do(chromedp.Navigate(files.url("notes.txt")), until(button("Write by hand (1)")+` !== undefined`),
		chromedp.Evaluate[chromedp.Void](button("Write by hand (1)")+`.click()`),
		until(`document.querySelector('aside.hand .written canvas')?.width === 40`),
		chromedp.Evaluate[chromedp.Void](button("Remove")+`.click()`),
		until(`document.querySelector('aside.hand .written canvas') === null`))
	if entries, _ := os.ReadDir(filepath.Join(project, handwritingDir)); len(entries) != 0 {
		t.Fatalf("after the removal %v is left", entries)
	}
	if complaints := said(); len(complaints) > 0 {
		t.Fatalf("the browser complained: %q", complaints)
	}
}
