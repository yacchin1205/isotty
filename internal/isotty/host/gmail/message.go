package gmail

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"mime"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yazawa/isotty/internal/isotty/host/redact"
	"golang.org/x/text/encoding/htmlindex"
)

// message is what Gmail answers for a message in format full or metadata.
type message struct {
	ID           string   `json:"id"`
	ThreadID     string   `json:"threadId"`
	LabelIDs     []string `json:"labelIds"`
	InternalDate string   `json:"internalDate"`
	Payload      part     `json:"payload"`
}

type part struct {
	PartID   string   `json:"partId"`
	MimeType string   `json:"mimeType"`
	Filename string   `json:"filename"`
	Headers  []header `json:"headers"`
	Body     struct {
		Size         int    `json:"size"`
		Data         string `json:"data"`
		AttachmentID string `json:"attachmentId"`
	} `json:"body"`
	Parts []part `json:"parts"`
}

type header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type thread struct {
	ID       string    `json:"id"`
	Messages []message `json:"messages"`
}

func (p part) header(name string) string {
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

// find returns the part with the id, searching the parts below.
func (p *part) find(id string) *part {
	if p.PartID == id {
		return p
	}
	for i := range p.Parts {
		if found := p.Parts[i].find(id); found != nil {
			return found
		}
	}
	return nil
}

// What the VM receives.
type threadView struct {
	ID       string        `json:"id"`
	Messages []messageView `json:"messages"`
}

type messageView struct {
	ID          string           `json:"id"`
	Date        string           `json:"date"`
	From        []string         `json:"from"`
	To          []string         `json:"to,omitempty"`
	Cc          []string         `json:"cc,omitempty"`
	Subject     string           `json:"subject"`
	Labels      []string         `json:"labels,omitempty"`
	Body        string           `json:"body"`
	Attachments []attachmentView `json:"attachments,omitempty"`
}

type attachmentView struct {
	Part     string `json:"part"`
	Filename string `json:"filename"`
	MimeType string `json:"mime_type"`
	Size     int    `json:"size"`
}

type threadSummary struct {
	ID       string   `json:"id"`
	Date     string   `json:"date"`
	From     []string `json:"from"`
	Subject  string   `json:"subject"`
	Messages int      `json:"messages"`
	Labels   []string `json:"labels"`
}

// view turns Gmail's answers into what the VM receives, every text through
// the filter and every address a pseudonym, and keeps where it replaced
// something.
type view struct {
	filter *redact.Filter
	salt   []byte
	own    []string
	labels []Label
	hidden []string
	marks  []Mark
}

const meMark = "Me"

// isMe says whether an address is one of the human's, those of the accounts
// the project pins.
func (v *view) isMe(address string) bool {
	return slices.ContainsFunc(v.own, func(own string) bool { return strings.EqualFold(own, address) })
}

// person is the pseudonym of an address: Me for the human's own, and
// otherwise Person- and six hex digits of a keyed hash, the same for the
// same address under the project's salt.
func (v *view) person(address string) string {
	if v.isMe(address) {
		return meMark
	}
	address = strings.ToLower(address)
	mac := hmac.New(sha256.New, v.salt)
	mac.Write([]byte(address))
	return "Person-" + hex.EncodeToString(mac.Sum(nil))[:6]
}

// people gives the pseudonyms of the addresses in a header such as From or
// To. The display names are dropped: an address is the person, and the
// name is what the filter hides.
func (v *view) people(field, value string) []string {
	var out []string
	for _, address := range redact.Addresses(value) {
		alias := v.person(address)
		if slices.Contains(out, alias) {
			continue
		}
		v.marks = append(v.marks, Mark{Field: fmt.Sprintf("%s[%d]", field, len(out)), Start: 0, End: utf8.RuneCountInString(alias), Kind: "person"})
		out = append(out, alias)
	}
	return out
}

func (v *view) text(field, text string) string {
	filtered, marks := v.filter.TextHiding(text, v.hidden)
	for _, m := range marks {
		m.Field = field
		v.marks = append(v.marks, m)
	}
	return filtered
}

// pinnedLabels are the names of the pinned labels among the ids.
func (v *view) pinnedLabels(ids []string) []string {
	var names []string
	for _, label := range v.labels {
		if slices.Contains(ids, label.ID) {
			names = append(names, label.Name)
		}
	}
	return names
}

var wordDecoder = &mime.WordDecoder{CharsetReader: func(charset string, input io.Reader) (io.Reader, error) {
	enc, err := htmlindex.Get(charset)
	if err != nil {
		return nil, fmt.Errorf("unknown charset %s", charset)
	}
	return enc.NewDecoder().Reader(input), nil
}}

// decodeHeader decodes the encoded words of a header; one that does not
// decode is kept as Gmail gave it, and still goes through the filter.
func decodeHeader(value string) string {
	decoded, err := wordDecoder.DecodeHeader(value)
	if err != nil {
		return value
	}
	return decoded
}

func date(internal string) string {
	ms, err := strconv.ParseInt(internal, 10, 64)
	if err != nil {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func (v *view) summary(t thread) threadSummary {
	s := threadSummary{ID: t.ID, Messages: len(t.Messages)}
	if len(t.Messages) == 0 {
		return s
	}
	first, last := t.Messages[0], t.Messages[len(t.Messages)-1]
	s.Date = date(last.InternalDate)
	s.From = v.people("from", first.Payload.header("From"))
	s.Subject = v.text("subject", decodeHeader(first.Payload.header("Subject")))
	var ids []string
	for _, m := range t.Messages {
		ids = append(ids, m.LabelIDs...)
	}
	s.Labels = v.pinnedLabels(ids)
	return s
}

// message turns one message in format full into its view. fetch reads the
// body of a text part Gmail keeps apart, as it does a long one.
func (v *view) message(field string, m message, fetch func(messageID, attachmentID string) ([]byte, error)) (messageView, error) {
	p := m.Payload
	out := messageView{
		ID:      m.ID,
		Date:    date(m.InternalDate),
		From:    v.people(field+".from", p.header("From")),
		To:      v.people(field+".to", p.header("To")),
		Cc:      v.people(field+".cc", p.header("Cc")),
		Subject: v.text(field+".subject", decodeHeader(p.header("Subject"))),
		Labels:  v.pinnedLabels(m.LabelIDs),
	}
	var plain, htmls []*part
	var attachments []*part
	collect(&p, &plain, &htmls, &attachments)
	bodies := plain
	isHTML := false
	if len(bodies) == 0 {
		bodies, isHTML = htmls, true
	}
	var texts []string
	for _, b := range bodies {
		content, err := partContent(m.ID, b, fetch)
		if err != nil {
			return messageView{}, err
		}
		// Gmail hands a message's text parts over in UTF-8, whatever
		// charset they declare; anything else is refused, not guessed.
		if !utf8.Valid(content) {
			return messageView{}, fmt.Errorf("message %s part %s is not UTF-8 as Gmail gives text parts, so it is withheld", m.ID, b.PartID)
		}
		text := string(content)
		if isHTML {
			text = htmlText(text)
		}
		texts = append(texts, text)
	}
	out.Body = v.text(field+".body", strings.Join(texts, "\n"))
	for i, a := range attachments {
		out.Attachments = append(out.Attachments, attachmentView{
			Part:     a.PartID,
			Filename: v.text(fmt.Sprintf("%s.attachments[%d].filename", field, i), decodeHeader(a.Filename)),
			MimeType: a.MimeType,
			Size:     a.Body.Size,
		})
	}
	return out, nil
}

// collect sorts the parts below p into text bodies, HTML bodies and
// attachments: a part with a file name is an attachment, whatever its type.
func collect(p *part, plain, htmls, attachments *[]*part) {
	switch {
	case p.Filename != "":
		*attachments = append(*attachments, p)
	case strings.HasPrefix(p.MimeType, "multipart/"):
		for i := range p.Parts {
			collect(&p.Parts[i], plain, htmls, attachments)
		}
	case p.MimeType == "text/plain":
		*plain = append(*plain, p)
	case p.MimeType == "text/html":
		*htmls = append(*htmls, p)
	}
}

// partContent is the bytes of a part, read apart when Gmail keeps them so.
func partContent(messageID string, p *part, fetch func(messageID, attachmentID string) ([]byte, error)) ([]byte, error) {
	if p.Body.Data == "" && p.Body.AttachmentID != "" {
		return fetch(messageID, p.Body.AttachmentID)
	}
	return decodeData(p.Body.Data)
}

// decodeData decodes Gmail's base64url, which may or may not be padded.
func decodeData(data string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(data, "="))
}

// decodeCharset turns a text attachment, which Gmail hands over as it was
// sent, into UTF-8 by the charset it declares. One that declares none is
// read as UTF-8 when it is, and one that does not decode cleanly is
// refused: decoded wrong, its names would pass as mojibake.
func decodeCharset(p *part, content []byte) (string, error) {
	charset := ""
	if _, params, err := mime.ParseMediaType(p.header("Content-Type")); err == nil {
		charset = strings.ToLower(params["charset"])
	}
	switch charset {
	case "", "utf-8", "utf8", "us-ascii":
		if !utf8.Valid(content) {
			return "", fmt.Errorf("it is not UTF-8 and declares no other charset")
		}
		return string(content), nil
	}
	enc, err := htmlindex.Get(charset)
	if err != nil {
		return "", fmt.Errorf("its charset %s is unknown", charset)
	}
	out, err := enc.NewDecoder().Bytes(content)
	if err != nil {
		return "", fmt.Errorf("it does not decode as %s: %w", charset, err)
	}
	// The decoders put a replacement character where a byte does not
	// decode, and these charsets have none of their own.
	if bytes.ContainsRune(out, utf8.RuneError) || !utf8.Valid(out) {
		return "", fmt.Errorf("it does not decode as %s", charset)
	}
	return string(out), nil
}

var (
	htmlDropped = regexp.MustCompile(`(?is)<(script|style|head)\b.*?</(script|style|head)\s*>`)
	htmlBreak   = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|li|tr|h[1-6]|blockquote)\s*>`)
	htmlTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	blankLines  = regexp.MustCompile(`\n[ \t]*\n(?:[ \t]*\n)+`)
)

// htmlText is the text of an HTML body, for a message that has no text
// one: tags dropped, line breaks where blocks end, entities decoded.
func htmlText(s string) string {
	s = htmlDropped.ReplaceAllString(s, "")
	s = htmlBreak.ReplaceAllString(s, "\n")
	s = htmlTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimSpace(blankLines.ReplaceAllString(s, "\n\n"))
}

// isText says whether an attachment is text the filter reads as it is.
func isText(mimeType string) bool {
	return strings.HasPrefix(mimeType, "text/") || mimeType == "application/json"
}
