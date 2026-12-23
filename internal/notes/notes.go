package notes

import (
	"errors"
	"os"
	"path"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrInvalid = fs.Invalid
	ErrDamaged = fs.Damaged
)

func (*Conflict) Error() string { return "note version conflict" }

// Keep the key in the immutable file, without changing the public response.
type noteContent struct {
	Key
	Note
	Version int `json:"version"`
}
type storedVersion struct {
	noteContent
	SHA256 string `json:"sha256"`
}

func (v storedVersion) result() *Version {
	return &Version{Note: v.Note, Version: v.Version, SHA256: v.SHA256}
}

func (v storedVersion) valid(k Key) bool {
	return v.Key == k && v.Version > 0 && fs.ID(v.RequestID) && v.SHA256 == fs.Digest(v.noteContent)
}

func history(r *os.Root, k Key, write bool) ([]storedVersion, *fs.Conflicts[storedVersion], error) {
	if !fs.ID(k.Study.ID) || !fs.ID(k.Branch) || !fs.ID(k.Node) {
		return nil, nil, ErrInvalid
	}
	if _, err := fs.Studies(r, "notes"); err != nil {
		return nil, nil, err
	}
	var cleanup fs.Cleanup
	if err := cleanup.Tree(r, path.Join("notes", k.Study.Dir()), 2); err != nil {
		return nil, nil, err
	}
	dir, err := fs.Dir(r, false, "notes", k.Study.Dir(), k.Branch, k.Node)
	var vs []storedVersion
	if err == nil {
		vs, err = fs.History(r, dir, func(v storedVersion, n int) string {
			if v.Version != n || !v.valid(k) {
				return ""
			}
			return v.RequestID
		})
	} else if write && errors.Is(err, os.ErrNotExist) {
		dir = path.Dir(File(k, 1))
		err = nil
	}
	if err != nil {
		return nil, nil, err
	}
	var copies *fs.Conflicts[storedVersion]
	if write {
		copies, err = fs.ReadConflicts(r, dir, func(v storedVersion) bool { return v.valid(k) })
		if err != nil {
			return nil, nil, err
		}
	}
	return vs, copies, cleanup.Apply(r)
}

// Read uses zero for the latest version. A missing note returns os.ErrNotExist.
func Read(workspace string, k Key, version int) (*Version, error) {
	return locked(workspace, func(r *os.Root) (*Version, error) { return ReadLocked(r, k, version) })
}
func ReadLocked(r *os.Root, k Key, version int) (*Version, error) {
	if version < 0 {
		return nil, ErrInvalid
	}
	vs, _, e := history(r, k, false)
	if e != nil {
		return nil, e
	}
	if version == 0 {
		version = len(vs)
	}
	if version == 0 || version > len(vs) {
		return nil, os.ErrNotExist
	}
	return vs[version-1].result(), nil
}

// Check reads one version as it lies on disk, whatever came after it, and changes
// nothing.
func Check(r *os.Root, k Key, version int) error {
	dir, e := fs.Dir(r, false, "notes", k.Study.Dir(), k.Branch, k.Node)
	if e != nil {
		return e
	}
	var v storedVersion
	if e = fs.Read(r, fs.Name(dir, version), &v); e != nil {
		return e
	}
	if v.Version != version || !v.valid(k) {
		return ErrDamaged
	}
	return nil
}

func locked(workspace string, fn func(*os.Root) (*Version, error)) (*Version, error) {
	r, e := fs.Root(workspace)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	l, e := fs.Lock(r, "dispatch.lock")
	if e != nil {
		return nil, e
	}
	defer l.Close()
	// A decision that was cut off may already have promised the next version.
	if e = record.Reconcile(r, nil); e != nil {
		return nil, e
	}
	return fn(r)
}
func Save(workspace string, w Write) (*Version, error) {
	return locked(workspace, func(r *os.Root) (*Version, error) { return SaveLocked(r, w) })
}

// SaveLocked and ReadLocked allow a decision transaction already holding
// dispatch.lock to use the same immutable history without taking it twice.
func SaveLocked(r *os.Root, w Write) (*Version, error) { return save(r, w, nil) }
func save(r *os.Root, w Write, stage func(string)) (*Version, error) {
	if w.BaseVersion < 0 || !fs.ID(w.RequestID) || w.DecisionRequestID != "" && !fs.ID(w.DecisionRequestID) || !utf8.ValidString(w.Text) {
		return nil, ErrInvalid
	}
	vs, copies, e := history(r, w.Key, true)
	if e != nil {
		return nil, e
	}
	var latest *Version
	if len(vs) > 0 {
		latest = vs[len(vs)-1].result()
	}
	conflict := w.BaseVersion != len(vs)
	for _, v := range vs {
		if v.RequestID == w.RequestID {
			if v.Note == w.Note {
				return v.result(), nil
			}
			conflict = true
			break
		}
	}
	content := noteContent{w.Key, w.Note, w.BaseVersion + 1}
	if content.Version < 1 {
		return nil, ErrInvalid
	}
	v := storedVersion{content, fs.Digest(content)}
	if conflict {
		if err := copies.KeepConflict(r, v); err != nil {
			return nil, err
		}
		return nil, &Conflict{latest}
	}
	dir, e := fs.Dir(r, true, "notes", w.Study.Dir(), w.Branch, w.Node)
	if e != nil {
		return nil, e
	}
	if e = fs.Publish(r, fs.Name(dir, v.Version), v, stage); e != nil {
		return nil, e
	}
	return v.result(), nil
}
