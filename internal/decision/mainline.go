package decision

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Mainline is one version of what the researcher takes as the main result. It
// pins the notes of its branch, so that an old choice can be read as it was.
type Mainline struct {
	Schema            string         `json:"schema"`
	Study             record.Study   `json:"study"`
	Version           int            `json:"version"`
	BaseVersion       int            `json:"base_version"`
	FromVersion       int            `json:"from_version,omitempty"` // a withdrawal went back to it
	Branch            string         `json:"branch"`
	Run               string         `json:"run"`
	RunSHA256         string         `json:"run_sha256"`
	Scope             string         `json:"scope"`
	Notes             map[string]int `json:"notes"`
	Reason            string         `json:"reason"`
	Evidence          []record.Ref   `json:"evidence"`
	At                string         `json:"at"`
	DecisionRequestID string         `json:"decision_request_id"`
	SHA256            string         `json:"sha256"`
}

func (m Mainline) digest() string { m.SHA256 = ""; return fs.Digest(m) }

// Moved says that the mainline is not the one that a request starts from.
type Moved struct {
	Latest Mainline `json:"latest"`
}

func (*Moved) Error() string { return "主线已经改变" }
func (*Moved) Unwrap() error { return branch.ErrConflict }

// line reads the chosen mainlines of a study, oldest first, and the one that
// applies. Until the first choice this is the current baseline, as version zero.
// A study without one has no run there.
func line(d *branch.Dispatcher, log record.Log, study record.Study, baseline func(record.Study) (*branch.Facts, error)) ([]Mainline, Mainline, error) {
	r := d.Workspace()
	var none Mainline
	if !fs.ID(study.ID) {
		return nil, none, record.ErrInvalid
	}
	names, e := fs.Names(r, "mainline")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, none, e
	}
	for _, name := range names {
		if fs.ID(name) { // a study without its kind
			return nil, none, fmt.Errorf("%w：主线目录 %s 没有标明真实还是合成", record.ErrDamaged, name)
		}
	}
	dir, e := record.Folder(r, false, record.MainlineFile(study, 1))
	if e == nil {
		all, e := fs.History(r, dir, func(m Mainline, n int) string {
			if m.Schema != "ariadne.mainline/v1" || m.Version != n || m.Study != study {
				return ""
			}
			return path.Base(record.MainlineFile(study, n)) // the first two share a request
		})
		if e != nil || len(all) == 0 {
			return nil, none, errors.Join(record.ErrDamaged, e)
		}
		for _, m := range all {
			// The log has compared each output with its decision.
			x, name := log.Find(record.ID(m.DecisionRequestID)), record.MainlineFile(study, m.Version)
			if x == nil || !slices.ContainsFunc(x.Outputs, func(r record.Ref) bool { return r.File == name }) {
				return nil, none, fmt.Errorf("%w：主线版本 %d 没有决定", record.ErrDamaged, m.Version)
			}
		}
		return all, all[len(all)-1], nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return nil, none, e
	}
	f, e := baseline(study)
	if errors.Is(e, os.ErrNotExist) {
		return nil, Mainline{Study: study, Notes: map[string]int{}, Evidence: []record.Ref{}}, nil
	} else if e != nil {
		return nil, none, e
	}
	m, e := mainline(d, f)
	m.Reason = "隐含的初始主线"
	return nil, m, e
}

// mainline describes a run as a mainline of now.
func mainline(d *branch.Dispatcher, f *branch.Facts) (Mainline, error) {
	pinned, e := notes.LatestLocked(d.Workspace(), f.Study.ID, f.Branch)
	return Mainline{Schema: "ariadne.mainline/v1", Study: f.Study, Branch: f.Branch, Run: f.Run, RunSHA256: f.RunSHA256, Notes: pinned, Evidence: []record.Ref{}}, e
}

// Mainlines returns the mainline that applies and all that were ever chosen.
func Mainlines(d *branch.Dispatcher, study record.Study) (current Mainline, all []Mainline, e error) {
	e = d.Transact(func(d *branch.Dispatcher) error {
		log, e := record.All(d.Workspace())
		if e == nil {
			all, current, e = line(d, log, study, d.Baseline)
		}
		return e
	})
	return current, all, e
}
