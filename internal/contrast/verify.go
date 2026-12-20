package contrast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// Verify compares the complete JSON, including omitted, extra and mistyped fields.
// Evidence roots come from the caller, never from the table.
func Verify(runs, workspace string, raw []byte) ([]string, error) {
	var header struct {
		Request Request `json:"request"`
	}
	if err := json.Unmarshal(raw, &header); err != nil {
		return nil, err
	}
	table, e := Generate(runs, workspace, header.Request)
	if e != nil {
		return []string{"evidence: " + e.Error()}, nil
	}
	encoded, e := json.Marshal(table)
	if e != nil {
		return nil, e
	}
	var a, b any
	for _, x := range []struct {
		data []byte
		dest *any
	}{{raw, &a}, {encoded, &b}} {
		d := json.NewDecoder(bytes.NewReader(x.data))
		d.UseNumber()
		if e = d.Decode(x.dest); e != nil {
			return nil, e
		}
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
