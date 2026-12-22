package egress

import (
	"encoding/csv"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Infer format once per column. Only relational keys are functions of the
// original value. All other cells are keyed by their synthetic coordinate.
type column struct {
	name, kind string
	decimals   int
	missing    map[int]bool
}

// kept marks rows whose original cell stays in the copy. Their empty cells
// stay where they are, and only the other empty cells move.
func describe(name string, rows [][]string, i int, seed string, kept func(int) bool) column {
	c := column{name: name, missing: map[int]bool{}}
	missing := 0
	for j, row := range rows[1:] {
		x := row[i]
		if x == "" {
			if !kept(j) {
				missing++
			}
			continue
		}
		kind := "text"
		if _, e := strconv.ParseInt(x, 10, 64); e == nil {
			kind = "int"
		} else if _, e := strconv.ParseFloat(x, 64); e == nil {
			kind = "decimal"
			_, tail, _ := strings.Cut(x, ".")
			c.decimals = max(c.decimals, len(tail), 1)
		} else if _, e := time.Parse("2006-01", x); e == nil {
			kind = "month"
		} else if _, e := time.Parse("2006-01-02", x); e == nil {
			kind = "date"
		}
		if c.kind == "" {
			c.kind = kind
		} else if c.kind != kind {
			if (kind == "decimal" || kind == "int") && (c.kind == "decimal" || c.kind == "int") {
				c.kind = "decimal"
			} else {
				c.kind = "text"
			}
		}
	}
	if missing > 0 {
		var order []string
		index := map[string]int{}
		for j := range rows[1:] {
			if !kept(j) {
				x := hash([]byte(seed + strconv.Itoa(j)))
				order = append(order, x)
				index[x] = j
			}
		}
		slices.Sort(order)
		for _, x := range order[:missing] {
			c.missing[index[x]] = true
		}
	}
	return c
}

func (c *Catalog) copy(sel selection, seed string, full bool) (map[string]string, error) {
	if seed == "" {
		return nil, ErrRestricted
	}
	files := map[string]string{}
	for k, v := range c.scripts {
		files[k] = v
	}
	for name, rows := range c.data {
		h := rows[0]
		key := slices.Index(h, c.fields.Key)
		cols := make([]column, len(h))
		for i, n := range h {
			cols[i] = describe(n, rows, i, seed+"\x00"+name+"\x00"+n, func(j int) bool {
				_, yes := sel.text[field(rows[j+1], key)]
				return yes && (n == c.fields.Text || n == c.fields.Label)
			})
		}
		var buf strings.Builder
		w := csv.NewWriter(&buf)
		if e := w.Write(h); e != nil {
			return nil, e
		}
		for j, row := range rows[1:] {
			next := slices.Clone(row)
			for i, col := range cols {
				if full {
					continue
				}
				id := field(row, key)
				if text, yes := sel.text[id]; yes {
					if col.name == c.fields.Text {
						next[i] = text
						continue
					}
					if col.name == c.fields.Label {
						next[i] = sel.labels[id]
						continue
					}
				}
				if col.missing[j] {
					next[i] = ""
					continue
				}
				source := name + "\x00" + strconv.Itoa(j)
				related := i == key || col.name == c.fields.Account || slices.Contains(c.fields.Relations, col.name)
				if related {
					source = row[i]
				}
				digest := hash([]byte(seed + "\x00" + col.name + "\x00" + source))
				n, _ := strconv.ParseInt(digest[:12], 16, 64)
				token := strings.Map(func(r rune) rune {
					if r >= 'a' {
						return r - 'a' + 'q'
					}
					return r - '0' + 'g'
				}, digest)
				switch {
				case col.name == c.fields.Label && col.kind == "int":
					next[i] = strconv.Itoa(int(n % 2))
				case col.kind == "int":
					next[i] = strconv.FormatInt(100000+n, 10)
				case col.kind == "decimal":
					next[i] = fmt.Sprintf("%.*f", col.decimals, float64(n%100000000)/1000000)
				case col.kind == "month":
					next[i] = fmt.Sprintf("%04d-%02d", 1980+n/12%100, 1+n%12)
				case col.kind == "date":
					next[i] = fmt.Sprintf("%04d-%02d-%02d", 1980+n/336%100, 1+n/28%12, 1+n%28)
				case related:
					next[i] = "id-" + token[:24]
				default:
					next[i] = "placeholder-" + token[:16]
				}
			}
			if e := w.Write(next); e != nil {
				return nil, e
			}
		}
		w.Flush()
		if e := w.Error(); e != nil {
			return nil, e
		}
		files[name] = buf.String()
	}
	return files, nil
}
