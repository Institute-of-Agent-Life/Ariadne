package egress

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func normalize(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		if r >= 0xff01 && r <= 0xff5e {
			r -= 0xfee0
		}
		return unicode.ToLower(r)
	}, s)
}

// contains finds normalized short text between word boundaries of the original.
// Both sides drop the same punctuation and fold the same wide forms.
func contains(raw, part string) bool {
	want := []rune(part)
	source := []rune(raw)
	var text []rune
	var at []int
	for i, r := range source {
		for _, n := range normalize(string(r)) {
			text = append(text, n)
			at = append(at, i)
		}
	}
	for i := 0; len(want) > 0 && i+len(want) <= len(text); i++ {
		if !slices.Equal(text[i:i+len(want)], want) {
			continue
		}
		left, right := at[i]-1, at[i+len(want)-1]+1
		if (left < 0 || !word(source[left])) && (right == len(source) || !word(source[right])) {
			return true
		}
	}
	return false
}
func field(row []string, i int) string {
	if i < 0 {
		return ""
	}
	return row[i]
}

// A key begins with "sk-". Inside a word, as in "risk-averse", it is none, unless
// the letter before it ends a JSON escape.
var credential = regexp.MustCompile(`(?i)(bearer\s+|authorization|api[_-]?key|access[_-]?token|password|secret|(?:^|[^a-z]|\\[a-z]|\\u[0-9a-f]{4})sk-[a-z0-9])`)
var numeric = regexp.MustCompile(`[-+]?[0-9]+(?:\.[0-9]+)?(?:[eE][-+]?[0-9]+)?`)
var digits = regexp.MustCompile(`^[0-9]+$`)

func number(x string) string {
	n, e := strconv.ParseFloat(x, 64)
	if e != nil {
		return ""
	}
	return strconv.FormatFloat(n, 'g', -1, 64)
}
func numbers(s string) []string {
	var out []string
	for _, n := range numeric.FindAllString(s, -1) {
		out = append(out, number(n))
	}
	return out
}
func count(values []string, x string) int {
	n := 0
	for _, v := range values {
		if v == x {
			n++
		}
	}
	return n
}

func word(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
func whole(s, key string) bool {
	for offset := 0; offset < len(s); {
		i := strings.Index(s[offset:], key)
		if i < 0 {
			return false
		}
		i += offset
		left, _ := utf8.DecodeLastRuneInString(s[:i])
		right, _ := utf8.DecodeRuneInString(s[i+len(key):])
		if !word(left) && !word(right) {
			return true
		}
		offset = i + 1
	}
	return false
}

// Inspect the visible text, including JSON escapes. A selection permits
// only its saved intervals, never the rest of the selected record.
func (c *Catalog) text(sel selection, raw string, full bool) error {
	if !utf8.ValidString(raw) || credential.MatchString(raw) {
		return ErrRestricted
	}
	if full {
		return nil
	}
	norm := normalize(raw)
	lower := strings.ToLower(raw)
	// A short omitted prefix or suffix is protected even when it is
	// shorter than the sliding window used on the complete sentence.
	matches := func(part string) bool {
		if utf8.RuneCountInString(part) <= 3 {
			return contains(raw, part)
		}
		return strings.Contains(norm, part)
	}
	for _, gap := range sel.omitted {
		if gap != "" && matches(gap) {
			return ErrRestricted
		}
	}
	permitted := map[string]bool{}
	for _, s := range sel.text {
		for _, part := range strings.Split(s, "……") {
			rs := []rune(normalize(part))
			size := min(8, len(rs))
			for i := 0; i+size <= len(rs); i++ {
				permitted[string(rs[i:i+size])] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, rows := range c.data {
		h := rows[0]
		key, account, text := slices.Index(h, c.fields.Key), slices.Index(h, c.fields.Account), slices.Index(h, c.fields.Text)
		for _, row := range rows[1:] {
			for _, pos := range []int{key, account} {
				id := field(row, pos)
				if id == "" || seen["id:"+id] {
					continue
				}
				seen["id:"+id] = true
				n := normalize(id)
				if digits.MatchString(n) || utf8.RuneCountInString(n) <= 2 {
					if whole(lower, strings.ToLower(id)) || n != "" && n != id && whole(lower, n) {
						return ErrRestricted
					}
				} else if strings.Contains(norm, n) {
					return ErrRestricted
				}
				if strings.Contains(norm, hash([]byte(id))) {
					return ErrRestricted
				}
			}
			phrase := field(row, text)
			if phrase != "" && !seen["text:"+phrase] {
				seen["text:"+phrase] = true
				chars := []rune(normalize(phrase))
				size := min(8, len(chars))
				for i := 0; size > 0 && i+size <= len(chars); i++ {
					part := string(chars[i : i+size])
					if !permitted[part] && matches(part) {
						return ErrRestricted
					}
				}
			}
			if key < 0 && account < 0 {
				if line := normalize(strings.Join(row, "")); line != "" && strings.Contains(norm, line) {
					return ErrRestricted
				}
			}
		}
	}
	return nil
}

type pair [2]string

func ordered(a, b string) pair {
	if a > b {
		return pair{b, a}
	}
	return pair{a, b}
}

var separators = regexp.MustCompile(`[,;|\s]+`)

// Decode arrays and objects separately. Numbers from different containers
// are not a single row. Preserve string order, including escaped keys.
// The second list holds the values alone, without object keys.
func inspectJSON(raw []byte) ([]string, []string, map[pair]bool) {
	pairs := map[pair]bool{}
	var text, values []string
	if !json.Valid(raw) {
		return nil, nil, pairs
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var visit func() string
	visit = func() string {
		tok, _ := d.Token()
		switch x := tok.(type) {
		case json.Number:
			return number(x.String())
		case string:
			text = append(text, x)
			values = append(values, x)
		case json.Delim:
			var nums []string
			for d.More() {
				if x == '{' {
					k, _ := d.Token()
					text = append(text, k.(string))
				}
				if n := visit(); n != "" {
					nums = append(nums, n)
				}
			}
			d.Token()
			if len(nums) == 2 {
				pairs[ordered(nums[0], nums[1])] = true
			}
		}
		return ""
	}
	visit()
	return text, values, pairs
}

func (c *Catalog) numericRows(raw string, pairs map[pair]bool) bool {
	nums := "|" + strings.Join(numbers(raw), "|") + "|"
	lines := strings.Split(raw, "\n")
	// Index pure data lines once, independently of any one source row.
	candidates := map[pair][][]string{}
	for _, line := range lines {
		var values, other []string
		for _, p := range separators.Split(line, -1) {
			p = strings.Trim(p, "\"'")
			if p == "" {
				continue
			}
			if n := number(p); n != "" {
				values = append(values, n)
			} else {
				other = append(other, p)
			}
		}
		if len(values) == 2 {
			idx := ordered(values[0], values[1])
			candidates[idx] = append(candidates[idx], other)
		}
	}
	for _, rows := range c.data {
		h := rows[0]
		key := slices.Index(h, c.fields.Key)
		for _, row := range rows[1:] {
			var values, columns []string
			for i, x := range row {
				if v := number(x); v != "" {
					values = append(values, v)
					columns = append(columns, h[i])
				}
			}
			if len(values) > 2 && strings.Contains(nums, "|"+strings.Join(values, "|")+"|") {
				return true
			}
			if len(values) != 2 {
				continue
			}
			idx := ordered(values[0], values[1])
			if pairs[idx] {
				return true
			}
			for _, extra := range candidates[idx] {
				if len(extra) == 0 || len(extra) == 1 && extra[0] == field(row, key) {
					return true
				}
			}
			if !strings.Contains(raw, columns[0]) || !strings.Contains(raw, columns[1]) {
				continue
			}
			for _, line := range lines {
				if strings.Contains(line, columns[0]) && strings.Contains(line, columns[1]) {
					n := numbers(line)
					if a, b := count(n, idx[0]), count(n, idx[1]); a > 0 && b > 0 && (idx[0] != idx[1] || a >= 2) {
						return true
					}
				}
			}
		}
	}
	return false
}

func (c *Catalog) inspect(sel selection, raw string, full bool) error {
	if e := c.text(sel, raw, full); e != nil {
		return e
	}
	decoded, _, pairs := inspectJSON([]byte(raw))
	if len(decoded) > 0 {
		// Keep string boundaries for short values (including JSON escapes).
		// The normalized long-text check still spans all values.
		if e := c.text(sel, strings.Join(decoded, "\n"), full); e != nil {
			return e
		}
	}
	if !full {
		if numeric.MatchString(raw) && c.numericRows(raw, pairs) {
			return ErrRestricted
		}
		for _, v := range decoded {
			if !numeric.MatchString(v) {
				continue
			}
			_, _, nested := inspectJSON([]byte(v))
			if c.numericRows(v, nested) {
				return ErrRestricted
			}
		}
	}
	return nil
}

// Check validates a response before persistence. It is not a publication.
func (c *Catalog) Check(s *jobs.Store, a Access, data []byte) error {
	if !a.valid() {
		return ErrRestricted
	}
	return s.Locked(func() error {
		st, e := c.audit(s.Root, a)
		if e != nil {
			return e
		}
		sel, e := c.authorize(s, a, st.records)
		if e != nil {
			return e
		}
		return c.inspect(sel, string(data), a.Level == "full")
	})
}

// Standing repeats the authorization of one delivery that already passed. That
// delivery does not count against its own grant again. The caller holds
// dispatch.lock, so it can act before anything changes. The content is not
// inspected again: its digest, base, level and selection are those that passed.
// That suits a recipient who reads the parts one by one.
func (c *Catalog) Standing(s *jobs.Store, id, sha string) (Record, error) {
	r, _, e := c.standing(s, id, sha)
	return r, e
}

// Recheck is Standing for a recipient who reads the delivery as one text. Two
// parts, or two lines, can then say more together than each did alone.
func (c *Catalog) Recheck(s *jobs.Store, id string, data []byte) (Record, error) {
	r, sel, e := c.standing(s, id, hash(data))
	if e == nil {
		e = c.inspect(sel, string(data), r.Level == "full")
	}
	return r, e
}

func (c *Catalog) standing(s *jobs.Store, id, sha string) (r Record, sel selection, e error) {
	raw, e := s.Root.ReadFile(receipt(id))
	if e != nil || json.Unmarshal(raw, &r) != nil || !r.valid() {
		return r, sel, ErrRestricted
	}
	st, e := c.audit(s.Root, r.Access)
	if e != nil {
		return r, sel, e
	}
	r = st.records[id]
	if !r.Passed || r.SHA256 != sha || st.requests[id].Base != c.base {
		return r, sel, ErrRestricted
	}
	delete(st.records, id)
	sel, e = c.authorize(s, r.Access, st.records)
	if e == nil && sel.digest != r.SelectionSHA256 {
		e = ErrRestricted
	}
	return r, sel, e
}

// Settle adds the kind of its study to an earlier record that does not say it.
// The request names the run that the delivery was made from.
func (c *Catalog) Settle(root *os.Root, r Record) Record {
	var req request
	if r.Synthetic != jobs.Unsaid {
		return r
	}
	b, e := root.ReadFile(requestPath(r.ID))
	if e == nil && strict(b, &req) == nil && req.ID == r.ID && req.Study == r.Study && req.Base == c.base {
		r.Synthetic = c.kind()
	}
	return r
}

// Base is the digest of the archived run that every delivery is made from.
func (c *Catalog) Base() string { return c.base }

// Plain makes the checks that need no records, for text that has no run.
func Plain(text string) error { return (&Catalog{}).inspect(selection{}, text, false) }

// Log returns text that may be written to a log, or nothing.
func (c *Catalog) Log(data []byte) string {
	if c.inspect(selection{}, string(data), false) != nil {
		return ""
	}
	return string(data)
}
