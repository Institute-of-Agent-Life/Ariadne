package rawdata

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Side is one table of a join: a batch, how its columns are read and what a row
// of it stands for.
type Side struct {
	Ref        refs.Ref `json:"ref"`
	Schema     refs.Ref `json:"schema"`
	RowMeaning refs.Ref `json:"row_meaning"`
	Keys       []string `json:"keys"`
}

// Cardinalities say how many rows of the left and of the right one key may have.
const (
	OneOne  = "one_one"
	ManyOne = "many_one"
	OneMany = "one_many"
)

// JoinSpec says how two tables belong together. Carry names columns that both
// have and that must agree in every pair, because a wrong file can have the
// right number of rows. Rows whose event is outside Window take no part. Unit is
// a column of the right table by which the result is going to be used.
type JoinSpec struct {
	Left        Side     `json:"left"`
	Right       Side     `json:"right"`
	Cardinality string   `json:"cardinality"`
	Window      *Period  `json:"window"`
	Unit        string   `json:"unit"`
	Carry       []string `json:"carry"`
	Seed        uint64   `json:"seed"`
}

// Mismatch is a pair that has one key and is about two things.
type Mismatch struct {
	Key    []string `json:"key"`
	Column string   `json:"column"`
	Left   string   `json:"left"`
	Right  string   `json:"right"`
	Pair   Matched  `json:"pair"`
}

// Matched names the captures of a pair.
type Matched struct {
	Left  string `json:"left"`
	Right string `json:"right"`
}

// Row is one row that found no partner.
type Row struct {
	Capture string   `json:"capture"`
	Key     []string `json:"key"`
	// Reason is empty when no other row has the key.
	Reason string `json:"reason"`
}

// Checked is a pair as the researcher sees it, drawn by the seed.
type Checked struct {
	Pair  Matched           `json:"pair"`
	Key   []string          `json:"key"`
	Month string            `json:"month"`
	Left  map[string]string `json:"left"` // the columns to carry
	Right map[string]string `json:"right"`
}

// JoinReport is what a join comes to.
type JoinReport struct {
	Pairs     int   `json:"pairs"`
	LeftRows  int   `json:"left_rows"`
	RightRows int   `json:"right_rows"`
	LeftOnly  []Row `json:"left_only"`
	RightOnly []Row `json:"right_only"`
	// Expansion is how many rows more than matched rows of the left there are.
	Expansion      int        `json:"expansion"`
	DuplicateLeft  [][]string `json:"duplicate_left"`
	DuplicateRight [][]string `json:"duplicate_right"`
	// Lookalikes are keys that found no partner and only look like one.
	Lookalikes [][]string `json:"lookalikes"`
	Mismatches []Mismatch `json:"mismatches"`
	// Unverified are pairs of which one side does not say what it is about, or says
	// it in a way that nobody can compare with the other.
	Unverified []Mismatch `json:"unverified"`
	Warnings   []string   `json:"warnings"`
	Sample     []Checked  `json:"sample"`
}

// Join is a stored join. The report that it was confirmed on can name every row
// of both tables, so it is a file of its own.
type Join struct {
	Schema string `json:"schema"`
	JoinSpec
	Pairs        int    `json:"pairs"`
	LeftOnly     int    `json:"left_only"`
	RightOnly    int    `json:"right_only"`
	ReportSHA256 string `json:"report_sha256"`
}

type JoinRequest struct {
	library.Head
	JoinSpec
}

const sampled = 5

// JoinOverlap refuses joins that bring the same pairs, which would count twice.
type JoinOverlap struct {
	Rows []string `json:"rows"`
}

func (e *JoinOverlap) Error() string {
	return fmt.Sprintf("所选连接有 %d 个相同的配对：%s", len(e.Rows), strings.Join(e.Rows[:min(len(e.Rows), 3)], "、"))
}
func (e *JoinOverlap) Is(target error) bool { return target == refs.ErrConflict }

// meant is a cell with what it means as its field reads it. Its kind has the unit.
type meant struct {
	Value
	kind, what string
}

// joinRow is a row of either table with only what a join looks at.
type joinRow struct {
	ref     refs.Ref
	key     []string
	id      string // of the key
	carry   map[string]meant
	unit    Value
	month   string
	missing string
	values  map[string]string // of the few rows in the sample
}

func (s Side) check(r *Reader, columns ...string) (source, error) {
	m, err := load[Meaning](r, "row_meaning", s.RowMeaning)
	if err != nil {
		return source{}, err
	}
	if blank(m.Unit) || s.RowMeaning.ID != s.Ref.ID {
		return source{}, invalid("row_meaning")
	}
	list, err := r.sources([]refs.Ref{s.Ref}, []refs.Ref{s.Schema})
	if err != nil {
		return source{}, err
	}
	for _, c := range slices.Concat(s.Keys, columns) {
		if list[0].read[c] == nil {
			return source{}, invalid("columns:" + c)
		}
	}
	return list[0], nil
}

// table reads one side. A row without a whole key takes part in no pair, even
// if another row lacks the same part.
func (r *Reader) table(s Side, x source, q JoinSpec, keep func(*Capture, refs.Ref) bool) ([]*joinRow, error) {
	out := []*joinRow{}
	err := r.Captures(s.Ref, func(ref refs.Ref, c Capture) error {
		if !keep(&c, ref) {
			return nil
		}
		row := &joinRow{ref: ref, carry: map[string]meant{}}
		id := []string{}
		for _, k := range s.Keys {
			v := x.read.cell(&c, k)
			if !v.tells() {
				row.missing = "key_missing"
			}
			row.key = append(row.key, v.Raw)
			if v.At == nil {
				id = append(id, "", v.Raw)
			} else { // two dates can have one spelling
				kind, what := x.fields.Columns[k].meaning(v)
				id = append(id, kind, what)
			}
		}
		at := x.read.cell(&c, x.fields.Roles.EventAt).At
		if at != nil {
			row.month = at.Format("2006-01")
		}
		if q.Window != nil && (at == nil || !q.Window.has(*at)) {
			row.missing = "outside_window"
		}
		for _, name := range q.Carry {
			v := meant{Value: x.read.cell(&c, name)}
			if v.tells() {
				v.kind, v.what = x.fields.Columns[name].meaning(v.Value)
				v.kind += " " + x.fields.Columns[name].Unit
			}
			row.carry[name] = v
		}
		row.unit = x.read.cell(&c, q.Unit)
		b, err := json.Marshal(id)
		row.id = string(b)
		out = append(out, row)
		return err
	})
	return out, err
}

// match joins two tables and calls pair for every pair.
func match(q JoinSpec, left, right []*joinRow, pair func(l, r *joinRow) error) (JoinReport, error) {
	out := JoinReport{LeftRows: len(left), RightRows: len(right), LeftOnly: []Row{}, RightOnly: []Row{}, DuplicateLeft: [][]string{},
		DuplicateRight: [][]string{}, Lookalikes: [][]string{}, Mismatches: []Mismatch{}, Unverified: []Mismatch{}, Warnings: []string{}, Sample: []Checked{}}
	index := func(rows []*joinRow, twice *[][]string) map[string][]*joinRow {
		by := map[string][]*joinRow{}
		for _, x := range rows {
			if x.missing != "" {
				continue
			}
			if by[x.id] = append(by[x.id], x); len(by[x.id]) == 2 {
				*twice = append(*twice, x.key)
			}
		}
		return by
	}
	ls, rs := index(left, &out.DuplicateLeft), index(right, &out.DuplicateRight)
	units, matched := map[string]int{}, 0
	for _, l := range left {
		partners := rs[l.id]
		if l.missing != "" || len(partners) == 0 {
			out.LeftOnly = append(out.LeftOnly, Row{l.ref.ID, l.key, l.missing})
			continue
		}
		matched++
		for _, r := range partners {
			out.Pairs++
			for _, c := range q.Carry {
				a, b := l.carry[c], r.carry[c]
				is := Mismatch{l.key, c, a.Raw, b.Raw, Matched{l.ref.ID, r.ref.ID}}
				if !a.tells() || a.kind != b.kind { // also when b tells nothing, which is of no kind
					out.Unverified = append(out.Unverified, is)
				} else if a.what != b.what {
					out.Mismatches = append(out.Mismatches, is)
				}
			}
			if err := pair(l, r); err != nil {
				return out, err
			}
		}
	}
	for _, r := range right {
		if r.missing != "" || len(ls[r.id]) == 0 {
			out.RightOnly = append(out.RightOnly, Row{r.ref.ID, r.key, r.missing})
		} else if r.unit.tells() {
			units[r.unit.Raw]++
		}
	}
	out.Expansion = out.Pairs - matched
	out.Lookalikes = lookalikeKeys(out.LeftOnly, out.RightOnly)
	if q.Unit != "" {
		for _, unit := range slices.Sorted(maps.Keys(units)) {
			if units[unit] > 1 {
				out.Warnings = append(out.Warnings, fmt.Sprintf("「%s」在右表有多行，未加权汇总会使多行者权重较大", unit))
			}
		}
	}
	return out, nil
}

// lookalikeKeys lists the keys without a partner that look like one of the
// other table.
func lookalikeKeys(left, right []Row) [][]string {
	form := func(key []string) string {
		out := make([]string, len(key))
		for i, k := range key {
			out[i] = fold(k)
		}
		b, _ := json.Marshal(out)
		return string(b)
	}
	by, out := map[string][]string{}, [][]string{}
	for _, r := range right {
		if r.Reason == "" {
			by[form(r.Key)] = r.Key
		}
	}
	for _, l := range left {
		if other := by[form(l.Key)]; l.Reason == "" && other != nil {
			out = append(out, slices.Concat(l.Key, other))
		}
	}
	return out
}

func (o JoinReport) broken(cardinality string) bool {
	return cardinality != ManyOne && len(o.DuplicateLeft) > 0 || cardinality != OneMany && len(o.DuplicateRight) > 0
}

// PreviewJoin shows what a join would come to, wrong pairs included.
func (r *Reader) PreviewJoin(q JoinSpec) (JoinReport, error) {
	if !one(q.Cardinality, OneOne, ManyOne, OneMany) {
		return JoinReport{}, invalid("cardinality")
	}
	if len(q.Left.Keys) == 0 || len(q.Left.Keys) != len(q.Right.Keys) {
		return JoinReport{}, invalid("keys")
	}
	if q.Window != nil {
		if err := q.Window.check("window"); err != nil {
			return JoinReport{}, err
		}
	}
	x, err := q.Left.check(r, q.Carry...)
	if err != nil {
		return JoinReport{}, err
	}
	more := q.Carry
	if q.Unit != "" {
		more = append(slices.Clone(q.Carry), q.Unit)
	}
	y, err := q.Right.check(r, more...)
	if err != nil {
		return JoinReport{}, err
	}
	all := func(*Capture, refs.Ref) bool { return true }
	left, err := r.table(q.Left, x, q, all)
	if err != nil {
		return JoinReport{}, err
	}
	right, err := r.table(q.Right, y, q, all)
	if err != nil {
		return JoinReport{}, err
	}
	// Every pair has the same chance to be drawn, however many there are.
	dice, drawn, n := rand.New(rand.NewPCG(q.Seed, 0)), [][2]*joinRow{}, 0
	out, err := match(q, left, right, func(l, r *joinRow) error {
		if n++; len(drawn) < sampled {
			drawn = append(drawn, [2]*joinRow{l, r})
		} else if i := dice.IntN(n); i < sampled {
			drawn[i] = [2]*joinRow{l, r}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	if out.broken(q.Cardinality) {
		out.Warnings = append(out.Warnings, "键的重复次数与所声明的对应关系不符")
	}
	return out, r.fill(&out, q.Right.Ref, drawn)
}

// fill adds the original cells of the right table to the sample.
func (r *Reader) fill(out *JoinReport, right refs.Ref, drawn [][2]*joinRow) error {
	values := map[string]map[string]string{}
	for _, p := range drawn {
		values[p[1].ref.ID] = nil
	}
	err := r.Captures(right, func(ref refs.Ref, c Capture) error {
		if _, ok := values[ref.ID]; ok {
			values[ref.ID] = c.Values
		}
		return nil
	})
	for _, p := range drawn {
		left := map[string]string{}
		for name, v := range p[0].carry {
			left[name] = v.Raw
		}
		out.Sample = append(out.Sample, Checked{Matched{p[0].ref.ID, p[1].ref.ID}, p[0].key, p[0].month, left, values[p[1].ref.ID]})
	}
	return err
}

// CreateJoin stores a join. One whose pairs disagree or do not tell what they are,
// or whose keys repeat against what was declared, is refused.
func (s *Store) CreateJoin(study refs.Study, by refs.Actor, q JoinRequest) (refs.Object, error) {
	return s.put(study, by, q.Head, "join", q, func(r *Reader) (any, error) {
		if q.Carry == nil {
			q.Carry = []string{}
		}
		report, err := r.PreviewJoin(q.JoinSpec)
		if err != nil {
			return nil, err
		}
		wrong := []string{}
		if len(report.Mismatches) > 0 {
			wrong = append(wrong, "carry_mismatch")
		}
		if len(report.Unverified) > 0 {
			wrong = append(wrong, "carry_unverified")
		}
		if len(wrong) > 0 {
			return nil, refuse(wrong...)
		}
		if report.broken(q.Cardinality) {
			return nil, refuse("cardinality")
		}
		at, err := r.beside("join", q.Head)
		if err != nil {
			return nil, err
		}
		sha, err := r.disk.create(at+".report", func(w io.Writer) error { return json.NewEncoder(w).Encode(report) })
		if err != nil {
			return nil, err
		}
		s.point("report")
		return Join{"ariadne.join/v1", q.JoinSpec, report.Pairs, len(report.LeftOnly), len(report.RightOnly), sha}, r.disk.settle(at)
	})
}

// JoinReport reads the report of a stored join.
func (r *Reader) JoinReport(ref refs.Ref) (out JoinReport, err error) {
	j, err := load[Join](r, "join", ref)
	if err != nil {
		return out, err
	}
	return out, r.disk.load(r.disk.version("join", ref.ID, ref.Version)+".report", j.ReportSHA256, &out)
}

// JoinedRow is one row of a join in a dataset.
type JoinedRow struct {
	Row   string   `json:"row"`
	Left  string   `json:"left"`
	Right refs.Ref `json:"right"`
}

// compatible refuses joins that one dataset cannot have together: one join twice,
// or two accounts of one collection among its batches and the right tables.
func (r *Reader) compatible(batches, joins []refs.Ref) error {
	used := []string{}
	for _, b := range batches {
		used = append(used, b.ID)
	}
	for i, ref := range joins {
		if slices.Contains(joins[:i], ref) {
			return invalid("joins")
		}
		j, err := load[Join](r, "join", ref)
		if err != nil {
			return err
		}
		if id := j.Right.Ref.ID; !slices.Contains(used, id) {
			used = append(used, id)
		}
	}
	return r.apart(used)
}

// joined goes through the pairs of a join whose left row is an item. The right table
// is no more visible than the left one before the date of the dataset.
func (r *Reader) joined(ref refs.Ref, d Dataset, items []*event, each func(JoinedRow) error) error {
	j, err := load[Join](r, "join", ref)
	if err != nil {
		return err
	}
	if !slices.Contains(d.Batches, j.Left.Ref) || !slices.Contains(d.Schemas, j.Left.Schema) {
		return refuse("join_outside_dataset:" + ref.ID)
	}
	x, err := j.Left.check(r)
	if err != nil {
		return err
	}
	y, err := j.Right.check(r)
	if err != nil {
		return err
	}
	item := map[string]string{}
	for _, e := range items {
		item[e.Capture.ID] = e.Item.Item
	}
	left, err := r.table(j.Left, x, j.JoinSpec, func(_ *Capture, ref refs.Ref) bool { return item[ref.ID] != "" })
	if err != nil {
		return err
	}
	right, err := r.table(j.Right, y, j.JoinSpec, func(c *Capture, _ refs.Ref) bool {
		return visible(c.AvailableAt, c.ArrivedAt, d.AsOf)
	})
	if err != nil {
		return err
	}
	_, err = match(j.JoinSpec, left, right, func(l, r *joinRow) error {
		id := item[l.ref.ID]
		return each(JoinedRow{id + "|" + r.ref.ID, id, r.ref})
	})
	return err
}

// JoinedRows goes through the rows of the joins of a dataset.
func (r *Reader) JoinedRows(ref refs.Ref, each func(JoinedRow) error) error {
	d, err := r.Dataset(ref)
	if err != nil {
		return err
	}
	return decoded(r.disk, r.disk.dataset(ref.ID, "joined.jsonl"), d.JoinedSHA256, func(x JoinedRow, _ []byte) error { return each(x) })
}
