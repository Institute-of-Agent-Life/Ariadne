package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// figures are what a run estimated, as its archive writes them.
type figures struct {
	estimate, se string
	n            int
}

// numeral is a number within a text.
var numeral = regexp.MustCompile(`[0-9]*\.[0-9]+(?:[eE][-+]?[0-9]+)?`)

// saidIn reports whether a number in a text is the estimate, also if it was
// rounded. Two digits or fewer could be anything.
func (f figures) saidIn(words string) bool {
	x, e := strconv.ParseFloat(f.estimate, 64)
	if e != nil {
		return false
	}
	return slices.ContainsFunc(numeral.FindAllString(words, -1), func(said string) bool {
		digits, _, _ := strings.Cut(strings.ToLower(said), "e")
		whole, part, _ := strings.Cut(digits, ".")
		if len(strings.TrimLeft(whole+part, "0")) < 3 {
			return false
		}
		y, e := strconv.ParseFloat(said, 64)
		if len(digits) < len(said) { // with an exponent
			return e == nil && (x == y || x == -y)
		}
		return e == nil && strings.TrimPrefix(strconv.FormatFloat(x, 'f', len(part), 64), "-") == strconv.FormatFloat(y, 'f', len(part), 64)
	})
}

// estimates collects the reports of runs in a delivery, and its other text.
func estimates(raw []byte) (reports []figures, words []string, e error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var x any
	if e = d.Decode(&x); e != nil {
		return nil, []string{string(raw)}, nil // not from the core, and still text
	}
	var walk func(any) error
	walk = func(v any) error {
		switch v := v.(type) {
		case string:
			words = append(words, v)
		case json.Number:
			words = append(words, v.String())
		case []any:
			for _, x := range v {
				if e := walk(x); e != nil {
					return e
				}
			}
		case map[string]any:
			of, report := v["coefficient"].(json.Number)
			if report {
				se, _ := v["se"].(json.Number)
				n, _ := v["n"].(json.Number)
				count, e := strconv.Atoi(n.String())
				if e != nil {
					return errUnrecorded // nobody can tell whose it is
				}
				reports = append(reports, figures{of.String(), se.String(), count})
			}
			for name, x := range v {
				if report && name == "coefficient" {
					continue // the report says whose it is
				}
				words = append(words, name)
				if e := walk(x); e != nil {
					return e
				}
			}
		}
		return nil
	}
	return reports, words, walk(x)
}

// noteDelivery writes down the runs whose estimates a delivery has, before it is
// shown. A report names no run, so its numbers say which one it is. If none of the
// runs that are here has them, nobody could write it down.
func (l *ShownLog) noteDelivery(study string, content []byte) error {
	reports, words, e := estimates(content)
	if e != nil {
		return e
	}
	text := strings.Join(words, "\n")
	runs, e := l.estimated(study)
	if e != nil {
		return errors.Join(errUnrecorded, e)
	}
	seen := []Seen{}
	for _, r := range runs {
		if slices.Contains(reports, r.result) || r.result.saidIn(text) {
			x, e := l.Archived(r.run)
			if e != nil {
				return errors.Join(errUnrecorded, e)
			}
			seen = append(seen, x)
		}
	}
	for _, f := range reports {
		if !slices.ContainsFunc(runs, func(r estimated) bool { return r.result == f }) {
			return errUnrecorded
		}
	}
	return l.Note("task", seen...)
}
