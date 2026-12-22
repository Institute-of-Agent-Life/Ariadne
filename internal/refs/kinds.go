package refs

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Lock names one of the locks of a study.
type Lock string

const (
	Library Lock = "library"
	Models  Lock = "models"
	Papers  Lock = "papers"
)

// every lists the locks in the only order in which they may be taken.
var every = []Lock{Library, Models, Papers}

type shape int

const (
	versioned shape = iota // <dir>/v<n>.json, only ever appended
	single                 // one immutable file
	lines                  // one JSON text a line, only ever appended
)

// place says where a kind is stored and which lock guards it.
type place struct {
	lock  Lock
	top   string // before the study
	group string // after the study
	tail  string // after the object
	shape shape
	sole  bool // one object a study, not named in the path
	owned bool // the id is <paper>/<id>, and the group is inside the paper
}

// Every kind of the shared layout is listed here, whichever package writes it.
var kinds = map[string]place{
	"source":     {lock: Library, top: "library", group: "sources"},
	"status":     {lock: Library, top: "library", group: "sources", tail: "status.jsonl", shape: lines},
	"passage":    {lock: Library, top: "library", group: "passages"},
	"claim":      {lock: Library, top: "library", group: "claims"},
	"alignment":  {lock: Library, top: "library", group: "alignments"},
	"search":     {lock: Library, top: "library", group: "searches", shape: single},
	"screening":  {lock: Library, top: "library", group: "searches", tail: "screening"},
	"review":     {lock: Library, top: "library", tail: "reviews.jsonl", shape: lines, sole: true},
	"start":      {lock: Library, top: "starts", sole: true},
	"idea":       {lock: Library, top: "ideas"},
	"direction":  {lock: Library, top: "directions"},
	"suggestion": {lock: Library, top: "suggestions", shape: single},

	"construct":  {lock: Models, top: "dictionary", group: "constructs"},
	"measure":    {lock: Models, top: "dictionary", group: "measures"},
	"model":      {lock: Models, top: "models"},
	"layout":     {lock: Models, top: "models", tail: "layout"},
	"link":       {lock: Models, top: "models", tail: "links.jsonl", shape: lines},
	"fork":       {lock: Models, top: "forks"},
	"experiment": {lock: Models, top: "experiments"},

	"paper":       {lock: Papers, top: "papers"},
	"document":    {lock: Papers, top: "papers", group: "documents", owned: true},
	"annotation":  {lock: Papers, top: "papers", group: "annotations", owned: true},
	"paper_claim": {lock: Papers, top: "papers", group: "claims", owned: true},
	"mention":     {lock: Papers, top: "papers", group: "mentions", owned: true},
	"paper_file":  {lock: Papers, top: "papers", group: "files", owned: true, shape: single},
	"comparison":  {lock: Papers, top: "papers", group: "comparisons", shape: single},
	"figure_card": {lock: Papers, top: "papers", group: "figure-cards"},
}

const decisionKind = "research_decision"

// decisions share one directory. The lock of the target guards each of them.
var decisions = place{top: "research-decisions", shape: single}

func placeOf(kind string) (place, bool) {
	if kind == decisionKind {
		return decisions, true
	}
	p, ok := kinds[kind]
	return p, ok
}

func (p place) parent(s Study) string { return path.Join(p.top, s.Dir(), p.group) }
func (p place) dir(s Study, id string) string {
	if p.sole {
		id = ""
	}
	if p.owned {
		// What a co-author sent back, <doc>@<name>, stands beside its versions.
		owner, name, _ := strings.Cut(id, "/")
		return path.Join(p.top, s.Dir(), owner, p.group, strings.Replace(name, "@", "/incoming/", 1))
	}
	return path.Join(p.parent(s), id, p.tail)
}

// named says whether an id fits the kind. Every part becomes a folder.
func (p place) named(id string) bool {
	if p.owned {
		owner, name, ok := strings.Cut(id, "/")
		name, incoming, sent := strings.Cut(name, "@")
		return ok && objectID.MatchString(owner) && objectID.MatchString(name) && (!sent || objectID.MatchString(incoming))
	}
	return objectID.MatchString(id)
}
func (p place) file(s Study, id string, version int) string {
	switch p.shape {
	case single:
		return p.dir(s, id) + ".json"
	case lines:
		return p.dir(s, id)
	}
	return path.Join(p.dir(s, id), fmt.Sprintf("v%d.json", version))
}

// ordered puts the locks in their order.
func ordered(list []Lock) ([]Lock, bool) {
	out := []Lock{}
	for _, l := range every {
		if slices.Contains(list, l) {
			out = append(out, l)
		}
	}
	return out, len(out) > 0 && !slices.ContainsFunc(list, func(l Lock) bool { return !slices.Contains(out, l) })
}

// Sole is the id of the one object of a kind such as "start".
const Sole = "start"

// lineRef names a line by its number. Lines are written in canonical form.
func lineRef(s Study, kind string, seq int, sha string) Ref {
	return Ref{Study: s, Kind: kind, ID: strconv.Itoa(seq), SHA256: sha}
}
