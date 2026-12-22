package manuscript

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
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
