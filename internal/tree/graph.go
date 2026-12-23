package tree

import (
	"cmp"
	"maps"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Node is one node of the graph. A lane is what the desktop draws it in.
type Node struct {
	Study refs.Study `json:"study"`
	Fact
	State      string   `json:"state"`
	Verdict    *Verdict `json:"verdict"`
	Unverified string   `json:"unverified"` // why the state may be another one
	Group      string   `json:"group"`
	Lane       Key      `json:"lane"`
	Cycle      bool     `json:"cycle"`
	Conflict   bool     `json:"conflict"`
	Activity   string   `json:"activity"`
	Pending    int      `json:"pending"`
	Unread     int      `json:"unread"`
}

// Group has the nodes of one research question. Differs says that the study puts
// its question in more than one way.
type Group struct {
	ID       string  `json:"id"`
	Question *string `json:"question"`
	Differs  bool    `json:"differs"`
	Members  []Key   `json:"members"`
	Pending  int     `json:"pending"`
	Unread   int     `json:"unread"`
}

// Clash is a node whose parent the sources do not agree on.
type Clash struct {
	Node    Key    `json:"node"`
	Kind    string `json:"kind"`
	Parents []Edge `json:"parents"`
}

type Graph struct {
	Basis
	SHA256    string  `json:"graph_sha256"`
	Nodes     []Node  `json:"nodes"`
	Edges     []Edge  `json:"edges"`
	Groups    []Group `json:"groups"`
	Conflicts []Clash `json:"conflicts"`
	// Elsewhere counts what waits for the researcher and belongs to no node.
	Elsewhere int `json:"pending_elsewhere"`
}

func (v *View) build() {
	v.link()
	v.order = slices.SortedFunc(maps.Keys(v.nodes), compare)
	for _, p := range v.Problems {
		if p.Node != nil && !p.aside && v.nodes[*p.Node] != nil {
			v.nodes[*p.Node].Problem = p.Reason
		}
	}
	v.findCycles()
	v.lanes()
	v.group()
	for _, k := range v.order {
		n := v.nodes[k]
		n.state = v.stateOf(n)
		slices.SortFunc(n.works, func(a, b Work) int { return cmp.Compare(a.ID, b.ID) })
	}
	v.items = v.pending()
}

func compareEdges(a, b Edge) int {
	return cmp.Or(compare(a.Child, b.Child), cmp.Compare(a.Kind, b.Kind), compare(a.Parent, b.Parent), cmp.Compare(a.Source, b.Source))
}

// link sets the parents and finds the children whose sources disagree.
func (v *View) link() {
	slices.SortFunc(v.edges, compareEdges)
	v.edges = slices.Compact(v.edges)
	for i := 0; i < len(v.edges); {
		first, end := v.edges[i], i+1
		for end < len(v.edges) && v.edges[end].Child == first.Child && v.edges[end].Kind == first.Kind {
			end++
		}
		same := v.edges[i:end]
		i = end
		n := v.node(first.Child)
		if first.Kind != CommonBase && first.Parent != same[len(same)-1].Parent {
			n.conflict = true
			v.clashes = append(v.clashes, Clash{first.Child, first.Kind, slices.Clone(same)})
		}
		for _, x := range same {
			if x.Parent == (Key{}) {
				continue
			}
			v.node(x.Parent)
			if x.Kind != CommonBase && !slices.Contains(n.parents, x.Parent) {
				n.parents = append(n.parents, x.Parent)
			}
		}
	}
	v.edges = slices.DeleteFunc(append([]Edge{}, v.edges...), func(x Edge) bool { return x.Parent == Key{} })
	for k, n := range v.nodes {
		slices.SortFunc(n.parents, compare)
		for _, p := range n.parents {
			v.nodes[p].children = append(v.nodes[p].children, k)
		}
	}
	for _, n := range v.nodes {
		slices.SortFunc(n.children, compare)
	}
}

// findCycles marks the nodes that are their own ancestors, after Tarjan.
func (v *View) findCycles() {
	number, low, onStack := map[Key]int{}, map[Key]int{}, map[Key]bool{}
	var stack []Key
	var visit func(Key)
	visit = func(k Key) {
		number[k] = len(number) + 1
		low[k] = number[k]
		stack, onStack[k] = append(stack, k), true
		for _, p := range v.nodes[k].parents {
			if number[p] == 0 {
				visit(p)
				low[k] = min(low[k], low[p])
			} else if onStack[p] {
				low[k] = min(low[k], number[p])
			}
		}
		if low[k] != number[k] {
			return
		}
		at := slices.Index(stack, k)
		ring := stack[at:]
		for _, x := range ring {
			onStack[x] = false
			v.nodes[x].cycle = len(ring) > 1 || slices.Contains(v.nodes[x].parents, x)
		}
		stack = stack[:at]
	}
	for _, k := range v.order {
		if number[k] == 0 {
			visit(k)
		}
	}
}

// spread finds for each node the nearest one above it that fits, itself
// included. It goes down from all of these at once, so a long chain is no matter.
func (v *View) spread(fits func(*node) bool) map[Key]Key {
	from := map[Key]Key{}
	var next []Key
	for _, k := range v.order {
		if fits(v.nodes[k]) {
			from[k] = k
			next = append(next, k)
		}
	}
	for i := 0; i < len(next); i++ {
		for _, c := range v.nodes[next[i]].children {
			if _, ok := from[c]; !ok {
				from[c] = from[next[i]]
				next = append(next, c)
			}
		}
	}
	return from
}

// lanes puts each node in its branch, or else its direction, or else its root. A
// cycle without any of these is a lane of its own.
func (v *View) lanes() {
	of := []map[Key]Key{
		v.spread(func(n *node) bool { return n.Kind == Branch }),
		v.spread(func(n *node) bool { return n.Kind == Direction }),
		v.spread(func(n *node) bool { return len(n.parents) == 0 }),
		v.spread(func(n *node) bool { return n.cycle }),
	}
	for _, k := range v.order {
		for _, lane := range of {
			if at, ok := lane[k]; ok {
				v.nodes[k].lane = at
				break
			}
		}
	}
}

func groupID(question string) string { return "q-" + fs.Hash([]byte(question))[:16] }

// group sorts the nodes by question. The start of a study has the question that
// counts. Without one each run says its own.
func (v *View) group() {
	root := ""
	for _, k := range v.order {
		if n := v.nodes[k]; k.Kind == Start && n.Question != "" {
			root = n.Question
		}
	}
	at, asked := map[string]int{}, map[string]bool{}
	asks := v.spread(func(n *node) bool { return n.Question != "" })
	for _, k := range v.order {
		n := v.nodes[k]
		if from, ok := asks[k]; root != "" {
			n.question = root
		} else if ok {
			n.question = v.nodes[from].Question
		}
		if n.Question != "" {
			asked[n.Question] = true
		}
		i, ok := at[n.question]
		if !ok {
			i = len(v.groups)
			at[n.question] = i
			g := Group{ID: groupID(n.question), Members: []Key{}}
			if n.question != "" {
				g.Question = &n.question
			}
			v.groups = append(v.groups, g)
		}
		v.groups[i].Members = append(v.groups[i].Members, k)
	}
	for i := range v.groups {
		v.groups[i].Differs = len(asked) > 1
	}
}

// stateOf is the only place that says what became of a node. What was decided
// before a decision that cannot be read may no longer hold.
func (v *View) stateOf(n *node) string {
	switch {
	case v.state.archived[n.Key.String()]:
		return Archived
	case v.unverified(n) != "":
		return Unknown
	case n.verdict != nil && n.verdict.State != Deferred:
		return n.verdict.State
	}
	return Open
}

func (v *View) unverified(n *node) string {
	if v.decided && !v.unsure[n.Key] || n.Kind == Start {
		return ""
	}
	return "有决定无法读取，这个状态可能已经改变"
}

func (v *View) Graph() Graph {
	g := Graph{Basis: v.basis(v.sight()), Nodes: []Node{}, Edges: v.edges, Groups: slices.Clone(v.groups), Conflicts: append([]Clash{}, v.clashes...)}
	for _, k := range v.order {
		n := v.nodes[k]
		g.Nodes = append(g.Nodes, Node{Study: v.Study, Fact: n.Fact, State: n.state, Verdict: n.verdict, Unverified: v.unverified(n),
			Group: groupID(n.question), Lane: n.lane, Cycle: n.cycle, Conflict: n.conflict})
	}
	// The digest is of the tree alone. Work and reading go on without changing it.
	g.SHA256, _ = refs.Digest([]any{g.Study, g.Nodes, g.Edges, g.Groups, g.Conflicts})
	v.count(&g)
	return g
}

// count adds what changes all the time. An item of several nodes counts once in
// a group.
func (v *View) count(g *Graph) {
	at := map[Key]*Node{}
	for i := range g.Nodes {
		at[g.Nodes[i].Key] = &g.Nodes[i]
		g.Nodes[i].Activity = activity(v.nodes[g.Nodes[i].Key].works)
	}
	inGroup := map[string]*Group{}
	for i := range g.Groups {
		inGroup[g.Groups[i].ID] = &g.Groups[i]
	}
	tally := func(nodes []Key, add func(*Node, *Group)) {
		seen := map[string]bool{}
		for _, k := range nodes {
			n, group := at[k], inGroup[at[k].Group]
			if seen[group.ID] {
				group = &Group{}
			}
			seen[n.Group] = true
			add(n, group)
		}
	}
	for _, x := range v.items {
		if len(x.Nodes) == 0 {
			g.Elsewhere++
		}
		tally(x.Nodes, func(n *Node, g *Group) { n.Pending++; g.Pending++ })
	}
	for _, x := range v.news() {
		tally(x.Nodes, func(n *Node, g *Group) { n.Unread++; g.Unread++ })
	}
}

const mostPaths = 64

// Ancestry has every way from a root to a node. Merges multiply the ways, so
// there is a limit, and Truncated says that it cut some off.
type Ancestry struct {
	Paths     [][]Key `json:"paths"`
	Truncated bool    `json:"truncated"`
}

// Ancestors lists the ways to a node. A way through a cycle ends where it meets
// itself, with that node at its beginning once more.
func (v *View) Ancestors(k Key) (Ancestry, error) {
	if v.nodes[k] == nil {
		return Ancestry{}, ErrNotFound
	}
	return v.ancestors(k, mostPaths), nil
}

func (v *View) ancestors(k Key, most int) Ancestry {
	out := Ancestry{Paths: [][]Key{}}
	on := map[Key]bool{}
	var way []Key
	var climb func(Key)
	climb = func(k Key) {
		if out.Truncated {
			return
		}
		way = append(way, k)
		parents := v.nodes[k].parents
		if on[k] || len(parents) == 0 {
			if len(out.Paths) == most {
				out.Truncated = true
			} else {
				path := slices.Clone(way)
				slices.Reverse(path)
				out.Paths = append(out.Paths, path)
			}
		} else {
			on[k] = true
			for _, p := range parents {
				climb(p)
			}
			delete(on, k)
		}
		way = way[:len(way)-1]
	}
	climb(k)
	return out
}
