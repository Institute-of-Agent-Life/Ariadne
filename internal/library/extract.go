package library

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
)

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

// Cell is a data cell of an HTML table. Row and column zero hold the headers.
type Cell struct {
	Table     int    `json:"table"`
	Row       int    `json:"row"`
	Col       int    `json:"col"`
	RowHeader string `json:"row_header"`
	ColHeader string `json:"col_header"`
	Text      string `json:"text"`
}

func paragraph(text string) Paragraph {
	p := Paragraph{Text: text, SHA256: fs.Hash([]byte(text))}
	at := 0
	for line := range strings.SplitSeq(text, "\n") {
		n := utf8.RuneCountInString(line)
		p.Lines = append(p.Lines, Span{at, at + n})
		at += n + 1
	}
	return p
}

// page numbers the lines of a plain text from one, empty ones included.
func page(n int, text string) Page {
	p := Page{Page: n, Text: "none", Paragraphs: []Paragraph{}}
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	if strings.TrimSpace(text) == "" {
		return p
	}
	p.Text = "layer"
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		p.Paragraphs = append(p.Paragraphs, paragraph(line))
	}
	return p
}

// textName includes the kind, because the same bytes read as HTML and as plain
// text have other paragraphs.
func textName(f File) string { return "text/" + f.SHA256 + "." + f.Kind + ".json" }

// AddFile stores an original and returns its digest.
func (s *Store) AddFile(study refs.Study, by refs.Actor, data []byte) (string, error) {
	if !by.IsResearcher() {
		return "", refs.ErrIdentity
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
	images := [][]byte{}
	switch {
	case f.Kind == "pdf" && bytes.HasPrefix(data, []byte("%PDF-")):
		if images, err = t.readPDF(data); err != nil {
			return nil, err
		}
	case f.Kind == "pdf" || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0:
		return nil, ErrFile
	case f.Kind == "html":
		p := Page{Page: 1, Text: "layer", Paragraphs: []Paragraph{}}
		blocks, cells := parseHTML(strings.TrimPrefix(string(data), "\ufeff"))
		for _, b := range blocks {
			p.Paragraphs = append(p.Paragraphs, paragraph(b))
		}
		t.Pages, t.Cells = []Page{p}, cells
	default:
		t.Pages = []Page{page(1, strings.TrimPrefix(string(data), "\ufeff"))}
	}
	for i, image := range images {
		name := t.Pages[i].Image
		if err = s.Journal.Keep(study, "text/"+name+".png", image); err != nil {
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

// Reading returns the stored text of a file.
func (s *Store) Reading(study refs.Study, file File) (*Text, error) {
	if !digest(file.SHA256) || !one(file.Kind, "pdf", "html", "text") {
		return nil, refs.ErrNotFound // the names become a path
	}
	b, err := s.Journal.Kept(study, textName(file))
	if err != nil {
		return nil, err
	}
	var t Text
	if err = fs.Decode(b, &t); err != nil {
		return nil, err
	}
	for _, p := range t.Pages {
		for _, x := range p.Paragraphs {
			if fs.Hash([]byte(x.Text)) != x.SHA256 {
				return nil, refs.ErrDamaged
			}
		}
	}
	return &t, nil
}

//go:embed extract.js
var extractor string

// The rules leave the reader its input, one folder for its output, and what the
// system frameworks need. It has no network and starts no other program.
const confinement = `(version 1)
(deny default)
(import "system.sb")
(allow process-exec (literal "/usr/bin/osascript"))
(allow file-read-metadata)
(allow file-read* (subpath "/System") (subpath "/usr") (subpath "/Library/Fonts"))
(allow file-read* (literal "%[1]s/input.pdf"))
(allow file-read* file-write* (subpath "%[1]s/out"))
`

// confined runs a script on a file that nobody has vouched for.
func confined(script string, data []byte, collect func(out string, dir *os.Root) error, more ...string) error {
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
	if err = errors.Join(os.WriteFile(dir+"/input.pdf", data, 0600), os.Mkdir(dir+"/out", 0700)); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	args := []string{"-p", fmt.Sprintf(confinement, dir), "/usr/bin/osascript", "-l", "JavaScript", "-e", script, dir + "/input.pdf", dir + "/out"}
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(args, more...)...)
	cmd.Env, cmd.Dir, cmd.WaitDelay = []string{"LANG=en_US.UTF-8"}, dir, time.Second
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && ctx.Err() == nil {
			return ErrFile
		}
		return errors.Join(ErrSandbox, err)
	}
	r, err := os.OpenRoot(dir + "/out")
	if err != nil {
		return err
	}
	defer r.Close()
	return collect(string(out), r)
}

func (t *Text) readPDF(data []byte) (images [][]byte, err error) {
	err = confined(extractor, data, func(out string, dir *os.Root) error {
		var got struct {
			OS    string   `json:"os"`
			Pages []string `json:"pages"`
		}
		if fs.Decode([]byte(strings.TrimSpace(out)), &got) != nil || len(got.Pages) == 0 {
			return ErrFile
		}
		t.Tool, t.OSVersion = "PDFKit", got.OS
		for i, text := range got.Pages {
			image, err := dir.ReadFile(fmt.Sprintf("p%d.png", i+1))
			if err != nil {
				return err
			}
			p := page(i+1, text)
			p.Image = fs.Hash(image)
			t.Pages, images = append(t.Pages, p), append(images, image)
		}
		return nil
	})
	return images, err
}

// Image returns the picture of a page as PNG.
func (s *Store) Image(study refs.Study, file File, n int) ([]byte, error) {
	t, err := s.Reading(study, file)
	if err != nil {
		return nil, err
	}
	if n < 1 || n > len(t.Pages) || t.Pages[n-1].Image == "" {
		return nil, refs.ErrNotFound
	}
	return s.Journal.Kept(study, "text/"+t.Pages[n-1].Image+".png")
}
