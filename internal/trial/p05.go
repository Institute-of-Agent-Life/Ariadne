package trial

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
)

type objectRef struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int    `json:"version"`
}

func (o objectRef) valid() bool { return o.Kind != "" && o.ID != "" && o.Version > 0 }

// p05 is a research decision as P05 publishes it. References whose element
// shape P05 leaves open stay raw.
type p05 struct {
	Schema          string            `json:"schema"`
	Kind            string            `json:"kind"`
	Study           Study             `json:"study"`
	ProposedBy      json.RawMessage   `json:"proposed_by"`
	ExecutedBy      json.RawMessage   `json:"executed_by"`
	DecidedBy       string            `json:"decided_by"`
	Inputs          []json.RawMessage `json:"inputs"`
	Reason          string            `json:"reason"`
	Evidence        []json.RawMessage `json:"evidence"`
	Seen            json.RawMessage   `json:"seen"`
	PreviewSHA256   json.RawMessage   `json:"preview_sha256"`
	Entry           string            `json:"entry"`
	At              string            `json:"at"`
	Outputs         []json.RawMessage `json:"outputs"`
	Target          objectRef         `json:"target"`
	ClaimSHA256     string            `json:"claim_sha256"`
	ReopenCondition string            `json:"reopen_condition"`
	Impact          json.RawMessage   `json:"impact"`
	TargetDecision  string            `json:"target_decision"`
	FromPoint       objectRef         `json:"from_point"`
	Carried         []json.RawMessage `json:"carried"`
	NotCarried      []json.RawMessage `json:"not_carried"`
}

var (
	decisionKinds = []string{"adopt_exception", "adopt_text", "mainline", "defer", "reject", "withdraw"}
	hexDigest     = regexp.MustCompile("^[0-9a-f]{64}$")
)

func given(raw json.RawMessage) bool {
	return !slices.Contains([]string{"", "null", `""`, "[]", "{}"}, string(raw))
}

// parseDecision accepts only a complete record of this study. Links to other
// decisions are resolved by withdraws.
func parseDecision(raw []byte, study Study) (p05, error) {
	var x p05
	if _, e := contrast.DecodeUnique(raw, &x); e != nil || x.Schema != "ariadne.decision/v1" || !slices.Contains(decisionKinds, x.Kind) {
		return x, reject(WrongKind, "decision")
	}
	if x.Study != study {
		return x, reject(WrongStudy, "decision")
	}
	text := func(s string) bool { return strings.TrimSpace(s) != "" }
	// Only records older than the decision entry lack a preview, and only
	// migrated ones lack the list of what had been seen.
	migrated := x.Entry == "migrated"
	old := migrated || x.Entry == "legacy"
	var preview string
	var seen []json.RawMessage
	json.Unmarshal(x.PreviewSHA256, &preview)
	json.Unmarshal(x.Seen, &seen)
	refusal, withdraw := x.Kind == "defer" || x.Kind == "reject", x.Kind == "withdraw"
	for _, f := range []struct {
		name string
		ok   bool
	}{
		{"proposed_by", given(x.ProposedBy)},
		{"executed_by", given(x.ExecutedBy)},
		// A digest is the fingerprint of an executor, never the researcher.
		{"decided_by", text(x.DecidedBy) && !hexDigest.MatchString(x.DecidedBy)},
		{"inputs", x.Inputs != nil},
		{"reason", text(x.Reason)},
		{"evidence", x.Evidence != nil},
		{"seen", seen != nil || migrated && string(x.Seen) == "null"},
		{"preview_sha256", hexDigest.MatchString(preview) || old && string(x.PreviewSHA256) == "null"},
		{"entry", old || x.Entry == "decision" || x.Entry == "cli"},
		{"at", validTime(x.At)},
		{"outputs", x.Outputs != nil},
		{"target", !refusal || x.Target.valid()},
		{"claim_sha256", !refusal || hexDigest.MatchString(x.ClaimSHA256)},
		{"reopen_condition", !refusal || text(x.ReopenCondition)},
		{"impact", !refusal || given(x.Impact)},
		{"target_decision", !withdraw || storage.ID(x.TargetDecision)},
		{"from_point", !withdraw || x.FromPoint.valid()},
		{"carried", !withdraw || x.Carried != nil},
		{"not_carried", !withdraw || x.NotCarried != nil},
	} {
		if !f.ok {
			return x, reject(Invalid, f.name)
		}
	}
	return x, nil
}

// concerns reports whether a decision produced or judged exactly this version.
func (x p05) concerns(o objectRef) bool {
	return x.Target == o || slices.ContainsFunc(x.Outputs, func(raw json.RawMessage) bool {
		var v objectRef
		return json.Unmarshal(raw, &v) == nil && v == o
	})
}

// decisions returns every complete decision of this study under its exact file
// name. Incomplete ones neither count nor withdraw anything.
func (d *db) decisions() (map[string]p05, error) {
	list, e := storage.List(d.root, "decisions")
	if e != nil {
		return nil, reject(EvidenceMissing, "decisions")
	}
	all := map[string]p05{}
	for _, f := range list {
		if storage.Ignore(f.Name()) || f.IsDir() || path.Ext(f.Name()) != ".json" {
			continue
		}
		b, e := storage.Read(d.root, "decisions/"+f.Name())
		if e != nil {
			return nil, reject(EvidenceMissing, "decisions")
		}
		if x, e := parseDecision(b, d.Study); e == nil {
			all[strings.TrimSuffix(f.Name(), ".json")] = x
		}
	}
	return all, nil
}

// withdraws resolves the target of a complete withdrawal.
func (x p05) withdraws(all map[string]p05) error {
	old, ok := all[x.TargetDecision]
	if !ok || old.Kind == "withdraw" || instant(old.At).After(instant(x.At)) {
		return reject(Invalid, "target_decision")
	}
	if !old.concerns(x.FromPoint) {
		return reject(WrongVersion, "from_point")
	}
	return nil
}

// withdrawal names the decision that withdrew id by the given time. The first
// valid one takes effect and any later one is a repeat.
func withdrawal(all map[string]p05, id, until string) string {
	first := ""
	for name, x := range all {
		if x.Kind != "withdraw" || x.TargetDecision != id || instant(x.At).After(instant(until)) || x.withdraws(all) != nil {
			continue
		}
		if order := instant(x.At).Compare(instant(all[first].At)); first == "" || order < 0 || order == 0 && name < first {
			first = name
		}
	}
	return first
}

func (d *db) decision(p *proof) error {
	t := p.binding.Target
	if path.Dir(t.Path) != "workspace/decisions" || path.Ext(t.Path) != ".json" {
		return reject(WrongKind, "decision")
	}
	x, e := parseDecision(p.data, d.Study)
	if e != nil {
		return e
	}
	if (p.binding.Kind == Withdraw) != (x.Kind == "withdraw") {
		return reject(WrongKind, "decision")
	}
	all, e := d.decisions()
	if e != nil {
		return e
	}
	id := strings.TrimSuffix(path.Base(t.Path), ".json")
	if _, ok := all[id]; !ok {
		return reject(EvidenceMissing, "target")
	}
	// A withdrawal must itself be the effective one. Any other decision must
	// still have stood when the session ended.
	subject, until, want := id, p.until, ""
	if x.Kind == "withdraw" {
		if e = x.withdraws(all); e != nil {
			return e
		}
		subject, until, want = x.TargetDecision, x.At, id
	}
	if withdrawal(all, subject, until) != want {
		return reject(Invalid, "withdrawn")
	}
	p.at, p.decision = x.At, x
	return nil
}
