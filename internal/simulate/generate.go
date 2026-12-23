package simulate

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
)

// version names the way in which data are made. Any change to the bytes that a
// seed gives needs another one, or old and new replicates would be mixed.
const version = "team/v1"

// files are what the generator writes: the answers, the group of each team and
// the team of each person.
var files = []string{"input.csv", "assignment.csv", "units.csv"}

// Generator makes teams of people who answer. Its kind is "team".
type Generator struct {
	Kind   string `json:"kind"`
	Params Params `json:"params"`
}

// Params describe the people. Noise and TeamEffect are standard deviations.
//
// With Tail and TailZ the error of the difference is not drawn. In each batch of
// 200 that share of the replicates misses the truth by TailZ standard errors and
// the rest by one, as many above as below. So the share has to be an even number
// of replicates, or the errors would not add up to zero. This checks what a script
// computes with few replicates. It says nothing about how real samples scatter.
//
// Mechanisms give the effect on each column of answers, by the id of the model.
type Params struct {
	Teams      int                               `json:"teams"`
	Members    int                               `json:"members"`
	Noise      json.Number                       `json:"noise"`
	TeamEffect json.Number                       `json:"team_effect"`
	Tail       *json.Number                      `json:"tail,omitempty"`
	TailZ      *json.Number                      `json:"tail_z,omitempty"`
	Groups     []string                          `json:"groups,omitempty"`
	Mechanisms map[string]map[string]json.Number `json:"mechanisms,omitempty"`
	Conditions []Condition                       `json:"conditions,omitempty"`
}

type Condition struct {
	ID     string  `json:"id"`
	Params Setting `json:"params"`
}

// Setting is what differs in one scenario or condition. Teams, Members, Noise
// and TeamEffect replace those of the generator, and Ratio multiplies the teams
// of each group. The others are shares of the people: Missing do not answer,
// Quality give usable answers, Careless answer as if the groups were the same,
// and Misread as if they were in the other one. Of the first group, the Selective
// share with the lowest answers drops out.
type Setting struct {
	Effect     *json.Number `json:"effect,omitempty"`
	Teams      *int         `json:"teams,omitempty"`
	Members    *int         `json:"members,omitempty"`
	Noise      *json.Number `json:"noise,omitempty"`
	TeamEffect *json.Number `json:"team_effect,omitempty"`
	Ratio      []int        `json:"ratio,omitempty"`
	Missing    *json.Number `json:"missing,omitempty"`
	Quality    *json.Number `json:"quality,omitempty"`
	Careless   *json.Number `json:"careless,omitempty"`
	Misread    *json.Number `json:"misread,omitempty"`
	Selective  *json.Number `json:"selective,omitempty"`
}

// world is one checked data generating process. Effects go by column.
type world struct {
	groups  [2]string
	columns []string
	effects []float64
	teams   [2]int
	members int

	noise, team, tailZ                  float64
	far                                 int // replicates of a batch in the tail
	lost                                int // people of each team who do not answer, with layers
	layered                             bool
	missing, quality, careless, misread float64
	selective                           *big.Rat
}

const answer = "y"

// maxInput is the size of the files of one replicate.
const maxInput = 64 << 20

// Basis is what the generator makes of a scenario, and not what the plan claims.
// Effect is the difference that the condition makes, and Expected the one that the
// answers show on average. Nobody can say it beforehand when people drop out
// because of their answers. The others are numbers of people, on average over the
// first Counted replicates. Each person counts for the first thing that changed
// what the analysis gets to read, and for nothing if that is the same as without.
type Basis struct {
	Effect   float64  `json:"effect"`
	Expected *float64 `json:"expected"`
	Teams    [2]int   `json:"teams"`
	Members  int      `json:"members"`
	Counted  int      `json:"counted"`
	Missing  float64  `json:"missing"`
	Unusable float64  `json:"unusable"`
	Careless float64  `json:"careless"`
	Misread  float64  `json:"misread"`
	Dropout  float64  `json:"dropout"`
}

// counts are the people of one replicate for a Basis.
type counts struct{ missing, unusable, careless, misread, dropout int }

// maxCounted is how many people are generated to count them. In large groups a
// few replicates show the same as a whole batch.
const maxCounted = 400_000

func (w world) basis(effect float64, seed uint64, key string) Basis {
	b := Basis{Effect: effect, Teams: w.teams, Members: w.members, Counted: min(batch, max(1, maxCounted/((w.teams[0]+w.teams[1])*w.members)))}
	if w.selective.Sign() == 0 {
		// Whoever misreads answers for the other group, and the careless for neither.
		expected := effect * (1 - 2*w.misread - (1-w.misread)*w.careless)
		b.Expected = &expected
	}
	var sum counts
	for rep := range b.Counted {
		_, _, _, n := w.data(seed, key, rep+1)
		sum.missing, sum.unusable, sum.dropout = sum.missing+n.missing, sum.unusable+n.unusable, sum.dropout+n.dropout
		sum.careless, sum.misread = sum.careless+n.careless, sum.misread+n.misread
	}
	mean := func(n int) float64 { return float64(n) / float64(b.Counted) }
	b.Missing, b.Unusable, b.Dropout = mean(sum.missing), mean(sum.unusable), mean(sum.dropout)
	b.Careless, b.Misread = mean(sum.careless), mean(sum.misread)
	return b
}

// shows checks that the data have what the kind of the scenario is about.
func (b Basis) shows(kind string) bool {
	switch kind {
	case "missing":
		return b.Missing >= 1 || b.Dropout >= 1
	case "low_quality":
		return b.Unusable >= 1 || b.Careless >= 1
	case "misunderstood":
		return b.Misread >= 1
	case "imbalance":
		return b.Teams[0] != b.Teams[1]
	}
	return true
}

// truth is what the estimates are held against: the difference that the answers
// show, or the effect itself where the analysis is meant to miss it or to correct
// for those who dropped out.
func (b Basis) truth(mode string) float64 {
	if mode == "estimates" && b.Expected != nil {
		return *b.Expected
	}
	return b.Effect
}

func (g Generator) scenario(s Setting, groups [2]string) (world, float64, error) {
	if s.Effect == nil {
		return world{}, 0, errors.New("params.effect")
	}
	w, err := g.world(s, groups)
	if err != nil {
		return w, 0, err
	}
	effect, ok := number(*s.Effect, finite)
	if !ok {
		return w, 0, errors.New("params.effect")
	}
	for i := range w.effects {
		w.effects[i] = effect
	}
	return w, effect, nil
}

func (g Generator) condition(s Setting, mechanism string, groups [2]string) (world, error) {
	if s.Effect != nil {
		return world{}, errors.New("effect")
	}
	w, err := g.world(s, groups)
	if err != nil {
		return w, err
	}
	for i, c := range w.columns {
		w.effects[i], _ = number(g.Params.Mechanisms[mechanism][c], finite)
	}
	return w, nil
}

func (g Generator) world(s Setting, groups [2]string) (world, error) {
	p := g.Params
	w := world{groups: groups, columns: []string{answer}, quality: 1, layered: p.Tail != nil || p.TailZ != nil}
	if g.Kind != "team" {
		return w, errors.New("generator.kind")
	}
	if err := w.name(p.Mechanisms); err != nil {
		return w, err
	}
	pick := func(own *int, all int) int {
		if own != nil {
			return *own
		}
		return all
	}
	teams := pick(s.Teams, p.Teams)
	w.members = pick(s.Members, p.Members)
	ratio := s.Ratio
	if ratio == nil {
		ratio = []int{1, 1}
	}
	if len(ratio) != 2 {
		return w, errors.New("params.ratio")
	}
	// Each factor is small enough that their products cannot overflow.
	people := 0
	for i, r := range ratio {
		if r < 1 || r > 1000 {
			return w, errors.New("params.ratio")
		}
		if teams < 1 || teams > maxPeople || w.members < 1 || w.members > maxPeople {
			return w, errors.New("params.teams")
		}
		w.teams[i] = teams * r
		people += w.teams[i] * w.members
	}
	// A number takes up to 25 bytes, and the names of a person and a team up to 60.
	size := people*(60+25*len(w.columns)) + (w.teams[0]+w.teams[1])*(20+2*max(len(groups[0]), len(groups[1])))
	if people > maxPeople || min(w.teams[0], w.teams[1]) < 2 || size > maxInput {
		return w, errors.New("params.teams")
	}
	first := func(list ...*json.Number) json.Number {
		for _, n := range list {
			if n != nil {
				return *n
			}
		}
		return ""
	}
	scale := func(x float64) bool { return x == 0 || x >= 1e-100 && x <= 1e100 } // its square is a number too
	zero, whole := json.Number("0"), json.Number("1")
	var selective float64
	for _, n := range []struct {
		name  string
		value json.Number
		ok    func(float64) bool
		to    *float64
	}{
		{"noise", first(s.Noise, &p.Noise), scale, &w.noise},
		{"team_effect", first(s.TeamEffect, &p.TeamEffect), scale, &w.team},
		{"missing", first(s.Missing, &zero), func(x float64) bool { return x >= 0 && x < 1 }, &w.missing},
		{"quality", first(s.Quality, &whole), portion, &w.quality},
		{"careless", first(s.Careless, &zero), portion, &w.careless},
		{"misread", first(s.Misread, &zero), portion, &w.misread},
		{"selective", first(s.Selective, &zero), func(x float64) bool { return x >= 0 && x < 1 }, &selective},
	} {
		var ok bool
		if *n.to, ok = number(n.value, n.ok); !ok {
			return w, errors.New("params." + n.name)
		}
	}
	var ok bool
	if w.selective, ok = exact(first(s.Selective, &zero)); !ok {
		return w, errors.New("params.selective")
	}
	missing, ok := exact(first(s.Missing, &zero))
	if !ok {
		return w, errors.New("params.missing")
	}
	w.lost = (part(missing, 2*w.members) + 1) / 2 // rounded to the nearest
	if w.layered {
		_, a := number(first(p.Tail), portion)
		var b bool
		if w.tailZ, b = number(first(p.TailZ), scale); !a || !b {
			return w, errors.New("params.tail")
		}
		tail, ok := exact(first(p.Tail))
		if !ok || !tail.Mul(tail, big.NewRat(batch/2, 1)).IsInt() {
			return w, errors.New("params.tail")
		}
		w.far = 2 * int(tail.Num().Int64())
	}
	return w, nil
}

// exact reads a number as it is written, for shares that have to come out in whole
// people or replicates. Its range was checked before, or it could take any space.
func exact(n json.Number) (*big.Rat, bool) {
	if len(n) > 40 {
		return nil, false
	}
	return new(big.Rat).SetString(n.String())
}

// part is a share of a number, rounded down.
func part(share *big.Rat, of int) int {
	x := new(big.Int).Mul(share.Num(), big.NewInt(int64(of)))
	return int(x.Quo(x, share.Denom()).Int64())
}

// name lists the columns. All mechanisms have to say something about each.
func (w *world) name(mechanisms map[string]map[string]json.Number) error {
	var columns []string
	for _, id := range slices.Sorted(maps.Keys(mechanisms)) {
		list := slices.Sorted(maps.Keys(mechanisms[id]))
		if columns == nil {
			columns = list
		}
		if !slices.Equal(columns, list) || !slices.Contains(list, answer) || !names(list) || slices.Contains(list, "observe_unit") {
			return errors.New("mechanisms." + id)
		}
		for _, c := range list {
			if _, ok := number(mechanisms[id][c], finite); !ok {
				return errors.New("mechanisms." + id + "." + c)
			}
		}
	}
	for _, c := range columns {
		if c != answer {
			w.columns = append(w.columns, c)
		}
	}
	w.effects = make([]float64, len(w.columns))
	return nil
}

// seeds are the two values that start the random numbers of one replicate. No
// other replicate has a part in them, so the order of the work does not matter.
func seeds(seed uint64, key string, rep int) (uint64, uint64) {
	b := append([]byte("ariadne.sim/v1"), 0)
	b = binary.BigEndian.AppendUint64(b, seed)
	b = binary.BigEndian.AppendUint32(b, uint32(len(key)))
	b = append(b, key...)
	b = binary.BigEndian.AppendUint64(b, uint64(rep))
	h := sha256.Sum256(b)
	return binary.BigEndian.Uint64(h[:8]), binary.BigEndian.Uint64(h[8:16])
}

func random(seed uint64, key string, rep int) *rand.PCG {
	a, b := seeds(seed, key, rep)
	return rand.NewPCG(a, b)
}

// error of the difference in standard errors, by the rank of the replicate among
// its batch.
func (w world) miss(seed uint64, key string, rep int) float64 {
	first := (rep-1)/batch*batch + 1
	own, rank := random(seed, key, rep).Uint64(), 0
	for i := first; i < first+batch; i++ {
		if v := random(seed, key, i).Uint64(); v < own || v == own && i < rep {
			rank++
		}
	}
	z := 1.0
	if rank < w.far {
		z = w.tailZ
	}
	if rank%2 == 0 {
		return -z
	}
	return z
}

// generate gives the files of one replicate.
func (w world) generate(seed uint64, key string, rep int) map[string][]byte {
	group, gone, answers, _ := w.data(seed, key, rep)
	return w.write(group, gone, answers)
}

// data draws one replicate: the group of each team, who gave no usable answer and
// the answers by column. It counts whom the disturbances have reached.
func (w world) data(seed uint64, key string, rep int) (group []int, gone []bool, answers [][]float64, n counts) {
	r := rand.New(random(seed, key, rep))
	teams := w.teams[0] + w.teams[1]
	// Which team gets which condition is drawn, as in the real experiment.
	group = make([]int, teams)
	for i, t := range r.Perm(teams) {
		if i >= w.teams[0] {
			group[t] = 1
		}
	}
	gone = w.gone(r, teams, &n)
	answers = make([][]float64, len(w.columns))
	for c := range w.columns {
		if w.layered {
			at := key
			if c > 0 {
				at += "\x00" + w.columns[c]
			}
			answers[c] = w.layers(r, group, gone, w.effects[c], w.miss(seed, at, rep))
		} else {
			answers[c] = w.draw(r, group, w.effects[c])
		}
	}
	moved := w.disturb(r, group, answers)
	w.dropout(group, gone, answers[0], &n)
	for i, how := range moved {
		if !gone[i] && how == byMisreading {
			n.misread++
		} else if !gone[i] && how == byCarelessness {
			n.careless++
		}
	}
	return group, gone, answers, n
}

// gone marks who gives no usable answer. With layers the same number is missing
// in each team, so that the standard error is known.
func (w world) gone(r *rand.Rand, teams int, n *counts) []bool {
	out := make([]bool, teams*w.members)
	for t := range teams {
		if w.layered {
			for _, i := range r.Perm(w.members)[:w.lost] {
				out[t*w.members+i] = true
			}
		}
		for i := range w.members {
			lost, unusable := r.Float64() < w.missing, r.Float64() >= w.quality
			if at := t*w.members + i; out[at] || lost && !w.layered {
				out[at] = true
				n.missing++
			} else if unusable {
				out[at] = true
				n.unusable++
			}
		}
	}
	return out
}

func (w world) draw(r *rand.Rand, group []int, effect float64) []float64 {
	out := make([]float64, 0, len(group)*w.members)
	for _, g := range group {
		mean := w.team * r.NormFloat64()
		if g == 0 {
			mean += effect
		}
		for range w.members {
			out = append(out, mean+w.noise*r.NormFloat64())
		}
	}
	return out
}

// layers scales the means of the teams that answered to the exact mean and
// variance, with an error of z standard errors.
func (w world) layers(r *rand.Rand, group []int, gone []bool, effect, z float64) []float64 {
	variance := w.team*w.team + w.noise*w.noise/(float64(w.members)*(1-w.missing))
	se := math.Sqrt(variance/float64(w.teams[0]) + variance/float64(w.teams[1]))
	means := make([]float64, len(group))
	for g, n := range w.teams {
		of := []float64{}
		for range n {
			of = append(of, r.NormFloat64())
		}
		center(of, math.Sqrt(variance))
		for t := range group {
			if group[t] == g {
				means[t], of = of[0], of[1:]
				if g == 0 {
					means[t] += effect + z*se
				}
			}
		}
	}
	out := []float64{}
	for t, mean := range means {
		own, sum, n := make([]float64, w.members), 0.0, 0.0
		for i := range own {
			own[i] = w.noise * r.NormFloat64()
			if !gone[t*w.members+i] {
				sum, n = sum+own[i], n+1
			}
		}
		for _, x := range own {
			out = append(out, mean+x-sum/max(n, 1))
		}
	}
	return out
}

// center gives numbers the mean zero and the standard deviation sd.
func center(list []float64, sd float64) {
	mean, squares := 0.0, 0.0
	for _, x := range list {
		mean += x / float64(len(list))
	}
	for _, x := range list {
		squares += (x - mean) * (x - mean)
	}
	scale := sd / math.Sqrt(squares/float64(len(list)-1))
	for i := range list {
		list[i] = (list[i] - mean) * scale
	}
}

// What changed the answers of a person.
const (
	byCarelessness = iota + 1
	byMisreading
)

// disturb moves the answers of those who did not take in what they were shown,
// and tells whose answers are others now.
func (w world) disturb(r *rand.Rand, group []int, answers [][]float64) []int {
	moved := make([]int, len(answers[0]))
	for i := range answers[0] {
		careless, misread := r.Float64() < w.careless, r.Float64() < w.misread
		for c, effect := range w.effects {
			if group[i/w.members] == 1 {
				effect = -effect
			}
			old, how := answers[c][i], 0
			if misread {
				answers[c][i] -= effect
				how = byMisreading
			} else if careless {
				answers[c][i] -= effect / 2
				how = byCarelessness
			}
			if answers[c][i] != old {
				moved[i] = how
			}
		}
	}
	return moved
}

func (w world) dropout(group []int, gone []bool, answers []float64, n *counts) {
	left := []int{}
	for i := range answers {
		if group[i/w.members] == 0 && !gone[i] {
			left = append(left, i)
		}
	}
	slices.SortStableFunc(left, func(a, b int) int {
		if answers[a] < answers[b] {
			return -1
		}
		if answers[a] > answers[b] {
			return 1
		}
		return 0
	})
	for _, i := range left[:part(w.selective, len(left))] {
		gone[i] = true
		n.dropout++
	}
}

func (w world) write(group []int, gone []bool, answers [][]float64) map[string][]byte {
	var input, assignment, units strings.Builder
	input.WriteString("observe_unit," + strings.Join(quoted(w.columns), ",") + "\n")
	assignment.WriteString("assign_unit,group\n")
	units.WriteString("observe_unit,assign_unit\n")
	labels := quoted(w.groups[:])
	for t, g := range group {
		team := fmt.Sprintf("T%05d", t+1)
		fmt.Fprintf(&assignment, "%s,%s\n", team, labels[g])
		for i := range w.members {
			person, at := fmt.Sprintf("%s-%d", team, i+1), t*w.members+i
			fmt.Fprintf(&units, "%s,%s\n", person, team)
			input.WriteString(person)
			for c := range answers {
				input.WriteByte(',')
				if !gone[at] {
					input.WriteString(strconv.FormatFloat(answers[c][at], 'g', -1, 64))
				}
			}
			input.WriteByte('\n')
		}
	}
	return map[string][]byte{"input.csv": []byte(input.String()), "assignment.csv": []byte(assignment.String()), "units.csv": []byte(units.String())}
}

func quoted(list []string) []string {
	out := []string{}
	for _, x := range list {
		if strings.ContainsAny(x, "\",\n\r ") {
			x = `"` + strings.ReplaceAll(x, `"`, `""`) + `"`
		}
		out = append(out, x)
	}
	return out
}
