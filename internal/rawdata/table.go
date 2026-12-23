package rawdata

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// errEncoding says that the bytes are not text of an encoding that is read.
var errEncoding = errors.New("不支持的编码")

// decode finds the encoding by the first bytes and returns the text rune by
// rune. Nothing is replaced: bytes that are no text end it with errEncoding, and
// so does a zero, which only text of another encoding has.
func decode(in io.Reader) (string, func() (rune, error)) {
	b := bufio.NewReaderSize(in, 1<<16)
	head, err := b.Peek(4)
	if err != nil && err != io.EOF { // Peek forgets it
		return "", func() (rune, error) { return 0, err }
	}
	starts := func(mark string) bool { return bytes.HasPrefix(head, []byte(mark)) }
	switch {
	case starts("\xff\xfe\x00\x00"), starts("\x00\x00\xfe\xff"):
		return "", func() (rune, error) { return 0, errEncoding }
	case starts("\xff\xfe"):
		b.Discard(2)
		return "utf-16le", wide(b, 0)
	case starts("\xfe\xff"):
		b.Discard(2)
		return "utf-16be", wide(b, 1)
	}
	encoding := "utf-8"
	if starts("\xef\xbb\xbf") {
		b.Discard(3)
		encoding = "utf-8-bom"
	}
	return encoding, func() (rune, error) {
		r, size, err := b.ReadRune()
		if err == nil && (r == utf8.RuneError && size == 1 || r == 0) {
			err = errEncoding
		}
		return r, err
	}
}

func wide(b *bufio.Reader, low int) func() (rune, error) {
	unit := func() (rune, error) {
		var x [2]byte
		_, err := io.ReadFull(b, x[:])
		if errors.Is(err, io.ErrUnexpectedEOF) {
			err = errEncoding
		}
		return rune(x[1-low])<<8 | rune(x[low]), err
	}
	return func() (rune, error) {
		r, err := unit()
		if err != nil || !utf16.IsSurrogate(r) {
			if err == nil && r == 0 {
				err = errEncoding
			}
			return r, err
		}
		second, err := unit()
		if r = utf16.DecodeRune(r, second); err == io.EOF || err == nil && r == utf8.RuneError {
			err = errEncoding
		}
		return r, err
	}
}

// row is one record of a table. Line is where it starts in the file, from one.
// Of a broken row only the original text is of use.
type row struct {
	line   int
	cells  []string
	broken bool
	raw    string
}

// table reads delimited text. encoding/csv is not used because it changes line
// ends inside a value and sets no limit on a row.
type table struct {
	next   func() (rune, error)
	comma  rune
	most   limits
	line   int
	ahead  rune
	peeked bool
}

func (t *table) read() (rune, error) {
	if t.peeked {
		t.peeked = false
		return t.ahead, nil
	}
	return t.next()
}

// newline reports whether r ends a line and takes the rest of the line end.
func (t *table) newline(r rune) (string, bool, error) {
	if r == '\n' {
		t.line++
		return "\n", true, nil
	}
	if r != '\r' {
		return "", false, nil
	}
	t.line++
	second, err := t.read()
	if err == io.EOF {
		return "\r", true, nil
	}
	if err == nil && second != '\n' {
		t.ahead, t.peeked = second, true
		return "\r", true, nil
	}
	return "\r\n", true, err
}

const (
	start  = iota // of a cell
	bare          // inside a cell without quotes
	quoted        // inside quotes
	closed        // after the closing quote
	lost          // the quotes make no sense, so the rest of the line is skipped
)

// row returns the next row, or io.EOF. Empty lines are none.
func (t *table) row() (row, error) {
	var raw, cell strings.Builder
	out, state := row{line: t.line}, start
	end := func() error {
		out.cells = append(out.cells, cell.String())
		cell.Reset()
		if state = start; len(out.cells) > t.most.columns {
			return ErrTooLarge
		}
		return nil
	}
	for {
		r, err := t.read()
		if err == io.EOF {
			if raw.Len() == 0 {
				return row{}, io.EOF
			}
			out.broken, out.raw = state == quoted || state == lost, raw.String()
			return out, end()
		}
		if err != nil {
			return row{}, err
		}
		mark, isEnd, err := t.newline(r)
		if err != nil {
			return row{}, err
		}
		if isEnd && state != quoted {
			if raw.Len() == 0 {
				out.line = t.line
				continue
			}
			out.broken, out.raw = state == lost, raw.String()
			return out, end()
		}
		if !isEnd {
			mark = string(r)
		}
		if raw.WriteString(mark); raw.Len() > t.most.row {
			return row{}, ErrTooLarge
		}
		switch {
		case state == lost:
		case state == quoted && r == '"':
			state = closed
		case state == closed && r == '"':
			cell.WriteRune(r)
			state = quoted
		case state != quoted && r == t.comma:
			if err = end(); err != nil {
				return row{}, err
			}
		case state == closed:
			state = lost
		case state == start && r == '"':
			state = quoted
		default:
			cell.WriteString(mark)
			if state == start {
				state = bare
			}
		}
	}
}

// Problems that keep a file as a whole out of the records.
const (
	BadEncoding = "unsupported_encoding"
	BadHeader   = "header"
	OtherHeader = "columns_differ"
)

// Sheet is what reading a file as a table came to.
type Sheet struct {
	Encoding string   `json:"encoding"`
	Problem  string   `json:"problem"`
	Header   []string `json:"header"`
	Rows     int      `json:"rows"`
	Failed   int      `json:"failed"` // rows that could not be read
}

// sheet reads a whole file. A row with another number of cells than the header
// is broken too. most.rows counts down over the files of a batch.
func (m *limits) sheet(in io.Reader, file string, each func(header []string, x row) error) (Sheet, error) {
	out := Sheet{Header: []string{}}
	encoding, next := decode(in)
	t := &table{next: next, comma: ',', most: *m, line: 1}
	if low := strings.ToLower(file); strings.HasSuffix(low, ".tsv") || strings.HasSuffix(low, ".tab") {
		t.comma = '\t'
	}
	out.Encoding = encoding
	stop := func(err error) (Sheet, error) {
		switch err {
		case errEncoding:
			out.Problem = BadEncoding
			return out, nil
		case io.EOF:
			return out, nil
		}
		return out, err
	}
	head, err := t.row()
	if err != nil && err != io.EOF {
		return stop(err)
	}
	if err == io.EOF || head.broken || !named(head.cells) {
		out.Problem = BadHeader
		return out, nil
	}
	out.Header = head.cells
	for {
		r, err := t.row()
		if err != nil {
			return stop(err)
		}
		if m.rows--; m.rows < 0 {
			return out, ErrTooLarge
		}
		if r.broken = r.broken || len(r.cells) != len(out.Header); r.broken {
			out.Failed++
		} else {
			out.Rows++
		}
		if err = each(out.Header, r); err != nil {
			return out, err
		}
	}
}

// named says whether every column has a name of its own.
func named(header []string) bool {
	for i, name := range header {
		if blank(name) || slices.Contains(header[:i], name) {
			return false
		}
	}
	return true
}
