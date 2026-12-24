package studydecl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// DecodeUnique preserves JSON numbers and rejects duplicate or shadowed fields.
func DecodeUnique(raw []byte, dst any) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	a, err := Tree(dec, reflect.TypeOf(dst))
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

// Tree reads one value as DecodeUnique does and only looks at the names of shape.
func Tree(d *json.Decoder, shape reflect.Type) (any, error) { return uniqueValue(d, "$", shape) }

// Read tokens before decoding bindings: encoding/json otherwise merges
// duplicate object members. Decode names first so escaped spellings match.
func uniqueValue(d *json.Decoder, path string, typ reflect.Type) (any, error) {
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	if typ != nil && typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch tok {
	case json.Delim('{'):
		// Only struct fields have canonical spellings. Map keys are data.
		// VisibleFields includes the embedded sweep entry, item and result.
		fields := map[string]reflect.Type{}
		if typ != nil && typ.Kind() == reflect.Struct {
			for _, f := range reflect.VisibleFields(typ) {
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if name != "" && name != "-" {
					fields[name] = f.Type
				}
			}
		}
		obj := map[string]any{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return nil, err
			}
			key := k.(string)
			field := path + "." + key
			if _, exists := obj[key]; exists {
				return nil, fmt.Errorf("%s 重複欄位", field)
			}
			child := fields[key]
			if typ != nil && typ.Kind() == reflect.Map {
				child = typ.Elem()
			}
			if child == nil {
				for name := range fields {
					if strings.EqualFold(key, name) {
						return nil, fmt.Errorf("%s 欄位大小寫不符，應為 %s.%s", field, path, name)
					}
				}
			}
			obj[key], err = uniqueValue(d, field, child)
			if err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return obj, err
	case json.Delim('['):
		var elem reflect.Type
		if typ != nil && typ.Kind() == reflect.Slice {
			elem = typ.Elem()
		}
		arr := []any{}
		for d.More() {
			v, err := uniqueValue(d, fmt.Sprintf("%s[%d]", path, len(arr)), elem)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		_, err = d.Token()
		return arr, err
	}
	return tok, nil
}
