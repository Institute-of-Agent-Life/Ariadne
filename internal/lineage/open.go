package lineage

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math/big"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

var (
	ErrIneligible = errors.New("运行不合格")
	ErrNotFound   = errors.New("找不到对象")
	ErrBadRequest = errors.New("无效的路径或语境")
)

type Check struct {
	OK     bool    `json:"ok"`
	Reason *string `json:"reason"`
}
type RunCheck struct {
	Check
	Status string `json:"status"`
}
type Eligibility struct {
	Archive Check    `json:"archive"`
	Run     RunCheck `json:"run"`
	Extract Check    `json:"extract"`
	Lineage Check    `json:"lineage"`
}

func (q Eligibility) OK() bool { return q.Archive.OK && q.Run.OK && q.Extract.OK && q.Lineage.OK }
func fail(reason string) Check { return Check{Reason: &reason} }
func ptr[T any](s T) *T        { return &s }
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Run is a point-in-time view. Open it anew for each request so subsequent
// changes to receipts and files must pass verification again.
type Run struct {
	exceptions                      map[string]Exception
	ID                              string
	Eligibility                     Eligibility
	Declaration                     *Declaration
	coefficient                     Coefficient
	sample, units, members, records *table
	states                          map[string]*unitState
	inputs                          map[string]*table
}

func Open(dir string) *Run {
	pending := fail("前置核验未通过")
	r := &Run{ID: filepath.Base(dir), Eligibility: Eligibility{Archive: pending, Run: RunCheck{Check: pending}, Extract: pending, Lineage: pending}}
	v, err := baseline.OpenVerified(dir)
	if err != nil {
		r.Eligibility.Archive = fail(err.Error())
		return r
	}
	defer v.Close()
	if err = r.load(v, false); err != nil {
		r.Eligibility.Archive = fail(err.Error())
		r.Declaration = nil
	}
	return r
}

// load reads the run. For a diagnosis it goes on without a coefficient, and from
// a run that failed with its evidence intact.
func (r *Run) load(v *baseline.VerifiedRun, diagnosis bool) error {
	lenient := diagnosis && NoEstimate(v)
	q := &r.Eligibility
	q.Archive = Check{OK: true}
	rec, m := v.Record, v.Manifest
	q.Run.Status = rec.Status
	var reasons []string
	if rec.Status != "succeeded" && !(lenient && rec.Status == "failed") {
		reasons = append(reasons, "运行状态 "+rec.Status)
	}
	if len(rec.EvidenceChanged) > 0 {
		reasons = append(reasons, "evidence_changed")
	}
	if len(rec.OriginalsUnchanged) > 0 {
		reasons = append(reasons, "originals_unchanged")
	}
	if len(reasons) > 0 {
		q.Run.Check = fail(strings.Join(reasons, "，"))
	} else {
		q.Run.OK = true
		q.Run.Reason = nil
	}
	if rec.Status == "refused" {
		return nil
	}

	// An intact declaration can still identify a failed run on the tree.
	var declarations []string
	for _, f := range m.Files {
		if f.Role == "support" && strings.HasSuffix(f.Path, ".lineage.json") {
			declarations = append(declarations, "evidence/files/"+f.Path)
		}
	}
	inv := map[string]bool{}
	for _, entry := range rec.Inventory {
		inv[entry.Path] = true
	}
	var sample, key string
	if m.Extract != nil && m.Extract.Sample != nil {
		s := m.Extract.Sample
		sample = "outputs/" + s.File
		if len(s.KeyCols) == 1 {
			key = s.KeyCols[0]
		}
	}
	n, err := strconv.Atoi(v.N.Raw)
	if lenient && v.N.Reason != "" {
		n, err = v.Sample.Rows, nil
	}
	unread := v.Estimate.Reason != "" || v.SE.Reason != "" || v.N.Reason != ""
	switch {
	case sample == "":
		q.Extract = fail("缺少 extract.sample")
	case unread && !lenient || err != nil:
		q.Extract = fail(fmt.Sprintf("目标项抽取失败 estimate=%s se=%s n=%s", v.Estimate.Reason, v.SE.Reason, v.N.Reason))
	case v.Sample.Reason != "":
		q.Extract = fail(v.Sample.Reason)
	case len(v.Sample.EmptyKeys)+len(v.Sample.Duplicates) > 0:
		q.Extract = fail(fmt.Sprintf("名单空键行 %v，重复键 %v", v.Sample.EmptyRows, v.Sample.Duplicates))
	case n != v.Sample.Rows:
		q.Extract = fail(fmt.Sprintf("名单行数 %d 与 n=%d 不符", v.Sample.Rows, n))
	default:
		q.Extract = Check{OK: true}
	}
	switch len(declarations) {
	case 0:
		q.Lineage = fail("missing: 未登记来源声明")
		return nil
	case 1:
	default:
		q.Lineage = fail("invalid: $.files 存在多份来源声明")
		return nil
	}
	if !inv[declarations[0]] {
		q.Lineage = fail("missing: 声明未入册")
		return nil
	}
	raw, err := v.Evidence(declarations[0])
	if err != nil {
		return err
	}
	d, err := ParseDeclaration(raw, m.Synthetic, m.Target.Term, sample, key, inv)
	if err != nil {
		q.Lineage = fail("invalid: " + err.Error())
		return nil
	}
	r.Declaration = d
	q.Lineage = Check{OK: true}
	if !q.OK() {
		return nil
	}
	r.coefficient = Coefficient{Term: d.Coefficient.Term, Label: d.Coefficient.Label, Estimate: v.Estimate.Raw, SE: v.SE.Raw, N: n}
	if diagnosis {
		r.coefficient.Estimate, r.coefficient.SE = "", ""
	}
	for _, item := range []struct {
		name string
		dst  **table
	}{{"sample", &r.sample}, {"unit", &r.units}, {"membership", &r.members}, {"record", &r.records}} {
		*item.dst, err = loadTable(v, item.name, d.Levels[item.name], d.Rules)
		if err != nil {
			return err
		}
		if item.name == "sample" && r.sample.issue != nil {
			q.Extract = fail(r.sample.issue.detail)
			return nil
		}
	}
	r.inputs = map[string]*table{}
	for _, node := range d.Flow.Nodes {
		if node.Kind == "input" {
			r.inputs[node.ID], err = loadTable(v, "input", Level{File: node.File, Key: node.Key}, nil)
			if err != nil {
				return err
			}
		}
	}
	r.index()
	return nil
}

type problem struct {
	reason, detail string
	keys           []string
}

// TableError says what is wrong with a table and where, without any of its cells.
type TableError struct {
	File, Column string // Column is empty if the whole row or table is concerned
	Row          int    // counts the rows below the header from 1, and is 0 for the header
	Reason       string
}

func (e *TableError) Error() string {
	at := e.File
	if e.Row > 0 {
		at += fmt.Sprintf(" 第 %d 行", e.Row)
	}
	if e.Column != "" {
		at += " 列 " + e.Column
	}
	return at + "：" + e.Reason
}

// CheckTable finds in the bytes of one table what opening a run would find.
func CheckTable(raw []byte, name string, l Level, rules map[string]Rule) error {
	var reader *csv.Reader
	if utf8.Valid(raw) {
		reader = baseline.NewCSVReader(raw)
	}
	t := readTable(reader, name, l, rules)
	if t.issue == nil {
		return nil
	}
	e := t.fault
	e.File = l.File
	if e.Reason == "" {
		e.Reason = t.issue.detail
	}
	return &e
}

type row map[string]string
type table struct {
	keys  []string
	rows  map[string]row
	issue *problem
	fault TableError // the place of an issue in a row
}

func broken(reason, detail string, keys ...string) *table {
	return &table{issue: &problem{reason, detail, keys}}
}

func loadTable(v *baseline.VerifiedRun, name string, l Level, rules map[string]Rule) (*table, error) {
	if l.File == "" {
		return broken("missing_level", "该步没有来源映射"), nil
	}
	reader, err := v.CSV(l.File)
	if err != nil {
		return nil, err
	}
	return readTable(reader, name, l, rules), nil
}

// readTable is given no reader for bytes that are not valid UTF-8 CSV.
func readTable(reader *csv.Reader, name string, l Level, rules map[string]Rule) *table {
	if reader == nil {
		return broken("invalid_value", "无效的 UTF-8 或 CSV 换行")
	}
	header, err := reader.Read()
	if err != nil {
		return broken("invalid_value", "CSV 表头无法解析")
	}
	positions := map[string]int{}
	for i, k := range header {
		if _, ok := positions[k]; ok {
			return broken("invalid_value", "表头重复 "+k)
		}
		positions[k] = i
	}
	index := map[string]int{}
	for _, k := range append([]string{"key", "unit"}, columns[name]...) {
		col := l.column(k)
		if col == "" {
			continue
		}
		i, ok := positions[col]
		if !ok {
			return broken("missing_column", "缺少列 "+col)
		}
		index[k] = i
	}
	t := &table{rows: map[string]row{}}
	var invalid []string
	var detail string
	var first TableError
	for n := 1; ; n++ {
		cells, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return broken("invalid_value", "CSV 无法解析 "+err.Error())
		}
		x := row{}
		for k, i := range index {
			x[k] = cells[i]
		}
		id := x["key"]
		column, reason, value := validateRow(name, x, rules)
		if id == "" || t.rows[id] != nil {
			column, reason, value = "key", "键为空或重复", ""
		}
		if reason != "" {
			if detail == "" {
				detail = reason + value
				first = TableError{Column: l.column(column), Row: n, Reason: reason}
			}
			if !slices.Contains(invalid, id) {
				invalid = append(invalid, id)
			}
		}
		t.rows[id] = x
		t.keys = append(t.keys, id)
	}
	if len(invalid) > 0 {
		t = broken("invalid_value", detail, invalid...)
		t.fault = first
	}
	return t
}

func (l Level) column(k string) string {
	switch k {
	case "key":
		return l.Key
	case "unit":
		return l.Unit
	}
	return l.Columns[k]
}

var decimalPattern = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

func number(s string) *big.Rat {
	if !decimalPattern.MatchString(s) {
		return nil
	}
	n, _ := new(big.Rat).SetString(s)
	return n
}

// validateRow names the first column with a cell that its level does not allow.
// Only the third result, which ends the reason, quotes the table.
func validateRow(name string, x row, rules map[string]Rule) (column, reason, value string) {
	if one(name, "membership", "record") && x["unit"] == "" {
		return "unit", "缺少单位键", ""
	}
	flag := func(k string) bool { return one(x[k], "0", "1") }
	numeric := func(k string) bool { return number(x[k]) != nil }
	failing := func(ok func(string) bool, columns ...string) bool {
		i := slices.IndexFunc(columns, func(k string) bool { return !ok(k) })
		if i >= 0 {
			column = columns[i]
		}
		return i >= 0
	}
	switch name {
	case "unit":
		status := func(k string) bool { return one(x[k], "computable", "not_computable") }
		if failing(flag, "in_sample") || failing(status, "status") {
			return column, "无效的入样标志或状态", ""
		}
		if failing(numeric, "numerator", "denominator") || x["value"] != "" && failing(numeric, "value") {
			return column, "无效的分子、分母或比例", ""
		}
	case "membership":
		if !one(x["label_state"], "", "determined", "undetermined") {
			return "label_state", "无效的标签状态", ""
		}
		if failing(flag, "kept", "in_numerator") || failing(numeric, "weight") {
			return column, "无效的保留标志、分子标志或权重", ""
		}
		if _, ok := rules[x["rule"]]; !ok {
			return "rule", "未定义的规则", " " + x["rule"]
		}
	case "record":
		if n, err := strconv.ParseUint(x["order"], 10, 64); err != nil || n == 0 {
			return "order", "无效的原始顺序", ""
		}
	}
	return "", "", ""
}
