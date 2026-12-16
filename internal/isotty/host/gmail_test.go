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
	if err := gmail.Save(project, "hash", home, gmail.ProjectConfig{Accounts: []gmail.AccountConfig{
		{Account: "me@example.com", Labels: []string{"a", "b"}, Approve: true},
		{Account: "work@example.com", Labels: []string{"a"}, Draft: true},
	}}); err != nil {
		t.Fatal(err)
	}
	remove := func(args string) error {
		return runGmail(project, "hash", home, append([]string{"remove"}, strings.Fields(args)...), io.Discard, io.Discard)
	}
	pinned := func() gmail.ProjectConfig {
		t.Helper()
		cfg, err := gmail.LoadPin(home, "hash")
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
	if me, _ := pinned().Find("me@example.com"); !slices.Equal(me.Labels, []string{"b"}) || !me.Approve {
		t.Fatalf("me = %+v", me)
	}
	if work, _ := pinned().Find("work@example.com"); !slices.Equal(work.Labels, []string{"a"}) || !work.Draft {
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
