package access

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Marker lies among the archived runs and tells which workspace they belong to,
// so that a command that works on the runs alone still finds the permissions.
const Marker = ".ariadne-work.json"

type marker struct {
	ID        string `json:"workspace_id"`
	Workspace string `json:"workspace"`
}

const identity = "access/.workspace.json"

// workspaceID reads the id of a workspace. It is empty if it has none yet.
func workspaceID(work *os.Root) (string, error) {
	var x marker
	e := load(work, identity, &x)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	if e == nil && !fs.ID(x.ID) {
		e = refs.ErrDamaged
	}
	return x.ID, e
}

// MarkLocked marks the runs as those of this workspace. Runs that belong to
// another one are refused, and a workspace that was moved is marked again.
func (s *Store) MarkLocked() error {
	if e := s.wired(s.Runs != nil); e != nil {
		return e
	}
	id, e := workspaceID(s.Work)
	if e != nil {
		return unknown("工作区标记", e)
	}
	if _, e = s.marked(id); e != nil {
		return e
	}
	if id == "" {
		id = "work-" + strings.ToLower(rand.Text())
		if e = s.save(s.Work, identity, marker{ID: id}); e != nil {
			return e
		}
	}
	// Another workspace holds another dispatch.lock. The folder is locked itself,
	// because a file for that would count as one of the runs.
	dir, e := s.Runs.Open(".")
	if e != nil {
		return e
	}
	for e = syscall.EINTR; e == syscall.EINTR; {
		e = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX)
	}
	if e != nil {
		return errors.Join(e, dir.Close())
	}
	defer fs.Unlock(dir)
	old, e := s.marked(id)
	if e != nil {
		return e
	}
	name, e := filepath.Abs(s.Work.Name())
	if e == nil {
		name, e = filepath.EvalSymlinks(name)
	}
	if e != nil {
		return e
	}
	if now := (marker{id, name}); now != old {
		return s.save(s.Runs, Marker, now)
	}
	return nil
}

// marked reads the marker, if there is one, and refuses that of another workspace.
func (s *Store) marked(id string) (marker, error) {
	var old marker
	e := load(s.Runs, Marker, &old)
	if none := errors.Is(e, os.ErrNotExist); e != nil && !none || !none && (id == "" || old.ID != id) {
		return old, unknown("工作区标记", errors.Join(e, ErrOther))
	}
	return old, nil
}

// ErrOther says that the runs belong to another workspace.
var ErrOther = errors.New("运行目录属于另一个工作区")

// Workspace finds the workspace of archived runs. Named is what the caller gave,
// or empty. The answer is empty only for runs that no workspace has marked: then
// nothing was checked, and the caller has to say so.
func Workspace(runs *os.Root, named string) (string, error) {
	var x marker
	e := load(runs, Marker, &x)
	if errors.Is(e, os.ErrNotExist) {
		return named, nil
	}
	if e == nil && (!fs.ID(x.ID) || !filepath.IsAbs(x.Workspace)) {
		e = refs.ErrDamaged
	}
	if e != nil {
		return "", unknown("工作区标记", e)
	}
	if named == "" {
		named = x.Workspace
	}
	work, e := os.OpenRoot(named)
	if e != nil {
		return "", unknown("工作区", e)
	}
	defer work.Close()
	id, e := workspaceID(work)
	if e == nil && id != x.ID {
		e = ErrOther
	}
	if e != nil {
		return "", unknown("工作区", e)
	}
	return named, nil
}
