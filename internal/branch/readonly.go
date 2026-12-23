package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// CheckIsolation also rejects a redirected quarantine directory, even when
// the particular marker is absent.
func (d *Dispatcher) CheckIsolation(run string) error {
	if info, e := d.work.Lstat("quarantine"); e == nil {
		if !info.IsDir() {
			return ErrInvalid
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return ErrStale
	}
	return d.CheckQuarantine(run)
}

// CheckDerivation verifies immutable P03/P04 records without reconciliation,
// recovery, execution, or a dispatch lock. Errors identify portable fields.
func (d *Dispatcher) CheckDerivation(v *baseline.VerifiedRun) error {
	x := v.Record.Derivation
	if x == nil || !valid(x.RequestID) || !reflect.DeepEqual(x, v.Manifest.Derivation) {
		return errors.New("derivation")
	}
	data, e := readFile(d.work, "requests/"+x.RequestID+".json")
	if e != nil {
		return errors.New("request")
	}
	b, e := readJSON[Binding](d.work, "requests/"+x.RequestID+".json")
	if e != nil || !b.valid() || !b.matches(x) || !bytes.Equal(data, b.record()) {
		return errors.New("request")
	}
	if !d.authorizedBinding(*b) {
		return errors.New("authorization.item")
	}
	id := jobs.ID(x.RequestID)
	j, e := readJSON[jobs.Job](d.work, "jobs/"+id+"/job.json")
	if e != nil || j.Exec != "exited" || j.Outcome != "succeeded" {
		return errors.New("job.exec")
	}
	// Both files are canonical. Compare their shared top-level fields
	// without projecting the registration down to its P03 Binding.
	var request, jobFields map[string]json.RawMessage
	if json.Unmarshal(data, &request) != nil || json.Unmarshal(encode(j), &jobFields) != nil {
		return errors.New("job.binding")
	}
	for _, key := range slices.Sorted(maps.Keys(request)) {
		if other, ok := jobFields[key]; ok && key != "args" && !bytes.Equal(request[key], other) {
			return errors.New("job." + key)
		}
	}
	job, e := decodeRun(j)
	if e != nil || job.Binding != *b || job.Digest != v.Record.ManifestSHA256 || j.Version != x.Preview.Version {
		return errors.New("job.binding")
	}
	receipt, e := readJSON[jobs.Receipt](d.work, "jobs/"+id+"/receipt.json")
	if e != nil {
		return errors.New("receipt")
	}
	if e = j.CheckRunReceipt(x.RequestID, v.Record.RunID, v.RunSHA256(), receipt); e != nil {
		if errors.Is(e, jobs.ErrUnverified) {
			return errors.New("receipt")
		}
		return e
	}
	// The two saved receipts agree. Reconstruct the execution evidence
	// from the verified archive without entering the publication path.
	var codes []int
	for _, step := range v.Record.Steps {
		for _, stage := range step.Stages {
			if stage.ExitCode != nil {
				codes = append(codes, *stage.ExitCode)
			}
		}
	}
	if !slices.Equal(receipt.ExitCodes, codes) {
		return errors.New("receipt.exit_codes")
	}
	scripts := map[string]string{}
	for _, file := range v.Record.Files {
		if file.Role == "script" {
			scripts[file.Path] = file.SHA256
		}
	}
	if !maps.Equal(receipt.Scripts, scripts) {
		return errors.New("receipt.scripts")
	}
	use, e := readJSON[Reservation](d.work, b.use())
	want := Result{Run: v.Record.RunID, RunSHA256: v.RunSHA256(), Status: "succeeded"}
	if e != nil || use.Binding != *b || use.Result == nil || !use.Result.same(want) {
		return errors.New("authorization.use")
	}
	// Reapply the exact authorized changes in memory, including cleaning flags
	// and the lineage exception list. Never consult the original machine's root.
	p, base, e := d.checked(x.Proposal)
	if e != nil {
		return errors.New("proposal.base")
	}
	expected, _, e := base.derive(p)
	if e != nil || !reflect.DeepEqual(expected.Steps, v.Manifest.Steps) || !reflect.DeepEqual(expected.Files, v.Manifest.Files) {
		return errors.New("proposal.manifest")
	}
	return nil
}
