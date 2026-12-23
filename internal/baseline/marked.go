package baseline

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"unicode"
)

const maxRecord = 64 << 20

const simulationMark = "simulated"

// marks lists the names at the top level of a JSON text that read as the mark of
// a simulation, as they are written. It looks at the names alone: a null, a
// second one or an odd spelling is a mark as well, though a decoder may drop it.
func marks(text []byte) []string {
	var found []string
	for name := range topLevel(text) {
		if strings.EqualFold(strings.Map(shown, name), simulationMark) {
			found = append(found, name)
		}
	}
	return found
}

// topLevel goes through the top level of a JSON text without giving the values a
// type. A text that breaks off is read up to there, and its last value is empty.
func topLevel(text []byte) iter.Seq2[string, json.RawMessage] {
	return func(yield func(string, json.RawMessage) bool) {
		d := json.NewDecoder(bytes.NewReader(text))
		if t, err := d.Token(); err != nil || t != json.Delim('{') {
			return
		}
		for d.More() {
			t, err := d.Token()
			name, ok := t.(string)
			if err != nil || !ok {
				return
			}
			var value json.RawMessage
			err = d.Decode(&value)
			if !yield(name, value) || err != nil {
				return
			}
		}
	}
}

// about reports whether a line of the ledger names a run.
func about(line []byte, id string) bool {
	for name, value := range topLevel(line) {
		var s string
		if strings.EqualFold(name, "run_id") && json.Unmarshal(value, &s) == nil && s == id {
			return true
		}
	}
	return false
}

// shown drops the characters that nobody sees.
func shown(r rune) rune {
	if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
		return -1
	}
	return r
}

// checkMark separates the runs of a simulation from all others. A mark in any of
// the manifest, the record and the receipt makes a run a simulation. To be read as
// one, it has to carry the same mark in all three. The files are read again each
// time, so whatever is published on the ground of a run asks here just before.
func (a *archive) checkMark() error {
	record, err := readRegular(a.root, "run.json")
	manifest, unread := readRegular(a.root, "manifest.json")
	err = errors.Join(err, unread, a.readLedger(io.Discard))
	if err == nil && (hashBytes(record) != a.runHash || hashBytes(manifest) != a.record.ManifestSHA256) {
		err = errors.New("核驗期間運行記錄或清單已變動")
	}
	// A mark counts whatever else is wrong with its file.
	places := [][]string{marks(manifest), marks(record), a.receipts.marks}
	if !a.simulated {
		for _, found := range places {
			if len(found) > 0 {
				return errors.Join(ErrSimulated, err)
			}
		}
		return err
	}
	if err != nil {
		return err
	}
	for _, found := range places {
		if len(found) != 1 || found[0] != simulationMark {
			return errors.New("模拟标记在清单、运行记录与回执中缺失或不明确")
		}
	}
	m, _, err := decode(manifest)
	if err != nil || m.Simulated == nil || !reflect.DeepEqual(m.Simulated, a.record.Simulated) {
		return errors.New("模拟标记在清单与运行记录中不一致")
	}
	return nil
}

// Marked reports whether a run belongs to a simulation. It does not verify the
// archive, and what it cannot read clearly counts as marked.
func Marked(dir string) bool {
	base, id := filepath.Split(filepath.Clean(dir))
	parent, err := os.OpenRoot(filepath.Clean(base))
	if err != nil {
		return true
	}
	defer parent.Close()
	root, err := parent.OpenRoot(id)
	if err != nil {
		return true
	}
	defer root.Close()
	for _, name := range []string{"manifest.json", "run.json"} {
		if !unmarked(root, name) {
			return true
		}
	}
	ledger, err := openLedger(parent, false)
	if err != nil {
		return true
	}
	defer ledger.Close()
	receipts, err := readReceipts(ledger, id, nil)
	return err != nil || len(receipts.marks) > 0
}

func unmarked(root *os.Root, name string) bool {
	f, info, err := openRegular(root, name)
	if err != nil {
		return false
	}
	defer f.Close()
	if info.Size() > maxRecord {
		return false
	}
	b, err := io.ReadAll(f)
	var fields map[string]json.RawMessage
	return err == nil && json.Unmarshal(b, &fields) == nil && fields != nil && len(marks(b)) == 0
}
