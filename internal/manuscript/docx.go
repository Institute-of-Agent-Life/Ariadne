package manuscript

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The limits of a DOCX. The directory of the archive is counted before it is
// read, and a part is never unpacked further than its limit.
const (
	mostArchive = 48 << 20
	mostEntries = 4096
	mostTotal   = 512 << 20 // as the directory states it
	mostPart    = 32 << 20
	mostTags    = 6 << 20
	longestTag  = 1 << 16
	mostDepth   = 256
	mostNodes   = 1 << 20
)

const converter = "ariadne.docx/4"

// Run is a piece of a text node, or a break or a tab, which has no node.
type Run struct {
	Part string `json:"part,omitempty"`
	Node int    `json:"node,omitempty"`
	Text string `json:"text"`
}

type Call struct {
	Label string `json:"label"`
	At    int    `json:"at"`
}

type Extract struct {
	Kind  string `json:"kind"`
	Level int    `json:"level,omitempty"`
	Label string `json:"label,omitempty"`
	Table int    `json:"table,omitempty"`
	Row   int    `json:"row,omitempty"`
	Col   int    `json:"col,omitempty"`
	Runs  []Run  `json:"runs"`
	Calls []Call `json:"calls,omitempty"`
}

type Picture struct {
	Name  string `json:"name"`  // the digest of its file, or empty when that is not known
	Place int    `json:"place"` // how many blocks came before

	odd bool // something else is drawn there
}

// Extracted is what was read from a DOCX. The base of the version is made from
// it and from nothing else.
type Extracted struct {
	Schema   string         `json:"schema"`
	Blocks   []Extract      `json:"blocks"`
	Pictures []Picture      `json:"pictures"`
	Unread   []Gap          `json:"unread"`
	Changes  map[string]int `json:"changes"`           // tracked changes that were taken as accepted
	Partial  []int          `json:"partial,omitempty"` // tables whose cells may stand in other places
}

func readDocx(data []byte) (*Extracted, error) {
	// Every entry of the directory begins with this mark.
	if len(data) > mostArchive || bytes.Count(data, []byte("PK\x01\x02")) > mostEntries {
		return nil, refuse("too_large")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrFile
	}
	parts, seen, total := map[string]*zip.File{}, map[string]bool{}, uint64(0)
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "" || path.IsAbs(name) || strings.ContainsAny(name, "\\\x00") || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") ||
			seen[strings.ToLower(name)] || f.Flags&1 != 0 || !utf8.ValidString(name) {
			return nil, ErrFile
		}
		seen[strings.ToLower(name)], parts[name] = true, f
		if total += f.UncompressedSize64; total > mostTotal || f.UncompressedSize64 > mostTotal {
			return nil, refuse("too_large")
		}
	}
	x := &Extracted{Schema: converter, Blocks: []Extract{}, Pictures: []Picture{}, Unread: []Gap{}, Changes: map[string]int{}}
	if parts["word/document.xml"] == nil {
		return nil, ErrFile
	}
	r := &office{}
	for _, name := range []string{"document", "footnotes"} {
		if f := parts["word/"+name+".xml"]; f != nil {
			text, err := unpack(f)
			if err != nil {
				return nil, err
			}
			r = &office{Extracted: x, part: name, tables: r.tables, places: r.places, images: images(parts, name)}
			if err = r.read(text); err != nil {
				return nil, err
			}
		}
	}
	for i, p := range x.Pictures {
		if p.odd {
			x.Pictures[i].Name = ""
		}
	}
	return x, nil
}

// images gives the digests of the pictures that a part of the archive shows, by the
// names that it has for them. One whose file cannot be read has none.
func images(parts map[string]*zip.File, part string) map[string]string {
	out := map[string]string{}
	f := parts["word/_rels/"+part+".xml.rels"]
	if f == nil {
		return out
	}
	text, err := unpack(f)
	var x struct {
		Relationship []struct {
			ID         string `xml:"Id,attr"`
			Type       string `xml:",attr"`
			Target     string `xml:",attr"`
			TargetMode string `xml:",attr"`
		}
	}
	if err != nil || xml.Unmarshal(text, &x) != nil {
		return out
	}
	digests := map[string]string{}
	for _, r := range x.Relationship {
		name := path.Join("word", r.Target)
		if strings.HasPrefix(r.Target, "/") {
			name = path.Clean(r.Target[1:])
		}
		f := parts[name]
		if _, twice := out[r.ID]; twice || f == nil || !strings.HasSuffix(r.Type, "/image") || r.TargetMode == "External" {
			out[r.ID] = ""
			continue
		}
		if _, ok := digests[name]; !ok {
			digests[name] = pictureDigest(f)
		}
		out[r.ID] = digests[name]
	}
	return out
}

func pictureDigest(f *zip.File) string {
	r, err := f.Open()
	if err != nil {
		return ""
	}
	defer r.Close()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(r, mostPart+1)); err != nil || n > mostPart {
		return ""
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func unpack(f *zip.File) ([]byte, error) {
	// Reading fails where a part goes on after the size that is stated here.
	if f.UncompressedSize64 > mostPart {
		return nil, refuse("too_large")
	}
	r, err := f.Open()
	if err != nil {
		return nil, ErrFile
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, ErrFile
	}
	if bytes.Count(b, []byte("<")) > mostTags || longTag(b) {
		return nil, refuse("too_large")
	}
	return b, nil
}

// longTag finds a tag with more attributes than any program writes. The decoder
// would make room for all of them at once.
func longTag(b []byte) bool {
	for at := 0; ; {
		n := bytes.IndexByte(b[at:], '<')
		if n < 0 {
			return false
		}
		at += n
		for open, close := range map[string]string{"<!--": "-->", "<![CDATA[": "]]>"} {
			if bytes.HasPrefix(b[at:], []byte(open)) {
				if n = bytes.Index(b[at:], []byte(close)); n < 0 {
					return false
				}
				at += n
			}
		}
		from, quote := at, byte(0)
		for ; at < len(b) && (quote != 0 || b[at] != '>'); at++ {
			if at-from > longestTag {
				return true
			}
			if c := b[at]; c == quote {
				quote = 0
			} else if quote == 0 && (c == '"' || c == '\'') {
				quote = c
			}
		}
	}
}

// office reads one part of a DOCX.
type office struct {
	*Extracted
	part   string
	images map[string]string
	nodes  int
	node   *strings.Builder // the text node that is being read
	inRun  bool
	hidden bool
	open   []*Extract // paragraphs, of which a text box can hold more
	size   []int
	grids  []grid
	later  []Extract // what stands in a cell but is no text of it
	tables int       // of all parts
	places int       // the cells that all rows have room for
	depth  int
}

type grid struct {
	table, row, col int
	cell            *Extract // or a footnote
	size            int
	inRow           bool // the properties of a row are being read
	gone            bool // the row was deleted
	dropped         bool // the cell was deleted
}

const (
	wordSpace   = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	strictSpace = "http://purl.oclc.org/ooxml/wordprocessingml/main"
)

var (
	headingStyle = regexp.MustCompile(`(?i)^(?:heading|标题|標題)\s*([1-9])$`)
	captionStyle = regexp.MustCompile(`(?i)^(?:caption|题注|題注)$`)
)

func attribute(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func on(e xml.StartElement) bool {
	return !slices.Contains([]string{"0", "false", "off"}, attribute(e, "val"))
}

func (r *office) read(text []byte) error {
	d := xml.NewDecoder(bytes.NewReader(text))
	for {
		token, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return ErrFile
		}
		switch t := token.(type) {
		case xml.Directive: // a document type, which could name other files
			return ErrFile
		case xml.StartElement:
			if r.depth++; r.depth > mostDepth {
				return refuse("too_deep")
			}
			word := t.Name.Space == wordSpace || t.Name.Space == strictSpace
			if skips, err := r.start(t, word); err != nil {
				return err
			} else if skips {
				if err = r.pass(d); err != nil {
					return err
				}
				continue
			}
			if word && t.Name.Local == "t" {
				if r.nodes++; r.nodes > mostNodes {
					return refuse("too_large")
				}
				r.node = &strings.Builder{}
			}
		case xml.EndElement:
			r.depth--
			if r.node != nil {
				if !r.hidden {
					r.text(Run{Part: r.part, Node: r.nodes - 1, Text: r.node.String()})
				}
				r.node = nil
			}
			if t.Name.Space == wordSpace || t.Name.Space == strictSpace {
				r.end(t.Name.Local)
			}
		case xml.CharData:
			if r.node != nil {
				r.node.Write(t)
			}
		}
	}
}

// pass goes to the end of the element that has just begun.
func (r *office) pass(d *xml.Decoder) error {
	for from := r.depth - 1; r.depth > from; {
		token, err := d.Token()
		if err != nil {
			return ErrFile
		}
		switch t := token.(type) {
		case xml.Directive:
			return ErrFile
		case xml.StartElement:
			if r.depth++; r.depth > mostDepth {
				return refuse("too_deep")
			}
			// A node that is left out counts all the same.
			if t.Name.Local == "t" && (t.Name.Space == wordSpace || t.Name.Space == strictSpace) {
				if r.nodes++; r.nodes > mostNodes {
					return refuse("too_large")
				}
			}
		case xml.EndElement:
			r.depth--
		}
	}
	return nil
}

// doubt marks the innermost table whose cells cannot be put in their places.
func (r *office) doubt() {
	if n := len(r.grids) - 1; n >= 0 && r.grids[n].table > 0 && !slices.Contains(r.Partial, r.grids[n].table) {
		r.Partial = append(r.Partial, r.grids[n].table)
	}
}

func (r *office) unread(what string) {
	if len(r.Unread) < mostGaps {
		r.Unread = append(r.Unread, Gap{What: what})
	}
}

func (r *office) text(x Run) {
	n := len(r.open) - 1
	if n < 0 || x.Text == "" {
		return
	}
	r.size[n] += utf8.RuneCountInString(x.Text)
	r.open[n].Runs = append(r.open[n].Runs, x)
}

// picture names a picture by its file. The name that a program shows for it says
// nothing about which one it is.
func (r *office) picture(e xml.StartElement) {
	n, sha := len(r.Pictures)-1, ""
	for _, a := range e.Attr {
		if strings.HasSuffix(a.Name.Space, "/relationships") && one(a.Name.Local, "embed", "id") {
			sha = r.images[a.Value]
		}
	}
	if n < 0 {
		return
	}
	p := &r.Pictures[n]
	p.Name, p.odd = strings.TrimPrefix(p.Name+" "+sha, " "), p.odd || sha == ""
}

// start handles the beginning of an element, and says whether to pass over it.
func (r *office) start(e xml.StartElement, word bool) (bool, error) {
	name := e.Name.Local
	if !word {
		switch name {
		case "Fallback":
			return true, nil // the same content once more, for older programs
		case "oMath":
			r.unread("math")
			return true, nil
		case "graphicData":
			if n := len(r.Pictures) - 1; n >= 0 && !strings.HasSuffix(attribute(e, "uri"), "/picture") {
				r.Pictures[n].odd = true
			}
		case "blip", "svgBlip", "imagedata":
			r.picture(e)
		}
		return false, nil
	}
	var now *Extract
	if n := len(r.open) - 1; n >= 0 {
		now = r.open[n]
	}
	if strings.HasSuffix(name, "Change") {
		return true, nil // how something was before
	}
	if n := len(r.grids) - 1; n >= 0 && r.grids[n].dropped && one(name, "p", "tbl") {
		return true, nil
	}
	switch name {
	case "cellDel":
		r.Changes["deleted"]++
		if n := len(r.grids) - 1; n >= 0 && r.grids[n].cell != nil {
			r.grids[n].dropped = true
		}
		return true, nil
	case "cellIns":
		r.Changes["inserted"]++
	case "cellMerge":
		r.doubt()
		r.unread(name)
		return true, nil
	case "del", "moveFrom":
		r.Changes["deleted"]++
		if n := len(r.grids) - 1; n >= 0 && r.grids[n].inRow {
			r.grids[n].gone = true
		}
		return true, nil
	case "ins", "moveTo":
		r.Changes["inserted"]++
	case "instrText", "delText", "delInstrText", "sectPr", "tblPr", "tblGrid":
		return true, nil
	case "endnoteReference", "commentReference", "altChunk", "subDoc", "sym", "object":
		r.unread(name)
		return true, nil
	case "footnote":
		if kind := attribute(e, "type"); kind != "" && kind != "normal" {
			return true, nil // the line above the notes
		}
		r.grids = append(r.grids, grid{cell: &Extract{Kind: Note, Label: attribute(e, "id"), Runs: []Run{}}})
	case "p":
		r.open, r.size = append(r.open, &Extract{Kind: Text, Runs: []Run{}}), append(r.size, 0)
	case "r":
		r.inRun, r.hidden = true, false
	case "vanish":
		if r.inRun && on(e) && !r.hidden {
			r.hidden = true
			r.unread("hidden")
		}
	case "tab":
		r.text(Run{Text: "\t"})
	case "br", "cr":
		r.text(Run{Text: "\n"})
	case "noBreakHyphen":
		r.text(Run{Text: "‑"})
	case "drawing", "pict":
		r.Pictures = append(r.Pictures, Picture{Place: len(r.Blocks)})
		if len(r.Pictures) > mostParagraphs {
			return false, refuse("too_large")
		}
	case "tbl":
		r.tables++
		r.grids = append(r.grids, grid{table: r.tables})
	case "tr":
		if n := len(r.grids) - 1; n >= 0 {
			g := &r.grids[n]
			g.row, g.col, g.gone = g.row+1, 0, false
		}
	case "trPr":
		if n := len(r.grids) - 1; n >= 0 {
			r.grids[n].inRow = true
		}
	case "tc":
		if n := len(r.grids) - 1; n >= 0 {
			g := &r.grids[n]
			if g.gone {
				return true, nil
			}
			if r.places++; r.places > mostNodes {
				return false, refuse("too_large")
			}
			g.cell, g.size = &Extract{Kind: CellText, Table: g.table, Row: g.row - 1, Col: g.col, Runs: []Run{}}, 0
			g.col++
		}
	case "gridSpan", "gridBefore":
		if n := len(r.grids) - 1; n >= 0 {
			span, err := strconv.Atoi(attribute(e, "val"))
			if name == "gridSpan" {
				span-- // its cell was counted
			}
			if err != nil || span < 0 || span >= 1000 {
				r.doubt()
			} else {
				r.grids[n].col, r.places = r.grids[n].col+span, r.places+span
			}
		}
	}
	if now == nil {
		return false, nil
	}
	switch name {
	case "pStyle":
		if m := headingStyle.FindStringSubmatch(attribute(e, "val")); m != nil {
			now.Kind, now.Level = heading, int(m[1][0]-'0')
		} else if captionStyle.MatchString(attribute(e, "val")) {
			now.Kind = Caption
		}
	case "outlineLvl":
		if n, err := strconv.Atoi(attribute(e, "val")); err == nil && n >= 0 && n < 9 {
			now.Kind, now.Level = heading, n+1
		}
	case "numPr":
		if now.Kind == Text {
			now.Kind = Item
		}
	case "footnoteReference":
		now.Calls = append(now.Calls, Call{attribute(e, "id"), r.size[len(r.size)-1]})
	}
	return false, nil
}

func (r *office) end(name string) {
	n := len(r.grids) - 1
	switch name {
	case "r":
		r.inRun, r.hidden = false, false
	case "p":
		k := len(r.open) - 1
		if k < 0 {
			return
		}
		p, size := *r.open[k], r.size[k]
		r.open, r.size = r.open[:k], r.size[:k]
		if n >= 0 && r.grids[n].cell != nil && k == 0 {
			g := &r.grids[n]
			if len(g.cell.Runs) > 0 && len(p.Runs) > 0 {
				g.cell.Runs, g.size = append(g.cell.Runs, Run{Text: " "}), g.size+1
			}
			for _, c := range p.Calls {
				g.cell.Calls = append(g.cell.Calls, Call{c.Label, g.size + c.At})
			}
			g.cell.Runs, g.size = append(g.cell.Runs, p.Runs...), g.size+size
			return
		}
		r.emit(p)
	case "tc", "footnote":
		if n >= 0 && r.grids[n].cell != nil {
			g := &r.grids[n]
			if g.dropped {
				g.col = g.cell.Col // the cells after it move up
			} else {
				r.emit(*g.cell)
			}
			g.cell, g.dropped = nil, false
		}
		if name == "footnote" && n >= 0 {
			r.grids = r.grids[:n]
		}
	case "trPr":
		if n >= 0 {
			r.grids[n].inRow = false
		}
	case "tr":
		if n >= 0 && r.grids[n].gone {
			r.grids[n].row--
		}
	case "tbl":
		if n >= 0 {
			r.grids = r.grids[:n]
		}
		if len(r.around()) == 0 {
			slices.SortStableFunc(r.later, func(a, b Extract) int { return a.Table - b.Table })
			for _, x := range r.later {
				r.keep(x)
			}
			r.later = nil
		}
	}
}

// around lists the tables that are open.
func (r *office) around() []grid {
	return slices.DeleteFunc(slices.Clone(r.grids), func(g grid) bool { return g.table == 0 })
}

// emit keeps a block, and what stands inside a table until the table is complete.
func (r *office) emit(x Extract) {
	if open := r.around(); len(open) > 0 && x.Table != open[0].table {
		if len(r.later) <= mostParagraphs {
			r.later = append(r.later, x)
		}
		return
	}
	r.keep(x)
}

// keep lists a block. A blank cell counts, because the cells after it have their
// column by it.
func (r *office) keep(x Extract) {
	if (len(x.Runs) > 0 || x.Kind == CellText) && len(r.Blocks) <= mostParagraphs {
		r.Blocks = append(r.Blocks, x)
	}
}

// convert writes the base of a DOCX as Markdown, and finds every text node in it
// again. The same extract always gives the same bytes.
func (x *Extracted) convert() ([]byte, *draft) {
	d, out := &draft{gaps: slices.Clone(x.Unread)}, []byte{}
	for _, k := range slices.Sorted(maps.Keys(x.Changes)) {
		d.gap("accepted_changes", k+" "+strconv.Itoa(x.Changes[k]), Range{})
	}
	put := func(e Extract) {
		b := block{kind: e.Kind, level: e.Level, label: e.Label, table: e.Table, row: e.Row, col: e.Col}
		at, calls := 0, e.Calls
		call := func() {
			for len(calls) > 0 && calls[0].At == at {
				b.marks = append(b.marks, mark{calls[0].Label, at})
				out = append(out, "[^"+calls[0].Label+"]"...)
				calls = calls[1:]
			}
		}
		call()
		for _, q := range e.Runs {
			if e.Kind == CellText || e.Kind == heading { // these are one line
				q.Text = strings.NewReplacer("\n", " ", "\r", " ").Replace(q.Text)
			}
			from := 0
			for i := 0; e.Kind == CellText && i < len(q.Text); i++ {
				if q.Text[i] == '|' { // written as \|
					b.add(piece{text: q.Text[from:i], base: len(out), part: q.Part, node: q.Node, from: utf8.RuneCountInString(q.Text[:from])})
					out, from = append(append(out, q.Text[from:i]...), '\\'), i
				}
			}
			b.add(piece{text: q.Text[from:], base: len(out), part: q.Part, node: q.Node, from: utf8.RuneCountInString(q.Text[:from])})
			out = append(out, q.Text[from:]...)
			at += utf8.RuneCountInString(q.Text)
			call()
		}
		d.push(b)
	}
	width := map[int]int{} // of the tables
	for _, e := range x.Blocks {
		if e.Kind == CellText {
			width[e.Table] = max(width[e.Table], e.Col+1)
		}
	}
	pictures := x.Pictures
	for i, e := range x.Blocks {
		for len(pictures) > 0 && pictures[0].Place <= i {
			d.figure(pictures[0].Name, "")
			pictures = pictures[1:]
		}
		same := i > 0 && e.Kind == CellText && x.Blocks[i-1].Kind == CellText && x.Blocks[i-1].Table == e.Table
		if i > 0 && !same {
			out = append(out, "\n\n"...)
		}
		switch e.Kind {
		case heading:
			out = append(out, strings.Repeat("#", min(e.Level, 6))+" "...)
		case Item:
			out = append(out, "- "...)
		case Note:
			out = append(out, "[^"+e.Label+"]: "...)
		case CellText:
			for e.Table > len(d.tables) {
				d.table("")
			}
			from := 0
			if !same {
				out = append(out, '|')
			} else if last := x.Blocks[i-1]; last.Row == e.Row {
				from = last.Col + 1
			} else {
				out = append(out, "\n|"...)
			}
			out = append(out, strings.Repeat(" |", e.Col-from)+" "...)
		}
		put(e)
		if e.Kind != CellText {
			continue
		}
		out = append(out, " |"...)
		// The first row is the header, as wide as the table.
		if n := width[e.Table]; e.Row == 0 && (i+1 == len(x.Blocks) || x.Blocks[i+1].Table != e.Table || x.Blocks[i+1].Row > 0) {
			out = append(out, strings.Repeat(" |", n-1-e.Col)+"\n|"+strings.Repeat(" --- |", n)...)
		}
	}
	for _, p := range pictures {
		d.figure(p.Name, "")
	}
	for _, n := range x.Partial {
		if n <= len(d.tables) {
			d.tables[n-1].Partial = true
		}
	}
	if len(out) > 0 {
		out = append(out, '\n')
	}
	return out, d
}
