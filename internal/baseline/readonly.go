package baseline

import (
	"encoding/csv"
	"errors"
	"io"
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
	r, err := (reviewer{readOnly: true}).loadReview(dir, io.Discard)
	if err != nil {
		return nil, err
	}
	if _, err = r.checkComparison(); err != nil {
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
