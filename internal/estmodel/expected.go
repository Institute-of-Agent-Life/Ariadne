package estmodel

import (
	"maps"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

// Field is fixed by the comparison contract, independently of model.json.
func Field(flag string) string { return studydecl.Field(flag) }

// derive reads the settings of a run from its commands, as a proposal does.
func derive(d Declaration, steps []baseline.Step, l branch.Levers, x *baseline.Derivation) (Settings, map[string]string, []string, error) {
	c, issues := l.Command(d, steps, x)
	if len(issues) > 0 {
		return c.Settings, c.Flags, c.Fixed, mismatch(issues...)
	}
	return c.Settings, c.Flags, c.Fixed, nil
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
	s, flags, fixed, err := derive(d, m.Steps, l, branch.Inherited(v))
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
