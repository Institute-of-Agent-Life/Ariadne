package refs

import (
	"fmt"
	"path"
	"slices"
	"strconv"
)

// Lock names one of the locks of a study.
type Lock string

const (
	Library   Lock = "library"
	Models    Lock = "models"
	Protocols Lock = "protocols"
)

// levels are all locks in the only order in which they may be taken.
var levels = []Lock{Library, Models, Protocols}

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

	"design":        {lock: Protocols, top: "designs"},
	"material":      {lock: Protocols, top: "materials"},
	"analysis":      {lock: Protocols, top: "analyses"},
	"pilot":         {lock: Protocols, top: "pilots"},
	"unit_domain":   {lock: Protocols, top: "unit-domains"},
	"launch":        {lock: Protocols, top: "launch"},
	"received":      {lock: Protocols, top: "exposures"},
	"alignment_map": {lock: Protocols, top: "alignments"},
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
	return path.Join(p.parent(s), id, p.tail)
}
func (p place) file(s Study, id string, version int) string {
	switch p.shape {
	case single:
		return path.Join(p.parent(s), id+".json")
	case lines:
		return p.dir(s, id)
	}
	return path.Join(p.dir(s, id), fmt.Sprintf("v%d.json", version))
}

// ordered puts the locks in the order of levels.
func ordered(list []Lock) ([]Lock, bool) {
	out := []Lock{}
	for _, l := range levels {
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
