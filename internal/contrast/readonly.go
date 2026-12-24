package contrast

import (
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

// BindPreview checks the proposal and the specific preview in the run binding.
func BindPreview(d *branch.Dispatcher, run, branchID string, x *baseline.Derivation) error {
	r := observation{Row: Row{Run: run, Branch: branchID, Derivation: x}}
	return r.bind(d)
}

// DecodeUnique preserves JSON numbers and rejects duplicate or shadowed fields.
func DecodeUnique(raw []byte, dst any) (any, error) { return studydecl.DecodeUnique(raw, dst) }

// JSONDifferences compares trees returned by DecodeUnique, including extra fields.
func JSONDifferences(a, b any) []string {
	diff := []string{}
	compareJSON("$", a, b, &diff)
	return diff
}
