package estmodel

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
)

// GroupCheck says which estimates a run repeats without some of its products. It
// changes nothing about the model itself, so Settings do not mention it.
type GroupCheck struct {
	Name string `json:"-"`
	// SHA256 is the digest of the definition as it was written.
	SHA256 string  `json:"-"`
	Loo    Deleted `json:"loo"`
	Clean  *Swap   `json:"clean"`
	Joint  []Group `json:"joint"`
	Limit  int     `json:"joint_limit"`
}

// Deleted lists the products that are left out one at a time.
type Deleted struct {
	All      bool
	Products []string
}

func (d *Deleted) UnmarshalJSON(b []byte) error {
	if string(b) == `"all"` {
		d.All = true
		return nil
	}
	return json.Unmarshal(b, &d.Products)
}

// Asks says whether a product is to be left out.
func (d Deleted) Asks(product string) bool { return d.All || slices.Contains(d.Products, product) }

// Swap is the other value of a cleaning lever.
type Swap struct {
	Lever string `json:"lever"`
	Value string `json:"value"`
}

// Group is a set of products that are left out together. Its basis tells which
// they are: all with one value in the table of products, or a list of the
// researcher, who has to give a reason.
type Group struct {
	ID    string `json:"id"`
	Basis Basis  `json:"basis"`
}

type Basis struct {
	Field      string `json:"field,omitempty"`
	Value      string `json:"value,omitempty"`
	Researcher *Named `json:"researcher,omitempty"`
}

type Named struct {
	Products []string `json:"products"`
	Reason   string   `json:"reason"`
}

func distinct(names []string) bool {
	for i, name := range names {
		if !Legible(name) || slices.Contains(names[:i], name) {
			return false
		}
	}
	return true
}

func (b Basis) valid() bool {
	if b.Researcher != nil {
		return b.Field == "" && b.Value == "" && len(b.Researcher.Products) > 0 && distinct(b.Researcher.Products) && Legible(b.Researcher.Reason)
	}
	return Legible(b.Field) && Legible(b.Value)
}

// GroupChecks reads the definitions of a declaration that has a flag for them. All
// of them have to be sound, also those that no command names.
func GroupChecks(raw []byte, d Declaration) (map[string]*GroupCheck, error) {
	options, out := d.Flags["--groupcheck"], map[string]*GroupCheck{}
	if len(options) == 0 {
		return out, nil
	}
	var x struct {
		Groupchecks map[string]json.RawMessage `json:"groupchecks"`
	}
	if _, e := contrast.DecodeUnique(raw, &x); e != nil {
		return nil, mismatch("groupchecks")
	}
	for name := range x.Groupchecks {
		if !Legible(name) {
			return nil, mismatch("groupchecks." + name)
		}
	}
	for name := range options {
		if x.Groupchecks[name] == nil {
			return nil, mismatch("groupchecks." + name)
		}
	}
	for name, raw := range x.Groupchecks {
		c, e := parseGroupCheck(name, raw)
		if e != nil {
			return nil, e
		}
		out[name] = c
	}
	return out, nil
}

func parseGroupCheck(name string, raw json.RawMessage) (*GroupCheck, error) {
	c, bad := GroupCheck{Name: name}, func(field string) error { return mismatch("groupchecks." + name + field) }
	tree, e := contrast.DecodeUnique(raw, &GroupCheck{})
	members, _ := tree.(map[string]any)
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e != nil || members == nil || d.Decode(&c) != nil {
		return nil, bad("")
	}
	for _, field := range []string{"loo", "clean", "joint", "joint_limit"} {
		if value, ok := members[field]; !ok || value == nil && field != "clean" {
			return nil, bad("." + field)
		}
	}
	if !distinct(c.Loo.Products) {
		return nil, bad(".loo")
	}
	if c.Clean != nil && !(Legible(c.Clean.Lever) && Legible(c.Clean.Value)) {
		return nil, bad(".clean")
	}
	ids := []string{}
	for _, g := range c.Joint {
		if ids = append(ids, g.ID); !g.Basis.valid() {
			return nil, bad(".joint." + g.ID)
		}
	}
	if !distinct(ids) {
		return nil, bad(".joint")
	}
	if c.Limit < 0 {
		return nil, bad(".joint_limit")
	}
	// Whoever writes a script takes this digest too, so text stays as it is and
	// does not get the escapes that Go adds for web pages.
	var text bytes.Buffer
	out := json.NewEncoder(&text)
	out.SetEscapeHTML(false)
	if out.Encode(tree) != nil {
		return nil, bad("")
	}
	c.SHA256 = SHA(bytes.TrimSuffix(text.Bytes(), []byte("\n")))
	return &c, nil
}
