package estmodel

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
)

// Field is fixed by the comparison contract, independently of model.json.
func Field(flag string) string {
	switch flag {
	case "--spec":
		return "terms"
	case "--sample":
		return "sample"
	case "--engine":
		return "engine"
	case "--vcov":
		return "inference"
	case "--products":
		return "products"
	case "--joint":
		return "joint"
	}
	return ""
}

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

func derive(d Declaration, argv []string, clean map[string]bool, x *baseline.Derivation) (Settings, map[string]string, []string, error) {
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
	flags := map[string]string{}
	var fixed []string
	for i := 0; i < len(argv); i++ {
		f := argv[i]
		if !strings.HasPrefix(f, "--") {
			fixed = append(fixed, f)
			continue
		}
		if _, found := flags[f]; found || i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "--") {
			return s, nil, nil, mismatch("argv." + f)
		}
		i++
		v := argv[i]
		patch, ok := d.Flags[f][v]
		if !ok {
			if d.Flags[f] != nil || !clean[f] || x == nil || x.Mode != "run" {
				return s, nil, nil, mismatch("argv." + f)
			}
		} else {
			if f == "--spec" {
				s.Terms = nil
			}
			if err := apply(&s, f, v, patch); err != nil {
				return s, nil, nil, err
			}
		}
		flags[f] = v
	}
	if s.Outcome == "" || len(s.Terms) == 0 || s.Sample == "" || s.Inference.SEType == "" || s.Engine == "" || s.Products == "" {
		return s, nil, nil, mismatch("expected")
	}
	return s, flags, fixed, nil
}

func declaration(v *baseline.VerifiedRun) (Declaration, error) {
	var d Declaration
	d.Stage = Stage{-1, -1}
	data, e := File(v, "support", "model.json")
	if e != nil {
		return d, e
	}
	if _, e = contrast.DecodeUnique(data, &d); e != nil || d.Schema != "ariadne.model-decl/v1" {
		return d, mismatch("model.json")
	}
	return d, nil
}
func command(v *baseline.VerifiedRun, d Declaration) (Settings, map[string]string, []string, error) {
	m := v.Manifest
	i, j := d.Stage.Step, d.Stage.Stage
	if i < 0 || i >= len(m.Steps) || j < 0 || j >= len(m.Steps[i].Pipeline) {
		return Settings{}, nil, nil, mismatch("stage")
	}
	clean := map[string]bool{}
	var l branch.Levers
	if b, e := File(v, "support", "levers.json"); e == nil {
		if _, e = contrast.DecodeUnique(b, &l); e != nil || l.Schema != "ariadne.levers/v1" {
			return Settings{}, nil, nil, mismatch("levers.json")
		}
		if l.Step == m.Steps[i].Name && l.Stage == j {
			for _, lever := range l.Levers {
				if Field(lever.Flag) == "" {
					clean[lever.Flag] = true
				}
			}
		}
	}
	return derive(d, m.Steps[i].Pipeline[j], clean, m.Derivation)
}

// Expected derives settings from a P01-verified archived manifest.
func Expected(v *baseline.VerifiedRun) (Settings, error) {
	d, e := declaration(v)
	if e != nil {
		return Settings{}, e
	}
	s, _, _, e := command(v, d)
	return s, e
}
