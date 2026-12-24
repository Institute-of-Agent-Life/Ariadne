// Package design turns competing explanations into an experiment that can be
// carried out: what the mechanisms predict, which groups and materials tell
// them apart, how many units that takes, what a pilot showed, and who was
// assigned to what. It contacts nobody and pays nobody.
package design

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrNotWired     = errors.New("所需的部分尚未接入")
	ErrNoSimulation = errors.New("还没有模拟结果")
)

// Head names the object that a request writes, and Refused gives the reasons
// against a write, both as in the library.
type (
	Head    = library.Head
	Refused = library.Refused
)

func refuse(reasons ...string) error { return &Refused{Reasons: reasons} }

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }

// visible is a text without the characters that Unicode lets a display ignore,
// such as joiners and variation selectors. It is for comparing only. What is
// stored stays as it was written.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
			return -1
		}
		return r
	}, s)
}

// words is what can be seen of a text, with one space wherever there is any.
func words(s string) string {
	return strings.Join(strings.FieldsFunc(visible(s), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}

func blank(s string) bool { return words(s) == "" }

// plain is a text without the differences that only spelling makes. Texts are
// brought to it before they may prove that two things differ.
func plain(s string) string { return fold(words(s)) }

func alike(a, b string) bool { return plain(a) == plain(b) }

func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }

// distinct reports whether every name is filled in and appears once. Case counts,
// since the terms of a report and the keys of people may differ in nothing else.
func distinct(list []string) bool {
	seen := map[string]bool{}
	for _, x := range list {
		if x = words(x); x == "" || seen[x] {
			return false
		}
		seen[x] = true
	}
	return true
}

// Edge, Moderation and Model are what a design needs of a model graph. The
// mediator is the construct through which the mechanism works.
type Edge struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

type Moderation struct {
	ID   string `json:"id"`
	Node string `json:"node"`
}

type Model struct {
	Edges       []Edge
	Moderations []Moderation
	Controls    []string
	Mediator    string
}

// Measure is what a design needs of a measure: the construct it belongs to, the
// questions it asks, or the column that holds it.
type Measure struct {
	Construct string
	Items     []string
	Column    string
}

// Mentioned is the size of an earlier study. It is shown and never filled in.
type Mentioned struct {
	Source string `json:"source"`
	N      int    `json:"n"`
}

// Draft is the experiment that was drafted on a model.
type Draft struct {
	Path         []string
	Factors      []Factor
	Controls     []string
	Primary      string
	Measures     []refs.Ref
	Discriminant Discriminant
	Mentioned    []Mentioned
}

// Discriminant is the evidence that constructs are not one and the same. State
// is pass, fail or untested, as the researcher decided, and Measures are the
// ones that the evidence is about.
type Discriminant struct {
	State    string
	Measures []Measure
}

// covers reports whether the evidence is about every mediator, asked in the way
// it is asked now.
func (e Discriminant) covers(models []Model, seen []observed) bool {
	asked := map[string][]string{}
	for _, m := range e.Measures {
		asked[plain(m.Construct)] = append(asked[plain(m.Construct)], m.asks()...)
	}
	for _, m := range models {
		questions := asked[plain(m.Mediator)]
		if blank(m.Mediator) || len(questions) == 0 {
			return false
		}
		for _, x := range seen {
			if alike(x.construct, m.Mediator) && (len(x.asks) == 0 || slices.ContainsFunc(x.asks, func(q string) bool { return !slices.Contains(questions, q) })) {
				return false
			}
		}
	}
	return true
}

// Causal is implemented by the package that keeps the models. It is called with
// every lock of the study held and must take none.
type Causal interface {
	Draft(v *refs.View, experiment refs.Ref) (Draft, error)
	Model(v *refs.View, model refs.Ref) (Model, error)
	Measure(v *refs.View, measure refs.Ref) (Measure, error)
	// Independent answers yes, no or unknown.
	Independent(v *refs.View, a, b refs.Ref) (string, error)
}

// Simulated is implemented by the package that runs simulations. It returns
// ErrNoSimulation when there is no result.
type Simulated interface {
	Get(result refs.Ref) (SimSummary, error)
	// At is Get for a caller who holds every lock of the study. It must take none.
	At(r *Reader, result refs.Ref) (SimSummary, error)
}

type SimScenario struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Verdict string   `json:"verdict"`
	Power   *float64 `json:"power"`
	MCSE    *float64 `json:"mc_se"`
	Reps    int      `json:"reps"`
	Stop    string   `json:"stop"`
}

// SimCell counts how often one mechanism was recognized under one condition.
type SimCell struct {
	Condition string     `json:"condition"`
	Mechanism string     `json:"mechanism"`
	Valid     int        `json:"valid"`
	Right     int        `json:"right"`
	Wrong     int        `json:"wrong"`
	Undecided int        `json:"undecided"`
	Rate      float64    `json:"rate"`
	CI        [2]float64 `json:"ci"`
	Threshold string     `json:"threshold"`
}

type SimSummary struct {
	Analysis  refs.Ref      `json:"analysis"`
	Plan      refs.Ref      `json:"plan"`
	Scenarios []SimScenario `json:"scenarios"`
	Verdict   string        `json:"verdict"`
	Cells     []SimCell     `json:"cells"`
}

// Seen is implemented by the package that records what was looked at. It is
// called without a lock.
type Seen interface {
	Seen(study refs.Study) ([]Batch, error)
}

// Store reads and writes designs. Only the researcher writes here: what an
// assistant proposes goes to the suggest package.
type Store struct {
	Journal   *refs.Journal
	Causal    Causal
	Simulated Simulated
	Seen      Seen
}

// A design refers to literature, models and to other designs.
var locks = []refs.Lock{refs.Library, refs.Models, refs.Protocols}

// Read runs fn on the published state of a study.
func (s *Store) Read(study refs.Study, fn func(*Reader) error) error {
	return s.Journal.Read(study, locks, func(v *refs.View) error { return fn(s.At(v)) })
}

// At reads inside an operation that already holds the locks.
func (s *Store) At(v *refs.View) *Reader { return &Reader{View: v, store: s} }

// Reader is a study while its locks are held.
type Reader struct {
	*refs.View
	store *Store
}

func (r *Reader) causal() (Causal, error) {
	if r.store.Causal == nil {
		return nil, ErrNotWired
	}
	return r.store.Causal, nil
}

func load[T any](r *Reader, kind string, ref refs.Ref) (T, error) {
	var none T
	if ref.Kind != kind {
		return none, refs.ErrKind
	}
	o, err := r.Resolve(ref)
	if err != nil {
		return none, err
	}
	return refs.Read[T](o)
}

func (r *Reader) Design(ref refs.Ref) (Design, error)     { return load[Design](r, "design", ref) }
func (r *Reader) Material(ref refs.Ref) (Material, error) { return load[Material](r, "material", ref) }
func (r *Reader) Analysis(ref refs.Ref) (Analysis, error) { return load[Analysis](r, "analysis", ref) }
func (r *Reader) Pilot(ref refs.Ref) (Pilot, error)       { return load[Pilot](r, "pilot", ref) }
func (r *Reader) Launch(ref refs.Ref) (Launch, error)     { return load[Launch](r, "launch", ref) }
func (r *Reader) Received(ref refs.Ref) (Received, error) { return load[Received](r, "received", ref) }

func name(h Head, kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return kind + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

// write runs a change that only the researcher may make.
func (s *Store) write(study refs.Study, by refs.Actor, id, op string, body any, plan func(*Reader, *refs.Tx) error) (refs.Result, error) {
	if !by.IsResearcher() {
		return refs.Result{}, refs.ErrIdentity
	}
	r := refs.Request{Study: study, ID: id, Op: op, Body: body, By: by, Locks: locks}
	return s.Journal.Write(r, func(tx *refs.Tx) error { return plan(s.At(&tx.View), tx) })
}

// put writes one version of one object.
func (s *Store) put(study refs.Study, by refs.Actor, h Head, kind string, body any, content func(*Reader) (any, error)) (refs.Object, error) {
	r, err := s.write(study, by, h.RequestID, kind, body, func(at *Reader, tx *refs.Tx) error {
		x, err := content(at)
		if err == nil {
			_, err = tx.Put(kind, name(h, kind), h.BaseVersion, x)
		}
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}

// decide records one decision. One object can have several matters of a kind,
// which same tells apart by their value.
func (s *Store) decide(study refs.Study, by refs.Actor, id string, body any, d refs.Decision, same func(json.RawMessage) bool) (refs.Object, error) {
	r, err := s.write(study, by, id, d.Kind, body, func(_ *Reader, tx *refs.Tx) error {
		_, err := tx.Decide(d, same)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Decisions[0], nil
}

// sum adds products of amounts, which are whole micro-units.
func sum(fixed int64, rows ...[2]int64) (int64, error) {
	total := big.NewInt(fixed)
	for _, r := range rows {
		if r[0] < 0 || r[1] < 0 {
			return 0, invalid("price_micros")
		}
		total.Add(total, new(big.Int).Mul(big.NewInt(r[0]), big.NewInt(r[1])))
	}
	if fixed < 0 || !total.IsInt64() {
		return 0, invalid("price_micros")
	}
	return total.Int64(), nil
}

// exact reads a number as it was typed. A float would round it.
func exact(n json.Number) (*big.Rat, bool) {
	f, err := n.Float64()
	if err != nil || len(n) > 40 || math.IsInf(f, 0) {
		return nil, false
	}
	if f == 0 { // a tiny exponent would cost a huge denominator
		mantissa, _, _ := strings.Cut(strings.ToLower(n.String()), "e")
		return new(big.Rat), !strings.ContainsAny(mantissa, "123456789")
	}
	return new(big.Rat).SetString(n.String())
}
