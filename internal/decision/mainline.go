package decision

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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

// Chosen reads every mainline that was ever chosen for a study, oldest first,
// and finds the decision of each in the log. There is none before the first choice.
func Chosen(r *os.Root, log record.Log, study record.Study) ([]Mainline, error) {
	if !fs.ID(study.ID) {
		return nil, record.ErrInvalid
	}
	if _, e := fs.Studies(r, "mainline"); e != nil {
		return nil, e
	}
	dir, e := fs.Dir(r, false, "mainline", refs.Study(study).Dir())
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	all, e := fs.History(r, dir, func(m Mainline, n int) string {
		if m.Schema != "ariadne.mainline/v1" || m.Version != n || m.Study != study {
			return ""
		}
		return path.Base(record.MainlineFile(study, n)) // the first two share a request
	})
	if e != nil || len(all) == 0 {
		return nil, errors.Join(record.ErrDamaged, e)
	}
	for _, m := range all {
		// The log has compared each output with its decision.
		x, name := log.Find(record.ID(m.DecisionRequestID)), record.MainlineFile(study, m.Version)
		if x == nil || !slices.ContainsFunc(x.Outputs, func(r record.Ref) bool { return r.File == name }) {
			return nil, fmt.Errorf("%w：主线版本 %d 没有决定", record.ErrDamaged, m.Version)
		}
	}
	return all, nil
}

// line is Chosen with the mainline that applies. Until the first choice this is
// the current baseline, as version zero. A study without one has no run there.
func line(d *branch.Dispatcher, log record.Log, study record.Study, baseline func(record.Study) (*branch.Facts, error)) ([]Mainline, Mainline, error) {
	var none Mainline
	all, e := Chosen(d.Workspace(), log, study)
	if e != nil {
		return nil, none, e
	} else if len(all) > 0 {
		return all, all[len(all)-1], nil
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
	pinned, e := notes.LatestLocked(d.Workspace(), refs.Study(f.Study), f.Branch)
	return Mainline{Schema: "ariadne.mainline/v1", Study: f.Study, Branch: f.Branch, Run: f.Run, RunSHA256: f.RunSHA256, Notes: pinned, Evidence: []record.Ref{}}, e
}

// Mainlines returns the mainline that applies and all that were ever chosen.
func Mainlines(d *branch.Dispatcher, study record.Study) (current Mainline, all []Mainline, e error) {
	read := func(d *branch.Dispatcher) error {
		log, e := record.All(d.Workspace())
		if e == nil {
			all, current, e = line(d, log, study, d.Baseline)
		}
		return e
	}
	// Nothing writes to an opened handoff, so there is no lock to take.
	if errors.Is(jobs.Received(d.Workspace()), jobs.ErrReceived) {
		e = read(d)
	} else {
		e = d.Transact(read)
	}
	return current, all, e
}
