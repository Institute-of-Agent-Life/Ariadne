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
	WallSeconds      int64    `json:"-"`
	Excerpt          bool     `json:"-"`
	Study            string   `json:"study"`
	BaseRunSHA256    string   `json:"base_run_sha256"`
	Selection        string   `json:"selection"`
	SelectionVersion int      `json:"selection_version"`
	Scopes           []string `json:"scopes"`
	Scripts          []string `json:"scripts"`
	ChangeSHA256     string   `json:"code_change_sha256,omitempty"`
}

type Grant struct {
	ID          string        `json:"id"`
	Fingerprint string        `json:"executor_fingerprint"`
	Action      string        `json:"action"`
	Object      Object        `json:"object"`
	Limits      budget.Limits `json:"limits"`
	ExpiresAt   time.Time     `json:"expires_at"`
}

type Policy struct {
	Schema    string             `json:"schema"`
	Study     string             `json:"study"`
	Version   int                `json:"version"`
	Channels  map[string]Channel `json:"channels"`
	Grants    []Grant            `json:"grants"`
	AlwaysAsk []string           `json:"always_ask"`
	Risks     []string           `json:"risks,omitempty"`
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

func Current(s *jobs.Store, study string) (Policy, error) {
	var p Policy
	if !safe.MatchString(study) {
		return p, ErrDenied
	}
	dir := "policy/" + study
	files, e := fs.ReadDir(s.Root.FS(), dir)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return p, e
	}
	n := 0
	for _, f := range files {
		if strings.HasPrefix(f.Name(), "v") && strings.HasSuffix(f.Name(), ".json") {
			i, e := strconv.Atoi(strings.TrimSuffix(f.Name()[1:], ".json"))
			if e != nil {
				return p, e
			}
			n = max(n, i)
		}
	}
	if n == 0 {
		return p, nil
	}
	e = load(s, fmt.Sprintf("%s/v%d.json", dir, n), &p)
	if e != nil || p.Study != study || p.Version != n || p.Schema != "ariadne.policy/v1" {
		return p, ErrDenied
	}
	return p, nil
}

func Publish(s *jobs.Store, p Policy, confirmed bool) error {
	if !confirmed {
		return ErrDenied
	}
	return s.Locked(func() error {
		old, e := Current(s, p.Study)
		if e != nil {
			return e
		}
		p.Schema = "ariadne.policy/v1"
		p.Version = old.Version + 1
		p.AlwaysAsk = []string{"关键清洗", "模型设置", "正式验证", "写回主线", "采纳结论", "新增付费", "扩大外发"}
		seen := map[string]bool{}
		for id, ch := range p.Channels {
			if !safe.MatchString(id) || seen[ch.Fingerprint] || ch.Fingerprint == "" || !slices.Contains([]string{"suggest", "branch", "simulate", "trial", "explore"}, ch.Autonomy) || !slices.Contains([]string{"none", "summary", "excerpt", "full"}, ch.Egress) {
				return ErrDenied
			}
			seen[ch.Fingerprint] = true
		}
		ids := map[string]bool{}
		for _, g := range p.Grants {
			if !safe.MatchString(g.ID) || ids[g.ID] || g.Fingerprint == "" || g.Object.Study != p.Study || g.Limits.Count < 0 || g.Limits.Cost < 0 || g.Limits.Seconds < 0 || g.Limits.Processes < 0 {
				return ErrDenied
			}
			ids[g.ID] = true
		}
		active, e := s.Active()
		if e != nil {
			return e
		}
		if e = s.SaveLocked(fmt.Sprintf("policy/%s/v%d.json", p.Study, p.Version), p); e != nil {
			return e
		}
		for _, j := range active {
			if exempt(j) || j.Terminal() {
				continue
			}
			var t jobs.Task
			if e = load(s, "tasks/"+j.TaskID+"/task.json", &t); e != nil {
				return e
			}
			if t.Study != p.Study {
				continue
			}
			if s.CheckGrant == nil || s.CheckGrant(j) != nil {
				if e = s.RevokeLocked(j, "授予已撤销"); e != nil {
					return e
				}
			}
		}
		return nil
	})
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

func (p Policy) Authorize(j *jobs.Job, o Object, action string) (budget.Request, error) {
	var r budget.Request
	if action == "" || slices.Contains(p.AlwaysAsk, action) || j.Executor == "" || p.Study != o.Study || j.PolicyVersion > p.Version {
		return r, ErrDenied
	}
	local := j.Kind == "preview" || j.Kind == "run"
	r.Study = o.Study
	r.Local = local
	if j.Executor == Local() && local {
		r.Channel = "local"
	} else {
		if j.PolicyVersion < 1 {
			return r, ErrDenied
		}
		for id, ch := range p.Channels {
			if ch.Fingerprint == j.Executor {
				if ch.Egress == "none" && !local || action == "read_excerpt" && ch.Egress == "summary" {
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
		if g.Fingerprint != j.Executor || g.Action != action || !slices.Contains(j.GrantIDs, g.ID) || !g.ExpiresAt.After(time.Now()) {
			continue
		}
		a := g.Object
		if o.SelectionSHA256 != "" && a.SelectionSHA256 != o.SelectionSHA256 || action == "read_excerpt" && (o.SelectionSHA256 == "" || o.Selection == "" || o.SelectionVersion != 0) {
			continue
		}
		if a.Study != o.Study || a.BaseRunSHA256 != o.BaseRunSHA256 || a.Selection != o.Selection || a.SelectionVersion != o.SelectionVersion || !covers(a.Scopes, o.Scopes) || !covers(a.Scripts, o.Scripts) {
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

// Attach wires a dispatcher which supplies an already measured identity.
// Adapters with access to the live tool should use AttachVerified to probe
// again at dispatch and on consumption of the execution grant.
func Attach(s *jobs.Store, resolve Resolver) { AttachVerified(s, resolve, nil) }

func AttachVerified(s *jobs.Store, resolve Resolver, probe Probe) {
	s.RequireIdentity = true
	s.CheckStorage = func(j *jobs.Job) error {
		if e := CheckVolumes(s, j.Runs, nil); e != nil {
			return e
		}
		if resolve == nil {
			return jobs.ErrUnverified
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
		if exempt(j) {
			return budget.Request{}, nil
		}
		if probe != nil && j.Executor != Local() {
			x, err := probe(j.Executor)
			if err != nil || x.Fingerprint() != j.Executor {
				return budget.Request{}, ErrDenied
			}
		}
		if resolve == nil {
			return budget.Request{}, ErrDenied
		}
		o, e := resolve(j)
		if e != nil {
			return budget.Request{}, e
		}
		p, e := Current(s, o.Study)
		if e != nil {
			return budget.Request{}, e
		}
		r, e := p.Authorize(j, o, Action(j, o.Excerpt))
		if e != nil {
			return r, e
		}
		if risks {
			if e = gate(s, j, p, o); e != nil {
				return r, e
			}
		}
		return r, nil
	}
	s.CheckGrant = func(j *jobs.Job) error { _, err := request(j, false); return err }
	s.Check = func(j *jobs.Job) error {
		if j.Runs != "" {
			if e := CheckVolumes(s, j.Runs, nil); e != nil {
				return e
			}
		}
		r, e := request(j, true)
		if e != nil || r.Study == "" {
			return e
		}
		_, e = budget.Check(s, j, r)
		if errors.Is(e, jobs.ErrBudget) {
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
		if exempt(j) {
			return nil
		}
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
func Withdrawn(s *jobs.Store, study string) ([]*jobs.Job, error) {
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
		if task.Study == study {
			x, e := s.Get(ev.JobID)
			if e != nil {
				return nil, e
			}
			out = append(out, x)
		}
	}
	return out, nil
}
