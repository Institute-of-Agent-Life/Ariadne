package contrast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

// Verify compares the complete JSON, including omitted, extra and mistyped fields.
// Evidence roots come from the caller, never from the table.
func Verify(runs, workspace string, raw []byte) ([]string, error) {
	return newReader().verify(runs, workspace, raw)
}
func (src reader) verify(runs, workspace string, raw []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	a, err := studydecl.Tree(dec, reflect.TypeFor[Table]())
	if err != nil {
		return nil, err
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("對照表含多餘內容")
	}
	var header bindings
	if err := json.Unmarshal(raw, &header); err != nil {
		return nil, err
	}
	if differences := src.preflight(runs, workspace, header); len(differences) > 0 {
		return differences, nil
	}
	table, e := src.generate(runs, workspace, header.Request)
	if e != nil {
		return []string{"evidence: " + e.Error()}, nil
	}
	encoded, e := json.Marshal(table)
	if e != nil {
		return nil, e
	}
	var b any
	d := json.NewDecoder(bytes.NewReader(encoded))
	d.UseNumber()
	if e = d.Decode(&b); e != nil {
		return nil, e
	}
	diff := []string{}
	compareJSON("$", a, b, &diff)
	return diff, nil
}
func compareJSON(path string, a, b any, diff *[]string) {
	switch x := a.(type) {
	case map[string]any:
		if y, ok := b.(map[string]any); ok {
			keys := maps.Clone(x)
			maps.Copy(keys, y)
			for _, k := range slices.Sorted(maps.Keys(keys)) {
				u, hasU := x[k]
				v, hasV := y[k]
				field := path + "." + k
				if hasU != hasV {
					*diff = append(*diff, field)
					continue
				}
				compareJSON(field, u, v, diff)
			}
			return
		}
	case []any:
		if y, ok := b.([]any); ok {
			if len(x) != len(y) {
				*diff = append(*diff, path+".length")
			}
			for i := 0; i < min(len(x), len(y)); i++ {
				compareJSON(fmt.Sprintf("%s[%d]", path, i), x[i], y[i], diff)
			}
			return
		}
	}
	if !reflect.DeepEqual(a, b) {
		*diff = append(*diff, path)
	}
}
