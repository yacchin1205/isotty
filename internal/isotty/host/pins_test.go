package host

import (
	"flag"
	"io"
	"slices"
	"testing"
)

// A command's flags are read wherever they stand among its arguments, a
// flag that takes a value with its value.
func TestFlagsStandAnywhereAmongTheArguments(t *testing.T) {
	for _, args := range [][]string{
		{"notes", "/home/me/notes", "--approve", "--profile", "work"},
		{"--approve", "notes", "--profile", "work", "/home/me/notes"},
		{"--profile=work", "notes", "/home/me/notes", "--approve"},
	} {
		fs := flag.NewFlagSet("host thing add", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		approve := fs.Bool("approve", false, "")
		profile := fs.String("profile", "", "")
		rest, err := parseAnywhere(fs, args)
		if err != nil || !slices.Equal(rest, []string{"notes", "/home/me/notes"}) || !*approve || *profile != "work" {
			t.Errorf("%v = %v, approve %v, profile %q, %v", args, rest, *approve, *profile, err)
		}
	}
	// What follows `--` is no flag, wherever the `--` stands.
	for _, args := range [][]string{
		{"--", "notes", "/home/me/notes", "--approve"},
		{"notes", "--", "/home/me/notes", "--approve"},
		{"notes", "/home/me/notes", "--", "--approve"},
	} {
		fs := flag.NewFlagSet("host thing add", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		approve := fs.Bool("approve", false, "")
		rest, err := parseAnywhere(fs, args)
		if err != nil || !slices.Equal(rest, []string{"notes", "/home/me/notes", "--approve"}) || *approve {
			t.Errorf("%v = %v, approve %v, %v", args, rest, *approve, err)
		}
	}
	fs := flag.NewFlagSet("host thing add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if _, err := parseAnywhere(fs, []string{"notes", "--no-such"}); err == nil {
		t.Error("a flag the command does not have was accepted")
	}
}
