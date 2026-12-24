package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/model"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Material is one thing that the researcher puts before a model in a discussion,
// in the version that they look at. Offsets count Unicode code points. A record
// without them is meant as a whole.
type Material struct {
	Kind      string `json:"kind"`
	Run       string `json:"run"`
	RunSHA256 string `json:"run_sha256"`
	ID        string `json:"id"`
	Version   int    `json:"version"`
	SHA256    string `json:"sha256"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Label     string `json:"label"`
}

// Kept is a material with what it said then. If the archive says something else
// later, both can be shown.
type Kept struct {
	Material
	Content       string `json:"content"`
	ContentSHA256 string `json:"content_sha256"` // SHA256 of an excerpt is that of its record
}

// Sound reports that the content is still what was kept.
func (x Kept) Sound() bool {
	return x.ContentSHA256 == hash([]byte(x.Content)) && (x.Kind == "excerpt" || x.SHA256 == x.ContentSHA256)
}

// Materials is one version of all that a discussion is about.
type Materials struct {
	Schema    string `json:"schema"`
	TaskID    string `json:"task_id"`
	Version   int    `json:"version"`
	RequestID string `json:"request_id"`
	At        string `json:"at"`
	Items     []Kept `json:"items"`
}

// Shown says what of the materials one turn could see, and at which level.
type Shown struct {
	Materials  int       `json:"materials"`
	Level      string    `json:"level"`
	Omitted    []Omitted `json:"omitted"`
	Copy       string    `json:"copy_id,omitempty"`
	CopySHA256 string    `json:"copy_sha256,omitempty"`
}

// Omitted is a material, counted from 0, that a turn did not see.
type Omitted struct {
	Item   int    `json:"item"`
	Reason string `json:"reason"`
}

const maxMaterials = 20

var ErrMaterial = errors.New("材料和加入讨论时不同")
var materialNames = map[string]string{"record": "记录", "variable": "变量", "relation": "关系", "coefficient": "系数", "excerpt": "文献片段"}

func materialsDir(task string) string { return "discussions/" + task + "/materials" }

// OpeningFile is where the request that opens a discussion lies.
func OpeningFile(request string) string { return "discussions/requests/" + request + ".json" }

// MaterialsFile is where one version of the materials of a discussion lies.
func MaterialsFile(task string, version int) string {
	return fmt.Sprintf("%s/v%d.json", materialsDir(task), version)
}

// Materials lists the versions of the materials of a discussion, oldest first.
func (r *Runner) Materials(task string) ([]Materials, error) {
	out := []Materials{}
	for n := 1; ; n++ {
		var x Materials
		e := load(r.s, MaterialsFile(task, n), &x)
		if errors.Is(e, os.ErrNotExist) {
			return out, nil
		}
		if e != nil || x.Schema != "ariadne.materials/v1" || x.TaskID != task || x.Version != n || len(x.Items) == 0 || slices.ContainsFunc(x.Items, func(x Kept) bool { return !x.Sound() }) {
			return nil, Broken(MaterialsFile(task, n), "", e)
		}
		out = append(out, x)
	}
}

// Take reads what the materials say now. They have to be from the study of the
// base run, and still be what the researcher saw.
func (r *Runner) Take(base string, list []Material) ([]Kept, error) {
	if len(list) == 0 || len(list) > maxMaterials {
		return nil, fmt.Errorf("%w：材料应为 1 到 %d 项", ErrInvalid, maxMaterials)
	}
	from := r.reader(base)
	var out []Kept
	for i, m := range list {
		now, e := from.read(m)
		if e != nil {
			return nil, fmt.Errorf("第 %d 项材料：%w", i+1, e)
		}
		if m.SHA256 == "" {
			m.SHA256 = now.SHA256
		}
		if m.SHA256 != now.SHA256 || m.RunSHA256 != now.RunSHA256 {
			return nil, fmt.Errorf("第 %d 项材料：%w", i+1, ErrMaterial)
		}
		out = append(out, Kept{m, now.Content, now.ContentSHA256})
	}
	return out, nil
}

// Look reads a material again. Without an error the result has the digests and the
// content of now, which can differ from what was kept.
func (r *Runner) Look(base string, m Material) (Kept, error) { return r.reader(base).read(m) }

// unchanged refuses materials that say something else by now.
func (r *Runner) unchanged(base string, list []Kept) error {
	from := r.reader(base)
	for i, m := range list {
		if now, e := from.read(m.Material); e != nil {
			return fmt.Errorf("%w：第 %d 项。%w", ErrMaterial, i+1, e)
		} else if now != m {
			return fmt.Errorf("%w：第 %d 项", ErrMaterial, i+1)
		}
	}
	return nil
}

// materialReader reads materials of the study that a run belongs to.
type materialReader struct {
	r     *Runner
	base  string
	study refs.Study
	runs  map[string]*lineage.Run
	sums  map[string]string
}

func (r *Runner) reader(base string) *materialReader {
	return &materialReader{r: r, base: base, runs: map[string]*lineage.Run{}, sums: map[string]string{}}
}

func (x *materialReader) run(id string) (*lineage.Run, error) {
	if x.runs[id] != nil {
		return x.runs[id], nil
	}
	if id == "" || id != filepath.Base(id) || strings.HasPrefix(id, ".") {
		return nil, ErrInvalid
	}
	dir := filepath.Join(x.r.runs, id)
	v, e := baseline.OpenVerified(dir)
	if e != nil {
		return nil, fmt.Errorf("%w：运行找不到，或没有通过核验", ErrMaterial)
	}
	defer v.Close()
	run := lineage.Open(dir)
	if !run.Eligibility.OK() {
		return nil, fmt.Errorf("%w：运行没有通过核验", ErrMaterial)
	}
	study := refs.Study{ID: run.Declaration.Study.ID, Synthetic: v.Manifest.Synthetic}
	if id == x.base {
		x.study = study
	} else if _, e = x.run(x.base); e != nil {
		return nil, e
	}
	if study != x.study {
		return nil, fmt.Errorf("%w：材料不属于这个研究", ErrInvalid)
	}
	x.runs[id], x.sums[id] = run, v.RunSHA256()
	return run, nil
}

func (x *materialReader) read(m Material) (Kept, error) {
	if materialNames[m.Kind] == "" || m.ID == "" || m.Start < 0 || m.End < m.Start {
		return Kept{}, fmt.Errorf("%w：材料不完整", ErrInvalid)
	}
	if m.Kind == "excerpt" {
		return x.passage(m)
	}
	run, e := x.run(m.Run)
	if e != nil {
		return Kept{}, e
	}
	text, e := content(run, m)
	if e != nil {
		return Kept{}, e
	}
	m.RunSHA256, m.SHA256 = x.sums[m.Run], hash([]byte(text))
	return Kept{m, text, m.SHA256}, nil
}

// content is what a run says about one of its objects.
func content(run *lineage.Run, m Material) (string, error) {
	var found any
	d := run.Declaration
	switch m.Kind {
	case "record":
		rec, e := run.Record(m.ID)
		if e != nil || rec.Text == nil {
			break
		}
		if m.End > len([]rune(*rec.Text)) {
			return "", fmt.Errorf("%w：选取的范围超出记录", ErrInvalid)
		}
		return *rec.Text, nil
	case "coefficient":
		c, e := run.Coefficient()
		if e == nil && d.Coefficient.Term == m.ID {
			found = map[string]any{"term": m.ID, "label": d.Coefficient.Label, "estimate": c.Estimate, "se": c.SE, "n": c.N}
		}
	case "variable":
		found = variable(d, m.ID)
	case "relation":
		for _, v := range d.Theory.Edges {
			if v.ID == m.ID {
				found = v
			}
		}
		for _, v := range d.Flow.Edges {
			if v.ID == m.ID {
				found = v
			}
		}
	}
	if found == nil {
		return "", fmt.Errorf("%w：运行里没有这一项", ErrMaterial)
	}
	raw, e := json.Marshal(found)
	return string(raw), e
}

// variable is a node of one of the maps together with the nodes it is bound to on
// the other one: these say how it was measured.
func variable(d *lineage.Declaration, id string) any {
	var bound []string
	for _, b := range d.Binds {
		if b.Theory == id {
			bound = append(bound, b.Flow)
		}
	}
	flow := slices.DeleteFunc(slices.Clone(d.Flow.Nodes), func(n lineage.FlowNode) bool { return n.ID != id && !slices.Contains(bound, n.ID) })
	i := slices.IndexFunc(d.Theory.Nodes, func(n lineage.TheoryNode) bool { return n.ID == id })
	switch {
	case i >= 0:
		return map[string]any{"variable": d.Theory.Nodes[i], "measured_by": flow}
	case len(flow) == 1:
		return map[string]any{"variable": flow[0]}
	}
	return nil
}

// passage reads an excerpt from the literature of the study.
func (x *materialReader) passage(m Material) (Kept, error) {
	if m.Run != "" || m.RunSHA256 != "" || m.Version < 1 {
		return Kept{}, fmt.Errorf("%w：文献片段要写明版本，不带运行", ErrInvalid)
	}
	if _, e := x.run(x.base); e != nil {
		return Kept{}, e
	}
	var p library.Passage
	e := (&library.Store{Journal: &refs.Journal{Root: x.r.s.Root}}).Read(x.study, func(l *library.Reader) (e error) {
		p, e = l.Passage(refs.Ref{Study: x.study, Kind: "passage", ID: m.ID, Version: m.Version, SHA256: m.SHA256})
		return e
	})
	if e != nil {
		return Kept{}, fmt.Errorf("%w：文献片段找不到，或内容已改变", ErrMaterial)
	}
	if m.End > len([]rune(p.Quote)) {
		return Kept{}, fmt.Errorf("%w：选取的范围超出片段", ErrInvalid)
	}
	return Kept{m, p.Quote, hash([]byte(p.Quote))}, nil
}

// Discuss registers a discussion. It is a task that nobody has said anything in,
// so it sends nothing yet. The visible copy is on record like that of any task.
func (r *Runner) Discuss(q Request) (string, error) {
	spec, t, e := r.begin(q, "task", "")
	if e != nil {
		return "", e
	}
	spec.Discussion = true
	var old Spec
	if e = load(r.s, specFile(spec.TaskID), &old); errors.Is(e, os.ErrNotExist) {
		if e = passed(r.s, spec.Settings.ID, spec.Executor); e != nil {
			return "", e
		}
		old.Copy = &Copy{}
		*old.Copy, e = r.copy(spec, t)
	}
	if e != nil {
		return "", e
	}
	if old.Copy != nil {
		q.Copy = old.Copy.SHA256
	}
	return spec.TaskID, r.create(q, spec, t, nil)
}

// MayDiscuss says why a discussion that was not registered yet cannot start now.
func (r *Runner) MayDiscuss(q Request, list []Kept) error {
	spec, t, e := r.begin(q, "task", "")
	if e == nil {
		e = passed(r.s, spec.Settings.ID, spec.Executor)
	}
	if e != nil {
		return e
	}
	return r.speakable(spec, t, q.Goal, list)
}

// Plan names the task that a request would create, and the program behind its
// channel.
func (r *Runner) Plan(q Request) (task, executor string, e error) {
	spec, _, e := r.begin(q, "task", "")
	return spec.TaskID, spec.Executor, e
}

// Say adds the words of the researcher about one version of the materials to a
// discussion, if they may be sent now. Words that are already in it are not
// reviewed again.
func (r *Runner) Say(task, request, text string, version int) (Input, error) {
	list, e := r.inputs(task)
	if e != nil {
		return Input{}, e
	}
	if !slices.ContainsFunc(list, func(x Input) bool { return x.Said(request) }) {
		about, e := r.version(task, version)
		if e != nil {
			return Input{}, e
		}
		if e = r.Sayable(task, text, about.Items); e != nil {
			return Input{}, e
		}
	}
	return r.addInput(task, request, text, version)
}

// version reads one version of the materials, or the last one for 0.
func (r *Runner) version(task string, n int) (Materials, error) {
	list, e := r.Materials(task)
	if e == nil && (len(list) == 0 || n > len(list)) {
		e = Broken(MaterialsFile(task, max(n, 1)), "", os.ErrNotExist)
	}
	if e != nil {
		return Materials{}, e
	}
	if n == 0 {
		n = len(list)
	}
	return list[n-1], nil
}

func said(request string) string { return "add " + request }

// Said reports whether an input holds the words of a request.
func (x Input) Said(request string) bool { return x.RequestID == said(request) }

// Typed reports an input that the researcher typed, not a note at a handback.
func (x Input) Typed() bool { return strings.HasPrefix(x.RequestID, said("")) }

// Request is the id of the request that Said knows it by.
func (x Input) Request() string { return strings.TrimPrefix(x.RequestID, said("")) }

// Registered returns what a task was registered as.
func (r *Runner) Registered(task string) (Spec, jobs.Task, error) { return r.spec(task) }

// Discusses reports whether a task is a discussion.
func (r *Runner) Discusses(task string) (bool, error) {
	spec, _, e := r.spec(task)
	return spec.Discussion, e
}

// Storable refuses a request that has the credential of a channel anywhere in it,
// also if JSON spells it with escapes. It is asked before anything is written.
func Storable(s model.Settings, body []byte) error {
	texts := []string{string(body)}
	d := json.NewDecoder(bytes.NewReader(body))
	for {
		t, e := d.Token()
		if e == io.EOF {
			return withoutSecret(s, texts...)
		}
		if e != nil {
			return ErrInvalid
		}
		if text, ok := t.(string); ok {
			texts = append(texts, text)
		}
	}
}

// Sayable says why words about some materials could not be sent to the model of a
// discussion now.
func (r *Runner) Sayable(task, text string, items []Kept) error {
	spec, t, e := r.spec(task)
	if e != nil {
		return e
	}
	if r.stopped(task) {
		return errStopped
	}
	if e = r.speakable(spec, t, text, items); e != nil {
		return e
	}
	b := jobs.Binding{Kind: "model_turn", TaskID: t.ID, RequestID: "say-" + t.ID, Executor: spec.Executor}
	if b.GrantIDs, b.PolicyVersion, e = r.grants(t.Study, spec.Executor, "model_call"); e != nil {
		return e
	}
	return r.s.Locked(func() error {
		if ok, e := r.allowed(t.Study, b); e != nil || !ok {
			return errors.Join(policy.ErrDenied, e)
		}
		return nil
	})
}

func (r *Runner) speakable(spec Spec, t jobs.Task, text string, list []Kept) error {
	if ids, e := r.s.HeldByLocked(&jobs.Job{Binding: jobs.Binding{TaskID: t.ID}}); e != nil {
		return e
	} else if len(ids) > 0 {
		return &jobs.Held{Decisions: ids}
	}
	if e := errors.Join(withoutSecret(spec.Settings, text), known(r.s, spec.Executor)); e != nil {
		return e
	}
	if e := r.check(spec, t, text); e != nil {
		return e
	}
	return r.unchanged(spec.Base, list)
}

// offer puts the materials that the words of a discussion are about before them. A
// material that the channel may not read is only counted.
func (r *Runner) offer(m *message, spec Spec, t jobs.Task, version int) error {
	if !spec.Discussion {
		return nil
	}
	about, e := r.version(t.ID, version)
	if e != nil {
		return e
	}
	if e = r.unchanged(spec.Base, about.Items); e != nil {
		return e
	}
	a, e := r.access(spec, t)
	if e != nil {
		return e
	}
	p, e := policy.Current(r.s, t.Study)
	if e != nil {
		return e
	}
	m.shown = &Shown{Materials: about.Version, Level: a.Level, Omitted: []Omitted{}}
	if p.Channels[t.Channel].Egress == "full" {
		m.shown.Level = "full"
		m.line("另有一条消息是获准的完整副本，数据和脚本都是原样。")
	}
	chosen, e := r.chosen(t.Selection)
	if e != nil {
		return e
	}
	var originals []int
	for i, x := range about.Items {
		name := fmt.Sprintf("材料 %d（%s）", i+1, materialNames[x.Kind])
		reason := "level"
		switch {
		case x.Kind == "coefficient":
			if reason, e = r.statistics(m, spec, t, a, x.Run, name); e != nil {
				return e
			}
		case x.Kind == "record" && m.shown.Level == "full" && x.Run == spec.Base:
			m.line("%s在完整副本里。", name)
			reason = ""
		case x.Kind == "record" && a.Level == "excerpt":
			if reason = "selection"; covered(chosen, x) {
				originals, reason = append(originals, i), ""
			}
		}
		if reason != "" {
			m.shown.Omitted = append(m.shown.Omitted, Omitted{i, reason})
			m.line("%s已省略（外发级别）。", name)
		}
	}
	if len(originals) == 0 {
		return nil
	}
	seen := reading{"describe_unit", spec.Base}
	ok, e := r.readable(spec, t, seen)
	if e != nil {
		return e
	}
	if ok {
		id, e := r.publishTo(spec, a, "pub-"+Letters(t.ID+" originals"), egress.Report{Run: spec.Base})
		if e == nil {
			m.report(seen, id, "研究者选定的记录：excerpt 里是获准的原文与标签，其余是由封存运行重算的统计。")
			return nil
		}
		if !errors.Is(e, egress.ErrRestricted) {
			return e
		}
	}
	for _, i := range originals {
		m.shown.Omitted = append(m.shown.Omitted, Omitted{i, "denied"})
		m.line("材料 %d（记录）已省略（外发级别）。", i+1)
	}
	return nil
}

// statistics adds the published numbers of a run, or says why it does not.
func (r *Runner) statistics(m *message, spec Spec, t jobs.Task, a egress.Access, run, name string) (string, error) {
	seen := reading{"describe_run", run}
	if ok, e := r.readable(spec, t, seen); e != nil || !ok {
		return "denied", e
	}
	// Originals do not belong to a number, whatever else the channel may read.
	a.Level, a.Selection, a.GrantID = "summary", "", ""
	id, e := r.publishTo(spec, a, "pub-"+Letters(t.ID+" "+run), egress.Report{Run: run})
	if errors.Is(e, egress.ErrRestricted) {
		return "restricted", nil
	}
	if e == nil {
		m.report(seen, id, name+"：由封存运行重算的统计。")
	}
	return "", e
}

type piece struct {
	Run    string `json:"run"`
	Record string `json:"record"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
}

func (r *Runner) chosen(selection string) ([]piece, error) {
	var x struct{ Items []piece }
	if selection == "" {
		return nil, nil
	}
	raw, e := r.s.Root.ReadFile("selections/" + selection + "/selection.json")
	if e == nil && json.Unmarshal(raw, &x) != nil {
		e = jobs.ErrUnverified
	}
	return x.Items, e
}

// covered reports whether a recipient of the pieces reads all of a record.
func covered(list []piece, m Kept) bool {
	end := m.End
	if end == 0 {
		end = len([]rune(m.Content))
	}
	return slices.ContainsFunc(list, func(p piece) bool {
		return p.Run == m.Run && p.Record == m.ID && p.Start <= m.Start && p.End >= end
	})
}

// whole stages the complete copy for a channel that may have it. It is a delivery
// of its own, because published numbers never travel together with originals.
func (r *Runner) whole(c *egress.Catalog, t jobs.Task, a egress.Access, secret string) (egress.Record, error) {
	a.Level, a.Selection, a.GrantID = "full", "", ""
	id := fmt.Sprintf("full-%s-v%d", t.ID, a.PolicyVersion)
	return c.Stage(r.s, id, a, []egress.Reference{{Kind: "copy", Seed: t.ID}}, secret)
}

// withheld reports a turn of a discussion whose reply may not stand in the next
// request. It can repeat what the turn saw, so the ledger decides.
func (r *Runner) withheld(m *message, spec Spec, a egress.Access, x turnState) (bool, error) {
	was := x.shown()
	if m.shown == nil || was == nil {
		return false, nil
	}
	c, e := r.catalog(spec)
	if e != nil {
		return false, e
	}
	ok, e := c.Inherits(r.s, x.job.ContextID, a)
	if e == nil && ok && was.Copy != "" {
		if m.shown.Level == "full" {
			a.Level, a.Selection, a.GrantID = "full", "", ""
		}
		ok, e = c.Inherits(r.s, was.Copy, a)
	}
	return !ok, e
}
