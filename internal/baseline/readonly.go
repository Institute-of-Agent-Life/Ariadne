package baseline

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"
)

// VerifiedRun holds the same read-only review used before Compare publishes.
// Close it after reading the required evidence. No source files are consulted.
type VerifiedRun struct {
	review          *review
	Record          Record
	Manifest        Manifest
	Estimate, SE, N Reading
	Sample          SampleDetails
}

func OpenVerified(dir string) (*VerifiedRun, error) {
	return openWith(reviewer{readOnly: true}, dir)
}

// OpenSimulated is OpenVerified for the runs of a simulation, which every other
// reader refuses.
func OpenSimulated(dir string) (*VerifiedRun, error) {
	return openWith(reviewer{readOnly: true, simulated: true}, dir)
}

func openWith(v reviewer, dir string) (*VerifiedRun, error) {
	r, err := v.loadReview(dir, io.Discard)
	if err != nil {
		return nil, err
	}
	return verified(r)
}

// OpenPartial is OpenVerified for a copy without some registered inputs.
// withheld maps their paths in the run directory to digests. Only an input that
// the inventory lists with the same digest may be absent. A file that is there is
// checked as usual. The second result names the absent files.
func OpenPartial(dir string, withheld map[string]string) (*VerifiedRun, []string, error) {
	base, id := filepath.Split(filepath.Clean(dir))
	parent, err := os.OpenRoot(filepath.Clean(base))
	if err != nil {
		return nil, nil, err
	}
	a := &archive{parent: parent}
	absent, err := a.verifyPartial(id, withheld)
	if err == nil {
		err = a.checkMark(false)
	}
	if err != nil {
		a.close()
		return nil, nil, err
	}
	r := &review{archive: a}
	if r.result, err = a.recompute(); err == nil {
		r.data, err = document(r.result)
	}
	if err == nil {
		r.accepted, err = a.checkAcceptance(r.result, r.data, false, nil)
	}
	if err != nil {
		a.close()
		return nil, nil, err
	}
	v, err := verified(r)
	return v, absent, err
}

func (a *archive) verifyPartial(id string, withheld map[string]string) ([]string, error) {
	var err error
	if a.root, err = a.parent.OpenRoot(id); err != nil {
		return nil, err
	}
	if err = a.checkPublished(id); err != nil {
		return nil, err
	}
	body, err := readRegular(a.root, "run.json")
	if err != nil {
		return nil, err
	}
	r := &a.record
	if err = json.Unmarshal(body, r); err != nil {
		return nil, err
	}
	if r.Schema != "ariadne.run/v1" || r.RunID != id {
		return nil, errors.New("運行目錄名稱或記錄格式不符")
	}
	a.runHash, a.marks = hashBytes(body), marks(body)
	if err = a.readLedger(io.Discard); err != nil {
		return nil, err
	}
	inputs := map[string]string{}
	for _, f := range r.Files {
		if f.Role == "input" {
			inputs["evidence/files/"+f.Path] = f.SHA256
		}
	}
	var absent []string
	for p, digest := range withheld {
		if digest == "" || inputs[p] != digest || !slices.Contains(r.Inventory, Entry{p, digest}) {
			return nil, fmt.Errorf("不是清冊登記的輸入 %s", p)
		}
		if _, err = a.root.Lstat(p); errors.Is(err, os.ErrNotExist) {
			absent = append(absent, p)
		} else if err != nil {
			return nil, err
		}
	}
	slices.Sort(absent)
	all := r.Inventory
	r.Inventory = slices.DeleteFunc(slices.Clone(all), func(x Entry) bool { return slices.Contains(absent, x.Path) })
	err = a.verifyInventory()
	r.Inventory = all
	return absent, err
}

func verified(r *review) (*VerifiedRun, error) {
	if _, err := r.checkComparison(); err != nil {
		r.close()
		return nil, err
	}
	v := &VerifiedRun{review: r, Record: r.record}
	if r.record.Status == "refused" {
		return v, nil
	}
	b, err := r.evidence("manifest.json")
	if err == nil {
		v.Manifest, _, err = decode(b)
	}
	if err == nil {
		if p := validate(&v.Manifest, nil); p != nil {
			err = errors.New(p.Reason)
		}
	}
	if err != nil {
		r.close()
		return nil, err
	}
	if d := r.result.NumericDetails; d != nil {
		v.Estimate, v.SE, v.N = d.Estimate.Run, d.SE.Run, d.N.Run
		v.Sample = r.result.MembershipDetails.Run
	}
	return v, nil
}
func (v *VerifiedRun) RunSHA256() string                    { return v.review.runHash }
func (v *VerifiedRun) Close()                               { v.review.close() }
func (v *VerifiedRun) Evidence(name string) ([]byte, error) { return v.review.evidence(name) }

// CSV uses the sample reader's byte-preserving newline handling. A nil reader
// with no I/O error means the verified bytes are not valid UTF-8 CSV.
func (v *VerifiedRun) CSV(name string) (*csv.Reader, error) {
	b, err := v.Evidence(name)
	if err != nil || !utf8.Valid(b) {
		return nil, err
	}
	return sampleCSV(b), nil
}

// WithinTolerance compares decimal readings using the exact P01 metric.
func WithinTolerance(a, b, tol string) (bool, error) {
	left, right, limit := decimal(a), decimal(b), decimal(tol)
	if left == nil || right == nil || limit == nil || limit.Sign() < 0 {
		return false, errors.New("invalid decimal or tolerance")
	}
	return difference(left, right).Cmp(limit) <= 0, nil
}
