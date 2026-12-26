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

// latest asks stored for the newest version.
const latest = 0

// stored reads one version as it was published. The journal knows all of them, so
// one that is lost or changed is damage, and ErrNotFound means that nobody ever
// stored it. An intact version can be read whatever became of the others.
func stored(v *refs.View, kind, id string, version int) (refs.Object, error) {
	if version < latest {
		return refs.Object{}, refs.ErrNotFound
	}
	list, unsure := v.Versions(kind, id)
	if unsure != nil && (version == latest || !errors.Is(unsure, refs.ErrDamaged)) {
		return refs.Object{}, unsure
	}
	read, want := func() (refs.Object, error) { return v.Version(kind, id, version) }, version
	if version == latest {
		read, want = func() (refs.Object, error) { return v.Latest(kind, id) }, refs.Last
	}
	x, err := read()
	if list == nil && unsure == nil {
		return x, err // a workspace that came without its journal
	}
	x, err = refs.Held(slices.Values(list), kind, id, want, x, err)
	if errors.Is(err, refs.ErrNotFound) && unsure != nil {
		err = unsure // the damaged entry may be the one that stored it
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
				if _, err := stored(&tx.View, kind, id, latest); err != nil && !errors.Is(err, refs.ErrNotFound) {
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
