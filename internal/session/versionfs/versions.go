package versionfs

import (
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
		if n == "conflicts" || temp.MatchString(n) {
			continue
		}
		if !strings.HasPrefix(n, "v") || !strings.HasSuffix(n, ".json") {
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

// KeepConflict is idempotent even if recovery itself dies after rename.
func KeepConflict[T any](r *os.Root, dir string, v T) error {
	d, e := Dir(r, true, strings.Split(dir+"/conflicts", "/")...)
	if e != nil {
		return e
	}
	names, e := Names(r, d)
	if e != nil {
		return e
	}
	name := func(n int) string { return path.Join(d, fmt.Sprintf("%d.json", n)) }
	for i := range names {
		var old T
		if err := Read(r, name(i+1), &old); err != nil {
			return Damaged
		}
		if Digest(old) == Digest(v) {
			return nil
		}
	}
	return Publish(r, name(len(names)+1), v, nil)
}
