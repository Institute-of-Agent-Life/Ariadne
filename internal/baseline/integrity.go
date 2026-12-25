package baseline

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

const (
	comparisonFile = "comparison.json"
	acceptanceFile = "acceptance.json"
)

var (
	errComparison = errors.New("比較記錄與重算不符，需人工處理")
	errAcceptance = errors.New("採納記錄遺失或不一致，需人工處理")
)

type acceptanceReceipt struct {
	Type             string `json:"type"`
	RunID            string `json:"run_id"`
	AcceptanceSHA256 string `json:"acceptance_sha256"`
}

type receipts struct {
	run      runReceipt
	intents  map[string]bool
	accepted string
	marks    []string
}

func readReceipts(f io.Reader, id string, diagnostics io.Writer) (receipts, error) {
	result := receipts{intents: map[string]bool{}}
	bad := 0
	defer func() {
		if bad > 0 && diagnostics != nil {
			fmt.Fprintf(diagnostics, "回執略過 %d 行無法解析的記錄。\n", bad)
		}
	}()
	reader := bufio.NewReader(f)
	var first, completion []byte
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return result, err
		}
		if len(line) == 0 {
			break
		}
		line = bytes.TrimSuffix(line, []byte{'\n'})
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		// The marks come first. A line that cannot be decoded is passed over, but
		// not when it says that this run is a simulation.
		if found := marks(line); len(found) > 0 && !bytes.Equal(first, line) && about(line, id) {
			result.marks = append(result.marks, found...)
		}
		var entry struct {
			runReceipt
			AcceptanceSHA256 string `json:"acceptance_sha256"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.RunID == "" || entry.Type == "" {
			bad++
			continue
		}
		if entry.RunID != id {
			continue
		}
		switch entry.Type {
		case "run":
			if first != nil && !bytes.Equal(first, line) {
				return result, errors.New("同一運行有互相矛盾的回執")
			}
			first = line
			result.run = entry.runReceipt
		case "accept_intent":
			result.intents[entry.AcceptanceSHA256] = true
		case "accepted":
			if !hashPattern.MatchString(entry.AcceptanceSHA256) || completion != nil && !bytes.Equal(completion, line) {
				return result, errAcceptance
			}
			completion = line
			result.accepted = entry.AcceptanceSHA256
		}
	}
	if first == nil {
		return result, errors.New("找不到運行回執")
	}
	return result, nil
}

// Receipts is what the file beside the runs says at one moment. The verification of
// every run rests on it, and on nothing else outside the folder of the run.
type Receipts struct {
	SHA256 string
	data   []byte
	err    error
}

// ReadReceipts opens the file in the same way as a verification.
func ReadReceipts(runs string) *Receipts {
	out := &Receipts{}
	var root *os.Root
	if root, out.err = os.OpenRoot(runs); out.err != nil {
		return out
	}
	defer root.Close()
	f, err := openLedger(root, false)
	if err != nil {
		out.err = err
		return out
	}
	defer f.Close()
	if out.data, out.err = io.ReadAll(f); out.err == nil {
		out.SHA256 = hashBytes(out.data)
	}
	return out
}

// Of is a digest of all that a verification takes from the file about one run. While
// it and the folder of the run are the same, so is the outcome.
func (r *Receipts) Of(id string) string {
	x, err := receipts{}, r.err
	if err == nil {
		x, err = readReceipts(bytes.NewReader(r.data), id, nil)
	}
	// The text of a receipt is the same without scripts and with none in the list,
	// and the verification tells them apart.
	said := []any{x.run, x.run.Scripts == nil, x.intents, x.accepted, x.marks, fmt.Sprint(err)}
	raw, err := json.Marshal(said)
	if err != nil {
		return ""
	}
	return hashBytes(raw)
}

// All comparisons, including the one performed by accept, use this same
// anchored view. No source path from Record.Root is opened.
type archive struct {
	parent, root *os.Root
	ledgerInfo   os.FileInfo
	receipts     receipts
	record       Record
	runHash      string
	simulated    bool // it was opened as the run of a simulation
	inventory    map[string]string
	absent       []string // left out of this copy
	partial      bool     // whether the comparison needed one of them
}

func readRegular(root *os.Root, name string) ([]byte, error) {
	f, _, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func (a *archive) close() {
	if a.root != nil {
		a.root.Close()
	}
	a.parent.Close()
}

func openArchive(dir string, diagnostics io.Writer) (*archive, error) {
	base, id := filepath.Split(strings.TrimRight(dir, "/"))
	if id == "" || id == "." || id == ".." || strings.HasPrefix(id, ".tmp-") {
		return nil, errors.New("無效或尚未發布的運行目錄")
	}
	if base == "" {
		base = "."
	}
	parent, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	a := &archive{parent: parent}
	if err = a.verify(id, diagnostics); err != nil {
		a.close()
		return nil, err
	}
	return a, nil
}

// Lookup and SameFile alone cannot distinguish case aliases on some volumes.
func (a *archive) checkPublished(id string) error {
	parent, err := a.parent.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	for {
		names, err := parent.Readdirnames(128)
		for _, name := range names {
			if name == id {
				return checkDirectory(a.parent, id, a.root)
			}
		}
		if err == io.EOF {
			return errors.New("運行目錄名稱不符")
		}
		if err != nil {
			return err
		}
	}
}

func (a *archive) verify(id string, diagnostics io.Writer) error {
	var err error
	a.root, err = a.parent.OpenRoot(id)
	if err != nil {
		return err
	}
	if err = a.checkPublished(id); err != nil {
		return err
	}
	body, err := readRegular(a.root, "run.json")
	if err != nil {
		return err
	}
	r := &a.record
	if err = json.Unmarshal(body, r); err != nil {
		return err
	}
	if r.Schema != "ariadne.run/v1" || r.RunID != id {
		return errors.New("運行目錄名稱或記錄格式不符")
	}
	a.runHash = hashBytes(body)
	if err = a.readLedger(diagnostics); err != nil {
		return err
	}
	return a.verifyInventory()
}

func (a *archive) readLedger(diagnostics io.Writer) error {
	ledger, err := openLedger(a.parent, false)
	if err != nil {
		return err
	}
	defer ledger.Close()
	info, err := ledger.Stat()
	if err != nil {
		return err
	}
	if a.ledgerInfo != nil && !os.SameFile(a.ledgerInfo, info) {
		return errors.New("核驗期間回執檔已被替換")
	}
	a.ledgerInfo = info
	r := &a.record
	id := r.RunID
	a.receipts, err = readReceipts(ledger, id, diagnostics)
	if err != nil {
		return err
	}
	expected := r.receipt(a.runHash)
	// P01/P03 receipts predate script hashes and supervised stage identities.
	if a.receipts.run.Scripts == nil && r.Derivation != nil && r.Derivation.CodeChange == nil {
		for _, step := range r.Steps {
			for _, stage := range step.Stages {
				if stage.PID != 0 {
					return errors.New("監管運行回執缺少腳本摘要")
				}
			}
		}
		expected.Scripts = nil
	}
	if !reflect.DeepEqual(a.receipts.run, expected) {
		return errors.New("運行記錄與回執不符")
	}

	return nil
}

func (a *archive) verifyInventory() error {
	r := &a.record
	a.inventory = make(map[string]string, len(r.Inventory))
	for _, entry := range r.Inventory {
		p := entry.Path
		if _, exists := a.inventory[p]; exists || p == "run.json" || p == comparisonFile || p == acceptanceFile || !hashPattern.MatchString(entry.SHA256) {
			return fmt.Errorf("無效的清冊項目 %q", p)
		}
		snap, _, err := transfer(a.root, p, nil, "")
		if err != nil {
			return fmt.Errorf("無法核對 %s: %w", p, err)
		}
		if snap.SHA256 != entry.SHA256 {
			return fmt.Errorf("清冊雜湊不符 %s", p)
		}
		a.inventory[p] = snap.SHA256
	}
	if digest := a.inventory["manifest.json"]; digest == "" || digest != r.ManifestSHA256 {
		return errors.New("清單雜湊不符")
	}
	// Directories have no file digest. Run records these anomalies in
	// evidence_changed and inventories their individual files as usual.
	dirs := make(map[string]bool)
	for _, ch := range r.EvidenceChanged {
		if ch.Error == errMetadataDir.Error() {
			dirs[ch.Path] = true
		}
	}
	var err error
	walkFiles(a.root, func(p string, walkErr error) {
		if err != nil {
			return
		}
		if walkErr == errMetadataDir {
			if !dirs[p] {
				err = fmt.Errorf("清冊以外的檔案 %s", p)
			}
			delete(dirs, p)
			return
		}
		if walkErr != nil {
			err = walkErr
			return
		}
		if p != "run.json" && p != comparisonFile && p != acceptanceFile && a.inventory[p] == "" {
			err = fmt.Errorf("清冊以外的檔案 %s", p)
		}
	})
	if err != nil {
		return err
	}
	for _, ch := range r.EvidenceChanged {
		if dirs[ch.Path] {
			return fmt.Errorf("已記錄的異常目錄遺失 %s", ch.Path)
		}
	}
	return nil
}

// A file already reported lost by run is different from an inventory
// entry removed after publication. verify has rejected the latter.
func (a *archive) lost(p string) bool {
	if slices.Contains(a.absent, p) {
		a.partial = true
		return true
	}
	if a.inventory[p] == "" {
		for _, ch := range a.record.EvidenceChanged {
			if ch.Path == p {
				return true
			}
		}
	}
	return false
}

// Recheck the bytes actually used for extraction, even if inventory was
// already verified. Large registered inputs need only the streaming check.
func (a *archive) evidence(p string) ([]byte, error) {
	digest, ok := a.inventory[p]
	if !ok {
		return nil, fmt.Errorf("清冊未登記 %s", p)
	}
	b, err := readRegular(a.root, p)
	if err != nil {
		return nil, err
	}
	if hashBytes(b) != digest {
		return nil, fmt.Errorf("核驗期間檔案已變動 %s", p)
	}
	return b, nil
}

func (a *archive) optional(name string, beforeOpen func()) ([]byte, bool, error) {
	if _, err := a.root.Lstat(name); errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	f, _, err := openRegularChecked(a.root, name, beforeOpen)
	if err != nil {
		return nil, true, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	return b, true, err
}
