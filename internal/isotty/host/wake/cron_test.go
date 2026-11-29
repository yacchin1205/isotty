package wake

import (
	"strings"
	"testing"
	"time"
)

func TestCronNext(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct{ spec, from, want string }{
		{"0 6 * * *", "2026-11-26 07:00", "2026-11-27 06:00"},
		{"0 6 * * *", "2026-11-26 05:59", "2026-11-26 06:00"},
		{"0 6 * * *", "2026-11-26 06:00", "2026-11-27 06:00"},
		{"*/15 * * * *", "2026-11-26 07:01", "2026-11-26 07:15"},
		{"0 9 * * 1-5", "2026-11-27 10:00", "2026-11-30 09:00"}, // Friday to Monday
		{"30 8 1 * *", "2026-11-26 07:00", "2026-12-01 08:30"},
		{"0 0 29 2 *", "2026-11-26 07:00", "2028-02-29 00:00"},
		{"0 12 * * 0", "2026-11-26 07:00", "2026-11-29 12:00"},
		{"0 12 * * 7", "2026-11-26 07:00", "2026-11-29 12:00"},
		{"0 6,18 * * *", "2026-11-26 07:00", "2026-11-26 18:00"},
	} {
		cron, err := ParseCron(c.spec)
		if err != nil {
			t.Fatalf("%s: %v", c.spec, err)
		}
		if got := cron.Next(at(c.from)); !got.Equal(at(c.want)) {
			t.Errorf("%s after %s = %s, want %s", c.spec, c.from, got.Format("2006-01-02 15:04"), c.want)
		}
	}
	for _, bad := range []string{"0 6 * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "*/0 * * * *", "a * * * *", "5-1 * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

// A recurring wake moves on past the times it missed; a one-time one goes.
func TestDoneMovesARecurringWakeOn(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 11, 26, 7, 0, 0, 0, time.Local)
	daily, err := Add(home, "abc", Request{Agent: "claude", Session: "s", At: now.AddDate(0, 0, -3), Cron: "0 6 * * *", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	once, err := Add(home, "abc", Request{Agent: "claude", Session: "s", At: now, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Done(home, "abc", daily, now, "delivered"); err != nil {
		t.Fatal(err)
	}
	if err := Done(home, "abc", once, now, "delivered"); err != nil {
		t.Fatal(err)
	}
	got, err := Load(home, "abc")
	if err != nil || len(got) != 1 || got[0].ID != daily.ID || !got[0].At.Equal(time.Date(2026, 11, 27, 6, 0, 0, 0, time.Local)) {
		t.Fatalf("after done: %+v %v", got, err)
	}
	if _, err := Add(home, "abc", Request{Agent: "claude", Session: "s", At: now, Cron: "61 * * * *", Prompt: "p"}); err == nil {
		t.Fatal("a bad cron was kept")
	}
}

// A one-time wake that never can be delivered is tried for MaxFailing from
// its first failure, however long it first waited for a busy conversation,
// then kept as given up, not due, until it is rerun.
func TestFailedGivesUpAfterTheLastTry(t *testing.T) {
	home := t.TempDir()
	now := time.Now().Truncate(time.Second)
	w, err := Add(home, "abc", Request{Agent: "claude", Session: "s", At: now, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Postpone(home, "abc", w.ID, now, now.Add(time.Hour), "busy"); err != nil {
		t.Fatal(err)
	}
	failed := now.Add(time.Hour)
	for at := failed; ; at = at.Add(10 * time.Minute) {
		outcome, err := Failed(home, "abc", w, at, 10*time.Minute, "gcloud: login expired")
		if err != nil {
			t.Fatal(err)
		}
		last := at.Add(10*time.Minute).Sub(failed) > MaxFailing
		if (outcome == Abandoned) != last || outcome == Skipped {
			t.Fatalf("at %v: outcome %v", at.Sub(failed), outcome)
		}
		if last {
			break
		}
	}
	got, _ := Load(home, "abc")
	if len(got) != 1 || !got[0].GivenUp || !got[0].Last.Failed {
		t.Fatalf("after the last try: %+v", got)
	}
	if _, ok := Due(got, now.Add(24*time.Hour)); ok {
		t.Fatal("a given-up wake is due")
	}
	if n, err := Rerun(home, "abc", now); err != nil || n != 1 {
		t.Fatalf("rerun: %d %v", n, err)
	}
	got, _ = Load(home, "abc")
	if due, ok := Due(got, now); !ok || due.ID != w.ID || due.GivenUp || !due.FailingSince.IsZero() {
		t.Fatalf("after rerun: %+v", got)
	}
	if _, err := Add(home, "abc", Request{Agent: "claude", Session: "s", At: now, Prompt: strings.Repeat("x", MaxPrompt+1)}); err == nil {
		t.Fatal("an overlong prompt was kept")
	}
}

// A recurring wake that could not be delivered is tried again until its
// next time comes, then waits for that time, and is tried afresh then.
func TestFailedRecurringWakeIsTriedUntilItsNextTime(t *testing.T) {
	home := t.TempDir()
	six := time.Date(2026, 11, 28, 6, 0, 0, 0, time.Local)
	w, err := Add(home, "abc", Request{Agent: "claude", Session: "s", At: six, Cron: "0 6 * * *", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := Failed(home, "abc", w, six, 10*time.Minute, "gcloud: login expired")
	got, _ := Load(home, "abc")
	if err != nil || outcome != Retried || len(got) != 1 || !got[0].At.Equal(six.Add(10*time.Minute)) {
		t.Fatalf("first failure: %v %v %+v", outcome, err, got)
	}
	// Twenty-four hours on, the next 06:00 comes before the next try.
	late := six.Add(23*time.Hour + 55*time.Minute)
	outcome, err = Failed(home, "abc", got[0], late, 10*time.Minute, "gcloud: login expired")
	got, _ = Load(home, "abc")
	if err != nil || outcome != Skipped || len(got) != 1 || !got[0].At.Equal(six.AddDate(0, 0, 1)) || !got[0].FailingSince.IsZero() {
		t.Fatalf("at the next time: %v %v %+v", outcome, err, got)
	}
	// Rerun makes it due now; one that was delivered is not rerun.
	if n, err := Rerun(home, "abc", late); err != nil || n != 1 {
		t.Fatalf("rerun: %d %v", n, err)
	}
	got, _ = Load(home, "abc")
	if err := Done(home, "abc", got[0], late, "delivered"); err != nil {
		t.Fatal(err)
	}
	if n, err := Rerun(home, "abc", late); err != nil || n != 0 {
		t.Fatalf("rerun after delivery: %d %v", n, err)
	}
}
