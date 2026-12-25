package library

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrFile    = errors.New("无法读取这个文件：需要未加密的 PDF，或 UTF-8 的 HTML 与纯文本")
	ErrSandbox = errors.New("无法在隔离环境中读取文件")
	// ErrTooLarge refuses a file as a whole. No part of it is stored as its text.
	ErrTooLarge = errors.New("文件超出可以读取的上限：文件、文字、页数、表格、图片或用时过多")
)

// limits bound what one file may cost. The counts go down while it is read.
type limits struct {
	file, text, images int64 // bytes
	pages, tables      int   // tables counts how deep one may stand in another
	parts              int   // lines of paragraphs and places of tables
	time               time.Duration
}

var standard = limits{file: 128 << 20, text: 32 << 20, images: 512 << 20, pages: 3000, tables: 32, parts: 1 << 20, time: 10 * time.Minute}

func (s *Store) bounds() *limits {
	m := standard
	if s.limits != nil {
		m = *s.limits
	}
	return &m
}

// add counts parts and their text. It comes before they are made.
func (m *limits) add(parts, text int) error {
	m.parts, m.text = m.parts-parts, m.text-int64(text)
	if m.parts < 0 || m.text < 0 {
		return ErrTooLarge
	}
	return nil
}

// Text is what was read from a file when it was imported. Quotes are compared
// with it and never with a second reading, which another system version could
// make differently. Offsets everywhere count Unicode code points.
type Text struct {
	SHA256    string `json:"sha256"`
	Tool      string `json:"tool"`
	OSVersion string `json:"os_version"`
	Pages     []Page `json:"pages"`
	Cells     []Cell `json:"cells"`
}

// Page has the text "none" when it is only a picture.
type Page struct {
	Page       int         `json:"page"`
	Text       string      `json:"text"`
	Paragraphs []Paragraph `json:"paragraphs"`
	Image      string      `json:"image,omitempty"`
}

type Paragraph struct {
	Text   string `json:"text"`
	SHA256 string `json:"sha256"`
	Lines  []Span `json:"lines"`
}

// Span is a half-open range.
type Span [2]int

// Cell is a data cell of an HTML table. Row and column zero hold the headers. A
// cell that spans several places is listed at each, with the one it starts at.
type Cell struct {
	Table     int    `json:"table"`
	Row       int    `json:"row"`
	Col       int    `json:"col"`
	Start     [2]int `json:"start"`
	RowHeader string `json:"row_header"`
	ColHeader string `json:"col_header"`
	Text      string `json:"text"`
	Unsure    bool   `json:"unsure,omitempty"` // the page does not say clearly that it is here
}

func (c Cell) at(x CellAt) bool { return c.Table == x.Table && c.Row == x.Row && c.Col == x.Col }
func (c Cell) place() [3]int    { return [3]int{c.Table, c.Start[0], c.Start[1]} }

func paragraph(text string) Paragraph {
	return Paragraph{text, fs.Hash([]byte(text)), lines(text)}
}

func endsLine(r rune) bool { return strings.ContainsRune("\n\r\v\f\u0085\u2028\u2029", r) }

// count is the number of lines that lines would find.
func count(text string) int {
	n := 1
	for _, r := range text {
		if endsLine(r) {
			n++
		}
	}
	return n
}

// lines finds the lines of a text by every character that ends one.
func lines(text string) []Span {
	out, from, at := []Span{}, 0, 0
	for _, r := range text {
		if endsLine(r) {
			out, from = append(out, Span{from, at}), at+1
		}
		at++
	}
	return append(out, Span{from, at})
}

// page numbers the lines of a plain text from one, empty ones included.
func (m *limits) page(n int, text string) (Page, error) {
	p := Page{Page: n, Text: "none", Paragraphs: []Paragraph{}}
	if strings.TrimSpace(text) == "" {
		return p, nil
	}
	text = strings.TrimSuffix(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n")
	if err := m.add(count(text), len(text)); err != nil {
		return p, err
	}
	p.Text = "layer"
	for line := range strings.SplitSeq(text, "\n") {
		p.Paragraphs = append(p.Paragraphs, paragraph(line))
	}
	return p, nil
}

// textName includes the kind, because the same bytes read as HTML and as plain
// text have other paragraphs.
func textName(f File) string { return "text/" + f.SHA256 + "." + f.Kind + ".json" }

// AddFile stores an original and returns its digest.
func (s *Store) AddFile(study refs.Study, by refs.Actor, data []byte) (string, error) {
	if !by.IsResearcher() {
		return "", refs.ErrIdentity
	}
	if int64(len(data)) > s.bounds().file {
		return "", ErrTooLarge
	}
	sha := fs.Hash(data)
	return sha, s.Journal.Keep(study, "files/"+sha, data)
}

// text returns the reading of a file. The first import makes it, outside any
// lock because a long PDF takes a while.
func (s *Store) text(study refs.Study, f File) (*Text, error) {
	t, err := s.Reading(study, f)
	if !errors.Is(err, refs.ErrNotFound) {
		return t, err
	}
	data, err := s.Journal.Kept(study, "files/"+f.SHA256)
	if err != nil {
		return nil, err
	}
	if fs.Hash(data) != f.SHA256 {
		return nil, refs.ErrDigest
	}
	t = &Text{SHA256: f.SHA256, Tool: "ariadne", OSVersion: runtime.GOOS, Cells: []Cell{}}
	m, plain := s.bounds(), strings.TrimPrefix(string(data), "\ufeff")
	images := [][]byte{}
	switch {
	case f.Kind == "pdf" && bytes.HasPrefix(data, []byte("%PDF-")):
		images, err = t.readPDF(data, m)
	case f.Kind == "pdf" || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0:
		err = ErrFile
	case f.Kind == "html":
		p := Page{Page: 1, Text: "layer", Paragraphs: []Paragraph{}}
		var blocks []string
		blocks, t.Cells, err = parseHTML(plain, m)
		for _, b := range blocks {
			p.Paragraphs = append(p.Paragraphs, paragraph(b))
		}
		t.Pages = []Page{p}
	default:
		t.Pages = make([]Page, 1)
		t.Pages[0], err = m.page(1, plain)
	}
	if err != nil {
		return nil, err
	}
	for i, image := range images {
		if err = s.Journal.Keep(study, "text/"+t.Pages[i].Image+".png", image); err != nil {
			return nil, err
		}
	}
	b, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	if err = s.Journal.Keep(study, textName(f), b); err != nil {
		return nil, err
	}
	return s.Reading(study, f)
}

// Reading returns the stored text of a file. One that lacks a page, a paragraph or
// the digest of a picture is damaged: it would pass for a page that has none.
func (s *Store) Reading(study refs.Study, file File) (*Text, error) {
	if !digest(file.SHA256) || !one(file.Kind, "pdf", "html", "text") {
		return nil, refs.ErrNotFound // the names become a path
	}
	b, err := s.Journal.Kept(study, textName(file))
	if err != nil {
		return nil, err
	}
	var t Text
	var tables struct {
		Cells json.RawMessage `json:"cells"`
	}
	if fs.Decode(b, &t) != nil || t.SHA256 != file.SHA256 || !t.whole(file.Kind) || json.Unmarshal(b, &tables) != nil || !has(tables.Cells, reflect.TypeOf(t.Cells)) {
		return nil, refs.ErrDamaged
	}
	return &t, nil
}

func (t *Text) whole(kind string) bool {
	for i, p := range t.Pages {
		// A table can be all that an HTML page has.
		words := p.Text == "layer" && (kind == "html" || len(p.Paragraphs) > 0) || p.Text == "none" && len(p.Paragraphs) == 0
		if p.Page != i+1 || !words || p.Paragraphs == nil || digest(p.Image) != (kind == "pdf") || kind != "pdf" && p.Image != "" {
			return false
		}
		for _, x := range p.Paragraphs {
			if fs.Hash([]byte(x.Text)) != x.SHA256 || !slices.Equal(x.Lines, lines(x.Text)) {
				return false
			}
		}
	}
	return len(t.Pages) > 0 && !slices.ContainsFunc(t.Cells, func(c Cell) bool { return c.Table < 1 || c.Row < 1 || c.Col < 1 })
}

// reading returns the text of a source, which is never stored without it.
func (r *Reader) reading(file File) (*Text, error) { return r.store.kept(r.Study, file) }

func (s *Store) kept(study refs.Study, file File) (*Text, error) {
	t, err := s.Reading(study, file)
	if isMissing(err) {
		err = refs.ErrDamaged
	}
	return t, err
}

//go:embed extract.js
var extractor string

// The rules leave the reader its input and what the system frameworks need. It
// writes nowhere but to its caller, has no network and starts no other program.
const confinement = `(version 1)
(deny default)
(import "system.sb")
(allow process-exec (literal "/usr/bin/osascript"))
(allow file-read-metadata)
(allow file-read* (subpath "/System") (subpath "/usr") (subpath "/Library/Fonts"))
(allow file-read* (literal "%[1]s/input.pdf"))
`

// confined runs a script on a file that nobody has vouched for. It reads the
// output as it comes and ends the script as soon as read gives up on it.
func confined(script string, data []byte, most time.Duration, read func(io.Reader) error, more ...string) error {
	dir, err := os.MkdirTemp("", "ariadne-reader-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	if strings.ContainsFunc(dir, func(r rune) bool { return r == '"' || r == '\\' || unicode.IsControl(r) }) {
		return ErrSandbox
	}
	if err = os.WriteFile(dir+"/input.pdf", data, 0600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), most)
	defer cancel()
	args := []string{"-p", fmt.Sprintf(confinement, dir), "/usr/bin/osascript", "-l", "JavaScript", "-e", script, dir + "/input.pdf"}
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(args, more...)...)
	cmd.Env, cmd.Dir, cmd.WaitDelay = []string{"LANG=en_US.UTF-8"}, dir, time.Second
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if ctx.Err() != nil && err != nil {
		return ErrTooLarge // the time was up before the reader began
	}
	if err != nil {
		return errors.Join(ErrSandbox, err)
	}
	failed := read(out)
	late := ctx.Err() != nil
	if failed != nil {
		cancel()
	}
	err = cmd.Wait()
	switch exit := (*exec.ExitError)(nil); {
	case late || errors.Is(failed, ErrTooLarge):
		return ErrTooLarge
	case failed != nil:
		return failed
	case errors.As(err, &exit):
		return ErrFile
	case err != nil:
		return errors.Join(ErrSandbox, err)
	}
	return nil
}

// readPDF takes the pages one by one, so it never holds more than the limits
// allow. It returns a picture of each.
func (t *Text) readPDF(data []byte, m *limits) (images [][]byte, err error) {
	err = confined(extractor, data, m.time, func(out io.Reader) error {
		in := &io.LimitedReader{R: out}
		next := json.NewDecoder(in)
		value := func(x any) error {
			// A page has at most the text that is left, with its escapes, and one
			// picture of 1600 by 1600 points.
			in.N = 2*m.text + 32<<20
			if err := next.Decode(x); err != nil && in.N <= 0 {
				return ErrTooLarge
			} else if err != nil {
				return ErrFile
			}
			return nil
		}
		var head struct {
			OS    string `json:"os"`
			Pages int    `json:"pages"`
		}
		if err := value(&head); err != nil {
			return err
		}
		t.Tool, t.OSVersion = "PDFKit", head.OS
		if head.Pages < 1 {
			return ErrFile
		}
		if head.Pages > m.pages {
			return ErrTooLarge
		}
		for i := range head.Pages {
			var got struct {
				Text  string `json:"text"`
				Image []byte `json:"image"`
			}
			if err := value(&got); err != nil {
				return err
			}
			if m.images -= int64(len(got.Image)); m.images < 0 {
				return ErrTooLarge
			}
			p, err := m.page(i+1, got.Text)
			if err != nil {
				return err
			}
			p.Image = fs.Hash(got.Image)
			t.Pages, images = append(t.Pages, p), append(images, got.Image)
		}
		if err := next.Decode(new(any)); !errors.Is(err, io.EOF) {
			return ErrFile
		}
		return nil
	})
	return images, err
}

// Image returns the picture of a page of a source as PNG.
func (s *Store) Image(study refs.Study, file File, n int) ([]byte, error) {
	t, err := s.kept(study, file)
	if err != nil {
		return nil, err
	}
	if n < 1 || n > len(t.Pages) || t.Pages[n-1].Image == "" {
		return nil, refs.ErrNotFound
	}
	b, err := s.Journal.Kept(study, "text/"+t.Pages[n-1].Image+".png")
	if err != nil || fs.Hash(b) != t.Pages[n-1].Image {
		return nil, refs.ErrDamaged
	}
	return b, nil
}
