// Package egress builds only the visible copy. Its evidence comes from an
// integrity-checked archive, never from a mutable research directory.
package egress

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

type Fields struct{ Key, Account, Text, Label string }
type Catalog struct {
	base    string
	Data    map[string][][]string
	Scripts map[string][]byte
	Fields  Fields
}

func Archive(v *baseline.VerifiedRun, fields Fields) (*Catalog, error) {
	if fields.Key == "" || fields.Text == "" || fields.Account == "" || fields.Label == "" {
		return nil, ErrRestricted
	}
	found := false
	c := &Catalog{base: v.RunSHA256(), Data: map[string][][]string{}, Scripts: map[string][]byte{}, Fields: fields}
	for _, f := range v.Manifest.Files {
		if f.Role == "script" {
			b, e := v.Evidence("evidence/files/" + f.Path)
			if e != nil {
				return nil, e
			}
			c.Scripts[f.Path] = b
			continue
		}
		if f.Role != "input" && f.Role != "data" {
			continue
		}
		r, e := v.CSV("evidence/files/" + f.Path)
		if e != nil || r == nil {
			return nil, ErrRestricted
		}
		rows, e := r.ReadAll()
		if e != nil || len(rows) == 0 {
			return nil, ErrRestricted
		}
		if slices.Contains(rows[0], fields.Text) {
			if !slices.Contains(rows[0], fields.Key) || !slices.Contains(rows[0], fields.Account) || !slices.Contains(rows[0], fields.Label) {
				return nil, ErrRestricted
			}
			found = true
		}
		c.Data[f.Path] = rows
	}
	if !found {
		return nil, ErrRestricted
	}
	return c, nil
}

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

var ErrRestricted = errors.New("受限内容，禁止外发")

// Selected must come from the named, versioned researcher selection.
// Check and Assistant inspect content only. Publication additionally checks
// the live channel and excerpt grant under the workspace lock.
type Access struct {
	GrantIDs                                    []string
	PolicyVersion                               int
	Recipient, Channel, Level, Study, Selection string
	Version                                     int
	Selected                                    map[string]bool
}

type Record struct {
	Recipient string `json:"recipient"`
	Channel   string `json:"channel"`
	Level     string `json:"level"`
	SHA256    string `json:"sha256"`
	Bytes     int    `json:"bytes"`
	Passed    bool   `json:"passed"`
}

type Aggregate struct {
	Table   string          `json:"table"`
	Unit    string          `json:"unit"`
	Members map[string]bool `json:"members"`
}

type Report struct {
	Units       []Aggregate `json:"-"`
	SampleUnits int         `json:"sample_units"`
	Coefficient *float64    `json:"coefficient,omitempty"`
	SE          *float64    `json:"se,omitempty"`
	N           int
	Rule        string `json:"rule"`
	Description string `json:"description"`
	Added       int    `json:"added"`
	Removed     int    `json:"removed"`
}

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

func field(row []string, i int) string {
	if i < 0 {
		return ""
	}
	return row[i]
}

func (a Access) selected(id string) bool {
	return a.Level == "excerpt" && a.Selection != "" && a.Version > 0 && a.Selected[id]
}

var credential = regexp.MustCompile(`(?i)(bearer\s+|authorization|api[_-]?key|access[_-]?token|password|secret|sk-[a-z0-9])`)
var numeric = regexp.MustCompile(`[-+]?[0-9]+(?:\.[0-9]+)?(?:[eE][-+]?[0-9]+)?`)

func numbers(s string) string {
	var out strings.Builder
	for _, n := range numeric.FindAllString(s, -1) {
		v, e := strconv.ParseFloat(n, 64)
		if e == nil {
			out.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
			out.WriteByte('|')
		}
	}
	return "|" + out.String()
}

// Apply to every outbound message and again to responses before persistence.
// JSON escapes count as their decoded text, including in nested messages.
func (c *Catalog) Check(a Access, data []byte) error {
	if !utf8.Valid(data) || !slices.Contains([]string{"summary", "excerpt", "full"}, a.Level) {
		return ErrRestricted
	}
	raw := string(data)
	var decoded any
	if json.Unmarshal(data, &decoded) == nil {
		var walk func(any)
		var extra strings.Builder
		walk = func(v any) {
			switch x := v.(type) {
			case string:
				extra.WriteString(" " + x)
			case []any:
				for _, item := range x {
					walk(item)
				}
			case map[string]any:
				for k, item := range x {
					extra.WriteString(" " + k)
					walk(item)
				}
			}
		}
		walk(decoded)
		raw += extra.String()
	}
	if credential.MatchString(raw) {
		return ErrRestricted
	}
	if a.Level == "full" {
		return nil
	}
	norm := normalize(raw)
	nums := numbers(raw)
	allowed := map[string]bool{}
	for _, rows := range c.Data {
		key, text := slices.Index(rows[0], c.Fields.Key), slices.Index(rows[0], c.Fields.Text)
		for _, row := range rows[1:] {
			if a.selected(field(row, key)) {
				allowed[normalize(field(row, text))] = true
			}
		}
	}
	for _, rows := range c.Data {
		h := rows[0]
		key, account, text := slices.Index(h, c.Fields.Key), slices.Index(h, c.Fields.Account), slices.Index(h, c.Fields.Text)
		for _, row := range rows[1:] {
			for _, i := range []int{key, account} {
				id := field(row, i)
				if id != "" && (strings.Contains(norm, normalize(id)) || strings.Contains(norm, hash([]byte(id)))) {
					return ErrRestricted
				}
			}
			phrase := normalize(field(row, text))
			if phrase != "" && !allowed[phrase] {
				chars := []rune(phrase)
				size := min(8, len(chars))
				for i := 0; i+size <= len(chars); i++ {
					if strings.Contains(norm, string(chars[i:i+size])) {
						return ErrRestricted
					}
				}
			}
			if strings.Contains(norm, normalize(strings.Join(row, ""))) {
				return ErrRestricted
			}
			var values []string
			for _, x := range row {
				if _, e := strconv.ParseFloat(x, 64); e == nil {
					values = append(values, x)
				}
			}
			// A sequence number and a binary label alone occur routinely
			// in code and aggregate reports. Keyed rows are also checked by
			// their original IDs, full text, and full normalized row above.
			if len(values) >= 2 && (key < 0 || len(values) > 2) && strings.Contains(nums, numbers(strings.Join(values, " "))) {
				return ErrRestricted
			}
		}
	}
	return nil
}

func (c *Catalog) Log(a Access, data []byte) string {
	a.Level = "summary"
	if c.Check(a, data) != nil {
		return ""
	}
	return string(data)
}

// A column/value mapping is shared between related tables. Only text and
// labels can be copied from a selected row, never its original identifiers.
func (c *Catalog) Assistant(a Access, seed string) (map[string][]byte, error) {
	if seed == "" || !slices.Contains([]string{"summary", "excerpt", "full"}, a.Level) {
		return nil, ErrRestricted
	}
	files := maps.Clone(c.Scripts)
	for name, rows := range c.Data {
		h := rows[0]
		key := slices.Index(h, c.Fields.Key)
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		if e := w.Write(h); e != nil {
			return nil, e
		}
		for _, row := range rows[1:] {
			next := slices.Clone(row)
			for i, v := range row {
				if v == "" || a.Level == "full" || a.selected(field(row, key)) && (h[i] == c.Fields.Text || h[i] == c.Fields.Label) {
					continue
				}
				id := hash([]byte(seed + "\x00" + h[i] + "\x00" + v))
				n, _ := strconv.ParseInt(id[:12], 16, 64)
				// A hexadecimal placeholder may itself contain a source ID
				// such as c00001. Use a digit-free alphabet for text fields.
				id = strings.Map(func(r rune) rune {
					if r >= 'a' {
						return r - 'a' + 'q'
					}
					return r - '0' + 'g'
				}, id)
				switch {
				case i == key || h[i] == c.Fields.Account:
					next[i] = "id-" + id[:24]
				case h[i] == c.Fields.Text:
					next[i] = "placeholder-" + id[:16]
				case h[i] == c.Fields.Label && (v == "0" || v == "1"):
					next[i] = strconv.Itoa(int(n % 2))
				default:
					if _, e := strconv.ParseInt(v, 10, 64); e == nil {
						next[i] = strconv.FormatInt(100000+n, 10)
					} else if _, e := strconv.ParseFloat(v, 64); e == nil {
						next[i] = fmt.Sprintf("%.6f", float64(n%100000000)/1000000)
					} else {
						next[i] = "value-" + id[:16]
					}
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
		files[name] = b.Bytes()
	}
	return files, nil
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}$`)
var fingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (a Access) valid(id string) bool {
	return identifier.MatchString(id) && fingerprint.MatchString(a.Recipient) && identifier.MatchString(a.Channel) && identifier.MatchString(a.Study)
}

func (c *Catalog) permitted(s *jobs.Store, a Access) bool {
	p, e := policy.Current(s, a.Study)
	if e != nil || a.PolicyVersion < 1 || a.PolicyVersion > p.Version {
		return false
	}
	ch := p.Channels[a.Channel]
	if ch.Fingerprint != a.Recipient || ch.Egress == "none" {
		return false
	}
	switch a.Level {
	case "summary":
		return true
	case "full":
		return ch.Egress == "full"
	case "excerpt":
		if a.Version < 1 || a.Selection == "" || c.base == "" {
			return false
		}
		o := policy.Object{Study: a.Study, BaseRunSHA256: c.base, Selection: a.Selection, SelectionVersion: a.Version}
		j := jobs.Job{Binding: jobs.Binding{Executor: a.Recipient, GrantIDs: a.GrantIDs, PolicyVersion: a.PolicyVersion, Kind: "tool_call", Tool: "describe_unit"}}
		_, err := p.Authorize(&j, o, "read_excerpt")
		return err == nil
	default:
		return false
	}
}

func (c *Catalog) Stage(s *jobs.Store, id string, a Access, files map[string][]byte) error {
	if !a.valid(id) || len(files) == 0 {
		return ErrRestricted
	}
	return s.Locked(func() error {
		var size int
		passed := c.permitted(s, a)
		digests := map[string]string{}
		for name, b := range files {
			if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") || c.Check(a, []byte(name)) != nil || c.Check(a, b) != nil {
				passed = false
			}
			size += len(b)
			digests[name] = hash(b)
		}
		raw, e := json.Marshal(digests)
		if e != nil {
			return e
		}
		digest := hash(raw)
		if !passed {
			return reject(s, id, a, digest, size)
		}
		return stage(s, id, a, files, digest, size)
	})
}

func reject(s *jobs.Store, id string, a Access, digest string, size int) error {
	f := "egress/" + id + ".json"
	if _, e := s.Root.Lstat(f); !errors.Is(e, os.ErrNotExist) {
		return jobs.ErrConflict
	}
	return errors.Join(ErrRestricted, s.SaveLocked(f, Record{a.Recipient, a.Channel, a.Level, digest, size, false}))
}

func stage(s *jobs.Store, id string, a Access, files map[string][]byte, digest string, size int) error {
	dir := "egress/" + id
	if _, e := s.Root.Lstat(dir + ".json"); !errors.Is(e, os.ErrNotExist) {
		return jobs.ErrConflict
	}
	if e := s.Root.MkdirAll("egress", 0700); e != nil {
		return e
	}
	if e := s.Root.Mkdir(dir, 0700); e != nil {
		return e
	}
	for name, data := range files {
		if e := s.Root.MkdirAll(path.Dir(dir+"/"+name), 0700); e != nil {
			return e
		}
		if e := s.Root.WriteFile(dir+"/"+name, data, 0600); e != nil {
			return e
		}
	}
	return s.SaveLocked(dir+".json", Record{a.Recipient, a.Channel, a.Level, digest, size, true})
}

// The ledger retains provenance locally. Recipients see counts only.
type entry struct {
	Study string `json:"study"`
	Aggregate
}

// A denominator can move by five while its numerator discloses one
// positive. Check both contributor sets independently, across tables too.
func delta(prev, next Aggregate, a Access) int {
	for _, positive := range []bool{true, false} {
		changed := map[string]bool{}
		for k, v := range prev.Members {
			if !positive || v {
				if other, ok := next.Members[k]; !ok || positive && !other {
					changed[k] = true
				}
			}
		}
		for k, v := range next.Members {
			if !positive || v {
				if other, ok := prev.Members[k]; !ok || positive && !other {
					changed[k] = true
				}
			}
		}
		if len(changed) >= 5 {
			continue
		}
		for k := range changed {
			if !a.selected(k) {
				return len(changed)
			}
		}
	}
	return 0
}

// Exported tables can rename a unit. Shared contributors still make
// those two aggregates comparable for disclosure purposes.
func corresponding(a, b Aggregate) bool {
	if a.Unit == b.Unit {
		return true
	}
	if a.Table != b.Table {
		for id := range a.Members {
			if _, ok := b.Members[id]; ok {
				return true
			}
		}
	}
	return false
}

func (c *Catalog) Publish(s *jobs.Store, id string, a Access, r Report) ([]byte, error) {
	if !a.valid(id) {
		return nil, ErrRestricted
	}
	var data []byte
	e := s.Locked(func() error {
		if !c.permitted(s, a) {
			return ErrRestricted
		}
		if _, e := s.Root.Lstat("egress/" + id + ".json"); !errors.Is(e, os.ErrNotExist) {
			return jobs.ErrConflict
		}
		file := "egress/ledger/" + a.Recipient + ".jsonl"
		raw, e := s.Root.ReadFile(file)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		var prior []entry
		for len(raw) > 0 {
			line, rest, ok := bytes.Cut(raw, []byte{'\n'})
			var x entry
			if !ok || json.Unmarshal(line, &x) != nil {
				return ErrRestricted
			}
			if x.Study == a.Study {
				prior = append(prior, x)
			}
			raw = rest
		}
		result := struct {
			Report
			Units   []any               `json:"units"`
			Excerpt []map[string]string `json:"excerpt,omitempty"`
		}{Report: r, Units: []any{}}
		var appendices bytes.Buffer
		for _, u := range r.Units {
			if len(u.Members) < 5 {
				continue
			}
			hidden := 0
			for _, old := range prior {
				if corresponding(old.Aggregate, u) {
					if n := delta(old.Aggregate, u, a); n > 0 {
						hidden = n
						break
					}
				}
			}
			if hidden > 0 {
				result.Units = append(result.Units, map[string]string{"unit": u.Unit, "reason": fmt.Sprintf("抑制：會辨識 %d 條記錄", hidden)})
				continue
			}
			n := 0
			for _, positive := range u.Members {
				if positive {
					n++
				}
			}
			result.Units = append(result.Units, map[string]any{"unit": u.Unit, "numerator": n, "denominator": len(u.Members), "ratio": float64(n) / float64(len(u.Members))})
			x := entry{a.Study, u}
			prior = append(prior, x)
			if e = json.NewEncoder(&appendices).Encode(x); e != nil {
				return e
			}
		}
		if a.Level == "excerpt" {
			seen := map[string]bool{}
			for _, name := range slices.Sorted(maps.Keys(c.Data)) {
				rows := c.Data[name]
				h := rows[0]
				for _, row := range rows[1:] {
					key := field(row, slices.Index(h, c.Fields.Key))
					text := field(row, slices.Index(h, c.Fields.Text))
					if text != "" && a.selected(key) && !seen[key] {
						result.Excerpt = append(result.Excerpt, map[string]string{"text": text, "label": field(row, slices.Index(h, c.Fields.Label))})
						seen[key] = true
					}
				}
			}
		}
		data, e = json.Marshal(result)
		if e != nil {
			return e
		}
		if e = c.Check(a, data); e != nil {
			return reject(s, id, a, hash(data), len(data))
		}
		// Commit disclosure history before exposing the corresponding copy.
		if appendices.Len() > 0 {
			if e = s.Root.MkdirAll("egress/ledger", 0700); e != nil {
				return e
			}
			f, e := s.Root.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			_, e = f.Write(appendices.Bytes())
			if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
				return e
			}
		}
		return stage(s, id, a, map[string][]byte{"summary.json": data}, hash(data), len(data))
	})
	if e != nil {
		return nil, e
	}
	return data, nil
}
