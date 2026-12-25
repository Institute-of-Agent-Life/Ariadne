package serve

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

var errUnrecorded = errors.New("活动日志写不进，所以不显示估计值")

// census knows which run belongs to which study. Each archive is read once, as
// long as none of its files changes.
type census struct {
	runs string

	mu    sync.Mutex
	known map[string]owned
}

type owned struct {
	study  refs.Study
	print  string
	result figures
}

// fingerprint changes when anybody touches a file of an archive, or what the
// receipts say about it. That takes no reading of the files.
func fingerprint(runs, id string) (string, error) {
	h := sha256.New()
	e := filepath.WalkDir(filepath.Join(runs, id), func(file string, _ fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		var s syscall.Stat_t
		if e = syscall.Lstat(file, &s); e == nil {
			fmt.Fprintf(h, "%q %d %d %v %v\n", file, s.Mode, s.Size, s.Mtimespec, s.Ctimespec)
		}
		return e
	})
	raw, bad := os.ReadFile(filepath.Join(runs, "RECEIPTS.jsonl"))
	if e = errors.Join(e, bad); e != nil {
		return "", e
	}
	for line := range bytes.Lines(raw) {
		if bytes.Contains(line, []byte(id)) {
			h.Write(line)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// owner says which study a usable run belongs to. The caller holds the lock.
func (l *census) owner(id string) (refs.Study, bool) {
	print, e := fingerprint(l.runs, id)
	if old := l.known[id]; e == nil && old.print == print {
		return old.study, true
	}
	delete(l.known, id)
	r := lineage.Open(l.runs + "/" + id)
	if e != nil || !r.Eligibility.OK() {
		return refs.Study{}, false
	}
	c, e := r.Coefficient()
	if e != nil {
		return refs.Study{}, false
	}
	x := owned{refs.Study{ID: r.Declaration.Study.ID, Synthetic: r.Declaration.Synthetic}, print, figures{c.Estimate, c.SE, c.N}}
	l.known[id] = x
	return x.study, true
}

// counted are the runs that matter to a study: those of it that can be used, those
// of it that cannot, and those that do not even say whose they are.
type counted struct{ whole, damaged, unknown []string }

func (c *census) of(study refs.Study) (out counted, e error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	dirs, e := os.ReadDir(c.runs)
	if e != nil {
		return out, e
	}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		s, usable := c.owner(d.Name())
		if !usable {
			id, synthetic, e := lineage.Owner(c.runs + "/" + d.Name())
			if e != nil {
				out.unknown = append(out.unknown, d.Name())
			} else if (refs.Study{ID: id, Synthetic: synthetic}) == study {
				out.damaged = append(out.damaged, d.Name())
			}
		} else if s == study {
			out.whole = append(out.whole, d.Name())
		}
	}
	return out, nil
}

type estimated struct {
	run    string
	result figures
}

// About is the study that an answer is about, as far as anybody can tell. Records
// from before the kind was written may be about the real study or the synthetic one
// with that id, and what names no study may be about any.
type About struct {
	ID   string
	Kind jobs.StudyKind
}

func Whole(study refs.Study) About { return About{study.ID, jobs.KindOf(study.Synthetic)} }

func (a About) may(be refs.Study) bool {
	return a.ID == "" || a.ID == be.ID && (a.Kind == jobs.Unsaid || a.Kind == jobs.KindOf(be.Synthetic))
}

// estimated lists the runs that can be used and that an answer may be about, with
// their results. Where the kind is not known these are the runs of both studies. The
// log has no field to say so: in both it looks like a result that was seen.
func (c *census) estimated(study About) (out []estimated, e error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	dirs, e := os.ReadDir(c.runs)
	if e != nil {
		return nil, e
	}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		if s, usable := c.owner(d.Name()); usable && study.may(s) {
			out = append(out, estimated{d.Name(), c.known[d.Name()].result})
		}
	}
	return out, nil
}

// Seen is a run whose estimate the researcher is about to see.
type Seen struct {
	Study  refs.Study
	Run    string
	SHA256 string
}

// ShownLog writes down which results the researcher saw, before they are shown.
// It notes a run once for each surface, as long as the process lives.
type ShownLog struct {
	*census
	workspace string
	process   string

	noted sync.Map
}

func (x Seen) ref() refs.Ref {
	return refs.Ref{Study: x.Study, Kind: "run", ID: x.Run, SHA256: x.SHA256}
}

func OpenShownLog(runs, workspace string) *ShownLog {
	return &ShownLog{census: &census{runs: runs, known: map[string]owned{}}, workspace: workspace, process: rand.Text()}
}

func (l *ShownLog) store(study refs.Study) *session.Store {
	return &session.Store{Workspace: l.workspace, Study: study}
}

// Cover notes that from now on every result of a study is written down. Whoever
// has runs already may have seen theirs.
func (l *ShownLog) Cover(study refs.Study) error {
	if _, done := l.noted.Load(study); done {
		return nil
	}
	started := func() (bool, error) {
		log, e := l.store(study).Events()
		for _, x := range log {
			if x.Type == session.CoverageStarted && x.Shown.Synthetic == study.Synthetic {
				return true, nil
			}
		}
		return false, e
	}
	done, e := started()
	if e != nil {
		return e
	}
	if !done {
		runs, e := l.of(study)
		if e != nil {
			return e
		}
		_, e = l.store(study).Append(session.Event{Actor: "researcher", Type: session.CoverageStarted, RequestID: "coverage-" + hashed([]byte(study.Dir()))[:32],
			Shown: &session.Shown{Synthetic: study.Synthetic, Older: len(runs.whole)+len(runs.damaged)+len(runs.unknown) > 0}})
		// Another process may have been first, with another answer about the runs.
		if e != nil {
			if done, _ := started(); !done {
				return e
			}
		}
	}
	l.noted.Store(study, true)
	return nil
}

// Note comes before an answer with estimates. If it fails, the answer must not
// be given.
func (l *ShownLog) Note(surface string, runs ...Seen) error {
	for _, x := range runs {
		key := surface + "\n" + x.Run
		if _, done := l.noted.Load(key); done {
			continue
		}
		if e := l.Cover(x.Study); e != nil {
			return errors.Join(errUnrecorded, e)
		}
		_, e := l.store(x.Study).Append(session.Event{Actor: "researcher", Type: session.ResultShown, RequestID: "shown-" + hashed([]byte(l.process + "\n" + key))[:32], Surface: surface,
			Shown: &session.Shown{Synthetic: x.Study.Synthetic, Run: x.Run, RunSHA256: x.SHA256}})
		if e != nil {
			return errors.Join(errUnrecorded, e)
		}
		l.noted.Store(key, true)
	}
	return nil
}

// Events tells the models what was seen. The coverage starts here at the latest,
// so a rule that is written before there is any run is known to be.
func (l *ShownLog) Events(study refs.Study) ([]causal.Event, bool, error) {
	out, whole := []causal.Event{}, true
	e := l.Cover(study)
	var log []session.Event
	if e == nil {
		log, e = l.store(study).Events()
	}
	if errors.Is(e, session.ErrDamaged) {
		// What can still be read may show that a result came first. Nothing can
		// show any more that it did not.
		log, _, e = l.store(study).Legible()
		whole = false
	}
	if e != nil {
		return nil, false, e
	}
	for _, x := range log {
		one := causal.Event{Seq: int(x.Seq), Kind: "other"}
		if x.Type == "log_repaired" {
			whole = false // a line was lost
		}
		if x.Shown != nil && x.Shown.Synthetic == study.Synthetic {
			one.Kind, one.Older = x.Type, x.Shown.Older
			if x.Type == session.ResultShown {
				one.Run = new(Seen{study, x.Shown.Run, x.Shown.RunSHA256}.ref())
			}
		}
		out = append(out, one)
	}
	return out, whole, nil
}

// SeenIn lists the runs whose estimates a table of contrasts has.
func SeenIn(t *contrast.Table) []Seen {
	out := []Seen{}
	for _, r := range t.Rows {
		if r.Estimate != nil {
			out = append(out, Seen{refs.Study{ID: r.Study, Synthetic: r.Synthetic}, r.Run, r.RunSHA256})
		}
	}
	return out
}

// SeenInSweep does the same for the summary of a sweep.
func (l *ShownLog) SeenInSweep(s *branch.Summary) ([]Seen, error) {
	out := []Seen{}
	for _, r := range s.Rows {
		if r.Estimate == "" {
			continue
		}
		x, e := l.Archived(r.Run)
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, nil
}

// Archived finds what the log says about a run that can be used.
func (l *ShownLog) Archived(id string) (Seen, error) {
	if !plainID.MatchString(id) {
		return Seen{}, lineage.ErrNotFound
	}
	raw, e := os.ReadFile(l.runs + "/" + id + "/run.json")
	if errors.Is(e, os.ErrNotExist) {
		e = lineage.ErrNotFound
	}
	if e != nil {
		return Seen{}, e
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, usable := l.owner(id)
	if !usable {
		return Seen{}, lineage.ErrIneligible
	}
	return Seen{s, id, hashed(raw)}, nil
}

// shown is for the answers that a run is read for. It answers itself when the
// log cannot be written.
func (a *api) shown(w http.ResponseWriter, surface string, runs ...string) bool {
	if a.desk == nil {
		return true
	}
	for _, id := range runs {
		x, e := a.desk.bench.Shown.Archived(id)
		if e == nil {
			e = a.desk.bench.Shown.Note(surface, x)
		}
		if e != nil {
			refuse(w, e)
			return false
		}
	}
	return true
}

// Quoted looks for estimates in what the older routes and commands return: in the
// tables, and in the words of proposals and of what was decided about them. On the
// desk each has a surface of its own, and then none is given.
func (l *ShownLog) Quoted(surface string, value any) error {
	switch v := value.(type) {
	case *contrast.Table:
		return l.Note(cmp.Or(surface, "contrast"), SeenIn(v)...)
	case *branch.SweepState:
		if v.Summary != nil {
			return l.Quoted(surface, v.Summary)
		}
	case *branch.Summary:
		runs, e := l.SeenInSweep(v)
		if e != nil {
			return e
		}
		return l.Note(cmp.Or(surface, "sweep"), runs...)
	case *branch.Proposal:
		return l.NoteReply(cmp.Or(surface, "task"), l.StudyOf(v.Base.Run), v)
	case *branch.ProposalState:
		return l.NoteReply(cmp.Or(surface, "task"), l.StudyOf(v.Proposal.Base.Run), v)
	case *branch.Adoption:
		return l.NoteReply(cmp.Or(surface, "task"), Whole(refs.Study{ID: v.Study, Synthetic: v.Synthetic}), v)
	case *branch.Judgment, []branch.Judgment, []branch.Refusal:
		return l.NoteReply(cmp.Or(surface, "task"), About{}, v)
	case []branch.ProposalState:
		for i := range v {
			if e := l.Quoted(surface, &v[i]); e != nil {
				return e
			}
		}
	case []branch.Adoption:
		for i := range v {
			if e := l.Quoted(surface, &v[i]); e != nil {
				return e
			}
		}
	case map[string]any:
		for _, x := range v {
			if e := l.Quoted(surface, x); e != nil {
				return e
			}
		}
	}
	return nil
}

// StudyOf names the study of a run that can be used, or none.
func (l *ShownLog) StudyOf(run string) About {
	x, e := l.Archived(run)
	if e != nil {
		return About{}
	}
	return Whole(x.Study)
}

// withBound adds the model that a derived run was proposed for. Any other run
// is answered as before.
func (a *api) withBound(id string, maps *lineage.Maps) (any, error) {
	if a.desk == nil {
		return maps, nil
	}
	var made struct {
		Derivation json.RawMessage `json:"derivation"`
	}
	raw, e := a.runs.ReadFile(id + "/run.json")
	if e != nil || json.Unmarshal(raw, &made) != nil || len(made.Derivation) == 0 || string(made.Derivation) == "null" {
		return maps, e
	}
	x, e := a.desk.bench.Shown.Archived(id)
	if e != nil {
		return nil, e
	}
	theory, state, e := a.desk.bench.Models.BoundTheory(x.Study, x.ref())
	if errors.Is(e, refs.ErrNotFound) {
		return maps, nil
	}
	if e == nil && theory != nil {
		e = a.desk.bench.Shown.Note("bound_map", x)
	}
	return struct {
		*lineage.Maps
		Bound *lineage.Theory `json:"bound_theory"`
		State string          `json:"bound_state"`
	}{maps, theory, state}, e
}

func (a *api) locateBound(w http.ResponseWriter, ctx lineage.Context, to string) {
	if a.desk == nil {
		failure(w, lineage.ErrNotFound)
		return
	}
	x, e := a.desk.bench.Shown.Archived(ctx.Run)
	var found causal.Located
	if e == nil {
		found, e = a.desk.bench.Models.LocateBound(x.Study, x.ref(), ctx.Object.ID, to)
	}
	if e != nil {
		refuse(w, e)
		return
	}
	reply(w, 200, found)
}
