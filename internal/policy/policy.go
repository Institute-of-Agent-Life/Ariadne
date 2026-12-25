// Package policy resolves grants under the workspace dispatch lock.
package policy

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func Local() string          { return digest([]byte("ariadne-local")) }

type Channel struct {
	Fingerprint string `json:"executor_fingerprint"`
	Autonomy    string `json:"autonomy"`
	Egress      string `json:"egress"`
}

type Object struct {
	SelectionSHA256  string   `json:"selection_sha256,omitempty"`
	WallSeconds      int64    `json:"wall_seconds,omitempty"`
	Excerpt          bool     `json:"excerpt,omitempty"`
	Study            string   `json:"study"`
	BaseRunSHA256    string   `json:"base_run_sha256"`
	Selection        string   `json:"selection"`
	SelectionVersion int      `json:"selection_version"`
	Scopes           []string `json:"scopes"`
	Scripts          []string `json:"scripts"`
	ChangeSHA256     string   `json:"code_change_sha256,omitempty"`
	// Records from before this was written say nothing here.
	Synthetic jobs.StudyKind `json:"synthetic,omitzero"`
	// Runless is the object of a grant for a study that has no run yet. All that
	// belongs to a run stays empty then.
	Runless json.RawMessage `json:"runless,omitempty"`
}

// Owner is the study of the object that a record holds.
func (o Object) Owner(record string) (refs.Study, error) {
	return jobs.Owner(record, o.Study, o.Synthetic)
}

type Grant struct {
	ID          string        `json:"id"`
	Fingerprint string        `json:"executor_fingerprint"`
	Action      string        `json:"action"`
	Object      Object        `json:"object"`
	Limits      budget.Limits `json:"limits"`
	ExpiresAt   time.Time     `json:"expires_at"`
}

type Change struct {
	Policy  Policy `json:"policy"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}
type Policy struct {
	Schema    string             `json:"schema"`
	Study     string             `json:"study"`
	Version   int                `json:"version"`
	Channels  map[string]Channel `json:"channels"`
	Grants    []Grant            `json:"grants"`
	AlwaysAsk []string           `json:"always_ask"`
	Risks     []string           `json:"risks,omitempty"`
	Synthetic jobs.StudyKind     `json:"synthetic,omitzero"`
	// Listed says that latestFile was kept when this was published.
	Listed bool `json:"listed,omitempty"`
	// Repaired says what was gone when the researcher published this.
	Repaired *jobs.Loss `json:"repaired,omitempty"`
	// Since is the last version that was Repaired. No work goes on by one before it.
	Since int `json:"since,omitempty"`
	// Stopped is the work that this ends, by what it no longer grants. It is on record,
	// as the pending file can be lost before all of it was stopped.
	Stopped []string `json:"stopped_jobs,omitempty"`
}

var safe = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,199}$")
var ErrDenied = errors.New("没有有效授予")

func load(s *jobs.Store, name string, x any) error {
	raw, e := s.Root.ReadFile(name)
	if e != nil {
		return e
	}
	return json.Unmarshal(raw, x)
}

// Current refuses to answer while a publication is unfinished. The previous
// version may hold a grant which the pending one withdraws. Stores with the
// policy hooks finish it on their next locked operation.
func Current(s *jobs.Store, study refs.Study) (Policy, error) {
	var m Change
	if e := load(s, pendingFile, &m); e == nil && m.Policy.Study == study.ID && m.Policy.Synthetic != other(study) {
		return Policy{}, fmt.Errorf("策略發布未完成: %w", jobs.ErrUnverified)
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return Policy{}, jobs.ErrUnverified
	}
	return published(s, study)
}

// other is the kind of the study that has the same id as this one.
func other(study refs.Study) jobs.StudyKind { return jobs.KindOf(!study.Synthetic) }

func versionFile(study refs.Study, n int) string {
	return fmt.Sprintf("policy/%s/v%d.json", study.Dir(), n)
}

// Version reads one publication, which never changes.
func Version(s *jobs.Store, study refs.Study, n int) (Policy, error) {
	var p Policy
	if !safe.MatchString(study.ID) {
		return p, ErrDenied
	}
	e := load(s, versionFile(study, n), &p)
	if errors.Is(e, os.ErrNotExist) {
		return p, e
	}
	// An earlier version does not say the kind. Its directory does.
	kind := jobs.KindOf(study.Synthetic)
	if p.Synthetic == jobs.Unsaid {
		p.Synthetic = kind
		for i := range p.Grants {
			if o := &p.Grants[i].Object; o.Synthetic == jobs.Unsaid {
				o.Synthetic = kind
			}
		}
	}
	if e != nil || p.Study != study.ID || p.Synthetic != kind || p.Version != n || p.Schema != "ariadne.policy/v1" {
		return p, ErrDenied
	}
	return p, nil
}

func Publish(s *jobs.Store, p Policy, confirmed bool, base int) error {
	return publish(s, p, confirmed, base, false)
}

// Republish is the way on after a loss, from what Lost says was the last version. All
// work of the study that has not ended is stopped, whatever is granted now.
func Republish(s *jobs.Store, p Policy, confirmed bool, base int) error {
	return publish(s, p, confirmed, base, true)
}

func publish(s *jobs.Store, p Policy, confirmed bool, base int, after bool) error {
	if !confirmed {
		return ErrDenied
	}
	return s.Locked(func() error {
		if e := replay(s); e != nil {
			return e
		}
		study, e := jobs.Owner("策略", p.Study, p.Synthetic)
		if e != nil {
			return e
		}
		if e = finish(s); e != nil {
			return e
		}
		gone, e := Lost(s, study)
		if e != nil {
			return e
		}
		var old Policy
		if after && gone == nil {
			return jobs.ErrConflict // nothing is missing
		} else if after {
			old.Version = gone.Last
		} else if gone != nil {
			return gone
		} else if old, e = published(s, study); e != nil {
			return e
		}
		if old.Version != base {
			return jobs.ErrConflict
		}
		uses, e := s.Uses()
		if e != nil {
			return e
		}
		stopped, e := unended(s, study) // what cannot be read stops this before it begins
		if e != nil {
			return e
		}
		p.Schema = "ariadne.policy/v1"
		p.Version, p.Listed = max(old.Version, highest(uses, study))+1, true
		p.Repaired, p.Since = nil, old.Since
		if after {
			gone.Stopped = stopped
			p.Repaired, p.Since = gone, p.Version
		}
		p.Stopped = nil // whatever the caller read before
		p.AlwaysAsk = []string{"关键清洗", "模型设置", "正式验证", "写回主线", "采纳结论", "新增付费", "扩大外发"}
		seen := map[string]bool{}
		for id, ch := range p.Channels {
			if !safe.MatchString(id) || seen[ch.Fingerprint] || ch.Fingerprint == "" || !slices.Contains([]string{"suggest", "branch", "simulate", "trial", "explore"}, ch.Autonomy) || !slices.Contains([]string{"none", "summary", "excerpt", "full"}, ch.Egress) {
				return ErrDenied
			}
			if _, e := recorded(s, ch.Fingerprint); e != nil {
				return e
			}
			seen[ch.Fingerprint] = true
		}
		ids := map[string]bool{}
		for _, g := range p.Grants {
			if _, e := g.Object.Owner("授予 " + g.ID); e != nil {
				return e
			}
			if !safe.MatchString(g.ID) || ids[g.ID] || g.Fingerprint == "" || g.Object.Study != p.Study || g.Object.Synthetic != p.Synthetic || g.Limits.Count < 0 || g.Limits.Cost < 0 || g.Limits.Seconds < 0 || g.Limits.Processes < 0 {
				return ErrDenied
			}
			if !g.sound() {
				return ErrDenied
			}
			if !seen[g.Fingerprint] && g.Fingerprint != Local() {
				if _, e := recorded(s, g.Fingerprint); e != nil {
					return e
				}
			}
			ids[g.ID] = true
		}
		if !after {
			if p.Stopped, e = p.ends(s); e != nil {
				return e
			}
		}
		data, _ := json.Marshal(p)
		if e = s.SaveLocked(pendingFile, Change{p, p.Version, digest(data)}); e != nil {
			return e
		}
		if e = s.Boundary("policy-pending"); e != nil {
			return e
		}
		return replay(s)
	})
}

const pendingFile = "policy/pending.json"

func replay(s *jobs.Store) error {
	var m Change
	if e := load(s, pendingFile, &m); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return jobs.ErrUnverified
	}
	p := m.Policy
	data, _ := json.Marshal(p)
	if m.Version != p.Version || p.Version < 1 || digest(data) != m.SHA256 || p.Schema != "ariadne.policy/v1" {
		return jobs.ErrUnverified
	}
	study, e := jobs.Owner(pendingFile, p.Study, p.Synthetic)
	if e != nil {
		return e
	}
	// The researcher confirmed a version that comes after all that was known then. So
	// what is lost before it does not stop it, only one that came later does.
	x, e := known(s, study)
	if e != nil {
		return e
	}
	name := versionFile(study, p.Version)
	b, e := s.Root.ReadFile(name)
	if last := x.last(); last > p.Version || last == p.Version && e != nil {
		return fmt.Errorf("%w：%s 是第 %d 版，但已经有第 %d 版", jobs.ErrConflict, pendingFile, p.Version, last)
	}
	if errors.Is(e, os.ErrNotExist) {
		e = s.SaveLocked(name, p)
	} else if e == nil && digest(b) != m.SHA256 {
		e = jobs.ErrConflict
	}
	if e != nil {
		return e
	}
	if e = s.Boundary("policy-version"); e != nil {
		return e
	}
	last, _ := latest(s)
	if last == nil { // the others that were in a lost one stay unknown
		last = map[string]int{}
	}
	last[study.Dir()] = p.Version
	if e = s.SaveLocked(latestFile, last); e != nil {
		return e
	}
	if e = s.Boundary("policy-listed"); e != nil {
		return e
	}
	if p.Repaired == nil && p.Stopped == nil { // one from before says nothing of it
		if p.Stopped, e = p.ends(s); e != nil {
			return e
		}
	}
	if e = p.stop(s); e != nil {
		return e
	}
	if e = s.Boundary("policy-complete"); e != nil {
		return e
	}
	return s.RemoveLocked(pendingFile)
}

// ends finds the work whose grant a publication withdraws. An old pending file can come
// back, so work that goes by this version already is left alone.
func (p Policy) ends(s *jobs.Store) (out []string, e error) {
	study := refs.Study{ID: p.Study, Synthetic: p.Synthetic == jobs.Synthetic}
	active, e := s.Active()
	if e != nil {
		return nil, e
	}
	for _, j := range active {
		if over(j) || exempt(j) || j.PolicyVersion >= p.Version { // the policy says nothing about local work
			continue
		}
		if in, grant, e := concerns(s, j, study); e != nil {
			return nil, e
		} else if in && grant != nil && !retained(s, j, p, *grant) {
			out = append(out, j.ID)
		}
	}
	slices.Sort(out)
	return out, nil
}

// stop ends what a publication ends.
func (p Policy) stop(s *jobs.Store) error {
	ends := p.Stopped
	if p.Repaired != nil {
		ends = p.Repaired.Stopped
	}
	if len(ends) == 0 {
		return nil
	}
	active, e := s.Active()
	if e != nil {
		return e
	}
	for _, j := range active {
		if over(j) || !slices.Contains(ends, j.ID) {
			continue
		}
		if e = s.RevokeLocked(j, "授予已撤销"); e != nil {
			return e
		}
		if e = s.Boundary("policy-stopped"); e != nil {
			return e
		}
	}
	return nil
}

func over(j *jobs.Job) bool { return j.Terminal() || j.StopRequested && !j.Unstarted() }

// concerns reports work on a study, or that may be on it. The grant is what was set
// aside for it. It is nil if neither the task nor what was set aside names a study.
func concerns(s *jobs.Store, j *jobs.Job, study refs.Study) (in bool, grant *string, e error) {
	t, e := s.TaskOf(j.TaskID)
	if e != nil {
		return false, nil, e
	}
	// Work that does not say its kind may lose its grant here.
	if t.Study != "" && (t.Study != study.ID || t.Synthetic == other(study)) {
		return false, nil, nil
	}
	var r budget.Commitment
	if load(s, "jobs/"+j.ID+"/commitment.json", &r) == nil && (r.Study != study.ID || r.Synthetic == other(study)) {
		return false, nil, nil
	}
	if t.Study == "" && r.Study == "" {
		return j.Executor != "" && uses(s, j, study), nil, nil
	}
	return true, &r.Grant, nil
}

// unended is the work that a publication after a loss stops, whatever is granted now.
func unended(s *jobs.Store, study refs.Study) (out []string, e error) {
	active, e := s.Active()
	if e != nil {
		return nil, e
	}
	for _, j := range active {
		if j.Terminal() {
			continue
		}
		if in, _, e := concerns(s, j, study); e != nil {
			return nil, e
		} else if in {
			out = append(out, j.ID)
		}
	}
	slices.Sort(out)
	return out, nil
}

// newest are the policies that the studies go by now. One that cannot be read says
// nothing here.
func newest(s *jobs.Store) (out []Policy) {
	dirs, _ := fs.ReadDir(s.Root.FS(), "policy")
	for _, d := range dirs {
		if id, synthetic, ok := versionfs.ParseStudy(d.Name()); ok {
			if p, e := beside(s, refs.Study{ID: id, Synthetic: synthetic}, func(int) bool { return true }, slices.Max[[]int]); e == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// finish stops what these publications were to stop, also if the pending file was lost
// before that was done.
func finish(s *jobs.Store) error {
	for _, p := range newest(s) {
		if e := p.stop(s); e != nil {
			return e
		}
	}
	return nil
}

// uses reports work on this study by what it reads, for work that names no study. It
// is taken for work on this one where that cannot be told either.
func uses(s *jobs.Store, j *jobs.Job, study refs.Study) bool {
	raw, e := s.ResourceObject(j)
	var o Object
	return e != nil || json.Unmarshal(raw, &o) != nil || o.Study == study.ID && o.Synthetic != other(study)
}

func retained(s *jobs.Store, j *jobs.Job, p Policy, grant string) bool {
	before, e := beside(s, refs.Study{ID: p.Study, Synthetic: p.Synthetic == jobs.Synthetic}, func(i int) bool { return i < p.Version }, slices.Max[[]int])
	if e != nil {
		return false
	}
	for _, g := range before.Grants {
		if g.Fingerprint != j.Executor || !slices.Contains(j.GrantIDs, g.ID) || grant != "" && grant != g.ID || g.Action != Action(j, g.Action == "read_excerpt") {
			continue
		}
		for _, next := range p.Grants {
			if next.ID != g.ID || next.Fingerprint != g.Fingerprint || next.Action != g.Action {
				continue
			}
			if !next.ExpiresAt.Equal(g.ExpiresAt) && !next.ExpiresAt.After(time.Now()) {
				continue
			}
			bound := *j
			bound.GrantIDs = []string{next.ID}
			if _, e := p.authorize(&bound, g.Object, g.Action, time.Time{}); e == nil {
				return true
			}
		}
	}
	return false
}

type Resolver func(*jobs.Job) (Object, error)

func exempt(j *jobs.Job) bool {
	return (j.Kind == "preview" || j.Kind == "run") && j.Executor == Local() && j.CodeChange == ""
}

func Action(j *jobs.Job, excerpt bool) string {
	switch j.Kind {
	case "preview":
		return "preview"
	case "run":
		return "run_derived"
	case "model_turn":
		return "model_call"
	case "assist":
		return "assist_code"
	case "yuki":
		return "yuki_delegate"
	case jobs.LibrarySearch:
		return "search_library"
	case "tool_call":
		switch j.Tool {
		case "describe_run", "contrast":
			return "read_summary"
		case "describe_unit":
			if excerpt {
				return "read_excerpt"
			}
			return "read_summary"
		case "propose", "note", "suggest":
			return "propose"
		case "preview":
			return "preview"
		case "request_run":
			return "run_derived"
		}
	}
	return ""
}

func covers(allowed, needed []string) bool {
	for _, x := range needed {
		if !slices.Contains(allowed, x) {
			return false
		}
	}
	return true
}

var ranks = map[string]int{"suggest": 1, "branch": 2, "simulate": 3, "trial": 4, "explore": 5}
var required = map[string]int{"model_call": 1, "read_summary": 1, "read_excerpt": 1, "read_source": 1, "search_library": 1, "propose": 2, "assist_code": 2, "preview": 3, "run_derived": 4, "background": 5, "yuki_delegate": 5}

func Allows(level, action string) bool {
	return action == "resume_after_risk" || required[action] > 0 && ranks[level] >= required[action]
}

// Given lists the grants of an executor for these actions, and for going on
// after a pause. The final review decides whether one of them fits.
func (p Policy) Given(fp string, actions ...string) []string {
	ids := []string{}
	for _, g := range p.Grants {
		if g.Fingerprint == fp && (g.Action == "resume_after_risk" || slices.Contains(actions, g.Action)) {
			ids = append(ids, g.ID)
		}
	}
	return ids
}
func (p Policy) Authorize(j *jobs.Job, o Object, action string) (budget.Request, error) {
	return p.authorize(j, o, action, time.Now())
}
func (p Policy) authorize(j *jobs.Job, o Object, action string, now time.Time) (budget.Request, error) {
	var r budget.Request
	if action == "" || slices.Contains(p.AlwaysAsk, action) || j.Executor == "" || p.Study != o.Study || p.Synthetic != o.Synthetic || j.PolicyVersion > p.Version {
		return r, ErrDenied
	}
	if j.PolicyVersion < p.Since {
		return r, fmt.Errorf("%w：策略遗失后重新发布成了第 %d 版，工作依据的还是之前的第 %d 版", ErrDenied, p.Since, j.PolicyVersion)
	}
	if j.PolicyVersion < 1 && !exempt(j) {
		return r, fmt.Errorf("%w：工作 %s 没有写明依据哪一版策略", ErrDenied, j.ID)
	}
	local := j.Kind == "preview" || j.Kind == "run"
	r.Study, r.Synthetic = o.Study, o.Synthetic
	r.Local = budget.LocalProcess(j.Kind)
	if j.Executor == Local() && (local || j.Kind == jobs.LibrarySearch) {
		r.Channel = "local"
	} else {
		for id, ch := range p.Channels {
			if ch.Fingerprint == j.Executor {
				if !Allows(ch.Autonomy, action) || ch.Egress == "none" && !local || action == "read_excerpt" && ch.Egress == "summary" {
					return r, ErrDenied
				}
				r.Channel = id
				break
			}
		}
		if r.Channel == "" {
			return r, ErrDenied
		}
	}
	if !local && j.Kind != "tool_call" {
		r.Price = r.Channel + "/" + action
	}
	for _, g := range p.Grants {
		if g.Fingerprint != j.Executor || g.Action != action || !slices.Contains(j.GrantIDs, g.ID) || !g.ExpiresAt.After(now) {
			continue
		}
		a := g.Object
		if len(a.Runless)+len(o.Runless) > 0 {
			if !a.coversRunless(action, o) {
				continue
			}
			r.Grant, r.Limits, r.Seconds = g.ID, g.Limits, max(1, o.WallSeconds)
			return r, nil
		}
		if o.SelectionSHA256 != "" && a.SelectionSHA256 != o.SelectionSHA256 || action == "read_excerpt" && (o.SelectionSHA256 == "" || o.Selection == "" || o.SelectionVersion != 0) {
			continue
		}
		if a.Study != o.Study || a.Synthetic != o.Synthetic || a.BaseRunSHA256 != o.BaseRunSHA256 || a.Selection != o.Selection || a.SelectionVersion != o.SelectionVersion || !covers(a.Scopes, o.Scopes) || !covers(a.Scripts, o.Scripts) {
			continue
		}
		if j.CodeChange != "" && (len(o.Scripts) == 0 || action == "preview" && (o.ChangeSHA256 == "" || a.ChangeSHA256 != o.ChangeSHA256)) {
			continue
		}
		r.Grant = g.ID
		r.Limits = g.Limits
		r.Seconds = max(1, o.WallSeconds)
		return r, nil
	}
	return r, ErrDenied
}

func Attach(s *jobs.Store, resolve Resolver) { AttachVerified(s, resolve, nil) }
func AttachVerified(s *jobs.Store, resolve Resolver, device func() (string, error)) {
	s.ReplayPolicy = func() error { return replay(s) }
	s.InitializeMetering = func() error { return budget.Initialize(s) }
	s.RepairMetering = func() error {
		if e := budget.Repair(s); e != nil {
			return e
		}
		return finish(s)
	}
	s.RepairCharge = func(j *jobs.Job) error { return budget.RepairCharge(s, j) }
	s.CheckAllocation = func(j *jobs.Job, study refs.Study, channel, grant string) error {
		if exempt(j) {
			if channel != "local" || grant != "" {
				return jobs.ErrUnverified
			}
			return nil
		}
		if !safe.MatchString(study.ID) || grant == "" {
			return jobs.ErrUnverified
		}
		// A proposal's default task can also be used by the researcher,
		// so its channel alone does not identify the bound agent.
		if j.Executor != Local() {
			p, e := Version(s, study, j.PolicyVersion)
			if e != nil {
				gone := lossOf(study)
				gone.Last, gone.Missing = j.PolicyVersion, []int{j.PolicyVersion}
				if forgotten(s, study, j.PolicyVersion) {
					return errors.Join(gone, os.ErrNotExist)
				}
				return gone
			}
			if p.Channels[channel].Fingerprint != j.Executor {
				return jobs.ErrUnverified
			}
			for _, g := range p.Grants {
				if g.ID == grant && (g.Fingerprint != j.Executor || Action(j, g.Action == "read_excerpt") != g.Action) {
					return jobs.ErrUnverified
				}
			}
		}
		return nil
	}
	s.ValidateIdentity = func(fp string) error { _, e := Remeasure(s, fp, device); return e }
	// A review model turn may be delivered by a store whose normal
	// resolver handles branch proposals. Use the pinned object only for
	// an exact review binding, never for a caller-chosen origin prefix.
	source := resolve
	resolve = func(j *jobs.Job) (Object, error) {
		if j.Kind == jobs.LibrarySearch {
			return searched(j)
		}
		if j.Kind == "model_turn" && safe.MatchString(j.ContextID) {
			if r, e := RiskState(s, j.ContextID); e == nil && r.Review.RequestID != "" && same(r.Review, j.Binding) {
				return r.Object, nil
			}
		}
		if source == nil {
			return Object{}, ErrDenied
		}
		return source(j)
	}
	s.ResourceObject = func(j *jobs.Job) (json.RawMessage, error) {
		o, e := resolve(j)
		if e != nil {
			return nil, e
		}
		return json.Marshal(o)
	}
	s.RequireIdentity = true
	s.MayPause = func(j *jobs.Job) bool { return !exempt(j) }
	s.Paused = func(j *jobs.Job) (bool, error) { return paused(s, j) }
	s.CheckStorage = func(j *jobs.Job) error {
		if e := CheckVolumes(s, j.Runs, nil); e != nil {
			return e
		}
		_, e := resolve(j)
		return e
	}
	request := func(j *jobs.Job, risks bool) (budget.Request, error) {
		// An unscoped, unbound journal entry can only be used by Dispatch
		// without an executor. ExecuteExternal requires a fingerprint.
		if j.Kind == "model_turn" && j.Executor == "" && j.Proposal == "" {
			var t jobs.Task
			if load(s, "tasks/"+j.TaskID+"/task.json", &t) == nil && t.Study == "" {
				return budget.Request{}, nil
			}
		}
		// Local work goes by no version, so the one that ended it says so.
		if exempt(j) && slices.ContainsFunc(newest(s), func(p Policy) bool { return p.Repaired != nil && slices.Contains(p.Repaired.Stopped, j.ID) }) {
			return budget.Request{}, fmt.Errorf("%w：策略遗失后重新发布时，这项工作已停下", ErrDenied)
		}
		if exempt(j) && source == nil && j.Proposal == "" {
			return budget.Request{}, nil
		}
		if j.Executor != Local() {
			if s.ValidateIdentity(j.Executor) != nil {
				return budget.Request{}, ErrDenied
			}
		}
		o, e := resolve(j)
		if e != nil {
			return budget.Request{}, e
		}
		if exempt(j) {
			return budget.Request{Study: o.Study, Synthetic: o.Synthetic, Channel: "local", Local: true, Seconds: max(1, o.WallSeconds)}, nil
		}
		study, e := o.Owner("工作 " + j.ID)
		if e != nil {
			return budget.Request{}, e
		}
		p, e := Current(s, study)
		if e != nil {
			return budget.Request{}, e
		}
		r, e := p.Authorize(j, o, Action(j, o.Excerpt))
		if e != nil {
			return r, e
		}
		if j.PolicyVersion > 0 && j.PolicyVersion != p.Version {
			// The commitment is checked against the version that the work names.
			if _, e = Version(s, study, j.PolicyVersion); e != nil {
				return r, fmt.Errorf("%w：工作依据的策略第 %d 版不在了", ErrDenied, j.PolicyVersion)
			}
		}
		if risks {
			if e = gate(s, j, p, o, false); e != nil {
				if errors.Is(e, jobs.ErrRisk) && r.Price != "" {
					if _, q := budget.Check(s, j, r); q != nil && !errors.Is(q, jobs.ErrBudget) && !errors.Is(q, budget.ErrLimit) {
						return r, q
					}
				}
				return r, e
			}
		}
		return r, nil
	}
	s.CheckPrice = func(j *jobs.Job) error {
		r, e := request(j, false)
		if e != nil || r.Price == "" {
			return e
		}
		x := *j
		x.Exec = "intent"
		_, e = budget.Check(s, &x, r)
		return e
	}
	s.CheckGrant = func(j *jobs.Job) error { _, err := request(j, false); return err }
	s.Check = func(j *jobs.Job) error {
		if j.Runs != "" || j.Executor != "" {
			if e := CheckVolumes(s, j.Runs, nil); e != nil {
				return e
			}
		}
		r, e := request(j, true)
		if e != nil || r.Study == "" {
			return e
		}
		_, e = budget.Check(s, j, r)
		if errors.Is(e, jobs.ErrBudget) && j.Exec != "intent" {
			return nil
		}
		return e
	}
	s.Reserve = func(j *jobs.Job) error {
		r, e := request(j, false)
		if e != nil || r.Study == "" {
			return e
		}
		return budget.Reserve(s, j, r)
	}
	s.Release = func(j *jobs.Job) error { return budget.Release(s, j) }
	s.Charge = func(j *jobs.Job, k string, n int64) error {
		return budget.Charge(s, j, k, n)
	}
}

// ChangedObject computes the grant target from the recorded change. It
// does not apply the patch or authorize materialization of any file.
func ChangedObject(o Object, base map[string]string, data []byte) (Object, error) {
	var change struct {
		Files []struct {
			Path   string `json:"path"`
			Kind   string `json:"kind"`
			Op     string `json:"op"`
			Before string `json:"before_sha256"`
			After  string `json:"after_sha256"`
		} `json:"files"`
	}
	if json.Unmarshal(data, &change) != nil || len(change.Files) == 0 {
		return Object{}, ErrDenied
	}
	scripts := maps.Clone(base)
	seen := map[string]bool{}
	for _, file := range change.Files {
		if file.Kind != "code" || !fs.ValidPath(file.Path) || file.Path == "." || seen[file.Path] || !sha.MatchString(file.After) {
			return Object{}, ErrDenied
		}
		prev, exists := scripts[file.Path]
		if !(file.Op == "add" && !exists && file.Before == "" || file.Op == "modify" && exists && prev == file.Before) {
			return Object{}, ErrDenied
		}
		scripts[file.Path] = file.After
		seen[file.Path] = true
	}
	o.Scripts = slices.Sorted(maps.Values(scripts))
	o.ChangeSHA256 = digest(data)
	return o, nil
}

var sha = regexp.MustCompile("^[0-9a-f]{64}$")

// Withdrawn returns latest cost and data references for jobs interrupted
// by revocation. Republishing a grant never starts these jobs again.
func Withdrawn(s *jobs.Store, study refs.Study) ([]*jobs.Job, error) {
	events, err := s.Read(&jobs.Cursor{})
	if err != nil {
		return nil, err
	}
	var out []*jobs.Job
	for _, ev := range events {
		if ev.Type != "stop_requested" && ev.Type != "blocked" {
			continue
		}
		var j jobs.Job
		if err = json.Unmarshal(ev.Data, &j); err != nil {
			return nil, err
		}
		if j.Note != "授予已撤销" {
			continue
		}
		task, err := s.TaskOf(ev.TaskID)
		if err != nil {
			return nil, err
		}
		if task.Study == study.ID && task.Synthetic != other(study) {
			x, e := s.Get(ev.JobID)
			if e != nil {
				return nil, e
			}
			out = append(out, x)
		}
	}
	return out, nil
}
