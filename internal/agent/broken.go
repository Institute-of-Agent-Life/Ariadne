package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// BrokenFile is a record that is gone, cut off or changed, by its name in the
// workspace, and the job that it is about if there is one.
type BrokenFile struct {
	Name, Job string
	cause     error
}

// Broken names the file that an error is about.
func Broken(name, job string, cause error) error { return &BrokenFile{name, job, cause} }

func (x *BrokenFile) Error() string {
	return fmt.Sprintf("%s: %s", x.Name, errors.Join(decisions.ErrDamaged, x.cause))
}

// Is reports damage. Whoever asks for the state of a job is told that it cannot be
// verified, as before its file had a name.
func (x *BrokenFile) Is(target error) bool {
	return target == decisions.ErrDamaged || target == jobs.ErrUnverified
}

// own reads a job of a task that is known by its id, and names it if it is broken.
func (r *Runner) own(id string) (*jobs.Job, error) {
	j, e := r.s.Get(id)
	if e == nil || errors.Is(e, os.ErrNotExist) {
		return j, e
	}
	name := "jobs/" + id + "/job.json"
	raw, bad := r.s.Root.ReadFile(name)
	if bad == nil && json.Unmarshal(raw, &j) == nil && j.ID == id && jobs.ID(j.RequestID) == id {
		return nil, e // something else that belongs to it
	}
	return nil, Broken(name, id, e)
}
