package manuscript

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const examples = "../../examples/p13-paper/"

var (
	home  = refs.Study{ID: "north", Synthetic: true}
	south = refs.Study{ID: "south", Synthetic: true}
	me    = refs.Researcher()
	bot   = refs.Assistant("job-1", "seat-1")
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func is(t testing.TB, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

// refused expects the reasons of a refusal.
func refused(t testing.TB, err error, reasons ...string) {
	t.Helper()
	var r *library.Refused
	if !errors.As(err, &r) || !slices.Equal(r.Reasons, reasons) {
		t.Fatalf("got %v, want %v", err, reasons)
	}
}
func encoded(t testing.TB, x any) string {
	t.Helper()
	b, err := json.Marshal(x)
	must(t, err)
	return string(b)
}
func equal(t testing.TB, got, want any) {
	t.Helper()
	if a, b := encoded(t, got), encoded(t, want); a != b {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}

type outcome struct {
	Outcome_Type, Scope, Level string
}

func (o outcome) wording() Wording {
	return Wording{OutcomeType: o.Outcome_Type, Population: o.Scope, Level: o.Level}
}

type item struct {
	Ref               struct{ ID string }
	Relation          string
	Primary, Reviewed bool
	outcome
}

func (x *item) UnmarshalJSON(b []byte) error {
	type plain struct {
		Ref               struct{ ID string }
		Relation          string
		Primary, Reviewed bool
	}
	var p plain
	err := errors.Join(json.Unmarshal(b, &p), json.Unmarshal(b, &x.outcome))
	x.Ref, x.Relation, x.Primary, x.Reviewed = p.Ref, p.Relation, p.Primary, p.Reviewed
	return err
}

type part struct {
	Text            string
	Span, Word_Span Span
	Wording         outcome
	Evidence        []item
}

// The scripts of the synthetic paper, and what has to come out of them.
type scripts struct {
	Paper struct {
		Plans map[string][3]json.RawMessage
		Card  struct {
			Visible, Claim string
			Supply         []string
		}
		Incoming []struct {
			First, Estimate string
			Table           int
		}
		Source struct {
			First, Estimate string
			Table           int
		}
	}
	Evidence struct {
		Sources                                                           map[string]item
		Sentence, Direction, Variable, Discussion, Candidate, Handwritten string
		Assertions, Four, Three                                           []part
		Cases                                                             map[string][]string
		Invalid, Strengths, Sample                                        []string
		Mentions                                                          []struct {
			Text   string
			Result *struct{}
		}
		Aliases map[string]string
		History [][2]string
	}
	Numbers struct {
		Forms, Rounding []struct{ Text string }
		Digits          int
	}
	Review struct {
		Versions, Locked [][4]string
		Dates            []time.Time
		Available        time.Time
	}
	Expected struct {
		Formats struct {
			Paragraphs, Sentences, Notes int
			Cross_Node                   bool
		}
		Align map[string][]struct {
			Old, New        int
			Source, Target  Span
			How             string
			Meaning_Changed bool
			Decision        string
		}
		V287 struct {
			Order                []string
			Split                int
			Detached, Shifted    bool
			Protected, Tombstone string
			Frozen               []int
			Margin_To            int
		}
		Incoming struct {
			Conflict, Main_Advanced bool
			Missing, Renumbered     []string
			Writes                  []struct {
				Status, Version int
			}
		}
		States map[string][3]json.RawMessage
		Narrow map[string][]struct {
			Assertion int
			Span      Span
			Remaining []string
			Reason    string
		}
		Remaining map[string][]struct {
			Before, After string
			Remaining     []string
		}
		V288 struct {
			States, Three []string
			Words         Span
		}
		V285 struct {
			Bound, Versions                            int
			Unresolved, No_Numbers, Unsearched, Causal []int
			Suspended, Scope, Alias_Conflict, SE_Only  bool
			Chain                                      []string
		}
		Literature struct {
			Independent, Preprint_Uses int
			Mixed, Level, Subgroup     string
			Frozen                     bool
		}
		Numbers struct {
			Points, Relative int
			Valid            []bool
			Rounding         []int
			Cell, Zero       string
		}
		History []struct {
			Post_Hoc, Restored bool
			Role               string
		}
		Card struct {
			Parts       map[string]string
			Coefficient string
		}
		Q7573 struct{ Distinct int }
		Q7579 [][]string
		Q7874 []bool
		Q7881 struct {
			Flag      Span
			Protected bool
		}
		Q7781 struct{ Original, Mapped int }
	}
}

var scripted = sync.OnceValues(func() (s scripts, err error) {
	for name, out := range map[string]any{"paper.json": &s.Paper, "evidence.json": &s.Evidence, "numbers.json": &s.Numbers, "review.json": &s.Review, "expected.json": &s.Expected} {
		b, e := os.ReadFile(examples + name)
		if err = errors.Join(err, e); e == nil {
			if e = json.Unmarshal(b, out); e != nil {
				err = errors.Join(err, fmt.Errorf("%s: %w", name, e))
			}
		}
	}
	return s, err
})

func script(t testing.TB) scripts {
	t.Helper()
	s, err := scripted()
	must(t, err)
	return s
}

// lab is a store on an empty disk with a real library. Runs, rights and the
// other packages that do not exist yet are stood in for.
type lab struct {
	*Store
	*shelf
	t     testing.TB
	paper string
	calls int
	doc   refs.Ref // the newest version of the body
	lit   map[string]refs.Ref
}

// shelf holds what the injected interfaces answer.
type shelf struct {
	sync.Mutex
	runs      map[string]*Result
	digests   map[string]string // of the runs that the examples name
	outputs   map[string][]byte
	cells     map[string]string
	units     map[string]string // of cells that are no fraction, or "?" when nobody knows
	contexts  map[string]Context
	revoked   map[refs.Ref]bool
	blinded   map[refs.Ref]bool
	untrusted map[string]bool
	past      map[string]Past
	asked     []string // what was read behind the gate
	uses      []string
}

func (s *shelf) Check(ref refs.Ref, use string) error {
	s.Lock()
	defer s.Unlock()
	s.uses = append(s.uses, use+" "+ref.ID)
	if s.revoked[ref] {
		return fmt.Errorf("%w", ErrRevoked)
	}
	return nil
}
func (s *shelf) Visible(ref refs.Ref) (bool, error) { return !s.blinded[ref], nil }
func (s *shelf) Result(ref refs.Ref) (*Result, error) {
	s.Lock()
	defer s.Unlock()
	s.asked = append(s.asked, ref.ID)
	r := s.runs[ref.ID]
	if r == nil || s.untrusted[ref.ID] {
		return nil, refs.ErrNotFound
	}
	if runRef(ref.ID) != ref && s.digests[ref.ID] != ref.SHA256 {
		return nil, refs.ErrDigest
	}
	return r, nil
}
func (s *shelf) Output(ref refs.Ref, path, sha string) ([]byte, error) {
	b, ok := s.outputs[path]
	if !ok || fs.Hash(b) != sha {
		return nil, refs.ErrDigest
	}
	return b, nil
}
func (s *shelf) Cell(ref refs.Ref, row, column string) (Measured, error) {
	s.asked = append(s.asked, ref.ID)
	c := Measured{Value: s.cells[row+"/"+column], Unit: s.units[row+"/"+column], Context: s.contexts[row+"/"+column]}
	switch c.Value {
	case "-":
		c.Value = ""
	case "":
		c.Reason = "undetermined"
	}
	switch c.Unit {
	case "":
		c.Unit = Fraction
	case "?":
		c.Unit = ""
	}
	return c, nil
}
func (s *shelf) Past(h refs.Ref) (Past, error) {
	p, ok := s.past[h.ID]
	if !ok {
		return p, refs.ErrNotFound
	}
	return p, nil
}

func runRef(id string) refs.Ref {
	return refs.Ref{Study: home, Kind: "run", ID: id, SHA256: fs.Hash([]byte(id))}
}

func report(term, estimate, se string, n int) *Result {
	groups := 3
	return &Result{Report: &estmodel.Report{Term: term, Sample: "full", N: n, Inference: estmodel.Statistics{Estimate: json.Number(estimate), SE: json.Number(se),
		CI: []json.Number{"0.1", "0.3"}, Groups: &groups}}, ModelSHA256: fs.Hash([]byte(term)), Files: []RunFile{{"input", fs.Hash([]byte("data"))}, {"script", fs.Hash([]byte("code"))}}}
}

func at(run, term, field string) ResultLoc {
	return ResultLoc{runRef(run), Locator{Report: &ReportAt{term, field}}}
}

// quick skips a test of speed under the race detector, which slows a regular
// expression down many times. Such a test runs in one goroutine.
func quick(t *testing.T) {
	t.Helper()
	info, _ := debug.ReadBuildInfo()
	if slices.Contains(info.Settings, debug.BuildSetting{Key: "-race", Value: "true"}) {
		t.Skip("the race detector is on")
	}
}

// spent is the processor time of the test program. The time on the clock says
// little on a busy machine.
func spent(t testing.TB) time.Duration {
	t.Helper()
	var u syscall.Rusage
	must(t, syscall.Getrusage(syscall.RUSAGE_SELF, &u))
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func newLab(t testing.TB) *lab {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	must(t, err)
	t.Cleanup(func() { root.Close() })
	x := &shelf{runs: map[string]*Result{"old": report("speed", "0.20", "0.04", 3), "new": report("speed", "0.215", "0.04", 4)}, digests: map[string]string{}, outputs: map[string][]byte{}, cells: map[string]string{}, units: map[string]string{}, contexts: map[string]Context{},
		revoked: map[refs.Ref]bool{}, blinded: map[refs.Ref]bool{}, untrusted: map[string]bool{}, past: map[string]Past{}}
	j := &refs.Journal{Root: root}
	l := &lab{Store: &Store{Journal: j, Library: &library.Store{Journal: j}, Runs: x, Access: x, Visibility: x, Measurements: x, Hypotheses: x}, shelf: x, t: t, paper: "paper", lit: map[string]refs.Ref{}}
	_, err = l.SavePaper(home, me, PaperRequest{Head: l.head("paper", 0), Plan: Plan{Title: "合成论文"}})
	must(t, err)
	return l
}

func (l *lab) head(id string, base int) library.Head {
	l.calls++
	return library.Head{RequestID: fmt.Sprintf("r-%d", l.calls), ID: id, BaseVersion: base}
}

// write imports the next version of the body.
func (l *lab) write(text string, ties ...Tie) *text_ {
	l.t.Helper()
	o, err := l.Import(home, me, ImportRequest{Head: l.head("body", l.doc.Version), Paper: l.paper, Format: Markdown, Data: []byte(text), Anchors: ties})
	must(l.t, err)
	l.doc = o.Ref
	return l.open(o.Ref)
}

type text_ = text

func (l *lab) open(ref refs.Ref) *text {
	l.t.Helper()
	d, err := l.desk(home, l.paper)
	must(l.t, err)
	x, err := d.text(ref)
	must(l.t, err)
	return x
}

// words anchors a part of a sentence of the newest body.
func (l *lab) words(sentence, words string) Anchor {
	l.t.Helper()
	x := l.open(l.doc)
	id := x.Structure.idOf(l.t, sentence)
	i := strings.Index(sentence, words)
	if i < 0 {
		l.t.Fatal("no such words", words)
	}
	n := len([]rune(sentence[:i]))
	return Anchor{Document: l.doc, Sentence: id, Span: Span{n, n + len([]rune(words))}, Text: words}
}

// source puts a text into the library, and adopts a claim that quotes it.
func (l *lab) source(id, edition string, relations ...library.Relation) (source, passage, claim refs.Ref) {
	l.t.Helper()
	quote := "Synthetic finding " + id + "."
	sha, err := l.Library.AddFile(home, me, []byte(quote+"\n"))
	must(l.t, err)
	put := func(o refs.Object, err error) refs.Ref { l.t.Helper(); must(l.t, err); return o.Ref }
	source = put(l.Library.AddSource(home, me, library.SourceRequest{Head: l.head("src-"+id, 0), Article: library.Article{Title: id, Edition: edition, File: library.File{SHA256: sha, Kind: "text"}, Relations: relations}}))
	passage = put(l.Library.AddPassage(home, me, library.PassageRequest{Head: l.head("pas-"+id, 0), Excerpt: library.Excerpt{Source: source, Loc: library.Loc{Page: 1, Paragraph: 1}, Quote: quote, Span: Span{0, len(quote)}}}))
	draft := put(l.Library.AddClaim(home, me, library.ClaimRequest{Head: l.head(id, 0), Statement: library.Statement{Text: quote, Relation: "association", Scope: library.Scope{Design: "survey"},
		Strength: "moderate", Measurable: "pending", Passages: []library.Cited{{Ref: passage, Role: "support"}, {Ref: passage, Role: "against"}}[:1]}}))
	claim = put(l.Library.AdoptClaim(home, me, library.AdoptRequest{Head: l.head(id, draft.Version), Reason: "合成"}))
	l.lit[id] = claim
	return source, passage, claim
}

func (l *lab) retract(source refs.Ref) {
	l.t.Helper()
	_, err := l.Library.SetStatus(home, me, library.StatusRequest{RequestID: l.head("", 0).RequestID, ID: source.ID, Target: &source, Status: library.Retracted, Reason: "合成", Affected: library.Affected{All: true}})
	must(l.t, err)
}

// support makes evidence of a scripted item. The claim is adopted when it is
// needed for the first time.
func (l *lab) support(x item) Support {
	l.t.Helper()
	if l.lit[x.Ref.ID].ID == "" {
		l.source(x.Ref.ID, "published")
	}
	return Support{Ref: l.lit[x.Ref.ID], Parts: library.Parts{Passages: []int{0}}, Aspect: "literature", Relation: x.Relation, Primary: x.Primary, Reviewed: x.Reviewed, Shows: x.wording()}
}

// measured is reviewed first-hand evidence from a run.
func measured(l ResultLoc, relation string) Support {
	return Support{Ref: l.Ref, Locator: &l.Locator, Aspect: "data", Relation: relation, Reviewed: true, Primary: true, Shows: Wording{Strength: "association"}}
}

// claim divides a sentence of the newest body into parts.
func (l *lab) claim(id, sentence string, list ...Assertion) refs.Ref {
	l.t.Helper()
	o, err := l.SaveClaim(home, me, l.asks(id, sentence, list...))
	must(l.t, err)
	return o.Ref
}

func (l *lab) asks(id, sentence string, list ...Assertion) ClaimRequest {
	l.t.Helper()
	base := 0
	d, err := l.desk(home, l.paper)
	must(l.t, err)
	for _, c := range d.claims {
		if c.Ref.ID == l.paper+"/"+id {
			base = c.Ref.Version
		}
	}
	return ClaimRequest{Head: l.head(id, base), Paper: l.paper, Anchor: l.words(sentence, sentence), Assertions: list}
}

func (l *lab) scripted(list []part) []Assertion {
	out := []Assertion{}
	for i, p := range list {
		a := Assertion{ID: fmt.Sprint(i), Span: p.Span, Text: p.Text, Kind: "effect", Wording: p.Wording.wording(), Marks: map[string]Span{}}
		if p.Word_Span != p.Span {
			a.Marks["outcome_type"] = p.Word_Span
		}
		for _, e := range p.Evidence {
			a.Evidence = append(a.Evidence, l.support(e))
		}
		out = append(out, a)
	}
	return out
}

func says(id, sentence, words string, evidence ...Support) Assertion {
	n := len([]rune(sentence[:strings.Index(sentence, words)]))
	return Assertion{ID: id, Span: Span{n, n + len([]rune(words))}, Text: words, Kind: "effect", Evidence: evidence}
}

func (l *lab) assess(lost ...refs.Ref) *Assessment {
	l.t.Helper()
	a, err := l.Assess(home, l.paper, lost...)
	must(l.t, err)
	return a
}

func (a *Assessment) states(claim int) []string {
	out := []string{}
	for _, x := range a.Claims[claim].Assertions {
		out = append(out, x.State)
	}
	return out
}

func (l *lab) mark(m Marks) {
	l.t.Helper()
	d, err := l.desk(home, l.paper)
	must(l.t, err)
	_, err = l.Annotate(home, me, NotesRequest{Head: l.head("body", d.notes["body"].Ref.Version), Paper: l.paper, Marks: m})
	must(l.t, err)
}

func measuredAt(row string) ResultLoc {
	return ResultLoc{refs.Ref{Study: home, Kind: "measurement", ID: "reply", Version: 2, SHA256: strings.Repeat("a", 64)}, Locator{Measurement: &MeasuredAt{row, "score"}}}
}
