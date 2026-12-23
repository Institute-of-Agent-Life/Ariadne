package coding

import (
	"math/big"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Roles of a set of cases. Nobody sees which cases a check set has before it is
// opened, and what development learned from may not be in it.
const (
	Dev   = "dev"
	Train = "train"
	Check = "check"
)

// States of a set. The last two follow from the log.
const (
	Drafted   = "drafted"
	Sealed    = "sealed"
	Opened    = "opened"
	Completed = "completed"
)

// How a case came into its set.
const (
	Stratified = "stratified"
	Random     = "random"
	Both       = "both"
	Purposive  = "purposive"
	Burned     = "burned" // taken over from a check set
	// Overlap is a case that was taken over from a check set only because another
	// check set, which was opened before, has a related one. It costs no other
	// check set anything.
	Overlap = "overlap"
)

// other is the stratum of the items that fit no other one.
const other = "other"

// Rule says which items belong to a stratum. Everything that it names has to
// hold: the item is one of Items, its text has one of the words and each column
// has one of its values. The column "source" is the source of the batch.
type Rule struct {
	Items       []string            `json:"items"`
	ContainsAny []string            `json:"contains_any"`
	Fields      map[string][]string `json:"fields"`
}

type Stratum struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Rule Rule   `json:"rule"`
	N    int    `json:"n"`
}

// TimeRule says whether a check set keeps a distance in time from development.
type TimeRule struct {
	Rule    string `json:"rule"` // disjoint or none
	GapDays int    `json:"gap_days"`
	Reason  string `json:"reason"` // needed for none
}

type Selection struct {
	Strata    []Stratum `json:"strata"`
	Time      TimeRule  `json:"time"`
	RandomN   int       `json:"random_n"`
	Purposive []string  `json:"purposive"`
}

type SetRequest struct {
	library.Head
	Role    string   `json:"role"`
	Dataset refs.Ref `json:"dataset"`
	Selection
	// AcceptBurn confirms that check sets lose the items that are not
	// independent of the purposive ones.
	AcceptBurn bool `json:"accept_burn"`
}

// Exclusion is an item that could not be drawn.
type Exclusion struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
	Set    string `json:"set"` // the other set that has it, if that is the reason
}

// Chosen is a case. Matched are the later strata that it fits too, and Prob is
// how likely it was to be drawn. A purposive case has no probability.
type Chosen struct {
	Item    string   `json:"item"`
	Stratum string   `json:"stratum"`
	Matched []string `json:"matched"`
	Via     string   `json:"via"`
	Prob    string   `json:"inclusion_prob"`
}

type Sized struct {
	Stratum
	Size int `json:"size"` // items that could be drawn from it
}

// Draw is everything about how the cases were found. It is sealed, since most
// of it would tell which cases there are.
type Draw struct {
	Salt      string      `json:"salt"`
	Strata    []Sized     `json:"strata"`
	Time      TimeRule    `json:"time"`
	RandomN   int         `json:"random_n"`
	Eligible  int         `json:"eligible"`
	Excluded  []Exclusion `json:"excluded"`
	Seed      uint64      `json:"seed,string"` // a number of this size is not exact in every reader of JSON
	OrderSeed uint64      `json:"order_seed,string"`
	Items     []Chosen    `json:"items"`
	// Datasets are all that there were. What a rule had used by then is what
	// these show of it.
	Datasets []string `json:"datasets"`
	// Against are the sets that nobody had opened then. As long as one of them is
	// closed, the numbers above would tell how much it holds.
	Against []string `json:"against"`
	Beside  []Making `json:"beside"`
	Cells   []Cell   `json:"cells"` // none when no set was closed
}

// Layer is a stratum as everybody may see it.
type Layer struct {
	ID string `json:"id"`
	N  int    `json:"n"`
}

// Set is what may be known of a set at any time.
type Set struct {
	Schema     string    `json:"schema"`
	Role       string    `json:"role"`
	Dataset    refs.Ref  `json:"dataset"`
	Strata     []Layer   `json:"strata"`
	ItemsSeal  string    `json:"items_seal"`
	DrawSHA256 string    `json:"draw_sha256"`
	State      string    `json:"state"`
	Origin     *refs.Ref `json:"origin"` // the suggestion or the check set that it was made from
}

// Seal is the digest that fixes the cases of a set before anybody sees them.
func Seal(salt string, items []string) string {
	return fs.Hash([]byte(salt + ":" + strings.Join(items, ",")))
}

func (d *Draw) ids() []string {
	out := make([]string, len(d.Items))
	for i, c := range d.Items {
		out[i] = c.Item
	}
	return out
}

// order is the order in which the cases are judged.
func (d *Draw) order() []string {
	ids := d.ids()
	out := make([]string, len(ids))
	for i, k := range rand.New(rand.NewPCG(d.OrderSeed, 0)).Perm(len(ids)) {
		out[i] = ids[k]
	}
	return out
}

// drawn is a stored set with all that is known of it. Only a SetView of it may
// leave the package.
type drawn struct {
	id       string
	ref      refs.Ref
	set      Set
	frame    *Frame
	log      *Log
	opened   int            // the number of the event
	before   map[string]int // the last number in each log when it was opened
	lost     []Loss
	burned   map[string]bool // all that it lost
	isolated bool            // in time
	ever     []*Item         // see used
	given    []*Item         // what earlier draws of it lost
	made     []string        // the draws that all of these are from
	Draw
}

// dark says that nobody may be told which cases a set has. A draft for
// development is shown to whoever draws it.
func (d *drawn) dark() bool {
	return d.opened == 0 && (d.set.Role == Check || d.set.State == Sealed)
}

// certain says that no other result was possible.
func (c *Chosen) certain() bool {
	p, ok := new(big.Rat).SetString(c.Prob)
	return ok && p.Cmp(big.NewRat(1, 1)) == 0
}

// chosen finds a case. A draw has them in order.
func (d *Draw) chosen(item string) (Chosen, bool) {
	i, ok := slices.BinarySearchFunc(d.Items, item, func(c Chosen, item string) int { return strings.Compare(c.Item, item) })
	if !ok {
		return Chosen{}, false
	}
	return d.Items[i], true
}

func (d *drawn) has(item string) bool { _, ok := d.chosen(item); return ok }

func (r *Reader) drawn(id string) (*drawn, error) {
	if d := r.sets[id]; d != nil {
		return d, nil
	}
	o, err := r.Latest("coding_set", id)
	if err != nil {
		return nil, err
	}
	d := &drawn{id: id, ref: o.Ref, burned: map[string]bool{}}
	if d.set, err = refs.Read[Set](o); err != nil {
		return nil, err
	}
	x, err := reveal[Draw](r, d.set.DrawSHA256)
	if err != nil {
		return nil, err
	}
	d.Draw, d.isolated = *x, x.Time.Rule == "disjoint"
	if d.frame, err = r.Frame(d.set.Dataset); err != nil {
		return nil, err
	}
	if d.log, err = r.log(d.set.Dataset); err != nil {
		return nil, err
	}
	for _, i := range d.log.in[id] {
		if e := d.log.Events[i]; e.Type == OpenedEvent {
			var x opening
			if err = fs.Decode(e.Body, &x); err != nil {
				return nil, err
			}
			d.opened, d.before = e.Seq, x.Logs
		}
	}
	if d.lost, err = r.losses(d.log, d.set.DrawSHA256); err != nil {
		return nil, err
	}
	for _, loss := range d.lost {
		d.isolated = d.isolated && !loss.Time
		for _, item := range loss.Items {
			d.burned[item] = true
		}
	}
	r.sets[id] = d
	return d, nil
}

// losses are those of one draw, whether it is still a draft or sealed by now.
func (r *Reader) losses(l *Log, draw string) ([]Loss, error) {
	out := []Loss{}
	for _, i := range l.in[""] {
		var x burning
		if l.Events[i].Type != BurnedEvent {
			continue
		}
		if err := fs.Decode(l.Events[i].Body, &x); err != nil {
			return nil, err
		}
		b, err := reveal[burnt](r, x.SealedSHA256)
		if err != nil {
			return nil, err
		}
		if loss, ok := b.Lost[draw]; ok {
			out = append(out, loss)
		}
	}
	return out, nil
}

// usable returns a set whose cases may be read.
func (r *Reader) usable(ref refs.Ref) (*drawn, error) {
	if _, err := load[Set](r, "coding_set", ref); err != nil {
		return nil, err
	}
	d, err := r.named(Named{Set: ref.ID, SetSHA256: ref.SHA256})
	if err == nil && d.opened == 0 {
		return nil, refuse("set_not_opened")
	}
	return d, err
}

// check compares a rule with the columns and items that there are.
func (q *Rule) check(f *Frame) error {
	if len(q.Items)+len(q.ContainsAny)+len(q.Fields) == 0 || slices.ContainsFunc(q.ContainsAny, blank) {
		return invalid("strata.rule")
	}
	for _, item := range q.Items {
		if f.at[item] == nil {
			return invalid("strata.rule.items")
		}
	}
	for column, values := range q.Fields {
		if !f.columns[column] || len(values) == 0 {
			return invalid("strata.rule.fields")
		}
	}
	return nil
}

func kindOfStratum(kind string) bool {
	return one(kind, "positive", "negative", "boundary", "rare", "source_conflict", "language", "version")
}

func (q *SetRequest) check(f *Frame) error {
	if !one(q.Role, Dev, Train, Check) {
		return invalid("role")
	}
	ids := []string{}
	n := 0
	for _, s := range q.Strata {
		if blank(s.ID) || s.ID == other || s.N < 0 {
			return invalid("strata")
		}
		if !kindOfStratum(s.Kind) {
			return invalid("strata.kind")
		}
		if err := s.Rule.check(f); err != nil {
			return err
		}
		ids = append(ids, s.ID)
		n += s.N
	}
	if twice(ids) {
		return invalid("strata")
	}
	if q.Role != Check && q.Time.Rule == "" {
		q.Time.Rule = "none"
	}
	t := q.Time
	if !one(t.Rule, "disjoint", "none") || t.GapDays < 0 || t.GapDays > 36500 || q.Role != Check && t.Rule != "none" {
		return invalid("time")
	}
	if q.Role == Check && t.Rule == "none" && blank(t.Reason) {
		return invalid("time.reason")
	}
	if q.RandomN < 0 || twice(q.Purposive) || n+q.RandomN+len(q.Purposive) == 0 {
		return invalid("random_n")
	}
	for _, item := range q.Purposive {
		if f.at[item] == nil {
			return invalid("purposive")
		}
	}
	return nil
}

// SaveSet draws the cases of a set. A draft can be drawn anew, and a set that is
// sealed or opened never changes.
func (s *Store) SaveSet(study refs.Study, by refs.Actor, q SetRequest) (refs.Object, error) {
	res, err := s.write(study, by, q.RequestID, "coding_set", q, func(r *Reader, tx *refs.Tx) error {
		_, err := r.draft(tx, q, nil)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

func (r *Reader) draft(tx *refs.Tx, q SetRequest, from *refs.Ref) (refs.Object, error) {
	var none refs.Object
	f, err := r.Frame(q.Dataset)
	if err != nil {
		return none, err
	}
	if err = q.check(f); err != nil {
		return none, err
	}
	id := name(q.Head, "set")
	if q.BaseVersion > 0 {
		old, err := r.drawn(id)
		if err != nil {
			return none, err
		}
		if old.ref.Version == q.BaseVersion && old.set.State != Drafted {
			return none, refuse("already_sealed")
		}
		if old.set.Role != q.Role || old.set.Dataset != q.Dataset {
			return none, invalid("role")
		}
	}
	u, err := r.used(id)
	if err != nil {
		return none, err
	}
	d, err := r.sample(q, f, u)
	if err != nil {
		return none, err
	}
	o, err := r.putSet(tx, id, q.BaseVersion, Set{Role: q.Role, Dataset: q.Dataset, State: Drafted, Origin: from}, d)
	if err != nil || q.Role == Check {
		return o, err
	}
	picked := &used{}
	for _, item := range q.Purposive {
		picked.add(f, f.at[item], origin{})
	}
	return o, r.burn(tx, u, picked.origins, o.Ref, q.AcceptBurn)
}

// putSet writes a version of a set beside its sealed draw.
func (r *Reader) putSet(tx *refs.Tx, id string, base int, x Set, d *Draw) (refs.Object, error) {
	x.Schema, x.Strata = "ariadne.coding-set/v1", []Layer{}
	for _, s := range d.Strata {
		if s.ID != other {
			x.Strata = append(x.Strata, Layer{s.ID, s.N})
		}
	}
	d.Salt = r.store.salt()
	x.ItemsSeal = Seal(d.Salt, d.ids())
	// An outdated request leaves no file behind.
	if _, err := r.With(refs.Output{Kind: "coding_set", ID: id, BaseVersion: base, Content: []byte("{}")}); err != nil {
		return refs.Object{}, err
	}
	var err error
	if x.DrawSHA256, err = r.store.hide(r.Study, d); err != nil {
		return refs.Object{}, err
	}
	return tx.Put("coding_set", id, base, x)
}

// Named is a request about one version of a set, which the digest pins.
type Named struct {
	RequestID string `json:"request_id"`
	Set       string `json:"set"`
	SetSHA256 string `json:"set_sha256"`
}

func (r *Reader) named(q Named) (*drawn, error) {
	d, err := r.drawn(q.Set)
	if err != nil {
		return nil, err
	}
	if d.ref.SHA256 != q.SetSHA256 {
		o, err := r.Latest("coding_set", q.Set)
		if err != nil {
			return nil, err
		}
		return nil, &refs.Stale{Latest: o}
	}
	return d, nil
}

// SealSet ends the drafting of a set. From then on its cases stay as they are.
func (s *Store) SealSet(study refs.Study, by refs.Actor, q Named) (refs.Object, error) {
	res, err := s.write(study, by, q.RequestID, "coding_set_seal", q, func(r *Reader, tx *refs.Tx) error {
		d, err := r.named(q)
		if err != nil {
			return err
		}
		if d.set.State != Drafted {
			return refuse("already_sealed")
		}
		d.set.State = Sealed
		_, err = tx.Put("coding_set", d.id, d.ref.Version, d.set)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

// OpenSet shows the cases of a set, which can be judged from then on. A set for
// development needs no seal before. A check set loses the cases that turn out
// to be related to development by data that came later.
func (s *Store) OpenSet(study refs.Study, by refs.Actor, q Named) (out SetView, err error) {
	_, err = s.write(study, by, q.RequestID, "coding_set_open", q, func(r *Reader, tx *refs.Tx) error {
		d, err := r.named(q)
		if err != nil {
			return err
		}
		if d.opened > 0 {
			return refuse("already_opened")
		}
		if d.set.State == Drafted {
			if d.set.Role == Check {
				return refuse("not_sealed")
			}
			d.set.State = Sealed
			o, err := tx.Put("coding_set", d.id, d.ref.Version, d.set)
			if err != nil {
				return err
			}
			d.ref = o.Ref
		}
		if d.set.Role == Check {
			if err = r.recheck(tx, d); err != nil {
				return err
			}
		}
		return r.disclose(tx, d.set.Dataset, d.ref, q.SetSHA256)
	})
	if err != nil {
		return SetView{}, err
	}
	err = s.Read(study, func(r *Reader) error { out, err = r.Set(q.Set); return err })
	return out, err
}

type opening struct {
	SetSHA256 string `json:"set_sha256"`
	// Logs are the last numbers in the logs of the study. What has a higher one
	// came later, whatever the clock says.
	Logs map[string]int `json:"logs"`
}

func (r *Reader) disclose(tx *refs.Tx, dataset, set refs.Ref, sha string) error {
	x := opening{sha, map[string]int{}}
	err := r.eachLog(func(l *Log) error { x.Logs[l.Dataset.ID] = l.Last; return nil })
	if err != nil {
		return err
	}
	return r.append(tx, dataset, &set, Act{Type: OpenedEvent, Body: body(x)})
}

// SetView is a set as somebody may see it now. Details are missing as long as it
// is closed.
type SetView struct {
	Ref       refs.Ref  `json:"ref"`
	Role      string    `json:"role"`
	State     string    `json:"state"`
	Dataset   refs.Ref  `json:"dataset"`
	Strata    []Layer   `json:"strata"`
	ItemsSeal string    `json:"items_seal"`
	Origin    *refs.Ref `json:"origin"`
	Details   *Details  `json:"details"`
}

// Details have no numbers about what could be drawn as long as another set was
// kept out of it that is still closed. Withheld says so, whether or not that set
// made a difference.
type Details struct {
	Salt      string      `json:"salt"`
	Strata    []Drawn     `json:"strata"`
	Time      TimeRule    `json:"time"`
	Isolated  bool        `json:"time_isolated"`
	RandomN   int         `json:"random_n"`
	Withheld  bool        `json:"withheld"`
	Eligible  *int        `json:"eligible"`
	Excluded  []Exclusion `json:"excluded"`
	Seed      *string     `json:"seed"`
	OrderSeed string      `json:"order_seed"`
	Items     []Chosen    `json:"items"` // in the order of judging
	Burned    []Loss      `json:"burned"`
	Beside    []Making    `json:"beside"` // draws of closed sets, and what was set aside for them
	Cells     []Cell      `json:"cells"`
}

type Drawn struct {
	Stratum
	Size *int `json:"size"`
}

// Set shows a set.
func (r *Reader) Set(id string) (SetView, error) {
	d, err := r.drawn(id)
	if err != nil {
		return SetView{}, err
	}
	out := SetView{Ref: d.ref, Role: d.set.Role, State: d.set.State, Dataset: d.set.Dataset, Strata: d.set.Strata, ItemsSeal: d.set.ItemsSeal, Origin: d.set.Origin}
	if d.dark() {
		return out, nil
	}
	if d.opened > 0 {
		out.State = Opened
		if done, err := r.completed(d); err != nil {
			return out, err
		} else if done {
			out.State = Completed
		}
	}
	out.Details, err = r.details(d)
	return out, err
}

// Sets shows all sets of the study.
func (r *Reader) Sets() ([]SetView, error) {
	ids, err := r.IDs("coding_set")
	if err != nil {
		return nil, err
	}
	out := []SetView{}
	for _, id := range ids {
		x, err := r.Set(id)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func (r *Reader) details(d *drawn) (*Details, error) {
	out := &Details{Salt: d.Salt, Strata: []Drawn{}, Time: d.Time, Isolated: d.isolated, RandomN: d.RandomN,
		Excluded: []Exclusion{}, OrderSeed: strconv.FormatUint(d.OrderSeed, 10), Items: []Chosen{}, Burned: d.lost}
	closed := map[string]bool{}
	for _, id := range d.Against {
		x, err := r.drawn(id)
		if err != nil {
			return nil, err
		}
		closed[id] = x.dark()
		out.Withheld = out.Withheld || closed[id]
	}
	for _, s := range d.Strata {
		if out.Withheld && s.ID == other {
			continue // that something is left over is a number too
		}
		x := Drawn{s.Stratum, nil}
		if !out.Withheld {
			x.Size = &s.Size
		}
		out.Strata = append(out.Strata, x)
	}
	for _, x := range d.Excluded {
		if !out.Withheld || x.Reason != reserved && !closed[x.Set] {
			out.Excluded = append(out.Excluded, x)
		}
	}
	if !out.Withheld {
		seed := strconv.FormatUint(d.Seed, 10)
		out.Eligible, out.Seed, out.Beside, out.Cells = &d.Eligible, &seed, d.Beside, d.Cells
	}
	for _, id := range d.order() {
		c, _ := d.chosen(id)
		if out.Withheld {
			c.Prob = ""
		}
		out.Items = append(out.Items, c)
	}
	return out, nil
}
