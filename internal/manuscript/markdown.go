package manuscript

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

type line struct{ start, end, next int } // end leaves out the line break

func linesOf(s string) []line {
	out := []line{}
	for at := 0; at < len(s); {
		n := strings.IndexAny(s[at:], "\r\n")
		if n < 0 {
			return append(out, line{at, len(s), len(s)})
		}
		end := at + n
		next := end + 1
		if strings.HasPrefix(s[end:], "\r\n") {
			next++
		}
		out = append(out, line{at, end, next})
		at = next
	}
	return out
}

var (
	mdHeading = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+|$)`)
	mdUnder   = regexp.MustCompile(`^ {0,3}(=+|-+)[ \t]*$`)
	mdRule    = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	mdFence   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,}|\\$\\$)")
	mdItem    = regexp.MustCompile(`^[ \t]*(?:[-*+]|[0-9]{1,9}[.)])[ \t]+`)
	mdNote    = regexp.MustCompile(`^ {0,3}\[\^([^\]\s]{1,100})\]:[ \t]*`)
	mdCall    = regexp.MustCompile(`\[\^([^\]\s]{1,100})\]`)
	mdQuote   = regexp.MustCompile(`^ {0,3}(?:>[ \t]?)+`)
	mdDivider = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
	mdImage   = regexp.MustCompile(`!\[([^\]\n]*)\]\(([^)\n]+)\)`)
)

// markdown reads the blocks of a Markdown text. What it does not take for text
// is listed as a gap.
func markdown(s string) *draft {
	d, all := &draft{}, linesOf(s)
	row := func(i int) string { return s[all[i].start:all[i].end] }
	blank := func(i int) bool { return strings.TrimSpace(row(i)) == "" }
	table := func(i int) bool {
		return i+1 < len(all) && strings.Contains(row(i), "|") && strings.Contains(row(i+1), "|") && mdDivider.MatchString(row(i+1))
	}
	starts := func(i int) bool {
		x := row(i)
		return mdHeading.MatchString(x) || mdFence.MatchString(x) || mdNote.MatchString(x) || mdItem.MatchString(x) || mdRule.MatchString(x) ||
			strings.HasPrefix(strings.TrimSpace(x), "<!--") || table(i)
	}
	i := 0
	if len(all) > 0 {
		all[0].start += len(s) - len(strings.TrimPrefix(s, "\ufeff"))
	}
	if len(all) > 1 && row(0) == "---" {
		for j := 1; j < len(all); j++ {
			if row(j) == "---" || row(j) == "..." {
				d.gap("front_matter", s[all[0].start:all[j].end], Range{all[0].start, all[j].end})
				i = j + 1
				break
			}
		}
	}
	// gather takes the lines of one block, without what stands before the text.
	gather := func(kind string, skip int, prefix *regexp.Regexp) block {
		b := block{kind: kind}
		quote := mdQuote.MatchString(row(i))
		for first := i; i < len(all) && !blank(i) && (i == first || !starts(i) && (quote || !mdQuote.MatchString(row(i)))); i++ {
			from := all[i].start
			if i == first {
				from += skip
			} else if mdUnder.MatchString(row(i)) && kind == Text {
				break
			}
			if prefix != nil {
				from += len(prefix.FindString(s[from:all[i].end]))
			}
			b.add(piece{text: s[from:all[i].next], base: from})
		}
		return b
	}
	for i < len(all) {
		x, at := row(i), all[i]
		if blank(i) {
			i++
			continue
		}
		if m := mdFence.FindStringSubmatch(x); m != nil {
			j := i + 1
			// "$$ x $$" on one line is closed already.
			for closed := m[1] == "$$" && strings.Count(x, "$$") > 1; !closed && j < len(all); j++ {
				if closed = strings.HasPrefix(strings.TrimSpace(row(j)), m[1]) || m[1] == "$$" && strings.HasSuffix(strings.TrimSpace(row(j)), "$$"); closed {
					j++
					break
				}
			}
			d.push(block{kind: Code, pieces: []piece{{text: s[at.start:all[j-1].end], base: at.start}}})
			i = j
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(x), "<!--") {
			end := len(s)
			if n := strings.Index(s[at.start:], "-->"); n >= 0 {
				end = at.start + n + 3
			}
			d.gap("comment", s[at.start:end], Range{at.start, end})
			for i < len(all) && all[i].end <= end {
				i++
			}
			if i < len(all) && all[i].start < end {
				all[i].start = end
			}
			continue
		}
		if m := mdHeading.FindStringSubmatchIndex(x); m != nil {
			title := strings.TrimRight(x[m[1]:], " \t")
			if bare := strings.TrimRight(title, "#"); bare == "" || strings.HasSuffix(bare, " ") {
				title = bare
			}
			d.push(block{kind: heading, level: m[3] - m[2], pieces: []piece{{text: title, base: at.start + m[1]}}})
			i++
			continue
		}
		if m := mdNote.FindStringSubmatchIndex(x); m != nil {
			b := gather(Note, m[1], nil)
			b.label = x[m[2]:m[3]]
			d.push(b)
			continue
		}
		if mdRule.MatchString(x) {
			i++
			continue
		}
		if table(i) {
			i = d.pipes(s, all, i)
			continue
		}
		var b block
		if m := mdItem.FindString(x); m != "" {
			b = gather(Item, len(m), nil)
		} else {
			b = gather(Text, 0, mdQuote)
			if i < len(all) && !blank(i) && mdUnder.MatchString(row(i)) {
				b.kind, b.level = heading, 1
				if strings.Contains(row(i), "-") {
					b.level = 2
				}
				i++
			}
		}
		d.inline(&b)
		d.push(b)
	}
	return d
}

// inline takes the marks of footnotes out of a block and lists its pictures.
func (d *draft) inline(b *block) {
	if m := mdImage.FindStringSubmatchIndex(strings.TrimSpace(b.text())); m != nil && len(b.pieces) == 1 && m[0] == 0 && m[1] == len(strings.TrimSpace(b.text())) {
		p := b.pieces[0]
		lead := strings.Index(p.text, "![")
		b.kind, b.owner = Caption, d.figure(strings.TrimSpace(p.text)[m[4]:m[5]], "")
		b.pieces = []piece{{text: p.text[lead+m[2] : lead+m[3]], base: p.base + lead + m[2]}}
		return
	}
	pieces, at := b.pieces, 0
	b.pieces = nil
	for _, p := range pieces {
		for _, m := range mdImage.FindAllStringSubmatch(p.text, -1) {
			d.figure(m[2], "")
		}
		from := 0
		for _, m := range mdCall.FindAllStringSubmatchIndex(p.text, -1) {
			b.add(piece{text: p.text[from:m[0]], base: p.base + from})
			at += utf8.RuneCountInString(p.text[from:m[0]])
			b.marks = append(b.marks, mark{p.text[m[2]:m[3]], at})
			from = m[1]
		}
		b.add(piece{text: p.text[from:], base: p.base + from})
		at += utf8.RuneCountInString(p.text[from:])
	}
}

// pipes reads a table and returns the line after it.
func (d *draft) pipes(s string, all []line, i int) int {
	n := d.table("")
	for row, first := 0, i; i < len(all); i++ {
		x := s[all[i].start:all[i].end]
		if !strings.Contains(x, "|") {
			break
		}
		if i == first+1 {
			continue
		}
		at, col := all[i].start, 0
		if trimmed := strings.TrimLeft(x, " \t"); strings.HasPrefix(trimmed, "|") {
			at += len(x) - len(trimmed) + 1
		}
		for from, j := at, at; j <= all[i].end; j++ {
			if j < all[i].end && (s[j] != '|' || s[j-1] == '\\' && j > from) {
				continue
			}
			if j < all[i].end || strings.TrimSpace(s[from:j]) != "" {
				b := block{kind: CellText, table: n, row: row, col: col}
				for k := from; k < j; k++ { // \| is a bar
					if s[k] == '\\' && s[k+1] == '|' && k+1 < j {
						b.add(piece{text: s[from:k], base: from})
						from = k + 1
					}
				}
				b.add(piece{text: s[from:j], base: from})
				d.push(b)
				col++
			}
			from = j + 1
		}
		row++
	}
	return i
}
