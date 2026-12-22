package manuscript

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const (
	Markdown = "markdown"
	Latex    = "latex"
	Docx     = "docx"
)

// parsed is a file as it was read. The base is what a revision changes: the file
// itself, or the Markdown that the converter wrote for a DOCX.
type parsed struct {
	Structure
	base      []byte
	extracted []byte
}

func parse(format string, data []byte) (parsed, error) {
	out := parsed{base: data}
	var d *draft
	switch format {
	case Markdown, Latex:
		if len(data) > mostText {
			return out, refuse("too_large")
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return out, ErrFile
		}
		if d = markdown(string(data)); format == Latex {
			d = readLatex(string(data))
		}
	case Docx:
		x, err := readDocx(data)
		if err != nil {
			return out, err
		}
		if out.extracted, err = json.Marshal(x); err != nil {
			return out, ErrFile
		}
		out.base, d = x.convert()
	default:
		return out, invalid("format")
	}
	var err error
	out.Structure, err = d.build()
	return out, err
}

// reads checks that every sentence stands in the base where its ranges say.
func (s *Structure) reads(base []byte) bool {
	for _, p := range s.Paragraphs {
		if fs.Hash([]byte(p.Text)) != p.SHA256 {
			return false
		}
		for _, x := range p.Sentences {
			var text []byte
			for _, r := range x.Base {
				if r[0] < 0 || r[1] < r[0] || r[1] > len(base) {
					return false
				}
				text = append(text, base[r[0]:r[1]]...)
			}
			if fs.Hash(text) != x.SHA256 || string(text) != cut(p.Text, x.Span) {
				return false
			}
		}
	}
	return true
}
