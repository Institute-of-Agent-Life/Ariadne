// Package specdiff generates and replays read-only comparisons of verified runs.
package specdiff

import (
	"os"
	"path/filepath"
	"reflect"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type Error = estmodel.Error

func fail(code string, paths ...string) error { return &Error{Code: code, Fields: paths} }

// VerifyDerived checks the exact P03 preview, debit, request, and P04 completion.
func VerifyDerived(runs, workspace, run string) error {
	v, e := estmodel.Archive(runs, run)
	if e != nil {
		return e
	}
	defer v.Close()
	var paths *lineage.Run
	if v.Record.Derivation != nil {
		paths = lineage.Open(filepath.Join(runs, run))
	}
	return verifyDerived(runs, workspace, v, paths)
}
func verifyDerived(runs, work string, v *baseline.VerifiedRun, paths *lineage.Run) error {
	if work == "" {
		return fail("workspace_required", "workspace")
	}
	bad := func(field string) error { return fail("unverified_derivation", field) }
	if info, e := os.Lstat(work); e != nil || !info.IsDir() {
		return bad("workspace")
	}
	d, e := branch.Open(runs, work)
	if e != nil {
		return bad("workspace")
	}
	defer d.Close()
	id := v.Record.RunID
	if d.CheckIsolation(id) != nil {
		return bad("quarantine")
	}
	x := v.Record.Derivation
	if !reflect.DeepEqual(x, v.Manifest.Derivation) {
		return bad("derivation")
	}
	if x == nil {
		return nil
	}
	if paths == nil || paths.Declaration == nil || contrast.BindPreview(d, id, paths.Declaration.Branch.ID, x) != nil {
		return bad("proposal.preview")
	}
	if e = d.CheckDerivation(v); e != nil {
		return bad(e.Error())
	}
	return nil
}
