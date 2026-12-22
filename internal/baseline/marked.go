package baseline

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const maxRecord = 64 << 20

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
	return err != nil || receipts.run.Simulated != nil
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
	if err != nil || json.Unmarshal(b, &fields) != nil || fields == nil {
		return false
	}
	for key := range fields {
		letters := strings.Map(func(r rune) rune {
			if !unicode.IsLetter(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, key)
		if letters == "simulated" {
			return false
		}
	}
	return true
}
