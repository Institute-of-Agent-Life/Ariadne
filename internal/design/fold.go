package design

import (
	"strings"
	"unicode"
)

//go:generate sh -c "/usr/bin/python3 -I testdata/fold.py | gofmt > fold_table.go"

// fold is the full case folding of Unicode, under which Straße and STRASSE are
// one. The standard library compares single characters only.
func fold(s string) string {
	var b strings.Builder
	for _, r := range s {
		if f, ok := folded[r]; ok {
			b.WriteString(f)
		} else if r = unicode.ToUpper(r); unicode.Is(unicode.Cherokee, r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}
