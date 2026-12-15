package runner

import (
	"context"
	"errors"
	"fmt"

	"github.com/sbroekhoven/brandhaardjes/internal/model"
	"github.com/sbroekhoven/brandhaardjes/internal/store"
)

// Outcomes of Add
const (
	AddEvent   = "event"   // Claude made it an event, or merged it into one
	AddSkipped = "skipped" // Claude says it is not an event for the site
	AddPending = "pending" // stored; the next update classifies it
	AddKnown   = "known"   // the article is already a source of an event
)

// AddResult says what happened to an article added by hand
type AddResult struct {
	Outcome string
	Event   *model.Event // for AddEvent and AddKnown
}

// Add stores an article someone added by hand and, when classifyNow is set and Claude is enabled,
// lets Claude decide right away whether it is an event. The keyword filter and the age limit for news
// do not apply: the person adding it thought it relevant, Claude has the final say. An article that
// was skipped before is classified again.
func (r *Runner) Add(ctx context.Context, it *model.RawItem, classifyNow bool) (AddResult, error) {
	if r.Cfg.Blocked(it.URL) {
		return AddResult{}, fmt.Errorf("%s is on a blocked domain", it.URL)
	}
	it.Source, it.State, it.Agenda = model.SourceManual, model.StatePending, nil
	old, err := r.Store.ItemByURL(it.URL)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if _, err := r.Store.AddItem(it, r.Now()); err != nil {
			return AddResult{}, err
		}
	case err != nil:
		return AddResult{}, err
	case old.State == model.StateDone:
		ev, err := r.Store.EventByID(old.EventID)
		if err != nil {
			return AddResult{}, fmt.Errorf("event %d: %w", old.EventID, err)
		}
		return AddResult{Outcome: AddKnown, Event: ev}, nil
	default:
		it.ID = old.ID
		if err := r.Store.RequeueItem(it); err != nil {
			return AddResult{}, err
		}
	}
	if !classifyNow || r.Classifier == nil {
		return AddResult{Outcome: AddPending}, nil
	}

	var sum ClassifySummary
	if !r.classifyBatch(ctx, []*model.RawItem{it}, &sum) {
		return AddResult{Outcome: AddPending}, errors.New("no answer from Claude; the next update tries again")
	}
	stored, err := r.Store.ItemByURL(it.URL)
	if err != nil {
		return AddResult{}, err
	}
	switch stored.State {
	case model.StateDone:
		ev, err := r.Store.EventByID(stored.EventID)
		if err != nil {
			return AddResult{}, fmt.Errorf("event %d: %w", stored.EventID, err)
		}
		return AddResult{Outcome: AddEvent, Event: ev}, nil
	case model.StateSkipped:
		return AddResult{Outcome: AddSkipped}, nil
	}
	return AddResult{Outcome: AddPending}, errors.New("the article could not be turned into an event (no date or place?); the next update tries again")
}
