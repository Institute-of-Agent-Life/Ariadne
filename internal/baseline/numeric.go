package baseline

import (
	"math/big"
	"regexp"
	"strings"
)

type Reading struct {
	File   string `json:"file"`
	Raw    string `json:"raw"`
	Line   int    `json:"line"`
	Text   string `json:"text"`
	Reason string `json:"reason,omitempty"`
}

type Metric struct {
	Status     string  `json:"status"`
	Run        Reading `json:"run"`
	Reference  Reading `json:"reference"`
	Difference string  `json:"difference,omitempty"`
	Tolerance  string  `json:"tolerance"`
}

type BlockDifference struct {
	RunLine        int    `json:"run_line"`
	ReferenceLine  int    `json:"reference_line"`
	Column         int    `json:"column"`
	RunText        string `json:"run_text"`
	ReferenceText  string `json:"reference_text"`
	RunField       string `json:"run_field"`
	ReferenceField string `json:"reference_field"`
}

type BlockComparison struct {
	Status          string           `json:"status"`
	RunCount        int              `json:"run_count"`
	ReferenceCount  int              `json:"reference_count"`
	RunReason       string           `json:"run_reason,omitempty"`
	ReferenceReason string           `json:"reference_reason,omitempty"`
	Tolerance       string           `json:"tolerance"`
	FirstDifference *BlockDifference `json:"first_difference,omitempty"`
}

type NumericDetails struct {
	Estimate Metric            `json:"estimate"`
	SE       Metric            `json:"se"`
	N        Metric            `json:"n"`
	Fit      map[string]Metric `json:"fit"`
	Block    BlockComparison   `json:"block"`
}

type textLine struct {
	number int
	text   string
	fields []string
}

type section struct {
	file, reason string
	count        int
	lines        []textLine
}

// Count every start independently of where the selected block ends.
func locate(file string, b []byte, rule Block) section {
	s := section{file: file}
	if len(b) == 0 {
		s.reason = "檔為空"
		return s
	}
	start, end := regexp.MustCompile(rule.Start), regexp.MustCompile(rule.End)
	active := false
	for i, raw := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		text := strings.TrimSuffix(raw, "\r")
		if active && end.MatchString(text) {
			active = false
		}
		if start.MatchString(text) {
			s.count++
			if s.count == rule.StartOccurrence {
				active = true
			}
		}
		if active {
			fields := strings.FieldsFunc(text, func(c rune) bool { return c == ' ' || c == '\t' })
			s.lines = append(s.lines, textLine{i + 1, text, fields})
		}
	}
	if len(s.lines) == 0 {
		s.reason = "區塊無法確認，找不到指定的起始行"
		return s
	}
	for _, pattern := range rule.Require {
		re := regexp.MustCompile(pattern)
		if s.find(1, func(l textLine) bool { return re.MatchString(l.text) }) == nil {
			s.reason = "區塊無法確認，缺少符合 " + pattern + " 的行"
			break
		}
	}
	return s
}

func (s section) find(occurrence int, match func(textLine) bool) *textLine {
	if s.reason != "" {
		return nil
	}
	for i, line := range s.lines {
		if match(line) {
			occurrence--
			if occurrence == 0 {
				return &s.lines[i]
			}
		}
	}
	return nil
}

var integerPattern = regexp.MustCompile("^[0-9]+$")

func (s section) read(line *textLine, field int, integer bool) Reading {
	r := Reading{File: s.file, Reason: s.reason}
	if r.Reason != "" {
		return r
	}
	if line == nil {
		r.Reason = "目標行不存在"
		return r
	}
	r.Line = line.number
	r.Text = line.text
	if field > len(line.fields) {
		r.Reason = "欄位不存在"
		return r
	}
	r.Raw = line.fields[field-1]
	if integer && !integerPattern.MatchString(r.Raw) || decimal(r.Raw) == nil {
		r.Reason = "讀值不合格式"
	}
	return r
}

func (s section) matching(pattern string, occurrence, field int, integer bool) Reading {
	re := regexp.MustCompile(pattern)
	line := s.find(occurrence, func(l textLine) bool { return re.MatchString(l.text) })
	return s.read(line, field, integer)
}

func (s section) target(term string, e Estimate) (Reading, Reading) {
	// Choose once by term. A short row cannot redirect either reading.
	l := s.find(e.Occurrence, func(l textLine) bool { return len(l.fields) >= e.TermField && l.fields[e.TermField-1] == term })
	return s.read(l, e.EstimateField, false), s.read(l, e.SEField, false)
}

func difference(a, b *big.Rat) *big.Rat {
	d := new(big.Rat).Sub(a, b)
	return d.Abs(d)
}

func metric(a, b Reading, tol string) Metric {
	m := Metric{Run: a, Reference: b, Tolerance: tol, Status: missing}
	if a.Reason != "" || b.Reason != "" {
		return m
	}
	d := difference(decimal(a.Raw), decimal(b.Raw))
	// Inputs are finite decimals, so the exact difference is finite as well.
	digits, _ := d.FloatPrec()
	m.Difference = d.FloatString(digits)
	m.Status = pass
	if d.Cmp(decimal(tol)) > 0 {
		m.Status = fail
	}
	return m
}

func equalField(a, b string, tol *big.Rat) bool {
	if a == b {
		return true
	}
	left, right := decimal(a), decimal(b)
	return left != nil && right != nil && difference(left, right).Cmp(tol) <= 0
}

func compareBlocks(a, b section, tol string) BlockComparison {
	c := BlockComparison{Status: missing, RunCount: a.count, ReferenceCount: b.count, RunReason: a.reason, ReferenceReason: b.reason, Tolerance: tol}
	if a.reason != "" || b.reason != "" || a.count != b.count {
		return c
	}
	limit := decimal(tol)
	for i := 0; i < max(len(a.lines), len(b.lines)); i++ {
		var x, y textLine
		if i < len(a.lines) {
			x = a.lines[i]
		}
		if i < len(b.lines) {
			y = b.lines[i]
		}
		col := 0
		for col < min(len(x.fields), len(y.fields)) && equalField(x.fields[col], y.fields[col], limit) {
			col++
		}
		if x.number != 0 && y.number != 0 && col == len(x.fields) && col == len(y.fields) {
			continue
		}
		diff := &BlockDifference{RunLine: x.number, ReferenceLine: y.number, Column: col + 1, RunText: x.text, ReferenceText: y.text}
		if col < len(x.fields) {
			diff.RunField = x.fields[col]
		}
		if col < len(y.fields) {
			diff.ReferenceField = y.fields[col]
		}
		c.Status = fail
		c.FirstDifference = diff
		return c
	}
	c.Status = pass
	return c
}

func (a *archive) section(m Manifest, reference bool) (section, error) {
	rule := m.Extract.Block
	file := "outputs/" + rule.File
	if reference {
		p := m.Reference.Files[rule.File]
		if p == "" {
			return section{reason: "參考未提供"}, nil
		}
		file = "evidence/reference/" + p
		if a.lost(file) {
			return section{file: file, reason: "參考檔在發布前已遺失"}, nil
		}
	} else if !a.collected(rule.File) {
		return section{file: file, reason: "運行未產生該檔"}, nil
	}
	data, err := a.evidence(file)
	if err != nil {
		return section{}, err
	}
	return locate(file, data, rule), nil
}

func (c *Comparison) missingReadings(part, left, right string) {
	if left == "" && right == "" {
		return
	}
	if left == right {
		c.gap(part, "兩側%s", left)
		return
	}
	var reasons []string
	for _, item := range []struct{ side, reason string }{{"運行", left}, {"參考", right}} {
		if item.reason == "" {
			continue
		}
		if !strings.HasPrefix(item.reason, item.side) {
			item.reason = item.side + "側" + item.reason
		}
		reasons = append(reasons, item.reason)
	}
	c.gap(part, "%s", strings.Join(reasons, "，"))
}

func (a *archive) numeric(m Manifest, c *Comparison) error {
	left, err := a.section(m, false)
	if err != nil {
		return err
	}
	right, err := a.section(m, true)
	if err != nil {
		return err
	}
	e := m.Extract
	x, se := left.target(m.Target.Term, e.Estimate)
	y, oldSE := right.target(m.Target.Term, e.Estimate)
	d := &NumericDetails{Fit: map[string]Metric{}}
	d.Estimate = metric(x, y, m.Tolerance.EstimateAbs)
	d.SE = metric(se, oldSE, m.Tolerance.SEAbs)
	n := e.N
	d.N = metric(left.matching(n.Line, n.Occurrence, n.Field, true), right.matching(n.Line, n.Occurrence, n.Field, true), "0")
	d.Block = compareBlocks(left, right, m.Tolerance.BlockAbs)
	c.NumericDetails = d
	c.Numeric = d.Block.Status
	if d.Block.Status == fail {
		diff := d.Block.FirstDifference
		switch {
		case diff.RunLine == 0:
			c.gap("numeric.block", "運行區塊缺少與參考第 %d 行對應的資料", diff.ReferenceLine)
		case diff.ReferenceLine == 0:
			c.gap("numeric.block", "運行第 %d 行超出參考區塊長度", diff.RunLine)
		default:
			c.gap("numeric.block", "區塊不同，運行第 %d 行、參考第 %d 行，第 %d 欄", diff.RunLine, diff.ReferenceLine, diff.Column)
		}
	} else if d.Block.Status == missing {
		c.missingReadings("numeric.block", left.reason, right.reason)
		if left.count != right.count {
			c.gap("numeric.block", "區塊數量不同，運行 %d 個，參考 %d 個", left.count, right.count)
		}
	}
	add := func(name string, v Metric) {
		c.Numeric = combine(c.Numeric, v.Status)
		if v.Status == fail {
			c.gap("numeric."+name, "差值 %s 超過容差 %s", v.Difference, v.Tolerance)
		}
		c.missingReadings("numeric."+name, v.Run.Reason, v.Reference.Reason)
	}
	add("estimate", d.Estimate)
	add("se", d.SE)
	add("n", d.N)
	for _, f := range e.Fit {
		v := metric(left.matching(f.Line, f.Occurrence, f.Field, false), right.matching(f.Line, f.Occurrence, f.Field, false), f.ToleranceAbs)
		d.Fit[f.Name] = v
		add("fit."+f.Name, v)
	}
	return nil
}
