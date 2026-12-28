package host

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/gmail"
)

func TestGmailRemoveOfSeveralAccounts(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	if err := gmail.File.Save(project, "hash", home, gmail.ProjectConfig{Accounts: []gmail.AccountConfig{
		{Account: "me@example.com", Labels: []string{"a", "b"}, Approved: []string{"a", "b"}},
		{Account: "work@example.com", Labels: []string{"a"}, Drafts: []string{"a"}},
	}}); err != nil {
		t.Fatal(err)
	}
	remove := func(args string) error {
		return runGmail(project, "hash", home, append([]string{"remove"}, strings.Fields(args)...), io.Discard, io.Discard)
	}
	pinned := func() gmail.ProjectConfig {
		t.Helper()
		cfg, err := gmail.File.LoadPin(home, "hash")
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if err := remove("--label a"); err == nil || !strings.Contains(err.Error(), "me@example.com, work@example.com") {
		t.Fatalf("a label of no account = %v", err)
	}
	if err := remove("--account work@example.com --label b"); err == nil {
		t.Fatal("a label of the other account was removed")
	}
	if err := remove("--account me@example.com --label a"); err != nil {
		t.Fatal(err)
	}
	// A label's approval goes with it, and a remove takes no flag that
	// would have it do another thing.
	if me, _ := pinned().Find("me@example.com"); !slices.Equal(me.Labels, []string{"b"}) || !slices.Equal(me.Approved, []string{"b"}) {
		t.Fatalf("me = %+v", me)
	}
	for _, flag := range []string{"--approve", "--draft"} {
		if err := remove("--account me@example.com --label b " + flag); err == nil {
			t.Fatalf("a remove with %s", flag)
		}
	}
	if me, _ := pinned().Find("me@example.com"); !slices.Equal(me.Labels, []string{"b"}) || !slices.Equal(me.Approved, []string{"b"}) {
		t.Fatalf("me = %+v", me)
	}
	if work, _ := pinned().Find("work@example.com"); !slices.Equal(work.Labels, []string{"a"}) || !slices.Equal(work.Drafts, []string{"a"}) {
		t.Fatalf("work = %+v", work)
	}
	if err := remove("--account work@example.com"); err != nil {
		t.Fatal(err)
	}
	if got := pinned().Addresses(); !slices.Equal(got, []string{"me@example.com"}) {
		t.Fatalf("accounts = %v", got)
	}
	// With one account left, it need not be named.
	if err := remove("--label b"); err != nil {
		t.Fatal(err)
	}
	if got := pinned().Addresses(); len(got) != 0 {
		t.Fatalf("accounts = %v", got)
	}
}
