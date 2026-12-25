package tree

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// hurt is a decision that does not agree with everything else on record about it.
type hurt struct {
	id  string
	why error
	// copies are what can be believed of it. If two of them differ, one is right.
	// None means that nobody can tell what it was about.
	copies []record.Decision
}

// decisions reads the log and the mainlines that it chose. If the log as a whole
// does not hold together, what is sound in it still counts, and for each record
// that is not, the nodes that it is about are unknown.
func (x *reading) decisions() Part {
	p := Part{Source: Decisions}
	root := x.Dispatcher.Workspace()
	var e error
	// A mainline is there a moment before the decision that chose it.
	patiently(func() error {
		if x.log, e = record.All(root); e != nil {
			return e
		}
		x.chosen, x.lost = decision.Chosen(root, x.log, x.study)
		return x.lost
	})
	if e != nil {
		if !errors.Is(e, record.ErrDamaged) {
			p.Unreadable = e.Error()
			return p
		}
		x.sound()
		if len(x.hurt) == 0 {
			x.hurt = []hurt{{id: "log", why: e}}
		}
		x.chosen, x.lost = decision.Chosen(root, x.log, x.study)
	}
	for _, d := range x.log {
		for _, k := range concerned(d) {
			x.tell(k, d.Study)
		}
	}
	for _, h := range x.hurt {
		if len(h.copies) == 1 {
			for _, k := range concerned(h.copies[0]) {
				x.tell(k, h.copies[0].Study)
			}
		}
	}
	return p
}

// sound splits the log into the decisions on which everything agrees, and the
// others. A request shows by any of its files that there was a decision.
func (x *reading) sound() {
	root := x.Dispatcher.Workspace()
	x.log = nil
	requests := map[string]string{} // by decision
	list := func(dir string, add func(string)) {
		names, e := x.names(dir)
		if e != nil {
			x.hurt = append(x.hurt, hurt{id: dir, why: e})
		}
		for _, name := range names {
			if id, ok := strings.CutSuffix(name, ".json"); ok {
				add(id)
			}
		}
	}
	list("decisions", func(id string) { requests[id] = "" })
	list("decisions/intents", func(request string) { requests[record.ID(request)] = request })
	for _, kind := range []string{"decision", "adoption"} {
		list(path.Dir(record.IndexFile(kind, "x")), func(request string) {
			if i, e := x.index(kind, request); e != nil || i.Complete && (kind == "decision" || i.Decision != "") {
				requests[record.ID(request)] = request
			}
		})
	}
	open, _ := record.Unfinished(root)
	for _, id := range slices.Sorted(maps.Keys(requests)) {
		d, e := record.Load(root, id)
		switch {
		case e == nil:
			x.log = append(x.log, *d)
		case open != "" && open == requests[id]:
			// It is being written, or its writer will complete it.
		default:
			x.hurt = append(x.hurt, x.examine(id, requests[id], e))
		}
	}
	slices.SortFunc(x.log, func(a, b record.Decision) int {
		if before(a.At, b.At) {
			return -1
		} else if before(b.At, a.At) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// index is what a request says about the decision that it led to.
type index struct {
	Complete bool   `json:"complete"`
	Result   string `json:"result_sha256"`
	Decision string `json:"decision_sha256"`
}

func (x *reading) index(kind, request string) (i index, e error) {
	raw, e := x.Dispatcher.Workspace().ReadFile(record.IndexFile(kind, request))
	if e == nil {
		e = json.Unmarshal(raw, &i)
	}
	return i, e
}

// examine finds what can still be believed of a damaged decision. It lies on disk
// twice, and its finished index has the digest of it.
func (x *reading) examine(id, request string, why error) hurt {
	root, h := x.Dispatcher.Workspace(), hurt{id: id, why: why}
	if errors.Is(why, os.ErrNotExist) {
		h.why = fmt.Errorf("%w：决定 %s 的文件不见了", record.ErrDamaged, id)
	}
	var all []record.Decision
	var d record.Decision
	if files.Read(root, record.Path(id), &d) == nil && d.ID == id {
		all = append(all, d)
		request = d.RequestID
	}
	var in record.Intent
	if files.Read(root, "decisions/intents/"+request+".json", &in) == nil && in.Decision.ID == id {
		all = append(all, in.Decision)
	}
	digest := func(d record.Decision) string { raw, _ := json.Marshal(d); return files.Hash(raw) }
	for _, kind := range []string{"decision", "adoption"} {
		i, e := x.index(kind, request)
		if e != nil || !i.Complete {
			continue
		}
		for _, d := range all {
			if sum := digest(d); sum == i.Result || sum == i.Decision {
				h.copies = []record.Decision{d}
				return h
			}
		}
	}
	if len(all) == 2 { // one alone may be the one that was changed
		if h.copies = all; digest(all[0]) == digest(all[1]) {
			h.copies = all[:1]
		}
	}
	return h
}

// concerned lists the nodes that a decision itself names.
func concerned(d record.Decision) []Key {
	switch {
	case d.Hold != nil && d.Hold.Target.Kind != "proposal":
		return nil // the tree has no node for a hypothesis, an explanation or a finding
	case d.Exception != nil:
		return []Key{{Proposal, d.Exception.Proposal}, {Run, d.Exception.Run}}
	case d.Mainline != nil:
		return []Key{{Run, d.Mainline.Run}}
	case d.Hold != nil && d.Hold.Impact.Scope == "branch" && d.Hold.Impact.ID != d.Hold.Target.ID:
		return []Key{{Proposal, d.Hold.Target.ID}, {Branch, d.Hold.Impact.ID}}
	case d.Hold != nil:
		return []Key{{Proposal, d.Hold.Target.ID}}
	case d.Text != nil:
		return []Key{{Branch, d.Text.TargetNote.Branch}}
	}
	return nil
}

// about lists all nodes that a decision changes. A withdrawal is about those of the
// decision that it ends, and nothing says so if that one is lost.
func (x *reading) about(d record.Decision) []Key {
	if d.Withdraw == nil {
		return x.twins(concerned(d))
	}
	if of := x.log.Find(d.Withdraw.TargetDecision); of != nil {
		return x.twins(concerned(*of))
	}
	out := []Key{}
	for _, h := range x.hurt {
		for _, c := range h.copies {
			if h.id == d.Withdraw.TargetDecision {
				out = append(out, concerned(c)...)
			}
		}
	}
	return x.twins(out)
}

// twins adds to a proposal the branch of the same name, where a run puts what it
// was made from.
func (x *reading) twins(nodes []Key) []Key {
	for _, k := range nodes {
		if in := (Key{Branch, k.ID}); k.Kind == Proposal && len(x.results[k.ID]) > 0 && !slices.Contains(nodes, in) {
			nodes = append(nodes, in)
		}
	}
	return nodes
}

func (x *reading) decisionParts(p *Part) {
	if p.Unreadable != "" {
		return
	}
	x.report(p)
	log := x.log.Of(x.study)
	for _, d := range log {
		p.Moments = append(p.Moments, Moment{Nodes: x.about(d), Event: Decision, By: d.DecidedBy, At: d.At, Object: Key{Decision, d.ID}})
	}
	x.adoptions(p, log)
	x.mainline(p, log)
	for _, d := range log.Effective() {
		for _, r := range slices.Concat(d.Inputs, d.Evidence) {
			p.Cited = append(p.Cited, x.ref(r.Kind, r.ID, r.Version, r.SHA256))
		}
		if d.Hold == nil {
			continue
		}
		state := map[string]string{record.Reject: Rejected, record.Defer: Deferred}[d.Kind]
		for _, k := range x.about(d) {
			v := verdict(k, state, d)
			v.Reopen = d.Hold.ReopenCondition
			p.Verdicts = append(p.Verdicts, v)
		}
	}
}

// report tells of the damaged decisions of this study, and of those that may
// belong to any. One of which nobody can tell what it was about gets no node, and
// then no state of any node is certain, and no mainline. See anywhere.
func (x *reading) report(p *Part) {
	for _, h := range x.hurt {
		known, nodes := len(h.copies) > 0, []Key{}
		for _, c := range h.copies {
			if c.Study == x.study {
				about := x.about(c)
				known, nodes = known && len(about) > 0, append(nodes, about...)
			}
		}
		if !known {
			p.damaged("decisions/"+h.id, nil, h.why)
		} else if len(nodes) > 0 {
			p.aside("decisions/"+h.id, nodes, h.why)
		}
	}
}

func verdict(k Key, state string, d record.Decision) Verdict {
	return Verdict{Node: k, State: state, Reason: d.Reason, By: d.DecidedBy, At: d.At, Decision: d.ID}
}

// adoptions takes those that apply, each by what is on record about it. Those from
// before decisions existed have none, and only their own record counts.
func (x *reading) adoptions(p *Part, log record.Log) {
	put := func(nodes []Key, v Verdict) {
		for _, v.Node = range nodes {
			p.Verdicts = append(p.Verdicts, v)
		}
	}
	for _, d := range log.Effective() {
		if d.Exception == nil {
			continue
		}
		id := d.Output("adoption").ID
		a, e := x.adoption(id)
		if e == nil {
			var of []refs.Study
			if of, _, e = x.owners(a); e == nil && of[0] != x.study {
				e = a.wrong("写明的研究与它的决定不一致")
			}
		}
		if e != nil {
			p.aside("adoptions/"+id, x.about(d), e)
		} else if a.Status == "adopted" {
			put(x.about(d), verdict(Key{}, Adopted, d))
		}
	}
	names, e := x.names("adoptions")
	if e != nil {
		p.damaged("adoptions", nil, e)
	}
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || x.decided(id) {
			continue
		}
		a, e := x.adoption(id)
		if e != nil {
			p.damaged("adoptions/"+id, nil, e)
			continue
		}
		of, nodes, e := x.owners(a)
		if !slices.Contains(of, x.study) {
			continue
		}
		nodes = x.twins(slices.DeleteFunc(nodes, func(k Key) bool { s, known := x.told[k]; return known && s != x.study }))
		switch {
		case e != nil:
			// Where it is about no node of this study, it says so and changes nothing.
			p.aside("adoptions/"+id, append(nodes, Key{"adoption", id}), e)
		case a.DecisionRequestID == "" && a.Status == "adopted":
			put(nodes, Verdict{State: Adopted, Reason: a.Reason, By: a.By, At: a.At})
		case a.DecisionRequestID != "" && !x.arriving(a.DecisionRequestID):
			p.aside("adoptions/"+id, nodes, a.wrong("没有决定"))
		}
	}
}

// adoption is one as it stands on disk, where it always says whether its study is a
// synthetic one.
type adoption struct {
	branch.Adoption
	Synthetic *bool `json:"synthetic"`
}

func (a adoption) wrong(why string) error {
	return fmt.Errorf("%w：采纳 %s %s", record.ErrDamaged, a.ID, why)
}

func (x *reading) adoption(id string) (adoption, error) {
	var a adoption
	e := files.Read(x.Dispatcher.Workspace(), "adoptions/"+id+".json", &a)
	if e == nil && (a.ID != id || !files.ID(a.Study) || !files.ID(a.Proposal) || !files.ID(a.Run)) {
		e = record.ErrDamaged
	}
	return a, e
}

// owners finds the study of an adoption and the nodes that it is about. The proposal
// and the run belong to one study, which has to agree with what the adoption says
// itself. An adoption that contradicts them, or that does not say whether it is the
// real or the synthetic study of that id, comes with an error and with every study
// that it may belong to.
func (x *reading) owners(a adoption) (of []refs.Study, about []Key, e error) {
	about = []Key{{Proposal, a.Proposal}, {Run, a.Run}}
	add := func(s refs.Study) {
		if !slices.Contains(of, s) {
			of = append(of, s)
		}
	}
	for _, k := range about {
		if s, known := x.told[k]; known {
			add(s)
		}
	}
	if a.Synthetic == nil {
		add(refs.Study{ID: a.Study})
		add(refs.Study{ID: a.Study, Synthetic: true})
		return of, about, a.wrong("没有写明是真实研究还是合成研究")
	}
	add(refs.Study{ID: a.Study, Synthetic: *a.Synthetic})
	if len(of) > 1 {
		return of, about, a.wrong("写明的研究与它的提案、运行不一致")
	}
	if a.Schema != "ariadne.adoption/v1" || !a.Identified() || strings.TrimSpace(a.Reason) == "" || a.Conflicts == nil || a.Status == "adopted" && len(a.Conflicts) > 0 {
		return of, about, a.wrong("缺少内容，或自相矛盾")
	}
	// Without a decision nothing else says what was adopted.
	decided := a.DecisionRequestID != ""
	for _, r := range x.runs {
		if r.id != a.Run {
			continue
		}
		if r.sha256 == "" {
			if !decided {
				return of, about, a.wrong("写明的运行无法核验")
			}
			return of, about, nil
		}
		o := r.origin
		if o != nil && o.Proposal != a.Proposal {
			about = append(about, Key{Proposal, o.Proposal})
		}
		if o == nil || o.Proposal != a.Proposal || r.sha256 != a.RunSHA256 || !x.made(r) && !(decided && x.proposal(a.Proposal) == nil) {
			return of, about, a.wrong("写明的运行不是由它的提案做出的那一个")
		}
		return of, about, nil
	}
	if !decided {
		return of, about, a.wrong("写明的运行没有记录")
	}
	return of, about, nil
}

// decided says whether a decision wrote an adoption. If that one is damaged, it is
// reported already.
func (x *reading) decided(adoption string) bool {
	made := func(d record.Decision) bool { out := d.Output("adoption"); return out != nil && out.ID == adoption }
	return slices.ContainsFunc(x.log, made) || slices.ContainsFunc(x.hurt, func(h hurt) bool { return slices.ContainsFunc(h.copies, made) })
}

// arriving says whether the decision of a request was finished after the log was
// read, or is not finished yet.
func (x *reading) arriving(request string) bool {
	open, e := record.Unfinished(x.Dispatcher.Workspace())
	if e == nil && open == request {
		return true
	}
	_, e = record.Load(x.Dispatcher.Workspace(), record.ID(request))
	return e == nil
}

// mainline marks the run that the study rests on now. Before the first choice
// that is one which the researcher never adopted. If any choice cannot be read,
// nobody knows which run it is, and no earlier one takes its place.
func (x *reading) mainline(p *Part, log record.Log) {
	e := x.unchosen()
	if e == nil && p.anywhere() {
		e = fmt.Errorf("%w：有的决定不知道是关于什么的，可能选过主线", record.ErrDamaged)
	}
	run := ""
	if e == nil && len(x.chosen) > 0 {
		run = x.chosen[len(x.chosen)-1].Run
	} else if e == nil {
		run, e = x.implicit(p)
	}
	if e != nil {
		nodes := []Key{{Kind: "mainline"}}
		for _, d := range slices.Concat(log, x.damaged()) {
			if d.Mainline != nil {
				nodes = append(nodes, concerned(d)...)
			}
		}
		p.aside("mainline", nodes, e)
		return
	}
	if run == "" {
		return
	}
	k := Key{Run, run}
	p.Facts = append(p.Facts, Fact{Key: k, Label: run, Mainline: true, Problem: "没有这个运行的记录"})
	if n := len(x.chosen); n > 0 && !x.neverChosen() {
		if by := log.Find(record.ID(x.chosen[n-1].DecisionRequestID)); by != nil {
			p.Verdicts = append(p.Verdicts, verdict(k, Adopted, *by))
		}
	}
}

// damaged has the copies of the damaged decisions of this study.
func (x *reading) damaged() (out record.Log) {
	for _, h := range x.hurt {
		out = append(out, record.Log(h.copies).Of(x.study)...)
	}
	return out
}

// unchosen says why there may be a choice of the mainline that is not among those
// which could be read.
func (x *reading) unchosen() error {
	if x.lost != nil {
		return x.lost
	}
	for _, d := range x.damaged() {
		if d.Mainline != nil || d.Output("mainline") != nil {
			return fmt.Errorf("%w：选定主线的决定 %s 无法核对", record.ErrDamaged, d.ID)
		}
	}
	return nil
}

// implicit finds what applies while nothing was chosen. An opened handoff has it
// on record from its sender, also if the run itself was left out. Anywhere else it
// is the newest baseline, and an archive that cannot be read may be a newer one.
func (x *reading) implicit(p *Part) (string, error) {
	if root := x.Dispatcher.Workspace(); errors.Is(jobs.Received(root), jobs.ErrReceived) {
		study, sent, e := decision.ImplicitReceived(root)
		if e != nil {
			return "", e
		}
		if study == x.study && sent != nil {
			k := Key{Run, sent.Run}
			i := slices.IndexFunc(x.runs, func(a *archive) bool { return a.id == k.ID })
			if k.ID != "" && (i < 0 || x.runs[i].sha256 != "" && x.runs[i].sha256 != sent.RunSHA256) {
				p.Problems = append(p.Problems, Problem{Source: Runs, Record: "runs/" + k.ID, Reason: "现在的主线依寄件端记录，原件未附", Node: &k})
			}
			return sent.Run, nil
		}
	}
	f, e := x.Dispatcher.Baseline(x.study)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	} else if e != nil {
		return "", e
	}
	derived := map[string]bool{}
	for _, j := range x.work.last {
		if j.Receipt != nil && j.Proposal != "" && x.work.torn[j.ID] == nil {
			derived[j.Receipt.Run] = true
		}
	}
	for _, a := range x.runs {
		if a.id == f.Run {
			break
		}
		if s, known := x.told[Key{Run, a.id}]; a.sha256 == "" && !derived[a.id] && (!known || s == x.study) {
			return "", fmt.Errorf("较新的运行 %s 无法核验，不知道它是不是现在的基准", a.id)
		}
	}
	return f.Run, nil
}

// neverChosen says whether withdrawals led back to what applied before the first
// choice. That one was written down by the request of the first choice.
func (x *reading) neverChosen() bool {
	m := x.chosen[len(x.chosen)-1]
	for m.FromVersion > 0 && m.FromVersion < m.Version {
		m = x.chosen[m.FromVersion-1]
	}
	return m.Version == 1 && len(x.chosen) > 1 && x.chosen[1].DecisionRequestID == m.DecisionRequestID
}
