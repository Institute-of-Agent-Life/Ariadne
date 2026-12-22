package rawdata

import "math/big"

// Count is a number of people and whom it counts, or why it is not known.
type Count struct {
	N          *int    `json:"n"`
	Definition string  `json:"definition"`
	Missing    Missing `json:"missing"`
}

// People are the groups behind the comments of a product. Only some of them all
// may comment, fewer do, and those who left say nothing.
type People struct {
	Active    Count `json:"active"`
	Inactive  Count `json:"inactive"`
	Eligible  Count `json:"eligible"` // may comment
	Speaking  Count `json:"speaking"` // did
	Complains Count `json:"complains"`
	// Assumed are shares of complaints among the inactive, each a guess of the
	// researcher.
	Assumed []string `json:"assumed"`
}

// Share is a fraction with its denominator in words.
type Share struct {
	Value       string  `json:"value"` // not reduced, or empty
	Denominator string  `json:"denominator"`
	Missing     Missing `json:"missing"`
}

// Scenario is what the share of complaints among all would be if a guess about
// those who left were true.
type Scenario struct {
	Assumed string `json:"assumed"`
	Share
}

type Observability struct {
	People
	ActiveShare Share `json:"active_share"`
	VoiceRate   Share `json:"voice_rate"`
	Complaints  Share `json:"complaint_rate"` // among those who spoke
	// Scenarios stand side by side. None of them is the answer.
	Scenarios []Scenario `json:"scenarios"`
}

func (c Count) check() error {
	if blank(c.Definition) || (c.N == nil) == (c.Missing == "") || c.N != nil && (*c.N < 0 || *c.N > 1<<53) { // beyond it JSON is not exact
		return invalid("people")
	}
	if c.Missing != "" && !one(c.Missing, NotCollected, NotApplicable, NotVisible, Unrecognized, Lost, Unknown) {
		return invalid("people.missing")
	}
	return nil
}

func share(part, whole Count) Share {
	out := Share{Denominator: whole.Definition}
	switch {
	case whole.N == nil:
		out.Missing = whole.Missing
	case part.N == nil:
		out.Missing = part.Missing
	case *whole.N == 0:
		out.Missing = NotApplicable
	default:
		out.Value = fraction(*part.N, *whole.N)
	}
	return out
}

func fraction(a, b int) string {
	return big.NewInt(int64(a)).String() + "/" + big.NewInt(int64(b)).String()
}

// Observe computes the shares of the groups. Everybody counted is active or not,
// and each narrower group is part of the wider one.
func (p People) Observe() (Observability, error) {
	out := Observability{People: p, Scenarios: []Scenario{}}
	for _, c := range []Count{p.Active, p.Inactive, p.Eligible, p.Speaking, p.Complains} {
		if err := c.check(); err != nil {
			return out, err
		}
	}
	all := Count{Definition: p.Active.Definition + "＋" + p.Inactive.Definition, Missing: p.Active.Missing}
	if all.Missing == "" {
		all.Missing = p.Inactive.Missing
	}
	if all.Missing == "" {
		all.N = new(*p.Active.N + *p.Inactive.N)
	}
	// Each group is compared with all that hold it, since one between them can be
	// unknown.
	for _, pair := range [][2]Count{{p.Eligible, all}, {p.Speaking, p.Eligible}, {p.Speaking, p.Active},
		{p.Complains, p.Speaking}, {p.Complains, p.Eligible}, {p.Complains, p.Active}} {
		if pair[0].N != nil && pair[1].N != nil && *pair[0].N > *pair[1].N {
			return out, invalid("people")
		}
	}
	out.ActiveShare, out.VoiceRate, out.Complaints = share(p.Active, all), share(p.Speaking, p.Eligible), share(p.Complains, p.Speaking)
	for _, guess := range p.Assumed {
		rate, ok := new(big.Rat).SetString(guess)
		if !ok || !decimal.MatchString(guess) || rate.Sign() < 0 || rate.Cmp(big.NewRat(1, 1)) > 0 {
			return out, invalid("assumed")
		}
		s := Scenario{guess, share(p.Complains, all)}
		if s.Value != "" {
			sum := rate.Mul(rate, big.NewRat(int64(*p.Inactive.N), 1))
			sum.Add(sum, big.NewRat(int64(*p.Complains.N), 1))
			s.Value = sum.Quo(sum, big.NewRat(int64(*all.N), 1)).RatString()
		}
		out.Scenarios = append(out.Scenarios, s)
	}
	return out, nil
}
