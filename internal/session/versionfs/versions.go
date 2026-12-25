package versionfs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
)

func Name(dir string, n int) string { return path.Join(dir, fmt.Sprintf("v%d.json", n)) }

// History checks for holes and conflicting request identities, including
// versions older than the caller's base.
func History[T any](r *os.Root, dir string, verify func(T, int) string) ([]T, error) {
	names, e := Names(r, dir)
	if e != nil {
		return nil, e
	}
	count := 0
	for _, n := range names {
		// Read-only recovery inspects versions before it may remove a torn temp.
		if n == "conflicts" || versionTemp.MatchString(n) {
			continue
		}
		if !versionName.MatchString(n) {
			return nil, Damaged
		}
		count++
	}
	seen := map[string]bool{}
	out := make([]T, count)
	for i := range out {
		if err := Read(r, Name(dir, i+1), &out[i]); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, Damaged
			}
			return nil, err
		}
		id := verify(out[i], i+1)
		if !ID(id) || seen[id] {
			return nil, Damaged
		}
		seen[id] = true
	}
	return out, nil
}

// Conflicts indexes a single directory while the writer lock is held.
// Its count includes every file, even when two old copies have equal data.
type Conflicts[T any] struct {
	dir   string
	count int
	seen  map[string]bool
}

func (c *Conflicts[T]) name(n int) string { return path.Join(c.dir, fmt.Sprintf("%d.json", n)) }

// conflictIdentity projects only the outer envelope of a validated version.
// The stored key, request and submitted body remain intact, including any
// nested version references. The first copy retains all publication metadata.
func conflictIdentity(v any) string {
	raw, err := json.Marshal(v)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ""
	}
	delete(fields, "version")
	delete(fields, "sha256")
	delete(fields, "event_sha256")
	return Meaning(fields)
}

// ReadConflicts decodes the complete sequence before cleanup or repair.
// Never stop at the first matching copy: a later one may be damaged.
func ReadConflicts[T any](r *os.Root, dir string, valid func(T) bool) (*Conflicts[T], error) {
	c := &Conflicts[T]{dir: path.Join(dir, "conflicts"), seen: map[string]bool{}}
	_, err := Dir(r, false, strings.Split(c.dir, "/")...)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := Names(r, c.dir)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if copyTemp.MatchString(n) {
			continue
		}
		if !copyName.MatchString(n) {
			return nil, Damaged
		}
		c.count++
	}
	for i := 1; i <= c.count; i++ {
		var old T
		if err := Read(r, c.name(i), &old); err != nil || valid != nil && !valid(old) {
			return nil, Damaged
		}
		id := conflictIdentity(old)
		if id == "" {
			return nil, Damaged
		}
		c.seen[id] = true
	}
	return c, nil
}

// Plan reserves the copy number in memory. A pending recovery and the new
// request share the index and can never publish the same copy twice.
func (c *Conflicts[T]) Plan(r *os.Root, v T) func() error {
	digest := conflictIdentity(v)
	if digest == "" {
		return func() error { return Invalid }
	}
	if c.seen[digest] {
		return func() error { return nil }
	}
	c.seen[digest] = true
	c.count++
	file := c.name(c.count)
	return func() error {
		if _, err := Dir(r, true, strings.Split(c.dir, "/")...); err != nil {
			return err
		}
		return Publish(r, file, v, nil)
	}
}

func (c *Conflicts[T]) KeepConflict(r *os.Root, v T) error {
	publish := c.Plan(r, v)
	return publish()
}

func KeepConflict[T any](r *os.Root, dir string, v T) error {
	c, err := ReadConflicts[T](r, dir, nil)
	if err != nil {
		return err
	}
	return c.KeepConflict(r, v)
}
