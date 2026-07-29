package notice

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/platform/notify"
)

// Dispatcher drains the outbox. It runs in the worker, inside a tenant
// transaction, and is the only thing in the codebase that talks to a provider.
//
// Ordering is deliberate: claim (which increments attempts) → send → record.
// Incrementing on claim rather than on failure means a message that makes the
// worker crash still runs out of attempts instead of poisoning the queue
// forever.
type Dispatcher struct {
	repo      *Repository
	providers *notify.Registry
	// BatchSize bounds one transaction. A 5,000-parent circular is drained over
	// many ticks rather than in one transaction that blocks VACUUM for minutes.
	BatchSize int
}

func NewDispatcher(r *Repository, p *notify.Registry, batch int) *Dispatcher {
	if batch <= 0 {
		batch = 100
	}
	return &Dispatcher{repo: r, providers: p, BatchSize: batch}
}

type DispatchStats struct {
	Claimed int
	Sent    int
	Skipped int
	Failed  int
}

func (d *Dispatcher) Run(ctx context.Context, tx pgx.Tx) (DispatchStats, error) {
	var st DispatchStats

	pending, err := d.repo.ClaimPending(ctx, tx, d.BatchSize)
	if err != nil {
		return st, err
	}
	st.Claimed = len(pending)

	for _, p := range pending {
		res, err := d.providers.Dispatch(ctx, p.Channels, notify.Message{
			Kind:    p.Kind,
			Subject: p.Subject,
			Body:    p.Body,
			Phone:   p.Phone,
			Email:   p.Email,
			Tokens:  p.Tokens,
			HasUser: p.HasUser,
		})

		switch {
		case err == nil:
			st.Sent++
			if err := d.repo.MarkSent(ctx, tx, p.ID, res.Channel, res.Ref, res.DeclinedString()); err != nil {
				return st, err
			}

		case errors.Is(err, notify.ErrUnreachable):
			// Every channel declined: no phone number, no login, no token. There
			// is nothing to retry, and leaving it pending would make it a
			// permanent resident of the dispatcher's batch.
			st.Skipped++
			if err := d.repo.MarkTerminal(ctx, tx, p.ID, "skipped", res.DeclinedString()); err != nil {
				return st, err
			}

		default:
			// A provider genuinely errored. Release for another attempt; the
			// repository fails it once attempts are exhausted.
			st.Failed++
			if err := d.repo.Release(ctx, tx, p.ID, res.DeclinedString()); err != nil {
				return st, err
			}
		}
	}
	return st, nil
}

// PublishDue promotes scheduled notices whose time has come, fanning each into
// the outbox. Returns how many were published.
func (d *Dispatcher) PublishDue(ctx context.Context, tx pgx.Tx) (int, error) {
	due, err := d.repo.DueScheduled(ctx, tx)
	if err != nil {
		return 0, err
	}
	for _, id := range due {
		n, err := d.repo.Get(ctx, tx, id)
		if err != nil {
			return 0, err
		}
		recipients, err := d.repo.Recipients(ctx, tx, id, n.BranchID)
		if err != nil {
			return 0, err
		}
		if _, err := d.repo.Enqueue(ctx, tx, n.BranchID, n, recipients); err != nil {
			return 0, err
		}
		// uuid.Nil as publisher: nobody clicked anything, the schedule fired.
		if err := d.repo.SetStatus(ctx, tx, id, "published", nil, uuid.Nil); err != nil {
			return 0, err
		}
	}
	return len(due), nil
}
