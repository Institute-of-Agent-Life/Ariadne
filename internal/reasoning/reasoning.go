// Package reasoning keeps why a direction was rejected, what may open it again,
// and what a hypothesis said before its results. Nothing here is ever taken back:
// a later success stands beside an earlier failure, and a story told after the
// fact says that it was.
package reasoning

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Refusal is an error with the code that a client goes by.
type Refusal struct {
	Code string `json:"code"`
	Text string `json:"text"`
	// Material is set when a request brings nothing new.
	Material *Tally `json:"material,omitempty"`
}

func (e *Refusal) Error() string { return e.Text }

// Is compares the codes, as some refusals carry more.
func (e *Refusal) Is(target error) bool {
	x, ok := target.(*Refusal)
	return ok && x.Code == e.Code
}

var (
	ErrWithdrawn    = &Refusal{Code: "rejection_withdrawn", Text: "这次否决已被撤回，方向本来就重新开放"}
	ErrReasons      = &Refusal{Code: "reasons_changed", Text: "否决理由已有新版本，请按新版本重新提出"}
	ErrDuplicate    = &Refusal{Code: "duplicate_material", Text: "没有新材料：所引材料都已考虑过，或已在先前的请求中用过"}
	ErrEvidence     = &Refusal{Code: "evidence_changed", Text: "所引材料已改变，或不再可信"}
	ErrNotAnswered  = &Refusal{Code: "reason_not_answered", Text: "这条理由没有绑定任何新材料，不能确认"}
	ErrNovelty      = &Refusal{Code: "novelty_required", Text: "材料出自已考虑过的研究，须写明新增了什么"}
	ErrSettled      = &Refusal{Code: "request_settled", Text: "这次重开请求已经有结果"}
	ErrEstablished  = &Refusal{Code: "already_established", Text: "这个异常群体已经升为已成立"}
	ErrEquivalence  = &Refusal{Code: "equivalence_required", Text: "预测为零时必须给出等效界限"}
	ErrContradicted = &Refusal{Code: "contradicted", Text: "证据已违背这一版预测，不能写成成立"}
	ErrUnsupported  = &Refusal{Code: "not_supported", Text: "现有结果不足以写成成立"}
	ErrPromote      = &Refusal{Code: "unverifiable", Text: "无法核验组间差异"}
	ErrNotWired     = &Refusal{Code: "not_wired", Text: "这一来源还没有接入"}
	ErrClock        = &Refusal{Code: "clock", Text: "无法确定现在的时间"}
	ErrAgain        = &Refusal{Code: "try_again", Text: "读取期间一直有新的结果写入，请再试一次"}
)

// Clock is the clock of the workspace.
type Clock interface {
	Effective() (clock.Reading, error)
}

// Store keeps the reasoning of a workspace. Whoever holds dispatch.lock may take
// the lock of a study, and never the other way round.
type Store struct {
	Journal    *refs.Journal
	Dispatcher *branch.Dispatcher
	Clock      Clock
	Runs       string
	Workspace  string
	// Deliberation says whether there is one of that id. Without it nothing can
	// come from a deliberation.
	Deliberation func(study refs.Study, id string) error
}

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }
func blank(list ...string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.TrimSpace(s) == "" })
}
func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }

// The kinds of the records. groups are their folders.
const (
	rejection   = "reasoning_rejection"
	evidence    = "reasoning_evidence"
	reopening   = "reasoning_reopening"
	confirmed   = "reasoning_confirmed"
	link        = "reasoning_link"
	reopened    = "reasoning_reopened"
	hypothesis  = "reasoning_hypothesis"
	event       = "reasoning_event"
	explanation = "reasoning_explanation"
	finding     = "reasoning_finding"
	ordered     = "reasoning_order"
	orderEnd    = "reasoning_end"
)

var groups = map[string]string{rejection: "rejections", evidence: "evidence", reopening: "reopens", confirmed: "confirmations", link: "links", reopened: "reopens",
	hypothesis: "hypotheses", event: "hypotheses", explanation: "explanations", finding: "findings"}

func home(study refs.Study) string { return path.Join("reasoning", study.Dir()) }

func (f file) path(study refs.Study) string {
	at := path.Join(home(study), groups[f.Kind], f.ID)
	switch f.Kind {
	case reopening, confirmed, link:
		return at + ".json"
	case reopened, event:
		return path.Join(at, "events.jsonl")
	}
	return fs.Name(at, f.Version)
}

// file is one version, or one line of a log, as the order of the study has it.
type file struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}

// step is a line of that order. There is one for each write. A file says on which
// line it is, so neither of them can be lost without the other one telling.
type step struct {
	Seq   int        `json:"seq"`
	Study refs.Study `json:"study"`
	At    time.Time  `json:"at"`
	Files []file     `json:"files"`
}

// placed is the part of every record that names its line.
type placed struct {
	Order int `json:"order"`
}

func (p placed) line() int { return p.Order }

// single says whether a kind has one file that never changes.
func single(kind string) bool { return one(kind, reopening, confirmed, link) }

// Moment is when something was registered. Runs carry what the system said, so
// they are compared with Wall.
type Moment struct {
	At      time.Time `json:"registered_at"`
	Wall    time.Time `json:"wall"`
	Trusted bool      `json:"clock_trusted"`
}

func (s *Store) now() (Moment, error) {
	if s.Clock == nil {
		return Moment{}, ErrNotWired
	}
	r, err := s.Clock.Effective()
	if err != nil || r.Lost {
		return Moment{}, errors.Join(ErrClock, err)
	}
	return Moment{r.At.UTC(), r.Wall.UTC(), r.Trusted}, nil
}

// op is one operation on a study while its lock is held.
type op struct {
	*refs.View
	store *Store
	tx    *refs.Tx            // nil in a reading operation
	now   Moment              // zero in a reading operation
	files map[string][]stored // also what this operation has added
	extra map[string]bool     // records with a version that the order does not name
	lines int                 // of the order as it was before
	wrote []file
}

type stored struct {
	file
	order int
}

func (s *Store) at(v *refs.View, tx *refs.Tx) (*op, error) {
	raw, err := v.Lines(ordered, refs.Sole)
	if err != nil {
		return nil, err
	}
	files, err := listed(v.Study, raw)
	if err != nil {
		return nil, err
	}
	o := &op{View: v, store: s, tx: tx, files: files, extra: map[string]bool{}, lines: len(raw)}
	x, err := v.Latest(orderEnd, refs.Sole)
	if errors.Is(err, refs.ErrNotFound) && len(raw) == 0 {
		return o, o.whole()
	}
	if err != nil && !errors.Is(err, refs.ErrNotFound) {
		return nil, err
	}
	if last, bad := refs.Read[end](x); err != nil || bad != nil || last != endOf(raw) || x.Ref.Version != len(raw) {
		return nil, refs.ErrDamaged
	}
	return o, o.whole()
}

// listed reads an order: which versions there are of each record, and the line
// that each of them came with.
func listed(study refs.Study, raw []json.RawMessage) (map[string][]stored, error) {
	out := map[string][]stored{}
	for i, line := range raw {
		var x step
		if fs.Decode(line, &x) != nil || x.Seq != i+1 || x.Study != study || len(x.Files) == 0 {
			return nil, refs.ErrDamaged
		}
		for _, f := range x.Files {
			key := f.Kind + "/" + f.ID
			if groups[f.Kind] == "" || f.Version != len(out[key])+1 || single(f.Kind) && f.Version > 1 {
				return nil, refs.ErrDamaged
			}
			out[key] = append(out[key], stored{f, i + 1})
		}
	}
	return out, nil
}

// end says how far the order of a study has come. It is kept outside of the
// folder and changes with every write, so an older copy of the folder tells
// itself from the present one.
type end struct {
	Lines  int    `json:"lines"`
	SHA256 string `json:"sha256"` // of the last line
}

func endOf(raw []json.RawMessage) end {
	if len(raw) == 0 {
		return end{}
	}
	return end{len(raw), fs.Hash(raw[len(raw)-1])}
}

// whole refuses an order that lost its end: a record is stored that it does not
// name. If there is only more of a record than it names, that one is damaged and the
// others are not. A log tells this by itself.
func (o *op) whole() error {
	known, named := map[string]bool{}, map[string]bool{}
	for _, list := range o.files {
		for _, f := range list {
			known[f.path(o.Study)], named[groups[f.Kind]+"/"+f.ID] = true, true
		}
	}
	err := iofs.WalkDir(o.store.Journal.Root.FS(), home(o.Study), func(name string, d iofs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") || name == home(o.Study)+"/order.jsonl" || known[name] {
			return err
		}
		record := strings.TrimPrefix(path.Dir(name), home(o.Study)+"/")
		if !named[record] {
			return refs.ErrDamaged
		}
		if d.Name() != "events.jsonl" || !one(path.Dir(record), groups[event], groups[reopened]) {
			o.extra[record] = true
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Store) read(study refs.Study, fn func(*op) error) error {
	return s.Journal.Read(study, []refs.Lock{refs.Reasoning}, func(v *refs.View) error {
		o, err := s.at(v, nil)
		if err != nil {
			return err
		}
		return fn(o)
	})
}

type writer func(refs.Request, func(*refs.Tx) error) (refs.Result, error)

// request names a write. Sent again, it changes nothing, and it answers with what
// is on record by then and not with what it first led to: a list or a page goes on
// from the newest version.
func (s *Store) request(study refs.Study, by refs.Actor, id, name string, body any) refs.Request {
	return refs.Request{Study: study, ID: id, Op: "reasoning." + name, Body: body, By: by, Locks: []refs.Lock{refs.Reasoning}}
}

// write runs a change and puts all that it wrote on one line of the order.
func (s *Store) write(w writer, r refs.Request, fn func(*op) error) (refs.Result, error) {
	return w(r, func(tx *refs.Tx) error {
		o, err := s.at(&tx.View, tx)
		if err != nil {
			return err
		}
		if o.now, err = s.now(); err == nil {
			err = fn(o)
		}
		if err != nil || len(o.wrote) == 0 {
			return err
		}
		if _, err = tx.Append(ordered, refs.Sole, func(seq int) any { return step{seq, o.Study, o.now.At, o.wrote} }); err != nil {
			return err
		}
		raw, err := o.Lines(ordered, refs.Sole)
		if err == nil {
			_, err = tx.Put(orderEnd, refs.Sole, o.lines, endOf(raw))
		}
		return err
	})
}

// here is the line that the records of this write are on.
func (o *op) here() placed { return placed{o.lines + 1} }

// intact holds all that is stored of a record to the order before more is added.
// The journal goes by what it finds, and would count on from a shorter one.
func (o *op) intact(kind, id string) error {
	if one(kind, reopened, event) {
		_, err := events[json.RawMessage](o, kind, id)
		return err
	}
	for n := range o.latest(kind, id) {
		if _, _, err := o.object(kind, id, n+1); err != nil {
			return err
		}
	}
	return nil
}

func (o *op) added(f file) {
	o.wrote = append(o.wrote, f)
	key := f.Kind + "/" + f.ID
	o.files[key] = append(o.files[key], stored{f, o.lines + 1})
}

func (o *op) put(kind, id string, base int, content any) error {
	if err := o.intact(kind, id); err != nil {
		return err
	}
	x, err := o.tx.Put(kind, id, base, content)
	if err == nil {
		o.added(file{kind, id, max(x.Ref.Version, 1), x.Ref.SHA256})
	}
	return err
}

func (o *op) add(kind, id string, line func(seq int) any) error {
	if err := o.intact(kind, id); err != nil {
		return err
	}
	var sha string
	seq, err := o.tx.Append(kind, id, func(seq int) any {
		x := line(seq)
		sha, _ = refs.Digest(x)
		return x
	})
	if err == nil {
		o.added(file{kind, id, seq, sha})
	}
	return err
}

// latest is the number of versions of a record, and zero when there never was one.
func (o *op) latest(kind, id string) int { return len(o.files[kind+"/"+id]) }

// ids lists the records of a kind that were ever written, also the lost ones.
func (o *op) ids(kind string) []string {
	out := []string{}
	for key := range o.files {
		if id, ok := strings.CutPrefix(key, kind+"/"); ok {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// object finds a version as the order has it. What that names and the folder does
// not have is lost, which is not the same as never written.
func (o *op) object(kind, id string, version int) (refs.Object, stored, error) {
	if o.extra[groups[kind]+"/"+id] {
		return refs.Object{}, stored{}, refs.ErrDamaged
	}
	return o.recorded(kind, id, version)
}

// recorded is object for a version that may have others beside it that the order
// does not name.
func (o *op) recorded(kind, id string, version int) (refs.Object, stored, error) {
	list := o.files[kind+"/"+id]
	n := version
	if single(kind) {
		n = 0
	}
	x, err := o.Version(kind, id, n)
	if version < 1 || version > len(list) {
		if err == nil {
			err = refs.ErrDamaged // the order lost its end
		}
		return refs.Object{}, stored{}, err
	}
	f := list[version-1]
	if errors.Is(err, refs.ErrNotFound) || err == nil && x.Ref.SHA256 != f.SHA256 {
		err = refs.ErrDamaged
	}
	return x, f, err
}

// load reads a version and holds it to its line.
func load[T interface{ line() int }](o *op, kind, id string, version int) (T, string, error) {
	return held[T](o.object(kind, id, version))
}

func held[T interface{ line() int }](x refs.Object, f stored, err error) (T, string, error) {
	var none T
	if err != nil {
		return none, "", err
	}
	out, err := refs.Read[T](x)
	if err != nil || out.line() != f.order {
		return none, "", errors.Join(refs.ErrDamaged, err)
	}
	return out, f.SHA256, nil
}

// last reads the newest version.
func last[T interface{ line() int }](o *op, kind, id string) (T, int, string, error) {
	n := o.latest(kind, id)
	x, sha, err := load[T](o, kind, id, max(n, 1))
	return x, n, sha, err
}

// events reads a log and holds every line of it to the order.
func events[T any](o *op, kind, id string) ([]T, error) {
	raw, err := o.Lines(kind, id)
	if err != nil {
		return nil, err
	}
	list := o.files[kind+"/"+id]
	if len(raw) != len(list) {
		return nil, refs.ErrDamaged
	}
	out := []T{}
	for i, line := range raw {
		var x T
		if fs.Hash(line) != list[i].SHA256 || fs.Decode(line, &x) != nil {
			return nil, refs.ErrDamaged
		}
		out = append(out, x)
	}
	return out, nil
}

// output finds what a request wrote of a kind.
func output[T any](r refs.Result, kind string) (T, refs.Ref, error) {
	var none T
	for _, x := range r.Outputs {
		if x.Ref.Kind == kind {
			out, err := refs.Read[T](x)
			return out, x.Ref, err
		}
	}
	return none, refs.Ref{}, refs.ErrDamaged
}

// core is who writes what the core found out by itself.
var core = refs.Assistant("core", "core")

// outside are the names by which others refer to three of the kinds.
var outside = map[string]string{"hypothesis": hypothesis, "explanation": explanation, "finding": finding}

// named gives a stored version the name that others know it by.
func named(r refs.Ref) refs.Ref {
	r.Kind = strings.TrimPrefix(r.Kind, "reasoning_")
	return r
}

// glance reads the order without the lock, as far as its end says. The end is read
// first and is the last thing that a write puts there, so the order goes at least as
// far, whatever others write meanwhile.
func (s *Store) glance(study refs.Study) (map[string][]stored, error) {
	root, dir := s.Journal.Root, path.Join("reasoning-ends", study.Dir())
	names, err := fs.Names(root, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, refs.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	last := 0
	for _, name := range names { // a lock is among them
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "v"), ".json")); err == nil {
			last = max(last, n)
		}
	}
	if last == 0 {
		return nil, refs.ErrNotFound
	}
	var want end
	b, err := root.ReadFile(fs.Name(dir, last))
	if err != nil || fs.Decode(b, &want) != nil {
		return nil, errors.Join(refs.ErrDamaged, err)
	}
	b, err = root.ReadFile(path.Join(home(study), "order.jsonl"))
	if err != nil {
		return nil, errors.Join(refs.ErrDamaged, err)
	}
	raw := []json.RawMessage{}
	for line := range bytes.Lines(b) {
		if line, whole := bytes.CutSuffix(line, []byte("\n")); whole { // another one may be under way
			raw = append(raw, line)
		}
	}
	if len(raw) < last || endOf(raw[:last]) != want {
		return nil, refs.ErrDamaged
	}
	return listed(study, raw[:last]) // what comes after is not published yet
}

// Resolve serves Journal.External. A version never changes, so it is read without
// the lock, which the caller may not hold or may hold already.
func (s *Store) Resolve(r refs.Ref) (refs.Object, error) {
	kind := outside[r.Kind]
	if kind == "" {
		return refs.Object{}, refs.ErrKind
	}
	if !fs.ID(r.Study.ID) || !fs.ID(r.ID) || r.Version < 1 {
		return refs.Object{}, refs.ErrNotFound
	}
	files, err := s.glance(r.Study)
	if err != nil {
		return refs.Object{}, err
	}
	list := files[kind+"/"+r.ID]
	if r.Version > len(list) {
		return refs.Object{}, refs.ErrNotFound
	}
	if list[r.Version-1].SHA256 != r.SHA256 {
		return refs.Object{}, refs.ErrDigest
	}
	name := list[r.Version-1].path(r.Study)
	half, err := s.Journal.Unpublished(r.Study)
	if err != nil {
		return refs.Object{}, err
	}
	if half[name] {
		return refs.Object{}, refs.ErrNotFound
	}
	b, err := s.Journal.Root.ReadFile(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return refs.Object{}, err
	}
	if fs.Hash(b) != r.SHA256 {
		return refs.Object{}, refs.ErrDamaged
	}
	return refs.Object{Ref: r, Content: b}, nil
}

var _ refs.Resolver = (*Store)(nil)
