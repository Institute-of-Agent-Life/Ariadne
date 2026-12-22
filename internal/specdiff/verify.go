package specdiff

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

// Verify replays a saved table with caller-controlled roots. Invalid evidence
// is an error. A well-formed comparison with changed fields returns their paths.
func Verify(runs, workspace string, raw []byte) ([]string, error) {
	var meta struct {
		Schema string `json:"schema"`
	}
	if _, e := contrast.DecodeUnique(raw, &meta); e != nil {
		return nil, e
	}
	switch meta.Schema {
	case SequenceSchema:
		return replay(runs, workspace, raw, Sequence)
	case ListsSchema:
		return replay(runs, workspace, raw, Lists)
	case InferenceSchema:
		return replay(runs, workspace, raw, Inference)
	case EnginesSchema:
		return replay(runs, workspace, raw, Engines)
	default:
		return []string{"$.schema"}, nil
	}
}

func bindings(q any) ([]string, []string) {
	var ids, fields []string
	add := func(name, id string) { ids = append(ids, id); fields = append(fields, "$.request."+name) }
	switch v := q.(type) {
	case SequenceRequest:
		add("original_old", v.OriginalOld)
		add("common_old", v.CommonOld)
		add("common_new", v.CommonNew)
		if v.OriginalNew != "" {
			add("original_new", v.OriginalNew)
		}
		if v.JointSample != "" {
			add("joint_sample", v.JointSample)
		}
		if v.JointSpec != "" {
			add("joint_spec", v.JointSpec)
		}
	case ListsRequest:
		add("a", v.A)
		add("b", v.B)
	case EnginesRequest:
		add("a", v.A)
		add("b", v.B)
	case InferenceRequest:
		for i, id := range v.Runs {
			add(fmt.Sprintf("runs[%d]", i), id)
		}
	}
	return ids, fields
}

func replay[Q, T any](runs, work string, raw []byte, generate func(string, string, Q) (*T, error)) ([]string, error) {
	// Decode only replay inputs. A changed output type (including a
	// numeric tolerance in place of a string) is a field difference.
	var h struct {
		Request       Q      `json:"request"`
		RequestSHA256 string `json:"request_sha256"`
		Evidence      []struct {
			Run       string `json:"run"`
			RunSHA256 string `json:"run_sha256"`
		} `json:"evidence"`
	}
	before, e := contrast.DecodeUnique(raw, &h)
	if e != nil {
		return nil, e
	}
	t, e := generate(runs, work, h.Request)
	ids, paths := bindings(h.Request)
	var diffs []string
	for i, id := range ids {
		if i >= len(h.Evidence) || h.Evidence[i].Run != id {
			diffs = append(diffs, paths[i])
		}
	}
	if h.RequestSHA256 != digest(h.Request) {
		diffs = append(diffs, "$.request")
	}
	if e != nil {
		var bad *Error
		if !errors.As(e, &bad) || bad.Code == "workspace_required" || bad.Code == "unverified_derivation" {
			return nil, e
		}
		// A replacement may itself violate a prerequisite, preventing generation.
		for i, id := range ids {
			if i >= len(h.Evidence) || id != h.Evidence[i].Run {
				continue
			}
			v, err := estmodel.Archive(runs, id)
			if err != nil || v.RunSHA256() != h.Evidence[i].RunSHA256 {
				diffs = append(diffs, fmt.Sprintf("$.evidence[%d].run_sha256", i))
			}
			if v != nil {
				v.Close()
			}
		}
		if len(diffs) == 0 {
			return nil, e
		}
		return append(diffs, bad.Fields...), nil
	}
	data, e := json.Marshal(t)
	if e != nil {
		return nil, e
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var after any
	if e = dec.Decode(&after); e != nil {
		return nil, e
	}
	diffs = append(diffs, contrast.JSONDifferences(before, after)...)
	slices.Sort(diffs)
	return slices.Compact(diffs), nil
}
