package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// figures are what a run estimated, as its archive writes them.
type figures struct {
	estimate, se string
	n            int
}

// numeral is a number within a text, also in one of the forms of scientific
// notation, with commas between the thousands, or in percent.
var numeral = regexp.MustCompile(`((?:[0-9]{1,3}(?:,[0-9]{3})+\b|[0-9]+)(?:\.[0-9]*)?|\.[0-9]+)(?:(?:[eE]|\s*(?:×|x|\*|·|\\times|\\cdot)\s*10\^?\{?)([-+]?[0-9]+)|\s*\\?([%％]))?`)

// A whole number next to one of these is part of a name or a date.
var (
	nameEnd   = regexp.MustCompile(`[0-9A-Za-z_/:.]$|[0-9A-Za-z_]-$`)
	nameStart = regexp.MustCompile(`^[0-9A-Za-z_/:-]`)
)

var hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

var superscripts = strings.NewReplacer("⁰", "0", "¹", "1", "²", "2", "³", "3", "⁴", "4", "⁵", "5", "⁶", "6", "⁷", "7", "⁸", "8", "⁹", "9", "⁻", "-", "⁺", "+", "−", "-")

// written has the digits of a number in a text, and the place of the last one as a
// power of ten.
type written struct {
	digits *big.Int
	last   int
}

// numbers finds what may be a result, also if it was rounded. Two digits or fewer
// could be anything, and so could digits that are part of a name.
func numbers(text string) (out []written) {
	text = superscripts.Replace(text)
	for _, at := range numeral.FindAllStringSubmatchIndex(text, -1) {
		whole, part, point := strings.Cut(strings.ReplaceAll(text[at[2]:at[3]], ",", ""), ".")
		power := 0
		if at[6] >= 0 {
			power = -2
		} else if at[4] >= 0 {
			var e error
			if power, e = strconv.Atoi(text[at[4]:at[5]]); e != nil || max(power, -power) > 400 {
				continue
			}
		} else if !point && (nameEnd.MatchString(text[max(0, at[0]-2):at[0]]) || nameStart.MatchString(text[at[1]:])) {
			continue
		}
		if len(strings.TrimLeft(whole+part, "0")) < 3 {
			continue
		}
		if n, ok := new(big.Int).SetString(whole+part, 10); ok {
			out = append(out, written{n, power - len(part)})
		}
	}
	return out
}

// saidIn reports whether one of the numbers is the estimate, rounded to the digits
// that were written.
func (f figures) saidIn(said []written) bool {
	x, ok := new(big.Rat).SetString(f.estimate)
	if !ok {
		return false
	}
	x.Abs(x)
	return slices.ContainsFunc(said, func(n written) bool {
		unit := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(max(n.last, -n.last))), nil))
		if n.last < 0 {
			unit.Inv(unit)
		}
		off := new(big.Rat).SetInt(n.digits)
		off.Sub(off, new(big.Rat).Quo(x, unit))
		return off.Abs(off).Cmp(big.NewRat(1, 2)) <= 0
	})
}

// estimates collects the reports of runs in a delivery, and its other text. In
// any other content a report is text too.
func estimates(raw []byte, delivery bool) (reports []figures, words []string, e error) {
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
			if _, e := time.Parse(time.RFC3339Nano, v); e != nil && !hexDigest.MatchString(v) { // both have digits too
				words = append(words, v)
			}
		case json.Number:
			if strings.ContainsAny(v.String(), ".eE") { // the rest are counts
				words = append(words, v.String())
			}
		case []any:
			for _, x := range v {
				if e := walk(x); e != nil {
					return e
				}
			}
		case map[string]any:
			of, report := v["coefficient"].(json.Number)
			if report = report && delivery; report {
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
func (l *ShownLog) noteDelivery(study About, content []byte) error {
	return l.noteText("task", study, content, true)
}

// NoteReply does so for an answer that has what somebody wrote. A number that
// belongs to no run that is here is only their word. If nobody can tell which study
// the answer is about, it may quote a run of any.
func (l *ShownLog) NoteReply(surface string, study About, answer any) error {
	raw, e := json.Marshal(answer)
	if e != nil {
		return e
	}
	return l.noteText(surface, study, raw, false)
}

// Said lets an answer out, or a refusal with what there is now, once the results in
// it are written down. If that fails, nobody gets either. What was done is done, and
// the same request says so again later.
func (l *ShownLog) Said(surface string, study About, v any, e error) (any, error) {
	told := v
	if e != nil {
		_, more := detail(e)
		var draft *jobs.DraftConflict
		errors.As(e, &draft)
		told = []any{e.Error(), more, draft}
	}
	if bad := l.NoteReply(surface, study, told); bad != nil {
		return nil, bad
	}
	return v, e
}

func (l *ShownLog) noteText(surface string, study About, content []byte, delivery bool) error {
	reports, words, e := estimates(content, delivery)
	if e != nil {
		return e
	}
	said := numbers(strings.Join(words, "\n"))
	if len(reports) == 0 && len(said) == 0 {
		return nil
	}
	runs, e := l.estimated(study)
	if e != nil {
		return errors.Join(errUnrecorded, e)
	}
	seen := []Seen{}
	for _, r := range runs {
		if slices.Contains(reports, r.result) || r.result.saidIn(said) {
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
	return l.Note(surface, seen...)
}
