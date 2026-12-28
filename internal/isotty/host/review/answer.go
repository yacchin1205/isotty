package review

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

// Passed is how an answer came to be handed to the VM: approved by the
// human in their review, made of lines they approved in earlier ones, let
// pass by a reviewer's score, or, with none of these, read from what the
// human approved in advance.
type Passed struct {
	Reviewed       bool
	ApprovedBefore bool
	Reviewer       string
	Score          float64
}

// Answer hands the VM the answer to its read: at once when the human
// approved in advance what it is read from, when they approved every line
// of it in earlier answers or when a reviewer on the host lets it pass, and
// otherwise once the human approved it in `isotty review`, which shows
// them the lines they have yet to read. The answer is rendered once first,
// so that one that cannot be made fails now and not before the human.
// record writes the audit record of an answer before the VM gets it, and
// withheld that of one the human kept back.
func (q *Queue) Answer(w http.ResponseWriter, req *http.Request, approve bool, wait time.Duration, render Render,
	record func(Rendered, Passed) error, withheld func() error) {
	deliver := func(rendered Rendered, how Passed) {
		if err := record(rendered, how); err != nil {
			gateway.WriteError(w, http.StatusBadGateway, "the answer is withheld because its audit record could not be written: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", rendered.ContentType)
		w.Write([]byte(rendered.Content))
	}
	hidden, err := q.Hidden()
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rendered, err := render(hidden)
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	if approve {
		deliver(rendered, Passed{})
		return
	}
	target := req.URL.RequestURI()
	render = q.marking(render)
	// A read before the human already stays theirs, as their decision on
	// it does.
	if !q.waits(target) {
		known, said, err := q.known(rendered.Display)
		if err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if said && !slices.Contains(known, false) {
			deliver(rendered, Passed{ApprovedBefore: true})
			return
		}
		verdict, noted := q.screen(req.Context(), unread(rendered.Display, known), render)
		if verdict.Pass {
			deliver(rendered, Passed{Reviewer: verdict.Reviewer, Score: verdict.Score})
			return
		}
		render = noted
	}
	// The first read learns at once that the human is asked, so that the
	// agent can tell them; the same read again waits for the decision.
	if id, fresh := q.Put(target, render); fresh {
		gateway.WriteError(w, http.StatusConflict, fmt.Sprintf("the answer waits for the human's review (#%d); ask the human now to run `isotty review` in the project on the host, then read it again: that read waits for their decision", id))
		return
	}
	final, outcome, id, err := q.Wait(req.Context(), target, render, wait)
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	switch outcome {
	case Approved:
		if err := q.approve(final.Display); err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		deliver(final, Passed{Reviewed: true, Reviewer: final.Reviewer, Score: final.Score})
	case Withheld:
		if err := withheld(); err != nil {
			gateway.WriteError(w, http.StatusBadGateway, "the audit record of the refusal could not be written: "+err.Error())
			return
		}
		gateway.WriteError(w, http.StatusForbidden, "the human withheld this answer in their review; do not try to read it another way")
	default:
		gateway.WriteError(w, http.StatusConflict, fmt.Sprintf("the human has not decided on the answer yet (#%d); ask them again to run `isotty review` in the project on the host, and read it again", id))
	}
}
