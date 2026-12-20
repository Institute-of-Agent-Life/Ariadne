package baseline

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type Acceptance struct {
	By               string   `json:"by"`
	Note             string   `json:"note"`
	At               string   `json:"at"`
	RunJSONSHA256    string   `json:"run_json_sha256"`
	ManifestSHA256   string   `json:"manifest_sha256"`
	ComparisonSHA256 string   `json:"comparison_sha256"`
	Reproduced       bool     `json:"reproduced"`
	Gaps             []string `json:"gaps"`
}

type reviewer struct {
	runner
	beforePublish func()
}

func Compare(dir string, diagnostics io.Writer) (*Comparison, error) {
	return (reviewer{}).compare(dir, diagnostics)
}

func Accept(dir, by, note string, diagnostics io.Writer) error {
	return (reviewer{}).accept(dir, by, note, diagnostics)
}

func document(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func (a *archive) checkAcceptance(c *Comparison, comparison []byte) (bool, error) {
	raw, present, err := a.optional(acceptanceFile)
	if err != nil || !present && a.receipts.accepted != "" {
		return false, errAcceptance
	}
	if !present {
		return false, nil
	}
	digest := hashBytes(raw)
	if !a.receipts.intents[digest] || a.receipts.accepted != "" && a.receipts.accepted != digest {
		return false, errAcceptance
	}
	var record Acceptance
	// A note may contain Unicode line separators, unlike manifest strings.
	// Check field presence independently of zero values such as false.
	var fields map[string]json.RawMessage
	if !utf8.Valid(raw) || !validSurrogates(raw) || json.Unmarshal(raw, &fields) != nil {
		return false, errAcceptance
	}
	for _, name := range []string{"by", "note", "at", "run_json_sha256", "manifest_sha256", "comparison_sha256", "reproduced", "gaps"} {
		if value, ok := fields[name]; !ok || string(value) == "null" {
			return false, errAcceptance
		}
	}
	if json.Unmarshal(raw, &record) != nil || record.Gaps == nil || record.RunJSONSHA256 != c.RunJSONSHA256 ||
		record.ManifestSHA256 != c.ManifestSHA256 || record.ComparisonSHA256 != hashBytes(comparison) ||
		record.Reproduced != c.Reproduced || !slices.Equal(record.Gaps, c.Gaps) || strings.TrimSpace(record.By) == "" ||
		!record.Reproduced && strings.TrimSpace(record.Note) == "" {
		return false, errAcceptance
	}
	if _, err := time.Parse(time.RFC3339Nano, record.At); err != nil {
		return false, errAcceptance
	}
	return true, nil
}

type review struct {
	*archive
	result   *Comparison
	data     []byte
	accepted bool
}

func loadReview(dir string, diagnostics io.Writer) (*review, error) {
	a, err := openArchive(dir, diagnostics)
	if err != nil {
		return nil, err
	}
	result, err := a.recompute()
	if err != nil {
		a.close()
		return nil, err
	}
	data, err := document(result)
	if err != nil {
		a.close()
		return nil, err
	}
	accepted, err := a.checkAcceptance(result, data)
	if err != nil {
		a.close()
		return nil, err
	}
	return &review{a, result, data, accepted}, nil
}

func (r *review) checkComparison() (bool, error) {
	existing, present, err := r.optional(comparisonFile)
	if err != nil || present && !bytes.Equal(existing, r.data) {
		return false, errComparison
	}
	return present, nil
}

func (v reviewer) compare(dir string, diagnostics io.Writer) (*Comparison, error) {
	r, err := loadReview(dir, diagnostics)
	if err != nil {
		return nil, err
	}
	defer r.close()
	if present, err := r.checkComparison(); err != nil {
		return nil, err
	} else if present {
		return r.result, nil
	}
	if v.beforePublish != nil {
		v.beforePublish()
	}
	if err = checkDirectory(r.parent, r.record.RunID, r.root); err != nil {
		return nil, err
	}
	dest := destination{Root: r.root}
	// Only the exclusive creator may write, including when a concurrent
	// comparison has been accepted since this review was computed.
	if err = dest.write(comparisonFile, r.data); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if present, err := r.checkComparison(); err != nil || !present {
			return nil, errComparison
		}
	}
	return r.result, nil
}

func (v reviewer) accept(dir, by, note string, diagnostics io.Writer) error {
	r, err := loadReview(dir, diagnostics)
	if err != nil {
		return err
	}
	defer r.close()
	present, err := r.checkComparison()
	if err != nil {
		return err
	}
	if !present {
		return errors.New("尚無比較記錄，請先執行 baseline compare")
	}
	if r.accepted {
		return errors.New("此運行已採納")
	}
	if strings.TrimSpace(by) == "" {
		return errors.New("請用 -by 填寫採納人")
	}
	c := r.result
	if !c.Reproduced && strings.TrimSpace(note) == "" {
		return errors.New("尚未復現，請用 -note 說明採納原因")
	}
	record := Acceptance{By: by, Note: note, At: stamp(), RunJSONSHA256: c.RunJSONSHA256, ManifestSHA256: c.ManifestSHA256, ComparisonSHA256: hashBytes(r.data), Reproduced: c.Reproduced, Gaps: c.Gaps}
	raw, err := document(record)
	if err != nil {
		return err
	}
	if err = checkDirectory(r.parent, r.record.RunID, r.root); err != nil {
		return err
	}
	ledger, err := openLedger(r.parent, true)
	if err != nil {
		return err
	}
	defer ledger.Close()
	info, err := ledger.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, r.ledgerInfo) {
		return errors.New("核驗期間回執檔已被替換")
	}
	receipt := acceptanceReceipt{"accept_intent", r.record.RunID, hashBytes(raw)}
	if err = v.appendReceipt(r.parent, ledger, receipt); err != nil {
		return err
	}
	dest := destination{Root: r.root}
	if err = dest.write(acceptanceFile, raw); err != nil {
		return err
	}
	receipt.Type = "accepted"
	return v.appendReceipt(r.parent, ledger, receipt)
}
