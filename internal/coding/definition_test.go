package coding

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// spoken is a definition whose labels also say who speaks, and how.
func spoken() Meaning {
	return Meaning{Labels: []Label{{ID: "forced", Role: Complaint, StanceRequired: Negative}, {ID: "patched", Role: Behaviour}, {ID: "crash", Role: Topic}},
		Statement: "被迫补救", Roles: true}
}

// claim gives one label to the whole text of an item.
func claim(x *Item, label string, r Roles) []LabelClaim {
	return []LabelClaim{{Label: label, Count: 1, Spans: []Evidence{{library.Span{0, len([]rune(x.Text))}, x.Text}}, Roles: &r}}
}

// What somebody did is not yet a complaint about it.
func TestP11_R08_01_Definition(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,闪退后我把照片重新传了一遍\nb,又要重做，烦死了\nc,NA\n")
	definition := l.define(spoken(), l.shows(dataset, "b"))
	l.read(func(r *Reader) error {
		d, err := r.Definition(definition)
		must(t, err)
		x, y := l.item(dataset, "a"), l.item(dataset, "b")
		did := Roles{Speaker: Author, Reporter: "作者", Target: "照片", Behaviour: "重传", Stance: NotExpressed}
		must(t, ValidateLabels(&d, x, claim(x, "patched", did)))
		refused(t, ValidateLabels(&d, x, claim(x, "forced", did)), "stance:forced")
		angry := did
		angry.Stance = Negative
		must(t, ValidateLabels(&d, y, claim(y, "forced", angry)))
		equal(t, d.Examples[0].Record+d.Examples[0].Quote, y.Record+y.Text)
		return nil
	})

	save := func(m Meaning, cases ...Case) error {
		_, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: m, Examples: cases})
		return err
	}
	for field, change := range map[string]func(*Meaning){
		"statement":              func(m *Meaning) { m.Statement = " " },
		"labels":                 func(m *Meaning) { m.Labels = nil },
		"labels.stance_required": func(m *Meaning) { m.Labels[0].StanceRequired = "" },
		"roles":                  func(m *Meaning) { m.Roles = false },
		"constraints":            func(m *Meaning) { m.Constraints = []Constraint{{"exclusive", []string{"forced", "else"}}} },
		"confusable":             func(m *Meaning) { m.Confusable = []Confusable{{"forced", ""}} },
		"valid":                  func(m *Meaning) { m.Valid.From, m.Valid.To = new(day("2025-02-01")), new(day("2025-02-01")) },
		"construct":              func(m *Meaning) { m.Construct = &dataset },
	} {
		m := spoken()
		change(&m)
		names(t, save(m), field)
	}
	for _, change := range []func(*Meaning){
		func(m *Meaning) { m.Labels[0].StanceRequired = NotExpressed },
		func(m *Meaning) { m.Labels[1].StanceRequired = "angry" },
	} {
		m := spoken()
		change(&m)
		names(t, save(m), "labels.stance_required")
	}
	for _, id := range []string{"", Undetermined, "crash"} {
		m := spoken()
		m.Labels[0].ID = id
		names(t, save(m), "labels")
	}
	m := spoken()
	m.Labels[1].Role = "act"
	names(t, save(m), "labels")
	m = spoken()
	m.Constraints = []Constraint{{"implies", []string{"forced", "crash"}}, {"exclusive", []string{"crash", "forced"}}}
	names(t, save(m), "constraints") // nobody could ever give the first label
	for _, v := range []Valid{{Languages: []string{}}, {AppVersions: []string{}}, {Languages: []string{"zh", " "}}, {AppVersions: []string{""}}} {
		m = spoken()
		m.Valid = v
		names(t, save(m), "valid") // which would be nowhere at all
	}
	m = spoken()
	m.Confusable = []Confusable{{" ", "说的是速度"}}
	names(t, save(m), "confusable")

	c := l.shows(dataset, "a")
	c.Quote = "闪退后我把相片重新传了一遍"
	refused(t, save(spoken(), c), "quote_mismatch")
	c = l.shows(dataset, "a")
	c.Role = "proof"
	names(t, save(spoken(), c), "examples.role")
	c = l.shows(dataset, "c")
	refused(t, save(spoken(), c), "text_missing")
	c.Item = "nobody"
	is(t, save(spoken(), c), refs.ErrNotFound)
	missing := refs.Ref{Study: study, Kind: "construct", ID: "c", Version: 1, SHA256: strings.Repeat("0", 64)}
	m = spoken()
	m.Construct = &missing
	is(t, save(m), refs.ErrNotFound)
	_, err := l.SaveDefinition(study, bot, DefinitionRequest{Head: l.head("", 0), Meaning: spoken()})
	is(t, err, refs.ErrIdentity)

	o, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head(definition.ID, 1), Meaning: spoken()})
	must(t, err)
	l.read(func(r *Reader) error {
		d, err := r.Definition(o.Ref)
		equal(t, []any{d.Parent, d.Include, d.Constraints}, []any{1, []string{}, []Constraint{}})
		return err
	})
}

func TestEvidence(t *testing.T) {
	t.Parallel()
	text := "很慢 👍🏽，慢"
	for _, c := range []struct {
		from, to int
		quote    string
		ok       bool
	}{{0, 2, "很慢", true}, {3, 5, "👍🏽", true}, {6, 7, "慢", true}, {1, 2, "很", false}, {6, 8, "慢", false}, {-1, 1, "很", false}, {2, 2, "", false}, {2, 3, " ", false}, {2, 1, "", false}, {0, 1000, "很慢", false}} {
		if err := (Evidence{library.Span{c.from, c.to}, c.quote}).check(text); (err == nil) != c.ok {
			t.Error(c, err)
		}
	}
}

// To pass a text on or to quote somebody is not to say it oneself.
func TestP11_R08_02_Quote(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,转发：又要重做，烦死了\nb,他说又要重做，烦死了\n")
	definition := l.define(spoken())
	l.read(func(r *Reader) error {
		d, err := r.Definition(definition)
		must(t, err)
		x, y := l.item(dataset, "a"), l.item(dataset, "b")
		forwarded := Roles{Reporter: "转发者", Behaviour: Forward, Stance: NotExpressed}
		must(t, ValidateLabels(&d, x, claim(x, "crash", forwarded)))
		refused(t, ValidateLabels(&d, x, claim(x, "forced", forwarded)), "stance:forced", "not_the_author:forced")
		angry := forwarded
		angry.Stance = Negative
		refused(t, ValidateLabels(&d, x, claim(x, "crash", angry)), "forwarded:crash")
		own := forwarded
		own.Speaker = Author
		refused(t, ValidateLabels(&d, x, claim(x, "crash", own)), "forwarded:crash")

		quoted := Roles{Speaker: Quoted, Reporter: "作者", Target: "软件", Behaviour: "重做", Stance: Negative}
		must(t, ValidateLabels(&d, y, claim(y, "crash", quoted)))
		refused(t, ValidateLabels(&d, y, claim(y, "forced", quoted)), "not_the_author:forced")

		for _, change := range []func(*Roles){
			func(r *Roles) { r.Speaker = "" }, func(r *Roles) { r.Speaker = "bot" }, func(r *Roles) { r.Reporter = "" },
			func(r *Roles) { r.Target = "" }, func(r *Roles) { r.Behaviour = "" }, func(r *Roles) { r.Stance = "" },
		} {
			r := quoted
			change(&r)
			refused(t, ValidateLabels(&d, y, claim(y, "crash", r)), "roles:crash")
		}
		none := claim(y, "crash", quoted)
		none[0].Roles = nil
		refused(t, ValidateLabels(&d, y, none), "roles:crash")
		return nil
	})
}

func TestConstraints(t *testing.T) {
	t.Parallel()
	m := tone()
	m.Constraints = []Constraint{{"exclusive", []string{"good", "bad"}}, {"co_occur", []string{"bad", "slow"}}}
	for _, c := range []struct{ labels, broken string }{
		{"", ""}, {"good", ""}, {"bad slow", ""}, {"bad", "co_occur:bad,slow"}, {"slow", "co_occur:bad,slow"}, {"good bad slow", "exclusive:good,bad"},
	} {
		got := []string{}
		for _, x := range m.Broken(strings.Fields(c.labels)) {
			got = append(got, x.String())
		}
		equal(t, strings.Join(got, " "), c.broken)
	}
	must(t, m.check())
	m.Constraints = append(m.Constraints, Constraint{"implies", []string{"slow", "good"}})
	names(t, m.check(), "constraints")
	for _, c := range []Constraint{{"exclusive", []string{"good"}}, {"exclusive", []string{"good", "good"}}, {"co_occur", []string{"good", "good"}}, {"never", []string{"good", "bad"}}} {
		m.Constraints = []Constraint{c}
		names(t, m.check(), "constraints")
	}

	// Of any constraints it finds what trying each label finds.
	random, clashes := rand.New(rand.NewPCG(5, 1)), 0
	for range 2000 {
		m := Meaning{Statement: "任意"}
		for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
			m.Labels = append(m.Labels, Label{ID: id, Role: Topic})
		}
		for range 1 + random.IntN(6) {
			c := Constraint{Kind: []string{"exclusive", "implies", "co_occur"}[random.IntN(3)]}
			for _, k := range random.Perm(6)[:2+random.IntN(2)] {
				c.Labels = append(c.Labels, m.Labels[k].ID)
			}
			m.Constraints = append(m.Constraints, c)
		}
		wrong := false
		for _, l := range m.Labels {
			has := map[string]bool{l.ID: true}
			for range m.Labels {
				for _, c := range m.Constraints {
					if c.Kind == "implies" && has[c.Labels[0]] || c.Kind == "co_occur" && slices.ContainsFunc(c.Labels, func(l string) bool { return has[l] }) {
						for _, l := range c.Labels {
							has[l] = true
						}
					}
				}
			}
			wrong = wrong || len(m.Broken(slices.Collect(maps.Keys(has)))) > 0
		}
		if err := m.check(); (err != nil) != wrong {
			t.Fatal(m.Constraints, wrong, err)
		}
		if wrong {
			clashes++
		}
	}
	if clashes < 200 || clashes > 1800 {
		t.Fatal("a weak test", clashes)
	}
}

// What would keep others waiting is refused before anything is locked.
func TestTooManyConstraints(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	many := func(chain, pairs int) DefinitionRequest {
		m := Meaning{Statement: "很多标签", Labels: []Label{{ID: "0", Role: Topic}}}
		for i := range chain {
			m.Labels = append(m.Labels, Label{ID: fmt.Sprint(i + 1), Role: Topic})
			m.Constraints = append(m.Constraints, Constraint{"implies", []string{fmt.Sprint(i), fmt.Sprint(i + 1)}})
		}
		for i := range pairs {
			m.Labels = append(m.Labels, Label{ID: fmt.Sprint("x", i), Role: Topic})
			m.Constraints = append(m.Constraints, Constraint{"exclusive", []string{fmt.Sprint(chain), fmt.Sprint("x", i)}})
		}
		return DefinitionRequest{Head: l.head("", 0), Meaning: m}
	}
	l.read(func(*Reader) error { // which has the lock
		_, err := l.SaveDefinition(study, me, many(2000, 501))
		refused(t, err, "constraints_too_many")
		_, err = l.SaveDefinition(study, bot, many(2000, 501))
		is(t, err, refs.ErrIdentity)
		return nil
	})
	q := many(2000, 5000)
	steps, _ := q.Meaning.clash() // which gives up, whatever is left to look at
	equal(t, steps, longest+1)
	q = many(2000, 499)
	first, _ := q.Meaning.clash()
	equal(t, first < longest, true)
	saved, err := l.SaveDefinition(study, me, q)
	must(t, err)
	again, err := l.SaveDefinition(study, me, q)
	must(t, err)
	equal(t, again.Ref, saved.Ref)

	// Close to the limit one constraint can have more labels than steps are left.
	q = many(2000, 499)
	group := []string{}
	for i := range 100000 {
		group = append(group, fmt.Sprint("z", i))
		q.Meaning.Labels = append(q.Meaning.Labels, Label{ID: group[i], Role: Topic})
	}
	q.Meaning.Constraints = append(q.Meaning.Constraints, Constraint{"co_occur", group}, Constraint{"exclusive", []string{"0", "z0"}})
	steps, _ = q.Meaning.clash()
	equal(t, steps, longest+1)
	l.read(func(*Reader) error {
		_, err := l.SaveDefinition(study, me, q)
		refused(t, err, "constraints_too_many")
		return nil
	})
}
