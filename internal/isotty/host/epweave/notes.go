package epweave

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ErrPadNotFound = errors.New("no pad with that title")
	ErrPadExists   = errors.New("a pad with that title already exists; add to it with edit_pad")
)

// PrefixError reports a pad outside the project's title prefixes.
type PrefixError struct {
	Title    string
	Prefixes []string
}

func (e PrefixError) Error() string {
	return fmt.Sprintf("title %q is outside this project's prefixes %s", e.Title, strings.Join(e.Prefixes, ", "))
}

// Notes is the operation set the gateway exposes to the VM: read and write
// only under the project's prefixes, never delete or replace wholesale.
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

// Search finds among the pads under the project's prefixes.
func (n *Notes) Search(query string, rows int) ([]SearchDoc, error) {
	docs, err := n.client.Search(query, rows)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(docs, func(doc SearchDoc) bool { return n.checkPrefix(doc.Title) != nil }), nil
}

func (n *Notes) Read(title string, asHTML bool) (ReadResult, error) {
	if err := n.checkPrefix(title); err != nil {
		return ReadResult{}, err
	}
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
	if err := n.checkPrefix(title); err != nil {
		return ChangesResult{}, err
	}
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

// NewsState is what the asker has been told of: the revision of each pad
// under the project's prefixes, and the last edit that was looked at.
type NewsState struct {
	Through time.Time      `json:"through"`
	Revs    map[string]int `json:"revs"`
}

// PadNews is a pad others wrote on after revision Since.
type PadNews struct {
	PadID     string `json:"pad_id"`
	Title     string `json:"title"`
	Since     int    `json:"since"`
	Revisions int    `json:"revisions"`
}

type NewsResult struct {
	State NewsState `json:"state"`
	News  []PadNews `json:"news"`
}

// newsQuiet is how long a pad must have gone without an edit before it is
// news: a human still writing is not told of line by line.
var newsQuiet = 5 * time.Minute

// newsRows bounds the pads looked at under one prefix, the last edited
// first.
const newsRows = 500

// News tells which pads under the project's prefixes others wrote on since
// seen, and the state to ask with next. What the project's own author
// wrote is no news to the project. Without seen nothing is news: the pads
// as they are become the state.
func (n *Notes) News(seen *NewsState, now time.Time) (NewsResult, error) {
	docs, err := n.padsUnderPrefixes()
	if err != nil {
		return NewsResult{}, err
	}
	result := NewsResult{State: NewsState{Revs: map[string]int{}}, News: []PadNews{}}
	if seen == nil {
		for _, doc := range docs {
			head, err := n.client.RevisionsCount(doc.ID)
			if err != nil {
				return NewsResult{}, err
			}
			result.State.Revs[doc.ID] = head
			if doc.Indexed.After(result.State.Through) {
				result.State.Through = doc.Indexed
			}
		}
		return result, nil
	}
	result.State.Through = seen.Through
	for padID, rev := range seen.Revs {
		result.State.Revs[padID] = rev
	}
	self, err := n.author()
	if err != nil {
		return NewsResult{}, err
	}
	for _, doc := range docs {
		if !doc.Indexed.After(seen.Through) || now.Sub(doc.Indexed) < newsQuiet {
			continue
		}
		if doc.Indexed.After(result.State.Through) {
			result.State.Through = doc.Indexed
		}
		head, err := n.client.RevisionsCount(doc.ID)
		if err != nil {
			return NewsResult{}, err
		}
		// A pad not seen before was made since: all of it is new.
		since := seen.Revs[doc.ID]
		result.State.Revs[doc.ID] = head
		if head <= since {
			continue
		}
		_, authors, err := n.client.DiffHTML(doc.ID, since, head)
		if err != nil {
			return NewsResult{}, err
		}
		if slices.ContainsFunc(authors, func(author string) bool { return author != self }) {
			result.News = append(result.News, PadNews{PadID: doc.ID, Title: doc.Title, Since: since, Revisions: head})
		}
	}
	return result, nil
}

func (n *Notes) padsUnderPrefixes() ([]SearchDoc, error) {
	var pads []SearchDoc
	seen := map[string]bool{}
	for _, prefix := range n.prefixes {
		docs, err := n.client.Search("title:"+searchEscapePattern.ReplaceAllString(prefix, `\$1`)+"*", newsRows)
		if err != nil {
			return nil, err
		}
		for _, doc := range docs {
			if seen[doc.ID] || !strings.HasPrefix(doc.Title, prefix) {
				continue
			}
			if doc.Indexed.IsZero() {
				return nil, fmt.Errorf("ep_weave's search told no time of the last edit of %q", doc.Title)
			}
			seen[doc.ID] = true
			pads = append(pads, doc)
		}
	}
	return pads, nil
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
