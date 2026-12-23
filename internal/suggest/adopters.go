package suggest

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Pointer is a passage or a claim that is stored already, or the place of one
// in the same suggestion.
type Pointer struct {
	Ref   *refs.Ref
	Index int
}

func (p Pointer) MarshalJSON() ([]byte, error) {
	if p.Ref != nil {
		return json.Marshal(p.Ref)
	}
	return json.Marshal(p.Index)
}
func (p *Pointer) UnmarshalJSON(b []byte) error {
	if n, err := strconv.Atoi(string(b)); err == nil {
		p.Index = n
		return nil
	}
	p.Ref = new(refs.Ref)
	return fs.Decode(b, p.Ref)
}

type Cited struct {
	Passage Pointer `json:"passage"`
	Role    string  `json:"role"`
}

type Number struct {
	library.Statistic
	Passage Pointer `json:"passage"`
}

// Claim is a claim as an assistant puts it.
type Claim struct {
	library.Statement
	Passages   []Cited  `json:"passages"`
	Statistics []Number `json:"statistics"`
}

// ClaimSet is a suggestion of claims with the passages that they quote.
type ClaimSet struct {
	Passages []library.Excerpt `json:"passages"`
	Claims   []Claim           `json:"claims"`
}

// ClaimOutputs makes the passages and claims for the chosen places of a set, and
// says which reference each chosen claim gets. A claim that rests on the
// adoption of a suggestion passes what any other claim has to pass. The adopter
// of models uses it too.
func ClaimOutputs(l *library.Store, v *refs.View, c Content, set ClaimSet, chosen []int) ([]refs.Output, map[int]refs.Ref, error) {
	out, claims := []refs.Output{}, map[int]refs.Ref{}
	suffix := strings.TrimPrefix(c.Origin.Origin.ID, "s-")
	// place also names the reference when the name of the object is taken.
	place := func(kind string, i int, content any) (refs.Ref, error) {
		b, err := json.Marshal(content)
		if err != nil {
			return refs.Ref{}, err
		}
		o := refs.Output{Kind: kind, ID: fmt.Sprintf("%s-%s-%d", kind, suffix, i), Content: b}
		ref, err := o.Ref(v.Study)
		if err != nil {
			return ref, err
		}
		next, err := v.With(o)
		if err == nil {
			v, out = next, append(out, o)
		}
		return ref, err
	}
	// brought says that a name is taken by the very content that this suggestion
	// has for it. The researcher may have added versions since. Anything else
	// there must not pass for what the assistant quoted.
	brought := func(ref refs.Ref, err error) bool {
		if stale := (*refs.Stale)(nil); !errors.As(err, &stale) {
			return false
		}
		first, err := v.Version(ref.Kind, ref.ID, 1)
		return err == nil && first.Ref == ref
	}
	passages := map[int]refs.Ref{}
	passage := func(p Pointer) (refs.Ref, error) {
		if p.Ref != nil {
			return *p.Ref, nil
		}
		if p.Index < 0 || p.Index >= len(set.Passages) {
			return refs.Ref{}, invalid("passage")
		}
		if ref, ok := passages[p.Index]; ok {
			return ref, nil
		}
		x, err := l.At(v).Compare(set.Passages[p.Index])
		if err != nil {
			return refs.Ref{}, err
		}
		x.Origin = c.Origin
		ref, err := place("passage", p.Index, x)
		if brought(ref, err) {
			err = nil // with another claim, adopted before
		}
		passages[p.Index] = ref
		return ref, err
	}
	for _, i := range chosen {
		if i < 0 || i >= len(set.Claims) {
			return nil, nil, invalid("selection.claims")
		}
		x, err := set.Claims[i].assemble(l, func() *refs.View { return v }, passage)
		if err != nil {
			return nil, nil, err
		}
		reasons, err := l.At(v).Unadoptable(x)
		if err != nil {
			return nil, nil, err
		}
		if len(reasons) > 0 {
			return nil, nil, &library.Refused{Reasons: reasons}
		}
		x.Status, x.Origin = library.Adopted, c.Origin
		claims[i], err = place("claim", i, x)
		if brought(claims[i], err) {
			return nil, nil, &library.Refused{Reasons: []string{"already_adopted"}}
		}
		if err != nil {
			return nil, nil, err
		}
	}
	return out, claims, nil
}

func (x Claim) assemble(l *library.Store, now func() *refs.View, passage func(Pointer) (refs.Ref, error)) (library.Claim, error) {
	statement, numbers := x.Statement, []library.Statistic{}
	statement.Passages = []library.Cited{}
	for _, p := range x.Passages {
		ref, err := passage(p.Passage)
		if err != nil {
			return library.Claim{}, err
		}
		statement.Passages = append(statement.Passages, library.Cited{Ref: ref, Role: p.Role})
	}
	for _, n := range x.Statistics {
		ref, err := passage(n.Passage)
		if err != nil {
			return library.Claim{}, err
		}
		n.Statistic.Passage = ref
		numbers = append(numbers, n.Statistic)
	}
	return l.At(now()).Assemble(statement, numbers)
}

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }

func view(r refs.Resolver) (*refs.View, error) {
	if v, ok := r.(*refs.View); ok {
		return v, nil
	}
	return nil, refs.ErrInvalid
}

// parse refuses unknown members, so an assistant cannot slip one through that
// a later version would understand.
func parse[T any](body []byte) (x T, err error) {
	if fs.Decode(body, &x) != nil {
		return x, invalid("content")
	}
	return x, nil
}

// finding turns a refusal into a check that is stored with the suggestion.
func finding(item string, err error) ([]Check, error) {
	var no *library.Refused
	if !errors.As(err, &no) {
		return nil, err
	}
	out := []Check{}
	for _, reason := range no.Reasons {
		out = append(out, Check{item, reason})
	}
	return out, nil
}

// Claims adopts claims with the passages that they quote.
type Claims struct{ Library *library.Store }

func (Claims) Kind() string { return "claim" }

func (a Claims) Preview(r refs.Resolver, c Content, target *refs.Ref, s Selection) ([]refs.Output, error) {
	set, err := parse[ClaimSet](c.Body)
	if err != nil {
		return nil, err
	}
	v, err := view(r)
	if err != nil {
		return nil, err
	}
	if target != nil || len(s.Claims) == 0 {
		return nil, invalid("selection")
	}
	out, _, err := ClaimOutputs(a.Library, v, c, set, s.Claims)
	return out, err
}

func (Claims) Explain(_ refs.Resolver, c Content, _ *refs.Ref, s Selection) (Details, error) {
	set, err := parse[ClaimSet](c.Body)
	return Details{Omitted: set.Omitted(s.Claims)}, err
}

// Omitted lists the claims that were not chosen.
func (set ClaimSet) Omitted(chosen []int) []Omitted {
	out := []Omitted{}
	for i := range set.Claims {
		if !slices.Contains(chosen, i) {
			out = append(out, Omitted{fmt.Sprintf("claims[%d]", i), "not_selected"})
		}
	}
	return out
}

// Check compares every quote and number with the original when they arrive.
func (a Claims) Check(v *refs.View, body json.RawMessage) ([]Check, error) {
	set, err := parse[ClaimSet](body)
	if err != nil {
		return nil, err
	}
	if len(set.Claims) == 0 {
		return nil, invalid("claims")
	}
	return set.Check(a.Library, v)
}

func (set ClaimSet) Check(l *library.Store, v *refs.View) ([]Check, error) {
	out, stored := []Check{}, []refs.Ref{}
	for i, x := range set.Passages {
		p, err := l.At(v).Compare(x)
		if err != nil {
			return nil, err
		}
		if p.Check != library.OK {
			out = append(out, Check{fmt.Sprintf("passages[%d]", i), p.Check})
		}
		b, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		o := refs.Output{Kind: "passage", ID: fmt.Sprintf("arriving-%d", i), Content: b}
		if v, err = v.With(o); err != nil {
			return nil, err
		}
		ref, err := o.Ref(v.Study)
		if err != nil {
			return nil, err
		}
		stored = append(stored, ref)
	}
	for i, x := range set.Claims {
		item := fmt.Sprintf("claims[%d]", i)
		c, err := x.assemble(l, func() *refs.View { return v }, func(p Pointer) (refs.Ref, error) {
			if p.Ref != nil {
				return *p.Ref, nil
			}
			if p.Index < 0 || p.Index >= len(stored) {
				return refs.Ref{}, invalid("passage")
			}
			return stored[p.Index], nil
		})
		if err != nil {
			found, err := finding(item, err)
			if err != nil {
				return nil, err
			}
			out = append(out, found...)
			continue
		}
		for k, n := range c.Statistics {
			if n.Check != library.OK {
				out = append(out, Check{fmt.Sprintf("%s.statistics[%d]", item, k), n.Check})
			}
		}
	}
	return out, nil
}

// Directions adopts a direction, as a new one or as the next version of the one
// that it is applied to. Evidence between explanations is not the assistant's
// to give, so a plan has no place for it.
type Directions struct{ Library *library.Store }

func (Directions) Kind() string { return "direction" }

func (a Directions) Preview(r refs.Resolver, c Content, target *refs.Ref, _ Selection) ([]refs.Output, error) {
	p, err := parse[library.Plan](c.Body)
	if err != nil {
		return nil, err
	}
	v, err := view(r)
	if err != nil {
		return nil, err
	}
	out := refs.Output{Kind: "direction", ID: "direction-" + strings.TrimPrefix(c.Origin.Origin.ID, "s-")}
	if target != nil {
		if target.Kind != out.Kind {
			return nil, invalid("target")
		}
		out.ID, out.BaseVersion = target.ID, target.Version
	}
	d, err := a.Library.At(v).Direct(p, out.ID, out.BaseVersion)
	if err != nil {
		return nil, err
	}
	d.Origin = c.Origin
	out.Content, err = json.Marshal(d)
	return []refs.Output{out}, err
}

func (a Directions) Check(v *refs.View, body json.RawMessage) ([]Check, error) {
	p, err := parse[library.Plan](body)
	if err != nil {
		return nil, err
	}
	if _, err = a.Library.At(v).Direct(p, "", 0); err != nil {
		return finding("direction", err)
	}
	return nil, nil
}

// Wordings puts another way to ask beside the words of the researcher.
type Wordings struct{}

type Rewording struct {
	Text string `json:"text"`
}

func (Wordings) Kind() string { return "alternative_wording" }

func (Wordings) Preview(r refs.Resolver, c Content, target *refs.Ref, _ Selection) ([]refs.Output, error) {
	x, err := parse[Rewording](c.Body)
	if err != nil {
		return nil, err
	}
	if target == nil || target.Kind != "start" {
		return nil, invalid("target")
	}
	o, err := r.Resolve(*target)
	if err != nil {
		return nil, err
	}
	start, err := refs.Read[library.Start](o)
	if err != nil {
		return nil, err
	}
	start.Wordings = append(start.Wordings, library.Wording{Text: x.Text, Origin: c.Origin})
	b, err := json.Marshal(start)
	return []refs.Output{{Kind: "start", ID: target.ID, BaseVersion: target.Version, Content: b}}, err
}

func (Wordings) Check(_ *refs.View, body json.RawMessage) ([]Check, error) {
	x, err := parse[Rewording](body)
	if err == nil && strings.TrimSpace(x.Text) == "" {
		err = invalid("text")
	}
	return nil, err
}
