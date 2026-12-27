package refs

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Lock names one of the locks of a study.
type Lock string

const (
	Library   Lock = "library"
	Models    Lock = "models"
	Protocols Lock = "protocols"
	Papers    Lock = "papers"
	Reasoning Lock = "reasoning"
)

// levels are all locks in the only order in which they may be taken.
var levels = []Lock{Library, Models, Protocols, Papers, Reasoning}

// Everything is for whoever reads records under any of the locks.
func Everything() []Lock { return slices.Clone(levels) }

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
	seq   bool // others refer to its lines by their seq, so each has to carry it
}

// Every kind of the shared layout is listed here, whichever package writes it.
var kinds = map[string]place{
	"source":     {lock: Library, top: "library", group: "sources"},
	"status":     {lock: Library, top: "library", group: "sources", tail: "status.jsonl", shape: lines, seq: true},
	"passage":    {lock: Library, top: "library", group: "passages"},
	"claim":      {lock: Library, top: "library", group: "claims"},
	"alignment":  {lock: Library, top: "library", group: "alignments"},
	"search":     {lock: Library, top: "library", group: "searches", shape: single},
	"screening":  {lock: Library, top: "library", group: "searches", tail: "screening"},
	"review":     {lock: Library, top: "library", tail: "reviews.jsonl", shape: lines, sole: true, seq: true},
	"start":      {lock: Library, top: "starts", sole: true},
	"idea":       {lock: Library, top: "ideas"},
	"direction":  {lock: Library, top: "directions"},
	"suggestion": {lock: Library, top: "suggestions", shape: single},
	"inventory":  {lock: Library, top: "inventories"},
	"oldtable":   {lock: Library, top: "oldtables"},
	"script_map": {lock: Library, top: "script-map", sole: true},

	// The rawdata package keeps captures, record versions and deletions itself:
	// they are too many for an intent.
	"import":      {lock: Library, top: "raw", group: "imports", shape: single},
	"batch":       {lock: Library, top: "raw", group: "batches", shape: single},
	"schema":      {lock: Library, top: "raw", group: "schemas"},
	"row_meaning": {lock: Library, top: "raw", group: "row-meanings"},
	"dataset":     {lock: Library, top: "datasets", shape: single},
	"product":     {lock: Library, top: "products"},
	"join":        {lock: Library, top: "joins"},
	"window":      {lock: Library, top: "windows"},
	"issue":       {lock: Library, top: "issues"},
	"template":    {lock: Library, top: "templates"},

	// What the coding package seals lies beside these, in files that no
	// reference, result or event shows.
	"definition":        {lock: Library, top: "coding", group: "definitions"},
	"coding_set":        {lock: Library, top: "coding", group: "sets"},
	"coding_log":        {lock: Library, top: "coding", group: "datasets", tail: "events.jsonl", shape: lines},
	"coding_suggestion": {lock: Library, top: "coding", group: "suggestions", shape: single},
	"identity":          {lock: Library, top: "coding", group: "identities"},
	"identity_judgment": {lock: Library, top: "coding", group: "identity-judgments"},

	"rule":            {lock: Library, top: "coding", group: "rules"},
	"ruleset":         {lock: Library, top: "coding", group: "rulesets"},
	"rule_list":       {lock: Library, top: "coding", tail: "rule-list.jsonl", shape: lines, sole: true, seq: true},
	"rule_effect":     {lock: Library, top: "coding", tail: "rule-effects.jsonl", shape: lines, sole: true, seq: true},
	"rule_log_end":    {lock: Library, top: "coding", group: "rule-log-ends"},
	"rule_run":        {lock: Library, top: "coding", group: "rule-runs", shape: single},
	"rule_adoption":   {lock: Library, top: "coding", group: "rule-adoptions"},
	"rule_correction": {lock: Library, top: "coding", group: "rule-corrections", shape: single},
	"rule_suggestion": {lock: Library, top: "coding", group: "rule-suggestions", shape: single},
	"similar":         {lock: Library, top: "coding", group: "similar"},
	"audit_policy":    {lock: Library, top: "coding", group: "audit-policies"},
	"audit":           {lock: Library, top: "coding", group: "audits", tail: "events.jsonl", shape: lines, seq: true},
	"recheck":         {lock: Library, top: "coding", group: "rechecks", tail: "events.jsonl", shape: lines, seq: true},

	// A coding is a snapshot, so what is measured does not change when somebody
	// goes on judging.
	"coding":              {lock: Library, top: "codings"},
	"denominator":         {lock: Library, top: "denominators"},
	"undetermined_policy": {lock: Library, top: "undetermined-policies"},
	"measurement":         {lock: Library, top: "measures"},
	// All that is stored of the measures is listed in one log, since a folder does
	// not say what it has lost.
	"measure_log":     {lock: Library, top: "measure-logs", tail: "measures.jsonl", shape: lines, sole: true, seq: true},
	"measure_log_end": {lock: Library, top: "measure-log-ends"},
	"measure_export":  {lock: Library, top: "measure-exports", tail: "exports.jsonl", shape: lines, sole: true, seq: true},
	"measure_use":     {lock: Library, top: "uses", tail: "uses.jsonl", shape: lines, sole: true, seq: true},
	"upgrade":         {lock: Library, top: "upgrades", group: "requests", shape: single},
	"upgrade_step":    {lock: Library, top: "upgrades", group: "steps", tail: "steps.jsonl", shape: lines, seq: true},
	"leakcheck":       {lock: Library, top: "leakchecks", shape: single},

	"construct":  {lock: Models, top: "dictionary", group: "constructs"},
	"measure":    {lock: Models, top: "dictionary", group: "measures"},
	"model":      {lock: Models, top: "models"},
	"layout":     {lock: Models, top: "models", tail: "layout"},
	"link":       {lock: Models, top: "models", tail: "links.jsonl", shape: lines},
	"fork":       {lock: Models, top: "forks"},
	"experiment": {lock: Models, top: "experiments"},
	"coverage":   {lock: Models, top: "coverage"},
	"spec_grid":  {lock: Models, top: "specs", tail: "grid", sole: true},

	"design":        {lock: Protocols, top: "designs"},
	"material":      {lock: Protocols, top: "materials"},
	"analysis":      {lock: Protocols, top: "analyses"},
	"pilot":         {lock: Protocols, top: "pilots"},
	"unit_domain":   {lock: Protocols, top: "unit-domains"},
	"launch":        {lock: Protocols, top: "launch"},
	"received":      {lock: Protocols, top: "exposures"},
	"alignment_map": {lock: Protocols, top: "alignments"},

	// What belongs to one protocol is inside its folder. A folder that starts with
	// an underscore is of the whole study, and no object can have such a name.
	"snapshot":       {lock: Protocols, top: "snapshots", shape: single},
	"protocol":       {lock: Protocols, top: "protocols"},
	"protocol_lock":  {lock: Protocols, top: "protocols", group: "locks", owned: true, shape: single},
	"protocol_event": {lock: Protocols, top: "protocols", group: "events", owned: true, shape: lines},
	"criterion":      {lock: Protocols, top: "protocols", group: "criteria", owned: true, shape: single},
	"authorization":  {lock: Protocols, top: "protocols", group: "authorizations", owned: true, shape: single},
	"reveal":         {lock: Protocols, top: "protocols", group: "reveals", owned: true, shape: single},
	"revision":       {lock: Protocols, top: "protocols", group: "revisions", owned: true},
	"exposure":       {lock: Protocols, top: "protocols", group: "_study", tail: "exposures.jsonl", shape: lines, sole: true, seq: true},
	"order":          {lock: Protocols, top: "protocols", group: "_study", tail: "order.jsonl", shape: lines, sole: true, seq: true},
	"ref_token":      {lock: Protocols, top: "protocols", group: "_tokens", shape: single},

	"paper":       {lock: Papers, top: "papers"},
	"document":    {lock: Papers, top: "papers", group: "documents", owned: true},
	"annotation":  {lock: Papers, top: "papers", group: "annotations", owned: true},
	"paper_claim": {lock: Papers, top: "papers", group: "claims", owned: true},
	"mention":     {lock: Papers, top: "papers", group: "mentions", owned: true},
	"paper_file":  {lock: Papers, top: "papers", group: "files", owned: true, shape: single},
	"comparison":  {lock: Papers, top: "papers", group: "comparisons", shape: single},
	"figure_card": {lock: Papers, top: "papers", group: "figure-cards"},

	// Outside, three of these are called hypothesis, explanation and finding. Others
	// refer to them without this lock, so Journal.External resolves those names.
	"reasoning_rejection":   {lock: Reasoning, top: "reasoning", group: "rejections"},
	"reasoning_evidence":    {lock: Reasoning, top: "reasoning", group: "evidence"},
	"reasoning_reopening":   {lock: Reasoning, top: "reasoning", group: "reopens", shape: single},
	"reasoning_confirmed":   {lock: Reasoning, top: "reasoning", group: "confirmations", shape: single},
	"reasoning_link":        {lock: Reasoning, top: "reasoning", group: "links", shape: single},
	"reasoning_reopened":    {lock: Reasoning, top: "reasoning", group: "reopens", tail: "events.jsonl", shape: lines, seq: true},
	"reasoning_hypothesis":  {lock: Reasoning, top: "reasoning", group: "hypotheses"},
	"reasoning_event":       {lock: Reasoning, top: "reasoning", group: "hypotheses", tail: "events.jsonl", shape: lines, seq: true},
	"reasoning_explanation": {lock: Reasoning, top: "reasoning", group: "explanations"},
	"reasoning_finding":     {lock: Reasoning, top: "reasoning", group: "findings"},
	"product_group":         {lock: Reasoning, top: "groups"},
	"reasoning_order":       {lock: Reasoning, top: "reasoning", tail: "order.jsonl", shape: lines, sole: true, seq: true},
	// This one is outside of the folder, so an older copy of that is not taken for all.
	"reasoning_end": {lock: Reasoning, top: "reasoning-ends", sole: true},
}

const decisionKind = "research_decision"

// decisions share one directory. The lock of its target guards each of them, so
// all of them together need both locks.
var decisions = place{top: "research-decisions", shape: single}

// Places says of every kind in which folder of the workspace it is stored.
func Places() map[string]string {
	out := map[string]string{decisionKind: decisions.top}
	for kind, p := range kinds {
		out[kind] = p.top
	}
	return out
}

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

// numbered reports whether a line may stand at a place of its log. The number in
// it is what others go by, so it has to be the number of the place.
func (p place) numbered(line []byte, n int) bool {
	var x map[string]json.RawMessage
	if json.Unmarshal(line, &x) != nil {
		return false
	}
	seq, ok := x["seq"]
	return !ok && !p.seq || string(seq) == strconv.Itoa(n)
}

// Sole is the id of the one object of a kind such as "start".
const Sole = "start"

// ref names something stored. The journal counts the lines of a log as its
// versions. Outside, a line of the only log of a kind is an object of its own,
// whose id is that number.
func (p place) ref(s Study, kind, id string, version int, sha string) Ref {
	if p.shape == lines && p.sole {
		id, version = strconv.Itoa(version), 0
	}
	return Ref{s, kind, id, version, sha}
}
