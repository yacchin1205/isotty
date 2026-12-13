package isotty

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"
	"time"

	hostreviewer "github.com/yazawa/isotty/internal/isotty/host/reviewer"
)

// runPlugin edits what this host adds to isotty for every project.
func (a *App) runPlugin(args []string) error {
	if len(args) == 0 || args[0] != "reviewer" {
		return errors.New("usage: isotty plugin reviewer add|remove <name> [flags] | clear | show")
	}
	return a.runPluginReviewer(args[1:])
}

// runPluginReviewer edits the reviewers that look at an answer before the
// human does. See docs/REVIEW.md.
func (a *App) runPluginReviewer(args []string) error {
	homeDir, err := isottyHome()
	if err != nil {
		return err
	}
	usage := errors.New("usage: isotty plugin reviewer add <name> --model <model> --threshold <score> [--url <url>] [--timeout <time>] | remove <name> | clear | show; isotty knows " + strings.Join(hostreviewer.Known, ", "))
	if len(args) == 0 {
		return usage
	}
	// clear is also the way out of a file this isotty cannot read.
	if args[0] == "clear" && len(args) == 1 {
		if err := hostreviewer.Save(homeDir, hostreviewer.Config{}); err != nil {
			return err
		}
		fmt.Fprintln(a.stdout, "Removed every reviewer.")
		return nil
	}
	cfg, err := hostreviewer.Load(homeDir)
	if err != nil {
		return fmt.Errorf("%w; `isotty plugin reviewer clear` removes the file", err)
	}
	index := func(name string) int {
		return slices.IndexFunc(cfg.Reviewers, func(r hostreviewer.Reviewer) bool { return r.Name == name })
	}
	switch {
	case args[0] == "add" && len(args) >= 2:
		fs := flag.NewFlagSet("plugin reviewer add", flag.ContinueOnError)
		fs.SetOutput(a.stderr)
		model := fs.String("model", "", "the model that answers, as `local-jev models` names it")
		at := fs.String("url", hostreviewer.LocalJevURL, "where the reviewer listens; the answers are sent there")
		timeout := fs.String("timeout", hostreviewer.DefaultTimeout, "how long one answer may take, such as 30s or 2m; past it the answer waits for you")
		threshold := fs.Float64("threshold", 0, "the score, from 0 to 1, from which you look yourself; what scores under it reaches the VM without you")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return usage
		}
		r := hostreviewer.Reviewer{Name: args[1], URL: *at, Timeout: *timeout}
		i := index(r.Name)
		if i >= 0 {
			r = cfg.Reviewers[i]
		}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "url":
				r.URL = *at
			case "timeout":
				r.Timeout = *timeout
			case "model":
				r.Model = *model
			case "threshold":
				r.Threshold = threshold
			}
		})
		if err := r.Validate(); err != nil {
			return err
		}
		// Nothing is saved until the reviewer has answered with the model.
		fmt.Fprintf(a.stdout, "Asking %s at %s a question with %s; its first answer waits for the model to load...\n", r.Name, r.URL, r.Model)
		score, took, err := hostreviewer.Check(context.Background(), r)
		if err != nil {
			fmt.Fprint(a.stderr, hostreviewer.Guide(r))
			return fmt.Errorf("%s was not set: %w", r.Name, err)
		}
		fmt.Fprintf(a.stdout, "It answered %.2f in %s; every read that waits for review takes it about that long first.\n", score, took.Round(100*time.Millisecond))
		if i >= 0 {
			cfg.Reviewers[i] = r
		} else {
			cfg.Reviewers = append(cfg.Reviewers, r)
		}
		if err := hostreviewer.Save(homeDir, cfg); err != nil {
			return err
		}
		fmt.Fprintln(a.stdout, describeReviewer(r))
		return nil
	case args[0] == "remove" && len(args) == 2:
		i := index(args[1])
		if len(args) != 2 || i < 0 {
			return fmt.Errorf("%s does not review on this host", args[1])
		}
		cfg.Reviewers = slices.Delete(cfg.Reviewers, i, i+1)
		fmt.Fprintf(a.stdout, "Removed %s\n", args[1])
		return hostreviewer.Save(homeDir, cfg)
	case args[0] == "show" && len(args) == 1:
		if len(cfg.Reviewers) == 0 {
			fmt.Fprintln(a.stdout, "No reviewer on this host.")
			return nil
		}
		for _, r := range cfg.Reviewers {
			fmt.Fprintln(a.stdout, describeReviewer(r))
			if err := hostreviewer.Alive(r); err != nil {
				fmt.Fprintf(a.stdout, "  not up, so every read waits for your review: %v\n", err)
			} else {
				fmt.Fprintln(a.stdout, "  up")
			}
		}
		fmt.Fprintf(a.stdout, "config: %s\n", hostreviewer.ConfigPath(homeDir))
		return nil
	}
	return usage
}

// describeReviewer says what the reviewer does to the reads of every
// project.
func describeReviewer(r hostreviewer.Reviewer) string {
	return fmt.Sprintf("%s at %s (%s), threshold %.2f, timeout %s: a read it scores under the threshold reaches the VM without you; the rest waits for your review with its score. isotty does not vouch for its judgement.", r.Name, r.URL, r.Model, *r.Threshold, r.Timeout)
}
