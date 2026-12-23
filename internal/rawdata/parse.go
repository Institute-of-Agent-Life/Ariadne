package rawdata

import (
	"io"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Column is how the cells of a column look before anybody says what they mean.
type Column struct {
	Name string `json:"name"`
	// Shapes counts the cells by what they could be read as.
	Shapes       map[string]int `json:"shapes"`
	Suggested    string         `json:"suggested"`
	LeadingZeros int            `json:"leading_zeros"`
	// Formats counts the dates that fit each notation.
	Formats        map[string]int `json:"formats"`
	AmbiguousDates int            `json:"ambiguous_dates"`
	NoTimeZone     int            `json:"no_time_zone"`
	Units          map[string]int `json:"units"`
	MissingCodes   map[string]int `json:"missing_codes"`
	// Unmergeable counts cells that look like another one and are not the same.
	Unmergeable   int  `json:"unmergeable"`
	KeysUnchecked bool `json:"keys_unchecked"`
}

type ParsedFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Sheet
	Columns []Column `json:"columns"`
}

// Report is what reading a batch found. Every single case is a Finding.
type Report struct {
	Schema         string       `json:"schema"`
	Files          []ParsedFile `json:"files"`
	Findings       int          `json:"findings"`
	FindingsSHA256 string       `json:"findings_sha256"`
}

func (r Report) failed() (n int) {
	for _, f := range r.Files {
		n += f.Failed
	}
	return n
}

// Kinds of findings.
const (
	FailedRow     = "failed_row"
	AmbiguousDate = "ambiguous_date"
	Unmergeable   = "unmergeable_key"
)

// Finding is one place in a file that needs the eyes of the researcher. Key is
// what keys that must not be merged have in common.
type Finding struct {
	File   int    `json:"file"`
	Line   int    `json:"line"`
	Column string `json:"column"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Key    string `json:"key"`
}

var absent = []string{"-9", "-99", "-999", "-9999", "NA", "N/A", "#N/A", "NAN", "NULL", "NONE", "NIL", "-", "--", "?", "无", "無",
	"缺失", "未知", "不详", "不詳"}

// Column reports list at most so many different units.
const mostUnits = 50

type shape struct {
	name string
	fits []format
}

// shapeOf says what a cell looks like. A flag such as 0 or 1 is an integer here.
func shapeOf(s string) shape {
	switch {
	case s == "":
		return shape{name: "empty"}
	case integer.MatchString(s):
		return shape{name: "integer"}
	case decimal.MatchString(s):
		return shape{name: "decimal"}
	case truth.MatchString(s):
		return shape{name: "bool"}
	}
	if s[0] < '0' || s[0] > '9' || len(s) < len("1-1-2006") || len(s) > 40 {
		return shape{name: "text"}
	}
	out := shape{name: "text"}
	for _, f := range formats {
		if _, err := time.Parse(f.layout, s); err == nil {
			out.fits = append(out.fits, f)
			if out.name = "date"; f.clock {
				out.name = "datetime"
			}
		}
	}
	return out
}

// ambiguous says that the day and the month of a date can change places.
func ambiguous(s string, fits []format) bool {
	for _, f := range fits[1:] {
		a, _ := time.Parse(fits[0].layout, s)
		if b, _ := time.Parse(f.layout, s); !a.Equal(b) {
			return true
		}
	}
	return false
}

// unitOf is what follows a number, as in 5星.
func unitOf(s string) string {
	unit := strings.TrimLeft(s, "+-0123456789.")
	if unit == s || unit == "" || utf8.RuneCountInString(unit) > 8 || !decimal.MatchString(strings.TrimSuffix(s, unit)) ||
		strings.ContainsFunc(unit, func(r rune) bool { return !unicode.IsLetter(r) && !strings.ContainsRune(" %°", r) }) {
		return ""
	}
	return unit
}

func (c *Column) add(s string) shape {
	x := shapeOf(s)
	c.Shapes[x.name]++
	if len(s) > 1 && s[0] == '0' && x.name == "integer" {
		c.LeadingZeros++
	}
	if slices.Contains(absent, strings.ToUpper(s)) {
		c.MissingCodes[s]++
	}
	for _, f := range x.fits {
		c.Formats[f.name]++
	}
	if len(x.fits) > 0 && !x.fits[0].zoned {
		c.NoTimeZone++
	}
	if unit := unitOf(s); unit != "" && x.name == "text" && (c.Units[unit] > 0 || len(c.Units) < mostUnits) {
		c.Units[unit]++
	}
	return x
}

// suggest names the type that all cells have. Leading zeros are part of a key,
// so such a column is text.
func (c *Column) suggest() {
	coded := 0
	for _, n := range c.MissingCodes {
		coded += n
	}
	for code, n := range c.MissingCodes {
		if integer.MatchString(code) { // counted as an integer above
			coded -= n
		}
	}
	names := []string{}
	for _, name := range slices.Sorted(maps.Keys(c.Shapes)) {
		if name != "empty" && (name != "text" || c.Shapes[name] > coded) {
			names = append(names, name)
		}
	}
	switch c.Suggested = "text"; {
	case c.LeadingZeros > 0:
	case len(names) == 1:
		c.Suggested = names[0]
	case slices.Equal(names, []string{"decimal", "integer"}):
		c.Suggested = "decimal"
	}
}

// odd collects the keys of a column that are not in their folded form. Two
// different keys can only look the same if one of them is.
type odd struct {
	folded map[string]string // to the first key that was seen
	many   map[string]bool   // more than one key folds to this
}

// longestKey keeps the search for colliding keys out of columns of prose.
const longestKey = 200

// parse reports on the stored files of a batch.
func (r *Reader) parse(batch string, files []File) (Report, string, error) {
	out, most := Report{Schema: "ariadne.rawparse/v1", Files: []ParsedFile{}}, r.store.bounds()
	sha, err := r.disk.create(r.disk.batch(batch, "findings.jsonl"), func(w io.Writer) error {
		found := &log{w: w}
		keys := map[string]*odd{}
		for i, f := range files {
			p, err := r.profile(&most, i, f, keys, found)
			if err != nil {
				return err
			}
			if i > 0 && p.Problem == "" && !slices.Equal(p.Header, out.Files[0].Header) {
				p.Problem = OtherHeader
			}
			out.Files = append(out.Files, p)
		}
		if err := r.collisions(files, keys, out.Files, found); err != nil {
			return err
		}
		out.Findings = found.n
		return nil
	})
	if err != nil {
		return out, "", err
	}
	out.FindingsSHA256 = sha
	sha, err = r.disk.create(r.disk.batch(batch, "parse.json"), func(w io.Writer) error {
		_, err := (&log{w: w}).add(out)
		return err
	})
	return out, sha, err
}

func (r *Reader) profile(most *limits, i int, f File, keys map[string]*odd, found *log) (ParsedFile, error) {
	out := ParsedFile{Name: f.Name, SHA256: f.SHA256, Columns: []Column{}}
	err := r.disk.open(r.disk.raw(f.SHA256), f.SHA256, func(in io.Reader) (err error) {
		var names []string
		out.Sheet, err = most.sheet(in, f.Name, func(header []string, x row) error {
			if names == nil {
				names = header
				out.Columns = columns(header)
			}
			if x.broken {
				_, err := found.add(Finding{i, x.line, "", FailedRow, x.raw, ""})
				return err
			}
			for j, s := range x.cells {
				c := &out.Columns[j]
				if seen := c.add(s); len(seen.fits) > 1 && ambiguous(s, seen.fits) {
					c.AmbiguousDates++
					if _, err := found.add(Finding{i, x.line, c.Name, AmbiguousDate, s, ""}); err != nil {
						return err
					}
				}
				suspect(keys, c.Name, s, most.keys)
			}
			return nil
		})
		if names == nil {
			out.Columns = columns(out.Header)
		}
		return err
	})
	for j := range out.Columns {
		out.Columns[j].suggest()
	}
	return out, err
}

func columns(header []string) []Column {
	out := make([]Column, len(header))
	for i, name := range header {
		out[i] = Column{Name: name, Shapes: map[string]int{}, Formats: map[string]int{}, Units: map[string]int{}, MissingCodes: map[string]int{}}
	}
	return out
}

func suspect(keys map[string]*odd, column, s string, most int) {
	if s == "" || len(s) > longestKey {
		return
	}
	k := keys[column]
	if k == nil {
		k = &odd{map[string]string{}, map[string]bool{}}
		keys[column] = k
	}
	if k.folded == nil {
		return
	}
	if f := fold(s); f != s && f != "" {
		if k.folded[f] = ""; len(k.folded) > most {
			k.folded = nil // too many to compare, and the report says so
		}
	}
}

// collisions goes through the files again and lists every cell that shares its
// folded form with a different one.
func (r *Reader) collisions(files []File, keys map[string]*odd, parsed []ParsedFile, found *log) error {
	pass := func(each func(i, j, line int, k *odd, f, s string) error) error {
		for i, f := range files {
			err := r.disk.open(r.disk.raw(f.SHA256), f.SHA256, func(in io.Reader) error {
				most := r.store.bounds()
				_, err := most.sheet(in, f.Name, func(header []string, x row) error {
					for j, s := range x.cells {
						if x.broken || s == "" || len(s) > longestKey {
							continue
						}
						if k := keys[header[j]]; k != nil && len(k.folded) > 0 {
							if f := fold(s); f != "" {
								if err := each(i, j, x.line, k, f, s); err != nil {
									return err
								}
							}
						}
					}
					return nil
				})
				return err
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	some := false
	for i := range parsed {
		for j := range parsed[i].Columns {
			c := &parsed[i].Columns[j]
			k := keys[c.Name]
			c.KeysUnchecked = k != nil && k.folded == nil
			some = some || k != nil && len(k.folded) > 0
		}
	}
	if !some {
		return nil
	}
	err := pass(func(_, _, _ int, k *odd, f, s string) error {
		if first, ok := k.folded[f]; ok && first == "" {
			k.folded[f] = s
		} else if ok && first != s {
			k.many[f] = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	return pass(func(i, j, line int, k *odd, f, s string) error {
		if !k.many[f] {
			return nil
		}
		parsed[i].Columns[j].Unmergeable++
		_, err := found.add(Finding{i, line, parsed[i].Header[j], Unmergeable, s, f})
		return err
	})
}

// Parse returns the report of an import.
func (r *Reader) Parse(batch string) (Report, error) {
	var out Report
	x, err := r.imported(batch)
	if err == nil {
		err = r.disk.load(r.disk.batch(batch, "parse.json"), x.ParseSHA256, &out)
	}
	return out, err
}

// Findings goes through the single findings of an import.
func (r *Reader) Findings(batch string, each func(Finding) error) error {
	p, err := r.Parse(batch)
	if err != nil {
		return err
	}
	return decoded(r.disk, r.disk.batch(batch, "findings.jsonl"), p.FindingsSHA256, func(f Finding, _ []byte) error { return each(f) })
}
