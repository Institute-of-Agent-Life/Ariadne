package groupcheck

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Store keeps the groups of products and the table of specifications.
type Store struct {
	Journal    *refs.Journal
	Dispatcher *branch.Dispatcher // knows who authorized a derived run
	Runs       string
	Workspace  string
}

const (
	groupKind = "product_group"
	gridKind  = "spec_grid"
)

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }
func blank(s string) bool        { return strings.TrimSpace(s) == "" }

// latest reads the newest version. The journal knows how many there were, so a lost
// one is not passed over.
func latest(v *refs.View, kind, id string) (refs.Object, error) {
	stored, err := v.Stored(kind)
	if err != nil {
		return refs.Object{}, err
	}
	x, err := v.Latest(kind, id)
	if last, ok := stored[id]; ok && (err != nil || x.Ref != last) {
		return refs.Object{}, errors.Join(refs.ErrDamaged, err)
	}
	return x, err
}

// put writes one version. check runs before any lock is taken and is left out for a
// request that was carried out already, because runs can change their standing since.
func put[T any](s *Store, r refs.Request, kind, id string, base int, check func() error, content func(*refs.Tx) (T, error)) (out T, ref refs.Ref, err error) {
	if !r.By.IsResearcher() {
		return out, ref, refs.ErrIdentity
	}
	res, done, err := s.Journal.Answered(r)
	if err == nil && !done {
		if err = check(); err == nil {
			res, err = s.Journal.Write(r, func(tx *refs.Tx) error {
				if _, err := latest(&tx.View, kind, id); err != nil && !errors.Is(err, refs.ErrNotFound) {
					return err
				}
				x, err := content(tx)
				if err == nil {
					_, err = tx.Put(kind, id, base, x)
				}
				return err
			})
		}
	}
	if err != nil {
		return out, ref, err
	}
	i := slices.IndexFunc(res.Outputs, func(o refs.Object) bool { return o.Ref.Kind == kind })
	if i < 0 {
		return out, ref, refs.ErrDamaged
	}
	out, err = refs.Read[T](res.Outputs[i])
	return out, res.Outputs[i].Ref, err
}
