// Package tree shows the whole of one study: its directions and proposals, what
// was decided about them, what is being worked on and what waits for the
// researcher. It only reads the records of others. All it writes is tree-state,
// which says how the researcher looks at the tree.
package tree

import (
	"cmp"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrInvalid  = refs.ErrInvalid
	ErrIdentity = refs.ErrIdentity
	ErrConflict = refs.ErrConflict
	ErrDamaged  = refs.ErrDamaged
	ErrNotFound = refs.ErrNotFound
	ErrChanged  = errors.New("内容已有新版本，请重新查看")
)

// The kinds of a node.
const (
	Start     = "start"
	Direction = "direction"
	Branch    = "branch"
	Run       = "run"
	Proposal  = "proposal"
)

var kinds = []string{Start, Direction, Branch, Run, Proposal}

type Key struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func (k Key) String() string { return k.Kind + "/" + k.ID }

func compare(a, b Key) int {
	return cmp.Or(cmp.Compare(slices.Index(kinds, a.Kind), slices.Index(kinds, b.Kind)), strings.Compare(a.ID, b.ID))
}

// Fact is what a source says about a node. Several may speak of the same one.
type Fact struct {
	Key
	Label string `json:"label"`
	// Question is the one that the record itself states, word for word.
	Question  string     `json:"question"`
	Testing   string     `json:"testing"`
	By        string     `json:"by"`
	At        string     `json:"at"`
	Standing  string     `json:"standing"` // of the evidence
	Evidence  []refs.Ref `json:"evidence"`
	Mainline  bool       `json:"mainline"`
	Generated bool       `json:"generated"` // one of many that a sweep made
	Problem   string     `json:"problem"`   // why the record cannot be read
}

// What the evidence of a node amounts to.
const (
	NoEvidence = "none"
	Previewed  = "preview"
	Resulted   = "result"
	Ineligible = "ineligible"
	Unreadable = "unreadable"
)

// The kinds of an edge. A common base is a remark and no parent.
const (
	Declared    = "declared"
	DerivedFrom = "derived_from"
	Produced    = "produced"
	MergeLeft   = "merge_left"
	MergeRight  = "merge_right"
	CommonBase  = "common_base"
	DirectionOf = "direction_of"
)

// Edge without a parent says that a source knows the child as a root.
type Edge struct {
	Child  Key    `json:"child"`
	Parent Key    `json:"parent"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
}

const (
	Open     = "open"
	Adopted  = "adopted"
	Rejected = "rejected"
	Archived = "archived"
	// Unknown is the state while a decision that may concern it is unreadable.
	Unknown = "unknown"
	// Deferred leaves a node open. It ends what waits for the researcher there.
	Deferred = "deferred"
)

// Verdict is a decision in force about a node.
type Verdict struct {
	Node     Key    `json:"node"`
	State    string `json:"state"`
	Reason   string `json:"reason"`
	Reopen   string `json:"reopen_condition"`
	By       string `json:"by"`
	At       string `json:"at"`
	Decision string `json:"decision"`
}

// Work is one job. Its nodes are those that it was given.
type Work struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Nodes []Key  `json:"nodes"`
	Seat  string `json:"seat"`
	State string `json:"state"`
	At    string `json:"at"`
}

// Moment is something that happened. It stands in a log, or came with an object.
type Moment struct {
	Nodes  []Key  `json:"nodes"`
	Event  string `json:"event"`
	By     string `json:"by"`
	At     string `json:"at"`
	Log    string `json:"log"`
	Seq    int64  `json:"seq"`
	Object Key    `json:"object"`
}

type Todo struct {
	Node Key    `json:"node"`
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Text is something to search in. What says Of is a quotation of that record.
type Text struct {
	Node  Key
	Field string
	Value string
	Of    *refs.Ref
}

// Problem is a record that could not be read, or an assignment that is not
// certain. Without a node nobody can tell which one it concerns. One about an
// original names it, and only who may see the original is told.
type Problem struct {
	Source string `json:"source"`
	Record string `json:"record"`
	Reason string `json:"reason"`
	Node   *Key   `json:"node"`

	Of *refs.Ref `json:"-"`
	// also has the other nodes of a decision that cannot be read.
	also []Key
	// aside says that the record of the node itself is all right.
	aside bool
}

// Part is what one source has about one study.
type Part struct {
	Source string
	// Unreadable says why there is nothing in it.
	Unreadable string

	Facts    []Fact
	Edges    []Edge
	Verdicts []Verdict
	// Cited is what decisions in force rest on.
	Cited    []refs.Ref
	Works    []Work
	Moments  []Moment
	Duties   []Duty
	Notices  []Notice
	Latest   []refs.Ref // versions in force of what a duty may be bound to
	Todos    []Todo
	Texts    []Text
	Problems []Problem
	// Undecided has for each log the first event of which nobody can tell yet
	// whether it is progress of this study.
	Undecided map[string]int64
}

func (p *Part) undecided(log string, seq int64) {
	if p.Undecided == nil {
		p.Undecided = map[string]int64{}
	}
	if old, ok := p.Undecided[log]; !ok || seq < old {
		p.Undecided[log] = seq
	}
}

func (p *Part) damaged(record string, node *Key, e error) {
	p.Problems = append(p.Problems, Problem{Source: p.Source, Record: record, Reason: e.Error(), Node: node})
}

// aside reports a record that is about some nodes and is none of their own.
func (p *Part) aside(record string, nodes []Key, e error) {
	p.Problems = append(p.Problems, Problem{Source: p.Source, Record: record, Reason: e.Error(), Node: &nodes[0], also: nodes[1:], aside: true})
}

// anywhere says whether a record is damaged that may be about any node.
func (p *Part) anywhere() bool {
	return slices.ContainsFunc(p.Problems, func(x Problem) bool { return x.Node == nil })
}

// Source reads the parts of one study without changing anything. A part that a
// source does not return counts as not connected.
type Source interface {
	Read(refs.Study) []Part
}

// The parts that a whole tree has.
const (
	Runs         = "runs"
	Proposals    = "proposals"
	Decisions    = "decisions"
	Jobs         = "jobs"
	Library      = "library"
	Sessions     = "sessions"
	Coding       = "coding"
	Rulesets     = "rulesets"
	Deliberation = "deliberation"
	Night        = "night"
)

// parts says what is missing from the tree without each of them.
var parts = []struct{ name, holds string }{
	{Library, "起点与方向"},
	{Runs, "运行与分支"},
	{Proposals, "提案、预览与授权"},
	{Decisions, "采纳、否决与主线"},
	{Jobs, "助手的工作与它等待的事"},
	{Sessions, "研究者的待办与编辑"},
	{Coding, "变量定义与产品"},
	{Rulesets, "规则集的待确认事项"},
	{Deliberation, "协作中待展开与待裁决的事"},
	{Night, "夜间计划的通知、冲突与期限"},
}

const (
	Connected  = "connected"
	Unwired    = "unwired"
	unwiredWhy = "未接入"
)

type SourceState struct {
	Name   string `json:"name"`
	Holds  string `json:"holds"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// Access answers whether the researcher may see an original now.
type Access interface {
	Check(study refs.Study, use string, of refs.Ref) error
}

type Tree struct {
	Root    *os.Root // the workspace
	Sources []Source
	Access  Access // without it nobody sees an original
	Now     func() time.Time
}

// Basis tells what an answer rests on, and what it lacks.
type Basis struct {
	Study    refs.Study    `json:"study"`
	Sources  []SourceState `json:"sources"`
	Problems []Problem     `json:"problems"`
}

// View is one reading of a study. All its answers agree with each other, but for
// the originals, which each answer shows only as far as they may be seen by then.
// Several answers can be asked for at the same time.
type View struct {
	Basis
	hidden  []Problem // of originals
	now     time.Time
	access  Access
	state   state
	nodes   map[Key]*node
	order   []Key
	edges   []Edge
	clashes []Clash
	groups  []Group
	moments []Moment
	duties  []Duty
	notices []Notice
	latest  map[refs.Ref]int
	cited   map[refs.Ref]bool
	texts   []Text
	items   []Item
	// undecided is where a look at everything stops covering each log as a whole.
	undecided map[string]int64
	decided   bool // no decision is damaged that could be about any node
	unsure    map[Key]bool
}

type node struct {
	Fact
	parents  []Key
	children []Key
	verdict  *Verdict
	works    []Work
	moments  []Moment
	todos    []Todo
	cycle    bool
	conflict bool
	question string // of its group
	lane     Key
	state    string
}

// Open reads a study. What cannot be read is a problem of the view. It fails
// only if there is no such name for a study.
func (t *Tree) Open(study refs.Study) (*View, error) {
	if !fs.ID(study.ID) {
		return nil, ErrInvalid
	}
	s, e := t.load(study)
	v := t.view(study, s)
	if e != nil {
		v.Problems = append(v.Problems, Problem{Source: stateDir, Record: stateFile(study), Reason: e.Error()})
	}
	return v, nil
}

func (t *Tree) view(study refs.Study, s state) *View {
	v := &View{Basis: Basis{Study: study, Sources: []SourceState{}, Problems: []Problem{}}, now: t.now(), access: t.Access, state: s, unsure: map[Key]bool{}, undecided: map[string]int64{}, nodes: map[Key]*node{}, latest: map[refs.Ref]int{}, cited: map[refs.Ref]bool{}}
	have := map[string]*Part{}
	for _, s := range t.Sources {
		for _, p := range s.Read(study) {
			v.add(&p)
			have[p.Source] = &p
		}
	}
	v.report(have)
	v.build()
	return v
}

func (t *Tree) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

func (v *View) report(have map[string]*Part) {
	for _, known := range parts {
		s := SourceState{Name: known.name, Holds: known.holds, State: Connected}
		if p := have[known.name]; p == nil {
			s.State, s.Reason = Unwired, unwiredWhy
		} else if p.Unreadable != "" {
			s.State, s.Reason = Unreadable, p.Unreadable
		}
		v.Sources = append(v.Sources, s)
	}
	p := have[Decisions]
	v.decided = p != nil && p.Unreadable == "" && !p.anywhere()
}

func (v *View) add(p *Part) {
	for _, f := range p.Facts {
		v.node(f.Key).learn(f)
	}
	for _, x := range p.Verdicts {
		if n := v.node(x.Node); n.verdict == nil || !before(x.At, n.verdict.At) {
			n.verdict = &x
		}
	}
	for _, x := range p.Works {
		for _, k := range x.Nodes {
			n := v.node(k)
			n.works = append(n.works, x)
		}
	}
	for _, x := range p.Moments {
		for _, k := range x.Nodes {
			n := v.node(k)
			n.moments = append(n.moments, x)
		}
	}
	for _, x := range p.Todos {
		n := v.node(x.Node)
		n.todos = append(n.todos, x)
	}
	v.edges = append(v.edges, p.Edges...)
	v.moments = append(v.moments, p.Moments...)
	for _, x := range p.Duties {
		x.From.Source = p.Source
		v.duties = append(v.duties, x)
		v.nodesOf(x.Nodes)
	}
	for _, x := range p.Notices {
		x.Source = p.Source
		v.notices = append(v.notices, x)
		v.nodesOf(x.Nodes)
	}
	for _, r := range p.Latest {
		v.latest[object(r)] = max(v.latest[object(r)], r.Version)
	}
	for _, r := range p.Cited {
		v.cited[r] = true
	}
	v.texts = append(v.texts, p.Texts...)
	maps.Copy(v.undecided, p.Undecided)
	for _, x := range p.Problems {
		if x.Of != nil {
			v.hidden = append(v.hidden, x)
			continue
		}
		v.Problems = append(v.Problems, x)
		if x.Source == Decisions && x.Node != nil {
			for _, k := range append([]Key{*x.Node}, x.also...) {
				v.unsure[k] = true
				if slices.Contains(kinds, k.Kind) {
					v.node(k)
				}
			}
		}
	}
}

func (v *View) nodesOf(list []Key) {
	for _, k := range list {
		v.node(k)
	}
}

// node returns the node of a key. One that others only refer to is there as
// well, so that no reference leads to nothing.
func (v *View) node(k Key) *node {
	n := v.nodes[k]
	if n == nil {
		n = &node{Fact: Fact{Key: k, Evidence: []refs.Ref{}, Problem: "没有这个对象的记录"}}
		v.nodes[k] = n
	}
	return n
}

// learn fills in what no earlier fact has said.
func (n *node) learn(f Fact) {
	if n.Problem != "" {
		n.Problem = f.Problem
	}
	for _, x := range []struct {
		to   *string
		from string
	}{{&n.Label, f.Label}, {&n.Question, f.Question}, {&n.Testing, f.Testing}, {&n.By, f.By}, {&n.At, f.At}, {&n.Standing, f.Standing}} {
		if *x.to == "" {
			*x.to = x.from
		}
	}
	for _, r := range f.Evidence {
		if !slices.Contains(n.Evidence, r) {
			n.Evidence = append(n.Evidence, r)
		}
	}
	n.Mainline = n.Mainline || f.Mainline
	n.Generated = n.Generated || f.Generated
}

// before compares two times of records. One that is no time is the earliest.
func before(a, b string) bool {
	x, _ := time.Parse(time.RFC3339Nano, a)
	y, _ := time.Parse(time.RFC3339Nano, b)
	return x.Before(y)
}
