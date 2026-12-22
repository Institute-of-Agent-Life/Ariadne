package audit

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

type row struct {
	data map[string]string
	line int
}
type table struct {
	rows []row
	cols map[string]bool
}

var invalid = errors.New("invalid_input")

func read(v *baseline.VerifiedRun, role, file string, cols ...string) (table, error) {
	var t table
	if _, err := estmodel.File(v, role, file); err != nil {
		return t, invalid
	}
	prefix := "evidence/files/"
	if role == "output" {
		prefix = "outputs/"
	}
	r, e := v.CSV(prefix + file)
	if e != nil || r == nil {
		return t, invalid
	}
	header, e := r.Read()
	if e != nil {
		return t, invalid
	}
	t.cols = map[string]bool{}
	for _, name := range header {
		if name == "" || t.cols[name] {
			return t, invalid
		}
		t.cols[name] = true
	}
	for _, name := range cols {
		if !t.cols[name] {
			return t, invalid
		}
	}
	for {
		fields, e := r.Read()
		if e == io.EOF {
			return t, nil
		}
		if e != nil {
			return t, invalid
		}
		line, _ := r.FieldPos(0)
		x := row{map[string]string{}, line}
		for i, s := range fields {
			x.data[header[i]] = s
		}
		t.rows = append(t.rows, x)
	}
}

type pair struct{ product, month string }
type source struct {
	product, month, first string
	rows                  map[pair]row
	cols                  map[string]bool
}

func validMonth(s string) bool { _, e := time.Parse("2006-01", s); return e == nil }
func indexSource(spec sourceSpec, c candidates, rows []row) (*source, error) {
	p, m := spec.Label.Product, spec.Label.Month
	if p == "" {
		p = c.Entity
	}
	if m == "" {
		m = c.Time
	}
	if len(spec.Key) != 2 || !slices.Contains(spec.Key, p) || !slices.Contains(spec.Key, m) || p == m {
		return nil, invalid
	}
	s := &source{product: p, month: m, rows: map[pair]row{}}
	for _, x := range rows {
		k := pair{x.data[p], x.data[m]}
		if k.product == "" || !validMonth(k.month) || s.rows[k].data != nil {
			return nil, invalid
		}
		if s.first == "" || k.month < s.first {
			s.first = k.month
		}
		s.rows[k] = x
	}
	return s, nil
}
func joinKey(x row, cols []string) string {
	var values []string
	for _, c := range cols {
		if x.data[c] == "" {
			return ""
		}
		values = append(values, x.data[c])
	}
	b, _ := json.Marshal(values)
	return string(b)
}
func fileError(c *Check, file string) {
	if !fs.ValidPath(file) || strings.ContainsAny(file, "\\\x00") {
		file = ""
	}
	c.add(Error, Item{File: file, Reason: "missing_or_invalid_file"})
}

// Index each export once. Preserve all matching source line numbers.
func checkSource(v *baseline.VerifiedRun, s *source, spec sourceSpec, rows []row, c *Check) {
	f := spec.From
	if f == nil {
		return
	}
	if len(f.Key) == 0 || len(f.Values) == 0 || !s.cols[f.By] || len(spec.Values) != 0 && len(spec.Values) != len(f.Values) {
		fileError(c, spec.Table)
		return
	}
	exports := map[string]map[string][]row{}
	for _, month := range slices.Sorted(maps.Keys(f.Files)) {
		file := f.Files[month]
		t, e := read(v, "input", file, slices.Concat(f.Key, f.Values)...)
		if e != nil {
			fileError(c, file)
			continue
		}
		index := map[string][]row{}
		for _, x := range t.rows {
			k := joinKey(x, f.Key)
			if k == "" {
				fileError(c, file)
				continue
			}
			index[k] = append(index[k], x)
		}
		exports[month] = index
	}
	for _, x := range rows {
		c.Counts["rows"]++
		by := x.data[f.By]
		item := Item{Product: x.data[s.product], Month: x.data[s.month], File: f.Files[by]}
		item.Key = item.Product + "-" + item.Month
		if _, ok := f.Files[by]; !ok {
			item.Reason = "missing_source"
			c.add(Error, item)
			continue
		}
		if exports[by] == nil {
			continue
		}
		matches := exports[by][joinKey(x, f.Key)]
		if len(matches) == 0 {
			item.Reason = "missing_source"
			for i, col := range f.Values {
				if len(spec.Values) > 0 {
					col = spec.Values[i]
				}
				item.Variable, item.Actual = col, x.data[col]
				c.add(Mismatch, item)
			}
			continue
		}
		for _, y := range matches {
			item.Row = y.line
			for i, col := range f.Values {
				dest := col
				if len(spec.Values) > 0 {
					dest = spec.Values[i]
				}
				item.Variable = dest
				item.Expected, item.Actual = y.data[col], x.data[dest]
				if len(matches) > 1 {
					item.Reason = "duplicate_source"
				} else if item.Expected != item.Actual {
					item.Reason = "value_mismatch"
				} else {
					continue
				}
				c.add(Mismatch, item)
			}
		}
	}
}
