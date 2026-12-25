package rawdata

import (
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Missing says why there is no value. Every empty value has one.
type Missing string

const (
	NotCollected  Missing = "not_collected"
	NotApplicable Missing = "not_applicable"
	NotVisible    Missing = "not_visible"
	Unrecognized  Missing = "unrecognized"
	Lost          Missing = "lost"
	TrueZero      Missing = "true_zero" // only where a complete collection found nothing
	Unknown       Missing = "unknown"
)

// Field is how the researcher reads a column.
type Field struct {
	Type         string             `json:"type"`
	Format       string             `json:"format"`
	TZ           string             `json:"tz"`
	Unit         string             `json:"unit"`
	MissingCodes map[string]Missing `json:"missing_codes"`
}

// Value is one cell as its field reads it. Raw stays what was collected.
type Value struct {
	Raw     string     `json:"raw"`
	At      *time.Time `json:"at"`
	Missing Missing    `json:"missing"`
	Problem string     `json:"problem"`
}

// tells says whether the cell names something.
func (v Value) tells() bool { return v.Missing == "" && !keyless(v.Raw) }

// meaning is what a cell says in one notation for all, and what kind of thing it
// is. Nobody can compare two kinds. The cell has to tell something.
func (f Field) meaning(v Value) (kind, what string) {
	switch f.Type {
	case "date":
		return f.Type, v.At.Format(time.DateOnly)
	case "datetime":
		return f.Type, v.At.UTC().Format(time.RFC3339Nano)
	case "integer", "decimal":
		return "number", number(strings.TrimSuffix(v.Raw, f.Unit))
	case "bool":
		if one(strings.ToLower(strings.TrimSuffix(v.Raw, f.Unit)), "1", "true") {
			return f.Type, "true"
		}
		return f.Type, "false"
	}
	return "text", v.Raw
}

// Sense is what a cell says, whatever its notation. Two cells say the same if all of it
// is the same.
type Sense struct {
	Kind, What, Unit string
	Missing          Missing
}

// Senses gives what the cells of a row say, by column.
func (r Reading) Senses() (func(row map[string]string) map[string]Sense, error) {
	read, err := r.compile(slices.Collect(maps.Keys(r.Columns)))
	return func(row map[string]string) map[string]Sense {
		out := map[string]Sense{}
		for name, f := range r.Columns {
			v := read[name](row[name])
			x := Sense{Unit: f.Unit}
			if v.Missing != "" {
				x = Sense{Missing: v.Missing}
			} else {
				x.Kind, x.What = f.meaning(v)
			}
			out[name] = x
		}
		return out
	}, err
}

// number writes a decimal number as its digits, without a zero around them, and a
// power of ten. The power can be too large to ever write the number out.
func number(s string) string {
	s, power, _ := strings.Cut(strings.ToLower(s), "e")
	whole, part, _ := strings.Cut(strings.TrimLeft(s, "+-"), ".")
	digits, sign := strings.TrimLeft(whole+part, "0"), ""
	short := strings.TrimRight(digits, "0")
	if short == "" {
		return "0"
	}
	if s[0] == '-' {
		sign = "-"
	}
	e, ok := new(big.Int).SetString(power, 10)
	if !ok { // there is none
		e = new(big.Int)
	}
	return sign + short + "e" + e.Add(e, big.NewInt(int64(len(digits)-len(short)-len(part)))).String()
}

type format struct {
	name, layout string
	clock, zoned bool
}

// formats are the notations of a date that a field can name. The layouts take
// days and months with one digit or two.
var formats = func() []format {
	out := []format{}
	for _, d := range [][2]string{
		{"YYYY-MM-DD", "2006-1-2"}, {"YYYY/MM/DD", "2006/1/2"}, {"YYYY.MM.DD", "2006.1.2"}, {"YYYY年MM月DD日", "2006年1月2日"},
		{"DD/MM/YYYY", "2/1/2006"}, {"MM/DD/YYYY", "1/2/2006"}, {"DD-MM-YYYY", "2-1-2006"}, {"MM-DD-YYYY", "1-2-2006"},
		{"DD.MM.YYYY", "2.1.2006"}, {"MM.DD.YYYY", "1.2.2006"},
	} {
		out = append(out, format{d[0], d[1], false, false})
		for _, c := range [][2]string{{" HH:mm", " 15:04"}, {" HH:mm:ss", " 15:04:05"}, {"THH:mm:ss", "T15:04:05"}} {
			out = append(out, format{d[0] + c[0], d[1] + c[1], true, false})
		}
	}
	return append(out, format{"RFC3339", time.RFC3339, true, true},
		format{"YYYY-MM-DD HH:mm:ssZZ", "2006-1-2 15:04:05Z07:00", true, true},
		format{"YYYY-MM-DD HH:mm:ss ZZ", "2006-1-2 15:04:05 -0700", true, true})
}()

func formatOf(name string) (format, bool) {
	i := slices.IndexFunc(formats, func(f format) bool { return f.name == name })
	if i < 0 {
		return format{}, false
	}
	return formats[i], true
}

var (
	integer = regexp.MustCompile(`^[+-]?[0-9]+$`)
	decimal = regexp.MustCompile(`^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?$`)
	truth   = regexp.MustCompile(`^(?i:true|false|0|1)$`)
)

// dayStart is the first instant of a calendar day. Some zones change their
// clocks at midnight, so that a day has no 00:00 or two of them.
func dayStart(year int, month time.Month, day int, loc *time.Location) time.Time {
	noon := time.Date(year, month, day, 12, 0, 0, 0, loc)
	list := instants(time.Date(noon.Year(), noon.Month(), noon.Day(), 0, 0, 0, 0, time.UTC), loc)
	if len(list) > 0 {
		return list[0]
	}
	t := time.Date(noon.Year(), noon.Month(), noon.Day(), 0, 0, 0, 0, loc)
	since, until := t.ZoneBounds()
	if t.Day() == noon.Day() {
		return since.In(loc)
	}
	return until.In(loc)
}

// instants lists when the clocks of a place show the wall time w, which is given
// as if it were UTC. That is never while they are put forward, and twice while
// they are put back.
func instants(w time.Time, loc *time.Location) []time.Time {
	out := []time.Time{}
	for _, near := range []time.Duration{-26 * time.Hour, 26 * time.Hour} {
		_, offset := w.Add(near).In(loc).Zone()
		t := w.Add(-time.Duration(offset) * time.Second).In(loc)
		_, now := t.Zone()
		if now == offset && !slices.ContainsFunc(out, t.Equal) {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return out
}

func zone(name string) (*time.Location, error) {
	if name == "" || name == "Local" { // the place of this machine is no statement about the data
		return nil, invalid("tz")
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, invalid("tz")
	}
	return loc, nil
}

// reader checks a field and returns how it reads a cell.
func (f Field) reader() (func(string) Value, error) {
	for _, kind := range f.MissingCodes {
		if kind == TrueZero || !one(kind, NotCollected, NotApplicable, NotVisible, Unrecognized, Lost, Unknown) {
			return nil, invalid("missing_codes")
		}
	}
	var read func(string, *Value) bool
	match := func(e *regexp.Regexp) func(string, *Value) bool {
		return func(s string, _ *Value) bool { return e.MatchString(s) }
	}
	switch f.Type {
	case "text":
		read = func(string, *Value) bool { return true }
	case "integer":
		read = match(integer)
	case "decimal":
		read = match(decimal)
	case "bool":
		read = match(truth)
	case "date", "datetime":
		how, ok := formatOf(f.Format)
		if !ok || how.clock != (f.Type == "datetime") {
			return nil, invalid("format")
		}
		var loc *time.Location
		if !how.zoned || f.TZ != "" {
			var err error
			if loc, err = zone(f.TZ); err != nil {
				return nil, err
			}
		}
		read = func(s string, v *Value) bool { return how.read(s, loc, v) }
	default:
		return nil, invalid("type")
	}
	if f.Format != "" && !one(f.Type, "date", "datetime") {
		return nil, invalid("format")
	}
	return func(raw string) Value {
		v := Value{Raw: raw}
		if kind, ok := f.MissingCodes[raw]; ok {
			v.Missing = kind
		} else if raw == "" {
			v.Missing = Unknown
		} else if !read(strings.TrimSuffix(raw, f.Unit), &v) {
			v.Missing = Unrecognized
		}
		return v
	}, nil
}

// read finds the instant of a date, which is the first of its day. A wall time
// that the clocks skipped or showed twice has none, and the core does not guess.
func (f format) read(s string, loc *time.Location, v *Value) bool {
	t, err := time.Parse(f.layout, s)
	switch {
	case err != nil:
		return false
	case f.zoned:
		v.At = &t
		return true
	case !f.clock:
		t = dayStart(t.Year(), t.Month(), t.Day(), loc)
		v.At = &t
		return true
	}
	list := instants(t, loc)
	if len(list) != 1 {
		v.Problem = map[int]string{0: "time_skipped", 2: "time_twice"}[len(list)]
		return false
	}
	v.At = &list[0]
	return true
}

// Roles names the columns that make a record. Without a text the whole row is
// what has versions.
type Roles struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	EventAt    string `json:"event_at"`
	Account    string `json:"account"`
	Product    string `json:"product"`
	AppVersion string `json:"app_version"`
}

// Reading is what the researcher confirms about the columns of a batch.
type Reading struct {
	Columns map[string]Field `json:"columns"`
	Roles   Roles            `json:"roles"`
}

// Schema is one confirmed reading, with how the cells came out under it.
type Schema struct {
	Schema string `json:"schema"`
	Reading
	Failed  int                        `json:"failed_rows"`
	Missing map[string]map[Missing]int `json:"missing"`
}

type readers map[string]func(string) Value

// compile checks a reading against the columns that are there.
func (r Reading) compile(header []string) (readers, error) {
	if len(r.Columns) != len(header) || slices.ContainsFunc(header, func(c string) bool { _, ok := r.Columns[c]; return !ok }) {
		return nil, invalid("columns")
	}
	out := readers{}
	for _, name := range slices.Sorted(maps.Keys(r.Columns)) {
		read, err := r.Columns[name].reader()
		if err != nil {
			return nil, err
		}
		out[name] = read
	}
	role := func(column string, types ...string) bool {
		f, ok := r.Columns[column]
		return column == "" || ok && one(f.Type, types...)
	}
	switch any := []string{"text", "integer", "decimal", "bool"}; {
	case !role(r.Roles.ID, "text"): // a number would lose leading zeros in the eyes of a reader
		return nil, invalid("roles.id")
	case !role(r.Roles.Text, "text"):
		return nil, invalid("roles.text")
	case !role(r.Roles.EventAt, "date", "datetime"):
		return nil, invalid("roles.event_at")
	case !role(r.Roles.Account, any...), !role(r.Roles.Product, any...), !role(r.Roles.AppVersion, any...):
		return nil, invalid("roles")
	}
	return out, nil
}

// cell reads one column of a capture. A column without a role has no value.
func (r readers) cell(c *Capture, column string) Value {
	if read := r[column]; read != nil {
		return read(c.Values[column])
	}
	return Value{Missing: Unknown}
}

func columnNames(s Schema) []string { return slices.Sorted(maps.Keys(s.Columns)) }
