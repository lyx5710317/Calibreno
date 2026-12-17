package readingsync

import (
	"context"
	"encoding/json"
	"strings"

	"dalibre/internal/readingstate"
)

// Pair is constructed after explicit pairing. Profile is the opaque
// credential-store index for this server and account, never a password.
type Pair struct {
	Library         *readingstate.Store
	Key             readingstate.Key
	Profile, Device string
	Book            Identity
	Cloud           Store
}

// Sync does at most one conditional upload. Pass allowDownload=false while
// the book is open to defer any remote jump until the reader agrees.
// Conflicts leave both positions intact, including on first pairing.
func (pair Pair) Sync(ctx context.Context, allowDownload bool) (Plan, error) {
	object, err := pair.Book.key()
	if err != nil || pair.Library == nil || pair.Cloud == nil || pair.Profile == "" || !token.MatchString(pair.Device) ||
		!strings.EqualFold(pair.Key.Format, pair.Book.Format) || pair.Key.Fingerprint != pair.Book.Fingerprint {
		return Plan{}, ErrRecord
	}
	channel := pair.Profile + "/" + object
	before, err := pair.Library.Checkpoint(ctx, pair.Key, channel)
	if err != nil {
		return Plan{}, err
	}
	var base *Record
	if len(before.Common) > 0 && (json.Unmarshal(before.Common, &base) != nil || base == nil) {
		return Plan{}, ErrRecord
	}
	plan, err := Inspect(ctx, pair.Cloud, pair.Book, base, before.Position)
	if err != nil {
		return Plan{}, err
	}
	if plan.Action == Upload {
		current, err := pair.Library.Checkpoint(ctx, pair.Key, channel)
		if err != nil {
			return Plan{}, err
		}
		if !before.SameRevision(current) || current.Position == nil {
			return Plan{}, ErrChanged
		}
		plan, err = plan.Publish(ctx, pair.Device, *current.Position)
		if err != nil {
			return Plan{}, err
		}
	}
	plan.checkpoint = before
	switch plan.Action {
	case Unchanged:
		if plan.Remote == nil || !before.Pending && base != nil && base.Revision == plan.Remote.Revision && before.ETag == plan.etag {
			return plan, nil
		}
	case Download:
		if !allowDownload {
			return plan, nil
		}
	default:
		return plan, nil
	}
	b, err := json.Marshal(plan.Remote)
	if err != nil {
		return Plan{}, ErrRecord
	}
	if err = pair.Library.CommitCheckpoint(ctx, before, plan.Remote.Position, b, plan.etag); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// LocalPosition is the position shown when asking which version to keep.
func (p Plan) LocalPosition() *readingstate.Position { return copyOf(p.local) }

// Resolve applies a choice only to the exact pair of positions the user saw.
// An intervening turn or a remote write requires a fresh review.
func (pair Pair) Resolve(ctx context.Context, shown Plan, keepLocal bool) (Plan, error) {
	if (shown.Action != Conflict && shown.Action != Download) || pair.Book != shown.id ||
		!token.MatchString(pair.Device) || pair.Library == nil || pair.Cloud == nil {
		return Plan{}, ErrRecord
	}
	cp, err := pair.Library.Checkpoint(ctx, pair.Key, pair.Profile+"/"+shown.key)
	if err != nil {
		return Plan{}, err
	}
	if !shown.checkpoint.SameRevision(cp) {
		return Plan{}, ErrChanged
	}
	fresh, err := Inspect(ctx, pair.Cloud, pair.Book, shown.base, cp.Position)
	if err != nil {
		return Plan{}, err
	}
	if fresh.Action != shown.Action || fresh.etag != shown.etag ||
		(fresh.Remote == nil) != (shown.Remote == nil) || fresh.Remote != nil && *fresh.Remote != *shown.Remote {
		return Plan{}, ErrChanged
	}
	var displaced *readingstate.Position
	if keepLocal {
		if cp.Position == nil {
			return Plan{}, ErrRecord
		}
		if fresh.Remote != nil {
			displaced = &fresh.Remote.Position
		}
		latest, err := pair.Library.Checkpoint(ctx, pair.Key, pair.Profile+"/"+shown.key)
		if err != nil {
			return Plan{}, err
		}
		if !latest.SameRevision(cp) {
			return Plan{}, ErrChanged
		}
		fresh, err = fresh.publish(ctx, pair.Device, *cp.Position)
		if err != nil {
			return Plan{}, err
		}
		if fresh.Action != Unchanged {
			return Plan{}, ErrChanged
		}
	}
	if fresh.Remote == nil {
		return Plan{}, ErrRecord
	}
	b, err := json.Marshal(fresh.Remote)
	if err != nil {
		return Plan{}, ErrRecord
	}
	if err = pair.Library.CommitResolved(ctx, cp, fresh.Remote.Position, b, fresh.etag, displaced); err != nil {
		return Plan{}, err
	}
	return fresh, nil
}
