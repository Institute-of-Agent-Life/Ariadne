package contrast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

// BindPreview checks the proposal and the specific preview in the run binding.
func BindPreview(d *branch.Dispatcher, run, branchID string, x *baseline.Derivation) error {
	r := observation{Row: Row{Run: run, Branch: branchID, Derivation: x}}
	return r.bind(d)
}

// DecodeUnique preserves JSON numbers and rejects duplicate or shadowed fields.
func DecodeUnique(raw []byte, dst any) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	a, err := uniqueValue(dec, "$", reflect.TypeOf(dst))
	if err != nil {
		return nil, err
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("$ trailing JSON")
	}
	if err = json.Unmarshal(raw, dst); err != nil {
		return nil, err
	}
	return a, nil
}

// JSONDifferences compares trees returned by DecodeUnique, including extra fields.
func JSONDifferences(a, b any) []string {
	diff := []string{}
	compareJSON("$", a, b, &diff)
	return diff
}
