package baseline

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
	readOnly bool
	// simulated opens the runs of a simulation and no others.
	simulated bool
	runner
	beforePublish        func()
	afterLedger          func(final bool)
	beforeAcceptanceOpen func()
}

func Compare(dir string, diagnostics io.Writer) (*Comparison, error) {
	return (reviewer{}).compare(dir, diagnostics)
}

func Accept(dir, by, note string, diagnostics io.Writer) error {
	return (reviewer{}).accept(dir, by, note, diagnostics)
}

func AcceptCommand(dir, by, note string, out, stderr io.Writer) int {
	return (reviewer{}).acceptCommand(dir, by, note, out, stderr)
}

func (v reviewer) acceptCommand(dir, by, note string, out, stderr io.Writer) int {
	if err := v.accept(dir, by, note, stderr); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	fmt.Fprintln(out, "accepted", dir)
	return 0
}

func document(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func (r receipts) matchesAcceptance(raw []byte) bool {
	digest := hashBytes(raw)
	return r.intents[digest] && (r.accepted == "" || r.accepted == digest)
}

func (a *archive) checkAcceptance(c *Comparison, comparison []byte, publishing bool, beforeOpen func()) (bool, error) {
	raw, present, err := a.optional(acceptanceFile, beforeOpen)
	if !present {
		if err != nil || a.receipts.accepted != "" {
			return false, errAcceptance
		}
		return false, nil
	}
	// A concurrent publication can expose an empty file, then a change
	// of inode on first sync. Once a file has been observed, this attempt
	// cannot publish. Refresh both sources to determine why it lost.
	for retries := 0; err != nil || !a.receipts.matchesAcceptance(raw); retries++ {
		if retries == 2 || err != nil && !publishing && !errors.Is(err, errFileIdentity) {
			return false, errAcceptance
		}
		if err = a.readLedger(io.Discard); err != nil {
			return false, err
		}
		raw, err = readRegular(a.root, acceptanceFile)
		if err == nil && publishing && len(raw) == 0 && a.receipts.accepted == "" && len(a.receipts.intents) > 1 {
			return false, errAlreadyAccepted
		}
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

func (v reviewer) loadReview(dir string, diagnostics io.Writer) (*review, error) {
	a, err := openArchive(dir, diagnostics)
	if err != nil {
		return nil, err
	}
	if !v.readOnly && a.record.Derivation != nil {
		a.close()
		return nil, errDerived
	}
	if err = a.checkMark(v.simulated); err != nil {
		a.close()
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
	if v.afterLedger != nil {
		v.afterLedger(false)
	}
	accepted, err := a.checkAcceptance(result, data, false, v.beforeAcceptanceOpen)
	if err != nil {
		a.close()
		return nil, err
	}
	return &review{a, result, data, accepted}, nil
}

func (r *review) checkComparison() (bool, error) {
	existing, present, err := r.optional(comparisonFile, nil)
	if err != nil || present && !bytes.Equal(existing, r.data) {
		return false, errComparison
	}
	return present, nil
}

func (v reviewer) compare(dir string, diagnostics io.Writer) (*Comparison, error) {
	r, err := v.loadReview(dir, diagnostics)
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
	if err = r.checkPublished(r.record.RunID); err != nil {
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

var errAlreadyAccepted = errors.New("此運行已被採納，採納檔已存在")

// Recheck the pinned inputs to the comparison after publishing our intent.
// The same run hash and inventory bind the original calculation to these bytes.
func (v reviewer) revalidate(r *review, intent string) error {
	body, err := readRegular(r.root, "run.json")
	if err != nil {
		return err
	}
	if hashBytes(body) != r.runHash {
		return errors.New("核驗期間運行記錄已變動")
	}
	if err = r.verifyInventory(); err != nil {
		return err
	}
	if present, err := r.checkComparison(); err != nil || !present {
		return errComparison
	}
	if err = r.checkPublished(r.record.RunID); err != nil {
		return err
	}
	if err = errors.Join(r.readLedger(io.Discard), r.checkMark(false)); err != nil {
		return err
	}
	if v.afterLedger != nil {
		v.afterLedger(true)
	}
	if !r.receipts.intents[intent] {
		return errAcceptance
	}
	accepted, err := r.checkAcceptance(r.result, r.data, true, v.beforeAcceptanceOpen)
	if accepted {
		return errAlreadyAccepted
	}
	return err
}

func (v reviewer) accept(dir, by, note string, diagnostics io.Writer) error {
	r, err := v.loadReview(dir, diagnostics)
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
		return errAlreadyAccepted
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
	if err = r.checkPublished(r.record.RunID); err != nil {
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
	if err = v.revalidate(r, receipt.AcceptanceSHA256); err != nil {
		return err
	}
	dest := destination{Root: r.root, beforeCreate: v.beforeCreate}
	if err = dest.write(acceptanceFile, raw); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errAlreadyAccepted
		}
		return err
	}
	// A previous winner's file may have been removed before our O_EXCL.
	// Never remove the file we just created, even if completion is refused.
	err = errors.Join(r.readLedger(io.Discard), r.checkMark(false))
	if r.receipts.accepted != "" {
		return errors.New("此運行已有完成採納記錄，採納檔與回執不一致，需人工處理")
	}
	if err != nil {
		return err
	}
	if !r.receipts.intents[receipt.AcceptanceSHA256] {
		return errAcceptance
	}
	receipt.Type = "accepted"
	return v.appendReceipt(r.parent, ledger, receipt)
}
