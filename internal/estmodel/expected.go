package estmodel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

// Field is fixed by the comparison contract, independently of model.json.
func Field(flag string) string { return studydecl.Field(flag) }

func apply(s *Settings, flag, value string, p Patch) error {
	field := Field(flag)
	path := "flags." + flag + "." + value
	if field == "" || value == "" {
		return mismatch(path)
	}
	for _, key := range slices.Sorted(maps.Keys(p)) {
		if key != field {
			return mismatch(path + "." + key)
		}
	}
	raw := p[field]
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return mismatch(path + "." + field)
	}
	var joint string
	var dst any
	switch field {
	case "terms":
		dst = &s.Terms
	case "sample":
		dst = &s.Sample
	case "inference":
		s.Inference = Inference{}
		dst = &s.Inference
	case "engine":
		dst = &s.Engine
	case "products":
		dst = &s.Products
	case "joint":
		dst = &joint
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || field == "joint" && (joint != value || joint != "sample" && joint != "spec") {
		return mismatch(path + "." + field)
	}
	return nil
}

// splitFlag consumes one argument or one complete long option. The
// model and cleaning stages use identical tokenization.
func splitFlag(argv []string) (name, value string, width int) {
	if !strings.HasPrefix(argv[0], "--") {
		return "", "", 1
	}
	name, value, joined := strings.Cut(argv[0], "=")
	if joined || len(argv) < 2 || strings.HasPrefix(argv[1], "--") {
		return name, value, 1
	}
	return name, argv[1], 2
}

// inherited returns the derivation of a run together with what its bases changed
// before it. A run keeps their cleaning flags, and the nearest change of a lever
// decides. What the archive cannot tell about a base explains no flag.
func inherited(v *baseline.VerifiedRun) *baseline.Derivation {
	x := v.Record.Derivation
	if x == nil {
		return nil
	}
	all := *x
	all.Changes = slices.Clone(x.Changes)
	for {
		base, err := v.Origin(x)
		if err != nil || base == nil || base.Mode != "run" {
			return &all
		}
		seen := slices.Clone(all.Changes)
		for _, c := range base.Changes {
			if !slices.ContainsFunc(seen, func(s baseline.LeverChange) bool { return s.Lever == c.Lever }) {
				all.Changes = append(all.Changes, c)
			}
		}
		x = base
	}
}

// changeOf finds what a derivation says about a lever. Two changes say nothing.
func changeOf(lever branch.Lever, x *baseline.Derivation) (change *baseline.LeverChange, ok bool) {
	if x != nil && x.Mode == "run" {
		for i := range x.Changes {
			if x.Changes[i].Lever == lever.ID {
				if change != nil {
					return nil, false
				}
				change = &x.Changes[i]
			}
		}
	}
	return change, true
}

func checkCleaning(lever branch.Lever, values []string, x *baseline.Derivation) bool {
	change, ok := changeOf(lever, x)
	if !ok || change == nil {
		return ok && len(values) == 0
	}
	switch lever.Kind {
	case "option":
		if change.New == lever.Default {
			return len(values) == 0
		}
		return len(values) == 1 && values[0] == change.New
	case "set":
		want := slices.Clone(change.Add)
		for _, key := range change.Base {
			if !slices.Contains(change.Remove, key) {
				want = append(want, key)
			}
		}
		slices.Sort(values)
		slices.Sort(want)
		return len(slices.Compact(slices.Clone(values))) == len(values) && slices.Equal(values, want)
	}
	return false
}

func validWeight(d Declaration, value any) bool {
	if value == nil {
		return true
	}
	name, ok := value.(string)
	_, declared := d.Variables[name]
	return ok && name != "" && declared
}

func derive(d Declaration, steps []baseline.Step, l branch.Levers, x *baseline.Derivation) (Settings, map[string]string, []string, error) {
	s := d.Base
	// Even unused options are part of the declaration. Do not mutate base slices.
	for _, flag := range slices.Sorted(maps.Keys(d.Flags)) {
		if Field(flag) == "" || len(d.Flags[flag]) == 0 {
			return s, nil, nil, mismatch("flags." + flag)
		}
		for _, value := range slices.Sorted(maps.Keys(d.Flags[flag])) {
			tmp := d.Base
			tmp.Terms = nil
			if err := apply(&tmp, flag, value, d.Flags[flag][value]); err != nil {
				return s, nil, nil, err
			}
		}
	}
	var fixed, issues []string
	if !validWeight(d, s.Weights) {
		issues = append(issues, "base.weights")
	}
	clean, models := map[string]branch.Lever{}, map[string]branch.Lever{}
	for _, lever := range l.Levers {
		if lever.Kind == "model" {
			if _, twice := models[lever.Flag]; twice || lever.Declares(d) != nil {
				issues = append(issues, "levers."+lever.ID)
			}
			models[lever.Flag] = lever
			continue
		}
		if _, exists := d.Flags[lever.Flag]; exists {
			issues = append(issues, "levers."+lever.ID+".flag")
		} else if lever.Flag != "" {
			clean[lever.Flag] = lever
		}
	}
	flags := map[string]string{}
	declaredFlags := slices.AppendSeq(slices.Collect(maps.Keys(clean)), maps.Keys(d.Flags))
	// Previews and batch checks add these flags themselves. A run that already
	// carries one, in full or abbreviated, is not a comparable formal run.
	if l.Batch != nil && l.Batch.Flag != "" {
		if slices.Contains(declaredFlags, l.Batch.Flag) {
			issues = append(issues, "levers.batch.flag")
		}
		declaredFlags = append(declaredFlags, l.Batch.Flag)
	}
	if l.Preview != nil {
		var added []string
		for _, arg := range l.Preview.Append {
			flag, _, _ := strings.Cut(arg, "=")
			if !strings.HasPrefix(flag, "--") {
				continue
			}
			if slices.Contains(declaredFlags, flag) {
				issues = append(issues, "levers.preview.append."+flag)
			}
			added = append(added, flag)
		}
		declaredFlags = append(declaredFlags, added...)
	}
	var cleanStage bool
	for i, step := range steps {
		for j, argv := range step.Pipeline {
			modelHere := d.Stage == (Stage{Step: i, Stage: j})
			cleanHere := step.Name == l.Step && j == l.Stage
			cleanStage = cleanStage || cleanHere
			prefix := fmt.Sprintf("steps[%d].pipeline[%d].argv.", i, j)
			values := map[string][]string{}
			for len(argv) > 0 {
				f, v, width := splitFlag(argv)
				arg := argv[0]
				argv = argv[width:]
				if f == "" {
					if modelHere {
						fixed = append(fixed, arg)
					}
					continue
				}
				if _, ok := clean[f]; ok {
					if !cleanHere || v == "" {
						issues = append(issues, prefix+f)
					} else {
						values[f] = append(values[f], v)
					}
					continue
				}
				options, declared := d.Flags[f]
				if !modelHere {
					// Other stages may have their own options, but parsers can
					// expand an abbreviated long option into a declared flag.
					if declared || slices.ContainsFunc(declaredFlags, func(name string) bool { return strings.HasPrefix(name, f) }) {
						issues = append(issues, prefix+f)
					}
					continue
				}
				patch, ok := options[v]
				if _, found := flags[f]; found || v == "" || !ok {
					issues = append(issues, prefix+f)
					continue
				}
				if f == "--spec" {
					s.Terms = nil
				}
				if err := apply(&s, f, v, patch); err != nil {
					return s, nil, nil, err
				}
				flags[f] = v
			}
			if modelHere {
				for _, f := range slices.Sorted(maps.Keys(models)) {
					m := models[f]
					// A command that leaves the flag out has the default.
					if _, given := flags[f]; !given {
						flags[f] = m.Values[m.Default].Argv.Word
					}
					if c, ok := changeOf(m, x); !ok || c != nil && m.Values[c.New].Argv.Word != flags[f] {
						issues = append(issues, prefix+f)
					}
				}
			}
			if cleanHere {
				for _, f := range slices.Sorted(maps.Keys(clean)) {
					if !checkCleaning(clean[f], values[f], x) {
						issues = append(issues, prefix+f)
					}
					if len(values[f]) > 0 {
						encoded, _ := json.Marshal(values[f])
						flags[f] = string(encoded)
					}
				}
			}
		}
	}
	if len(clean) > 0 && !cleanStage {
		issues = append(issues, "levers.stage")
	}
	if len(issues) > 0 {
		return s, flags, fixed, mismatch(issues...)
	}
	if s.Outcome == "" || len(s.Terms) == 0 || s.Sample == "" || s.Inference.SEType == "" || s.Engine == "" || s.Products == "" {
		return s, nil, nil, mismatch("expected")
	}
	return s, flags, fixed, nil
}

func declaration(v *baseline.VerifiedRun) (Declaration, error) {
	data, e := File(v, "support", "model.json")
	if e != nil {
		return Declaration{}, e
	}
	d, e := studydecl.Model(data)
	if e != nil {
		return d, mismatch("model.json")
	}
	return d, nil
}
func command(v *baseline.VerifiedRun, d Declaration) (Settings, map[string]string, []string, error) {
	m := v.Manifest
	if !reflect.DeepEqual(m.Derivation, v.Record.Derivation) {
		return Settings{}, nil, nil, mismatch("derivation")
	}
	i, j := d.Stage.Step, d.Stage.Stage
	if i < 0 || i >= len(m.Steps) || j < 0 || j >= len(m.Steps[i].Pipeline) {
		return Settings{}, nil, nil, mismatch("stage")
	}
	var l branch.Levers
	if b, e := File(v, "support", "levers.json"); e == nil {
		if _, e = contrast.DecodeUnique(b, &l); e != nil || l.Schema != "ariadne.levers/v1" {
			return Settings{}, nil, nil, mismatch("levers.json")
		}
	}
	s, flags, fixed, err := derive(d, m.Steps, l, inherited(v))
	if err == nil {
		err = engineBindings(d.Engines)
	}
	return s, flags, fixed, err
}

func engineBindings(engines map[string]Engine) error {
	names := slices.Sorted(maps.Keys(engines))
	for i, name := range names {
		for _, other := range names[:i] {
			a, b := engines[name], engines[other]
			if a.Probe == b.Probe {
				return mismatch("engines."+name+".probe", "engines."+other+".probe")
			}
			if slices.Equal(a.Argv, b.Argv) {
				return mismatch("engines."+name+".argv", "engines."+other+".argv")
			}
		}
	}
	return nil
}

// Expected checks archived settings and derivation flags only.
// Workspace authorization requires specdiff.VerifyDerived.
func Expected(v *baseline.VerifiedRun) (Settings, error) {
	d, e := declaration(v)
	if e != nil {
		return Settings{}, e
	}
	s, _, _, e := command(v, d)
	return s, e
}
