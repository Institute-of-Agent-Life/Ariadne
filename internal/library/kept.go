package library

import (
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// These kinds are compared with what the journal says was stored. Whether a text looks
// sound does not show that it was changed since. An older version is only compared
// when a complete reference asks for it.
var recorded = []string{"source", "passage", "claim", "alignment", "start", "idea", "direction", "search", "screening"}

// kept is the last version of each object of a kind that was stored. It is empty for a
// study without a journal.
func (r *Reader) kept(kind string) map[string]refs.Ref {
	if !slices.Contains(recorded, kind) {
		return nil
	}
	list, ok := r.stored[kind]
	if !ok {
		var err error
		list, err = r.Stored(kind)
		r.unsure = r.unsure || err != nil
		r.stored[kind] = list
	}
	return list
}

// Unsure says that the journal does not tell of all that was read so far, because a
// part of it is damaged or missing.
func (r *Reader) Unsure() bool { return r.unsure }

// sound compares what was read, or that nothing was there, with the journal. A version
// that the journal does not know is shown, and the reader is unsure then.
func (r *Reader) sound(kind, id string, version int, o refs.Object, err error) (refs.Object, error) {
	want, ok := r.kept(kind)[id]
	switch {
	case err != nil && !isMissing(err) && !errors.Is(err, refs.ErrDigest):
		return o, err
	case ok && version == want.Version && o.Ref != want:
		return refs.Object{}, refs.ErrDamaged
	case r.stored[kind] != nil && err == nil && (!ok || version > want.Version):
		r.unsure = true
	}
	return o, err
}

// Latest does not take the version before for one that is lost.
func (r *Reader) Latest(kind, id string) (refs.Object, error) {
	o, err := r.View.Latest(kind, id)
	return r.sound(kind, id, max(o.Ref.Version, r.kept(kind)[id].Version), o, err)
}

func (r *Reader) Version(kind, id string, version int) (refs.Object, error) {
	o, err := r.View.Version(kind, id, version)
	return r.sound(kind, id, version, o, err)
}

func (r *Reader) Resolve(ref refs.Ref) (refs.Object, error) {
	o, err := r.View.Resolve(ref)
	if ref.Study != r.Study || err != nil && r.kept(ref.Kind)[ref.ID] != ref {
		return o, err // it is of another study, or the reference is wrong
	}
	return r.sound(ref.Kind, ref.ID, ref.Version, o, err)
}

// IDs also names what was stored and is gone.
func (r *Reader) IDs(kind string) ([]string, error) {
	out, err := r.View.IDs(kind)
	for id := range r.kept(kind) {
		out = append(out, id)
	}
	slices.Sort(out)
	return slices.Compact(out), err
}

// base reads the version that a change starts from. It has to be the latest.
func (r *Reader) base(kind string, h Head) (refs.Object, error) {
	o, err := r.Latest(kind, h.ID)
	if err == nil && o.Ref.Version != h.BaseVersion {
		err = &refs.Stale{Latest: o}
	}
	return o, err
}
