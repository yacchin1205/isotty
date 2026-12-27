package gmail

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

// maxDraftBody bounds the body the VM sends for a draft.
const maxDraftBody = 1 << 20

// draftAnswer is what the VM receives once the draft is written.
type draftAnswer struct {
	Draft   string `json:"draft"`
	To      string `json:"to"`
	Subject string `json:"subject"`
}

// createDraft writes a reply draft in a pinned thread, to the latest
// message someone else wrote there. The VM gives the body only, written
// with pseudonyms; the relay decides the recipient, the subject and the
// thread from the thread itself, and puts the names the thread's headers
// give back in place of the pseudonyms. Nothing is sent: the human reads
// the draft in Gmail and sends it.
func (r *relay) createDraft(w http.ResponseWriter, req *http.Request) {
	labels, ok := r.resolved(w)
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	data, err := io.ReadAll(io.LimitReader(req.Body, maxDraftBody+1))
	if err != nil {
		gateway.WriteError(w, http.StatusBadRequest, "read the draft: "+err.Error())
		return
	}
	if len(data) > maxDraftBody {
		gateway.WriteError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("a draft is at most %d bytes", maxDraftBody))
		return
	}
	if err := json.Unmarshal(data, &in); err != nil || strings.TrimSpace(in.Body) == "" || !utf8.ValidString(in.Body) {
		gateway.WriteError(w, http.StatusBadRequest, `the draft is {"body": "<the reply's text in UTF-8>"}`)
		return
	}
	t, ok := r.pinnedThread(w, req.PathValue("id"), "metadata", labels)
	if !ok {
		return
	}
	if !under(labels, t, r.drafts) {
		gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("drafts are not allowed in this thread: a label it is under in %s does not take them; ask the human to pin that label again with `isotty host gmail add --account %s --label <label> --draft` on the host, and with --approve too if its threads are to go on reaching you without their review: what they write then is all that holds of the label", r.account, r.account))
		return
	}
	hidden, err := r.reviews.Hidden()
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	v := r.newView(labels, hidden)
	target := -1
	for i, m := range t.Messages {
		if !v.fromMe(m.Payload.header("From")) {
			target = i
		}
	}
	if target < 0 {
		gateway.WriteError(w, http.StatusConflict, fmt.Sprintf("thread %s has no message from anyone else to reply to", t.ID))
		return
	}
	original := t.Messages[target].Payload
	recipient := original.header("Reply-To")
	if recipient == "" {
		recipient = original.header("From")
	}
	to, err := mail.ParseAddressList(recipient)
	if err != nil || len(to) == 0 {
		gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("the message to reply to has an address that does not parse: %v", err))
		return
	}
	subject := decodeHeader(original.header("Subject"))
	if !strings.HasPrefix(strings.ToLower(subject), "re:") {
		subject = "Re: " + subject
	}
	raw := replyMessage(r.account, to, subject, original, in.Body)

	// The draft is recorded before it is written, as the VM wrote it, so
	// that no write goes unaccounted.
	if err := r.record(Delivery{Draft: true, Target: req.URL.RequestURI(), Content: in.Body}); err != nil {
		gateway.WriteError(w, http.StatusBadGateway, "the draft is not written because its audit record could not be written: "+err.Error())
		return
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := r.api.post("/drafts", map[string]any{"message": map[string]string{
		"raw":      base64.URLEncoding.EncodeToString(raw),
		"threadId": t.ID,
	}}, &created); err != nil {
		gateway.WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	answer := draftAnswer{Draft: created.ID, To: v.person(to[0].Address), Subject: v.text("subject", subject)}
	body, err := json.Marshal(answer)
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

// fromMe says whether a From header is the human's own address.
func (v *view) fromMe(from string) bool {
	parsed, err := mail.ParseAddress(from)
	return err == nil && v.isMe(parsed.Address)
}

// replyMessage is the reply as RFC 5322 text, in the original's thread.
func replyMessage(from string, to []*mail.Address, subject string, original part, body string) []byte {
	var recipients []string
	for _, a := range to {
		recipients = append(recipients, a.String())
	}
	var b strings.Builder
	header := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\r\n", name, value)
		}
	}
	header("From", from)
	header("To", strings.Join(recipients, ", "))
	header("Subject", mime.BEncoding.Encode("UTF-8", subject))
	if id := original.header("Message-ID"); id != "" {
		header("In-Reply-To", id)
		header("References", strings.TrimSpace(original.header("References")+" "+id))
	}
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=UTF-8")
	header("Content-Transfer-Encoding", "base64")
	b.WriteString("\r\n")
	text := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	for len(encoded) > 76 {
		b.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	b.WriteString(encoded + "\r\n")
	return []byte(b.String())
}
