package verify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// spoiled gives every content that differs from b in one value.
func spoiled(t *testing.T, b string) (out []string) {
	lines := strings.Split(strings.TrimSpace(b), "\n")
	for n, line := range lines {
		var v any
		d := json.NewDecoder(strings.NewReader(line))
		d.UseNumber()
		if len(lines) == 1 {
			d = json.NewDecoder(strings.NewReader(b))
			d.UseNumber()
		}
		if d.Decode(&v) != nil {
			return []string{b + "x"}
		}
		keep := func() {
			var c bytes.Buffer
			e := json.NewEncoder(&c)
			e.SetEscapeHTML(false)
			must(t, e.Encode(v))
			all := slices.Clone(lines)
			all[n] = strings.TrimSpace(c.String())
			out = append(out, strings.Join(all, "\n")+b[len(strings.TrimRight(b, "\n")):])
		}
		var walk func(x any, set func(any))
		walk = func(x any, set func(any)) {
			switch y := x.(type) {
			case map[string]any:
				for _, k := range slices.Sorted(maps.Keys(y)) {
					walk(y[k], func(z any) { y[k] = z })
				}
				return
			case []any:
				for i := range y {
					walk(y[i], func(z any) { y[i] = z })
				}
				return
			case nil:
				return
			case bool:
				set(!y)
			case json.Number:
				other := json.Number("1")
				if y != "0" {
					other = y + "1"
				}
				set(other)
			case string:
				other := y + "x"
				if at, err := time.Parse(time.RFC3339Nano, y); err == nil {
					other = at.Add(-time.Hour).Format(time.RFC3339Nano)
				} else if len(y) == 64 || drawn.MatchString(y) {
					other = y[1:] + y[:1]
				}
				set(other)
			}
			keep()
			set(x)
		}
		walk(v, func(z any) { v = z })
	}
	return out
}

// allowed reports whether an answer that differs says less than the one before: that
// something is not known.
func allowed(way, want, got string) bool {
	switch way {
	case "adopted", "dropped":
		return false
	case "cited":
		return strings.Contains(got, `"order": "unverified"`)
	case "seen":
		return strings.Contains(got, `"complete": false`) && !strings.Contains(want, `"complete": false`)
	}
	return strings.Count(got, `"independence": "unverified"`) >= max(1, strings.Count(want, `"independence": "unverified"`)) && strings.Count(got, `"independence": "new"`) == 0
}

// Whatever happens to one file, nobody gets another answer than before: they get
// the same one, or none.
func TestNoFileGivesAnotherAnswer(t *testing.T) {
	l := fresh(t)
	contents := map[string][]string{}
	note := func() {
		for name, b := range l.files(".") {
			if list := contents[name]; len(list) == 0 || list[len(list)-1] != b {
				contents[name] = append(list, b)
			}
		}
	}
	d := l.protocol("p")
	x := l.put("p", 0, d)
	note()
	_, err := l.lockIt(x)
	must(t, err)
	note()
	g := l.grant(x, "main")
	note()
	l.begin(x, g, "job")
	note()
	l.end("job", "2")
	l.pass(time.Hour)
	note()
	_, err = l.peek(slot(x, "main-1"), ScopeStatus)
	must(t, err)
	l.acknowledge(x)
	note()
	_, err = l.uncover(x)
	must(t, err)
	note()
	k2 := DecideRequest{RequestID: l.id(), Kind: "criterion_confirmed", Protocol: "p", Version: 1, Criterion: &l.cites(x, 1, "k2")[0], Value: true, Reason: "yes"}
	confirmed, err := l.Decide(study, me, k2)
	must(t, err)
	k2.RequestID, k2.Value, k2.Supersedes = l.id(), false, &confirmed.ID
	_, err = l.Decide(study, me, k2)
	must(t, err)
	ref, _, err := l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id(), ID: "r"}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1", "k2"), Reason: "why"})
	must(t, err)
	adopted := l.decide(ref.ID, 1, true, nil)
	adopted = l.decide(ref.ID, 1, false, &adopted.ID)
	_, _, err = l.Revise(study, me, RevisionRequest{Head: design.Head{RequestID: l.id(), ID: "s"}, Protocol: "p", Version: 1, Cites: l.cites(x, 1, "k1"), Reason: "why"})
	must(t, err)
	l.decide("p/s", 1, true, nil)
	note()
	d = l.protocol("q")
	y := l.locked("q", 0, d)
	l.begin(y, l.grant(y, "main"), "other")
	l.end("other", "3")
	l.pass(time.Hour)
	d.StopRule = "two attempts"
	l.put("q", 1, d)
	note()

	cite := l.cites(x, 1, "k2")[0]
	ways := map[string]func() (any, error){
		"page":    func() (any, error) { return l.Page(study, "p", 1) },
		"hidden":  func() (any, error) { return l.Page(study, "q", 1) },
		"list":    func() (any, error) { return l.Store.List(study) },
		"peek":    func() (any, error) { return l.PreviewPeek(study, me, slot(y, "main-1"), ScopeContent) },
		"compare": func() (any, error) { return l.Compare(study, []Target{{"p", 1}, {"q", 1}}) },
		"adopted": func() (any, error) { return l.Adopted(study, Target{"p/s", 1}) },
		"dropped": func() (any, error) { return l.Adopted(study, Target{"p/r", 1}) },
		"cited": func() (any, error) {
			return answer(l.Store, study, func(o *op) (any, error) {
				s, err := o.uncovered("p", 1)
				if err != nil {
					return nil, err
				}
				return o.cite(s, cite)
			})
		},
		"seats": func() (any, error) { return l.Isolation(study, "q", 1) },
		"seen":  func() (any, error) { return l.Seen(study) },
	}
	tokens := regexp.MustCompile(`"ref_token": "[0-9a-f]{32}"|"protocol_sha256": "[0-9a-f]{64}"`)
	ask := func(name string) (string, error) {
		v, err := ways[name]()
		if err != nil {
			return "", err
		}
		return tokens.ReplaceAllString(text(t, v), ""), nil // one token is as good as another
	}
	want := map[string]string{}
	for name := range ways {
		if want[name], err = ask(name); err != nil && !errors.Is(err, design.ErrNotWired) {
			t.Fatal(name, err)
		}
	}
	const each = 11 // of the changed values, all would take a minute
	count, n := map[string]int{}, 0
	for _, name := range slices.Sorted(maps.Keys(contents)) {
		list := contents[name]
		now := list[len(list)-1]
		if strings.HasSuffix(name, ".lock") || strings.HasPrefix(name, "sealed/") {
			continue
		}
		try := func(what string, damage func() error) {
			must(t, damage())
			for way := range ways {
				got, err := ask(way)
				r := "the same"
				if errors.Is(err, refs.ErrDamaged) {
					r = "damaged"
				} else if err != nil {
					r = "refused: " + err.Error()
				} else if got != want[way] {
					r = "less"
					if !allowed(way, want[way], got) {
						t.Error(name, what, way, got)
					}
				}
				count[fmt.Sprintf("%s | %s | %s | %s", path.Dir(name)+"/"+path.Ext(name), what, way, r)]++
			}
			must(t, l.root().WriteFile(name, []byte(now), 0600))
		}
		try("removed", func() error { return l.root().Remove(name) })
		for _, old := range list[:len(list)-1] {
			try("older", func() error { return l.root().WriteFile(name, []byte(old), 0600) })
		}
		for _, b := range spoiled(t, now) {
			if n++; n%each == 0 && b != now {
				try("changed", func() error { return l.root().WriteFile(name, []byte(b), 0600) })
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(count)) {
		t.Log(k, count[k])
	}
}
