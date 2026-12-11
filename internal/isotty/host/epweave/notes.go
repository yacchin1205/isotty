package epweave

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"strings"
	"sync"
)

var (
	ErrPadNotFound = errors.New("no pad with that title")
	ErrPadExists   = errors.New("a pad with that title already exists; add to it with edit_pad")
)

// PrefixError reports a write outside the project's title prefixes.
type PrefixError struct {
	Title    string
	Prefixes []string
}

func (e PrefixError) Error() string {
	return fmt.Sprintf("title %q is outside the writable prefixes %s", e.Title, strings.Join(e.Prefixes, ", "))
}

// Notes is the operation set the gateway exposes to the VM: read anything,
// write only under the project's prefixes, never delete or replace wholesale.
type Notes struct {
	client       *Client
	authorMapper string
	authorName   string
	prefixes     []string

	mu       sync.Mutex
	authorID string
}

type ReadResult struct {
	PadID     string `json:"pad_id"`
	Revisions int    `json:"revisions"`
	Content   string `json:"content"`
}

type WriteResult struct {
	PadID     string `json:"pad_id"`
	URL       string `json:"url"`
	Revisions int    `json:"revisions"`
}

// ChangesResult always carries the lines added between the two revisions;
// the full diff HTML is included only on request because it runs to tens of
// kilobytes with styling the agent rarely needs.
type ChangesResult struct {
	PadID      string            `json:"pad_id"`
	FromRev    int               `json:"from_rev"`
	ToRev      int               `json:"to_rev"`
	Authors    map[string]string `json:"authors"`
	AddedLines []string          `json:"added_lines"`
	HTML       string            `json:"html,omitempty"`
}

// NewNotes reaches ep_weave only when the VM asks for something, so that an
// attach does not depend on it being reachable.
func NewNotes(host HostConfig, project ProjectConfig, authorMapper string) *Notes {
	return &Notes{
		client:       NewClient(host),
		authorMapper: authorMapper,
		authorName:   project.Author,
		prefixes:     project.TitlePrefixes(),
	}
}

// author is the Etherpad author the VM's writes are attributed to.
func (n *Notes) author() (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.authorID == "" {
		id, err := n.client.CreateAuthorIfNotExistsFor(n.authorMapper, n.authorName)
		if err != nil {
			return "", err
		}
		n.authorID = id
	}
	return n.authorID, nil
}

// Reach obtains a new token, so that a status says whether ep_weave
// answers now.
func (n *Notes) Reach() error {
	return n.client.renewToken()
}

func (n *Notes) URL() string {
	return n.client.URL
}

func (n *Notes) Prefixes() []string {
	return n.prefixes
}

func (n *Notes) padURL(padID string) string {
	return n.client.URL + "/p/" + padID
}

func (n *Notes) Search(query string, rows int) ([]SearchDoc, error) {
	return n.client.Search(query, rows)
}

func (n *Notes) Read(title string, asHTML bool) (ReadResult, error) {
	padID, err := n.lookup(title)
	if err != nil {
		return ReadResult{}, err
	}
	revisions, err := n.client.RevisionsCount(padID)
	if err != nil {
		return ReadResult{}, err
	}
	var content string
	if asHTML {
		content, err = n.client.HTML(padID)
	} else {
		content, err = n.client.Text(padID)
	}
	if err != nil {
		return ReadResult{}, err
	}
	return ReadResult{PadID: padID, Revisions: revisions, Content: content}, nil
}

func (n *Notes) Create(title, markdown, tags string) (WriteResult, error) {
	if err := n.checkPrefix(title); err != nil {
		return WriteResult{}, err
	}
	if _, found, err := n.client.PadIDByTitle(title); err != nil {
		return WriteResult{}, err
	} else if found {
		return WriteResult{}, fmt.Errorf("%s: %w", title, ErrPadExists)
	}
	fragment := fmt.Sprintf("<h1>%s</h1>", html.EscapeString(title)) + MarkdownToHTML(markdown)
	if tags != "" {
		fragment += "<p>" + html.EscapeString(tags) + "</p>"
	}
	author, err := n.author()
	if err != nil {
		return WriteResult{}, err
	}
	padID := newPadID()
	if err := n.client.CreatePad(padID, author); err != nil {
		return WriteResult{}, err
	}
	if err := n.client.SetHTML(padID, htmlDocument(fragment), author); err != nil {
		return WriteResult{}, err
	}
	return n.writeResult(padID)
}

func (n *Notes) writeResult(padID string) (WriteResult, error) {
	revisions, err := n.client.RevisionsCount(padID)
	if err != nil {
		return WriteResult{}, err
	}
	return WriteResult{PadID: padID, URL: n.padURL(padID), Revisions: revisions}, nil
}

func (n *Notes) Changes(title string, since int, includeHTML bool) (ChangesResult, error) {
	padID, err := n.lookup(title)
	if err != nil {
		return ChangesResult{}, err
	}
	return n.changesSince(padID, since, includeHTML)
}

func (n *Notes) changesSince(padID string, since int, includeHTML bool) (ChangesResult, error) {
	revisions, err := n.client.RevisionsCount(padID)
	if err != nil {
		return ChangesResult{}, err
	}
	result := ChangesResult{PadID: padID, FromRev: since, ToRev: revisions, Authors: map[string]string{}, AddedLines: []string{}}
	if since >= revisions {
		return result, nil
	}
	before, err := n.client.HTMLAt(padID, since)
	if err != nil {
		return ChangesResult{}, err
	}
	after, err := n.client.HTML(padID)
	if err != nil {
		return ChangesResult{}, err
	}
	result.AddedLines = addedLines(htmlLines(before), htmlLines(after))
	diff, authors, err := n.client.DiffHTML(padID, since, revisions)
	if err != nil {
		return ChangesResult{}, err
	}
	if includeHTML {
		result.HTML = diff
	}
	for _, authorID := range authors {
		name, err := n.client.AuthorName(authorID)
		if err != nil {
			return ChangesResult{}, err
		}
		result.Authors[authorID] = name
	}
	return result, nil
}

func (n *Notes) lookup(title string) (string, error) {
	padID, found, err := n.client.PadIDByTitle(title)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("%s: %w", title, ErrPadNotFound)
	}
	return padID, nil
}

func (n *Notes) checkPrefix(title string) error {
	for _, prefix := range n.prefixes {
		if strings.HasPrefix(title, prefix) && len(title) > len(prefix) {
			return nil
		}
	}
	return PrefixError{Title: title, Prefixes: n.prefixes}
}

// newPadID returns a random UUID-shaped id, matching the pads ep_weave creates itself.
func newPadID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	s := hex.EncodeToString(b[:])
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}
