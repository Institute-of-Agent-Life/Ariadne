package baseline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Walk the JSON tokens against the manifest types. encoding/json alone
// accepts duplicate keys, case-insensitive field names and null scalars.
func readValue(d *json.Decoder, t reflect.Type, at string) (any, error) {
	v, e := d.Token()
	if e != nil {
		return nil, fmt.Errorf("%s: %w", at, e)
	}
	if v == nil {
		switch t.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice:
			return nil, nil
		}
		return nil, fmt.Errorf("%s: unexpected null", at)
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct, reflect.Map:
		if v != json.Delim('{') {
			break
		}
		fields := map[string]reflect.Type{}
		if t.Kind() == reflect.Struct {
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				fields[key] = f.Type
			}
		}
		obj := map[string]any{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", at, err)
			}
			key, ok := token.(string)
			if !ok || strings.ContainsAny(key, "\u2028\u2029") {
				return nil, fmt.Errorf("%s: invalid key", at)
			}
			child := at + "." + key
			if _, exists := obj[key]; exists {
				return nil, fmt.Errorf("%s: duplicate key", child)
			}
			sub := fields[key]
			if t.Kind() == reflect.Map {
				sub = t.Elem()
			}
			if sub == nil {
				return nil, fmt.Errorf("%s: unknown field", child)
			}
			obj[key], err = readValue(d, sub, child)
			if err != nil {
				return nil, err
			}
		}
		if _, err := d.Token(); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if t.Kind() == reflect.Struct {
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				rule := f.Tag.Get("manifest")
				if rule == "optional" || rule != "" && rule != obj["kind"] {
					continue
				}
				key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if _, present := obj[key]; !present {
					return nil, fmt.Errorf("%s.%s: missing field", at, key)
				}
			}
		}
		return obj, nil
	case reflect.Slice:
		if v != json.Delim('[') {
			break
		}
		list := []any{}
		for d.More() {
			item, err := readValue(d, t.Elem(), fmt.Sprintf("%s[%d]", at, len(list)))
			if err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		if _, err := d.Token(); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		return list, nil
	case reflect.Int:
		if n, ok := v.(json.Number); ok {
			if i, err := strconv.Atoi(string(n)); err == nil {
				return i, nil
			}
		}
	case reflect.String:
		if s, ok := v.(string); ok && !strings.ContainsAny(s, "\u2028\u2029") {
			return s, nil
		}
	case reflect.Bool:
		if b, ok := v.(bool); ok {
			return b, nil
		}
	}
	return nil, fmt.Errorf("%s: invalid %s", at, t)
}

// The default decoder silently substitutes U+FFFD for unpaired surrogate
// escapes. Substitution would change the value used for confirmation.
func validSurrogates(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		i++
		if i+5 > len(b) || b[i] != 'u' {
			continue
		}
		r, err := strconv.ParseUint(string(b[i+1:i+5]), 16, 16)
		if err != nil || r < 0xd800 || r > 0xdfff {
			continue
		}
		if r >= 0xdc00 || i+11 > len(b) || string(b[i+5:i+7]) != "\\u" {
			return false
		}
		low, err := strconv.ParseUint(string(b[i+7:i+11]), 16, 16)
		if err != nil || low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 10
	}
	return true
}

func decode(b []byte) (Manifest, string, error) {
	var m Manifest
	if !utf8.Valid(b) {
		return m, "", fmt.Errorf("$: invalid UTF-8")
	}
	if !validSurrogates(b) {
		return m, "", fmt.Errorf("$: invalid Unicode surrogate pair")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	value, err := readValue(d, reflect.TypeOf(m), "$")
	if err != nil {
		return m, "", err
	}
	if _, err = d.Token(); err != io.EOF {
		return m, "", fmt.Errorf("$: trailing JSON")
	}
	if err = json.Unmarshal(b, &m); err != nil {
		return m, "", err
	}
	raw := value.(map[string]any)
	selected := map[string]any{}
	for _, k := range []string{"target", "spec", "tolerance", "extract"} {
		selected[k] = raw[k]
	}
	// Encoder sorts map keys by UTF-8 bytes (Unicode scalar order).
	// U+2028 and U+2029 were rejected above.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err = enc.Encode(selected); err != nil {
		return m, "", err
	}
	return m, hashBytes(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

func Digest(filename string) (string, error) {
	root, name, err := manifestLocation(filename)
	if err != nil {
		return "", err
	}
	defer root.Close()
	b, err := readManifest(root, name)
	if err != nil {
		return "", err
	}
	m, digest, err := decode(b)
	if err != nil {
		return "", err
	}
	if problem := validate(&m, root); problem != nil {
		return "", fmt.Errorf("%s: %s", problem.Kind, problem.Reason)
	}
	return digest, nil
}
