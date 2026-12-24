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
	"strconv"
	"strings"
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

// published is the last version, without one that is still being published.
func published(s *jobs.Store, study refs.Study) (Policy, error) {
	if !safe.MatchString(study.ID) {
		return Policy{}, ErrDenied
	}
	if _, e := s.Root.Lstat("policy/" + study.ID); e == nil && !slices.Contains(own, study.ID) {
		return Policy{}, &jobs.UnsaidError{Record: "policy/" + study.ID, Study: study.ID}
	}
	for before := -1; ; {
		n, listed, e := highest(s, study)
		if errors.Is(e, errUnlisted) && listed != before {
			before = listed // somebody without our lock may just have published
			continue
		}
		if e != nil || n == 0 {
			return Policy{}, e
		}
		return Version(s, study, n)
	}
}

// latestFile tells how many versions the policy of each study has, so that a lost
// one is missed. A version is written before it is listed, and the pending file goes
// last. Work from before the list has no version that says it was Listed.
var errUnlisted = fmt.Errorf("%s: %w", latestFile, jobs.ErrUnverified)

// latest reads the list. It is nil if there is none.
func latest(s *jobs.Store) (last map[string]int, e error) {
	if e = load(s, latestFile, &last); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil || last == nil {
		return nil, errUnlisted
	}
	return last, nil
}

// highest finds the last version of a study, and what the list says it is.
func highest(s *jobs.Store, study refs.Study) (n, listed int, e error) {
	var m Change // read first, as it goes last
	if e = load(s, pendingFile, &m); e != nil && !errors.Is(e, os.ErrNotExist) {
		return 0, 0, jobs.ErrUnverified
	}
	last, e := latest(s)
	if e != nil {
		return 0, 0, e
	}
	mine, unfinished := study.Dir(), refs.Study{ID: m.Policy.Study, Synthetic: m.Policy.Synthetic == jobs.Synthetic}.Dir()
	if listed = last[mine]; mine == unfinished {
		listed = min(listed, m.Version-1)
	}
	dirs := []string{mine}
	if last == nil { // if any study was in it, nobody knows what else was
		all, e := fs.ReadDir(s.Root.FS(), "policy")
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return 0, 0, e
		}
		for _, d := range all {
			if _, _, ok := versionfs.ParseStudy(d.Name()); ok && d.Name() != mine {
				dirs = append(dirs, d.Name())
			}
		}
	}
	for _, dir := range dirs {
		versions, e := versionsIn(s, dir)
		if e != nil {
			return 0, 0, e
		}
		for _, i := range versions {
			if dir == unfinished && i == m.Version {
				continue
			}
			if dir == mine {
				n = max(n, i)
			}
			var v Policy
			if i > listed && load(s, fmt.Sprintf("policy/%s/v%d.json", dir, i), &v) == nil && v.Listed {
				return 0, listed, errUnlisted
			}
		}
	}
	if listed > n {
		return 0, listed, fmt.Errorf("%s: %w", versionFile(study, listed), jobs.ErrUnverified)
	}
	return n, listed, nil
}

func versionsIn(s *jobs.Store, dir string) (out []int, e error) {
	files, e := fs.ReadDir(s.Root.FS(), "policy/"+dir)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), "v") && strings.HasSuffix(f.Name(), ".json") {
			i, e := strconv.Atoi(strings.TrimSuffix(f.Name()[1:], ".json"))
			if e != nil {
				return nil, e
			}
			out = append(out, i)
		}
	}
	return out, nil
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
		old, e := published(s, study)
		if e != nil {
			return e
		}
		if old.Version != base {
			return jobs.ErrConflict
		}
		p.Schema = "ariadne.policy/v1"
		p.Version, p.Listed = old.Version+1, true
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

const pendingFile, latestFile = "policy/pending.json", "policy/latest.json"

// own are the names in the directory of the policies that are not of a study.
var own = []string{"pending.json", "latest.json", "volumes.json", "risks", "waiting", "reviews", "answers", "executors"}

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
	old, e := published(s, study)
	if e != nil {
		return e
	}
	if old.Version != p.Version-1 {
		return jobs.ErrConflict
	}
	name := versionFile(study, p.Version)
	b, e := s.Root.ReadFile(name)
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
	last, e := latest(s)
	if e != nil {
		return e
	}
	if last == nil {
		last = map[string]int{}
	}
	last[study.Dir()] = p.Version
	if e = s.SaveLocked(latestFile, last); e != nil {
		return e
	}
	active, e := s.Active()
	if e != nil {
		return e
	}
	for _, j := range active {
		if exempt(j) || j.Terminal() || j.StopRequested && !j.Unstarted() {
			continue
		}
		var t jobs.Task
		if e = load(s, "tasks/"+j.TaskID+"/task.json", &t); e != nil {
			return e
		}
		// Work that does not say its kind may lose its grant here.
		if t.Study != "" && (t.Study != p.Study || t.Synthetic == other(study)) {
			continue
		}
		var r budget.Commitment
		if load(s, "jobs/"+j.ID+"/commitment.json", &r) == nil && (r.Study != p.Study || r.Synthetic == other(study)) {
			continue
		}
		if t.Study == "" && r.Study == "" {
			continue
		}
		// Compare the policy change, independent of the passage of time.
		if retained(s, j, p, r.Grant) {
			continue
		}
		if e = s.RevokeLocked(j, "授予已撤销"); e != nil {
			return e
		}
		if e = s.Boundary("policy-stopped"); e != nil {
			return e
		}
	}
	if e = s.Boundary("policy-complete"); e != nil {
		return e
	}
	return s.RemoveLocked(pendingFile)
}
func retained(s *jobs.Store, j *jobs.Job, p Policy, grant string) bool {
	before, e := Version(s, refs.Study{ID: p.Study, Synthetic: p.Synthetic == jobs.Synthetic}, p.Version-1)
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
		case "propose", "note":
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
	local := j.Kind == "preview" || j.Kind == "run"
	r.Study, r.Synthetic = o.Study, o.Synthetic
	r.Local = budget.LocalProcess(j.Kind)
	if j.Executor == Local() && (local || j.Kind == jobs.LibrarySearch) {
		r.Channel = "local"
	} else {
		if j.PolicyVersion < 1 {
			return r, ErrDenied
		}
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
	s.RepairMetering = func() error { return budget.Repair(s) }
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
			if e != nil || p.Channels[channel].Fingerprint != j.Executor {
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
		var task jobs.Task
		if err = load(s, "tasks/"+ev.TaskID+"/task.json", &task); err != nil {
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
