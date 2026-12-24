// Package lineage resolves declared keys in a verified P01 run. It never
// executes analysis or publishes comparisons, receipts or selections.
package lineage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

type Exception struct {
	Key        string `json:"key"`
	Rule       string `json:"rule"`
	Decision   string `json:"decision"`
	ReasonCode string `json:"reason_code"`
	Note       string `json:"note"`
}

type Declaration struct {
	Exceptions  []Exception      `json:"exceptions,omitempty"`
	Schema      string           `json:"schema"`
	Synthetic   bool             `json:"synthetic"`
	Study       Study            `json:"study"`
	Branch      Branch           `json:"branch"`
	Coefficient Target           `json:"coefficient"`
	Rules       map[string]Rule  `json:"rules"`
	Levels      map[string]Level `json:"levels"`
	Theory      Theory           `json:"theory"`
	Flow        Flow             `json:"flow"`
	Binds       []Bind           `json:"binds"`
}
type Study struct {
	ID       string `json:"id"`
	Question string `json:"question"`
}
type Branch struct {
	ID      string  `json:"id"`
	Parent  *string `json:"parent"`
	Label   string  `json:"label"`
	Purpose string  `json:"purpose"`
}
type Target struct {
	Term  string `json:"term"`
	Label string `json:"label"`
}
type Rule struct {
	Label     string `json:"label"`
	Dedupe    string `json:"dedupe"`
	Weights   string `json:"weights"`
	Missing   string `json:"missing"`
	Threshold string `json:"threshold"`
	Restore   string `json:"restore"`
}
type Level struct {
	File    string            `json:"file"`
	Key     string            `json:"key"`
	Unit    string            `json:"unit,omitempty"`
	Columns map[string]string `json:"columns,omitempty"`
}
type Theory struct {
	Nodes []TheoryNode `json:"nodes"`
	Edges []TheoryEdge `json:"edges"`
}
type TheoryNode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}
type TheoryEdge struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
	Term string `json:"term,omitempty"`
}
type Flow struct {
	Nodes []FlowNode `json:"nodes"`
	Edges []FlowEdge `json:"edges"`
}
type FlowNode struct {
	ID     string   `json:"id"`
	Label  string   `json:"label"`
	Kind   string   `json:"kind"`
	Level  string   `json:"level,omitempty"`
	File   string   `json:"file,omitempty"`
	Key    string   `json:"key,omitempty"`
	Detail string   `json:"detail,omitempty"`
	Terms  []string `json:"terms,omitempty"`
}
type FlowEdge struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}
type Bind struct {
	Theory   string `json:"theory"`
	Flow     string `json:"flow"`
	Relation string `json:"relation"`
}

// The standard decoder alone accepts duplicate and case-folded keys,
// missing booleans and nulls. Check the exact shape before typed decoding.
func shape(d *json.Decoder, t reflect.Type, at string) error {
	token, err := d.Token()
	if err != nil {
		return fmt.Errorf("%s: %w", at, err)
	}
	switch t.Kind() {
	case reflect.Pointer: // branch.parent is the only nullable field
		if token == nil {
			return nil
		}
		if _, ok := token.(string); ok {
			return nil
		}
	case reflect.String:
		if s, ok := token.(string); ok && strings.TrimSpace(s) != "" {
			return nil
		}
	case reflect.Bool:
		if _, ok := token.(bool); ok {
			return nil
		}
	case reflect.Slice:
		if token != json.Delim('[') {
			break
		}
		for i := 0; d.More(); i++ {
			if err := shape(d, t.Elem(), fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
		if _, err = d.Token(); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		return nil
	case reflect.Map, reflect.Struct:
		if token != json.Delim('{') {
			break
		}
		fields := map[string]reflect.Type{}
		var required []string
		if t.Kind() == reflect.Struct {
			for i := range t.NumField() {
				f := t.Field(i)
				key, tag, _ := strings.Cut(f.Tag.Get("json"), ",")
				fields[key] = f.Type
				if tag != "omitempty" {
					required = append(required, key)
				}
			}
		}
		seen := map[string]bool{}
		for d.More() {
			v, err := d.Token()
			if err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			k, ok := v.(string)
			if !ok || strings.TrimSpace(k) == "" || seen[k] {
				return fmt.Errorf("%s.%s: 键为空或重复", at, k)
			}
			seen[k] = true
			sub := fields[k]
			if t.Kind() == reflect.Map {
				sub = t.Elem()
			}
			if sub == nil {
				return fmt.Errorf("%s.%s: 未知字段", at, k)
			}
			if err := shape(d, sub, at+"."+k); err != nil {
				return err
			}
		}
		if _, err = d.Token(); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		for _, k := range required {
			if !seen[k] {
				return fmt.Errorf("%s.%s: 缺少字段", at, k)
			}
		}
		return nil
	}
	return fmt.Errorf("%s: 字段类型错误或内容为空", at)
}

const declarationSchema = "ariadne.lineage/v1"

var idPattern = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,47}$")
var columns = map[string][]string{
	"sample":     {},
	"unit":       {"product", "time", "value", "numerator", "denominator", "status", "in_sample"},
	"membership": {"kept", "reason_code", "reason", "weight", "in_numerator", "group", "representative", "rule", "rule_version", "label_version", "label_state"},
	"record":     {"text", "account", "order", "source"},
}

func one(s string, values ...string) bool { return slices.Contains(values, s) }

// ParseDeclaration validates a declaration against the archived manifest,
// its single sample key and the inventory, without opening any named path.
func ParseDeclaration(raw []byte, synthetic bool, term, sample, key string, inventory map[string]bool) (*Declaration, error) {
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("$: 无效 UTF-8")
	}
	var d Declaration
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := shape(dec, reflect.TypeOf(d), "$"); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("$: 多余的 JSON 内容")
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	switch {
	case d.Schema != declarationSchema:
		return nil, fmt.Errorf("$.schema: 不支持的版本")
	case d.Synthetic != synthetic:
		return nil, fmt.Errorf("$.synthetic: synthetic_mismatch")
	case !idPattern.MatchString(d.Study.ID):
		return nil, fmt.Errorf("$.study.id: 格式错误")
	case !idPattern.MatchString(d.Branch.ID):
		return nil, fmt.Errorf("$.branch.id: 格式错误")
	case d.Coefficient.Term != term:
		return nil, fmt.Errorf("$.coefficient.term: 与目标项不符")
	case d.Levels["sample"].File != sample:
		return nil, fmt.Errorf("$.levels.sample.file: 缺少名单或与运行产物不符")
	case key == "" || d.Levels["sample"].Key != key:
		return nil, fmt.Errorf("$.levels.sample.key: 必须对应唯一名单键")
	}
	fileOK := func(p string) bool {
		return (strings.HasPrefix(p, "outputs/") || strings.HasPrefix(p, "evidence/files/")) && inventory[p]
	}
	for _, name := range slices.Sorted(maps.Keys(d.Levels)) {
		l := d.Levels[name]
		at := "$.levels." + name
		fields, ok := columns[name]
		if !ok {
			return nil, fmt.Errorf("%s: 未知层级", at)
		}
		if !fileOK(l.File) {
			return nil, fmt.Errorf("%s.file: 未登记 %s", at, l.File)
		}
		if one(name, "membership", "record") != (l.Unit != "") {
			return nil, fmt.Errorf("%s.unit: 缺少或不适用", at)
		}
		if name == "sample" && l.Columns != nil {
			return nil, fmt.Errorf("%s.columns: 不适用", at)
		}
		for _, f := range fields {
			if l.Columns[f] == "" && f != "source" && f != "label_state" {
				return nil, fmt.Errorf("%s.columns.%s: 缺少列声明", at, f)
			}
		}
		for _, f := range slices.Sorted(maps.Keys(l.Columns)) {
			if !slices.Contains(fields, f) {
				return nil, fmt.Errorf("%s.columns.%s: 未知列", at, f)
			}
		}
	}
	seen := map[string]bool{}
	for i, x := range d.Exceptions {
		if _, ok := d.Rules[x.Rule]; !ok || seen[x.Key] || x.ReasonCode != "exception_restore" || x.Decision != "kept" {
			return nil, fmt.Errorf("$.exceptions[%d]: 重复键或无效例外", i)
		}
		seen[x.Key] = true
	}
	if err := d.validateGraphs(fileOK); err != nil {
		return nil, err
	}
	return &d, nil
}

func (d *Declaration) validateGraphs(fileOK func(string) bool) error {
	nodes, edges := map[string]bool{}, map[string]bool{}
	for i, n := range d.Theory.Nodes {
		if nodes[n.ID] {
			return fmt.Errorf("$.theory.nodes[%d].id: 重复", i)
		}
		nodes[n.ID] = true
		if !one(n.Kind, "construct", "control", "mediator", "moderator") {
			return fmt.Errorf("$.theory.nodes[%d].kind: 未知类型", i)
		}
	}
	for i, e := range d.Theory.Edges {
		if nodes[e.ID] || edges[e.ID] {
			return fmt.Errorf("$.theory.edges[%d].id: 重复", i)
		}
		edges[e.ID] = true
	}
	for i, e := range d.Theory.Edges {
		if !one(e.Kind, "effect", "control", "mediation", "moderation") {
			return fmt.Errorf("$.theory.edges[%d].kind: 未知类型", i)
		}
		if !nodes[e.From] {
			return fmt.Errorf("$.theory.edges[%d].from: 未知节点", i)
		}
		valid := nodes[e.To]
		if e.Kind == "moderation" {
			valid = edges[e.To]
		}
		if !valid {
			return fmt.Errorf("$.theory.edges[%d].to: 引用无效", i)
		}
	}
	flow, ids := map[string]bool{}, map[string]bool{}
	for i, n := range d.Flow.Nodes {
		at := fmt.Sprintf("$.flow.nodes[%d]", i)
		if ids[n.ID] {
			return fmt.Errorf("%s.id: 重复", at)
		}
		flow[n.ID] = true
		ids[n.ID] = true
		var allowed []string
		switch n.Kind {
		case "source", "cleaning", "aggregate", "sample":
			if _, ok := columns[n.Level]; !ok {
				return fmt.Errorf("%s.level: 缺少或未知层级", at)
			}
			allowed = []string{"level"}
		case "input":
			if !fileOK(n.File) {
				return fmt.Errorf("%s.file: 未登记 %s", at, n.File)
			}
			if n.Key == "" {
				return fmt.Errorf("%s.key: 缺少键", at)
			}
			allowed = []string{"file", "key"}
		case "transform":
			if n.Detail == "" {
				return fmt.Errorf("%s.detail: 缺少变换说明", at)
			}
			allowed = []string{"detail"}
		case "estimate":
			if !slices.Contains(n.Terms, d.Coefficient.Term) {
				return fmt.Errorf("%s.terms: 缺少目标项", at)
			}
			allowed = []string{"terms"}
		default:
			return fmt.Errorf("%s.kind: 未知类型", at)
		}
		for _, field := range []struct {
			name string
			set  bool
		}{{"level", n.Level != ""}, {"file", n.File != ""}, {"key", n.Key != ""}, {"detail", n.Detail != ""}, {"terms", n.Terms != nil}} {
			if field.set && !slices.Contains(allowed, field.name) {
				return fmt.Errorf("%s.%s: 不适用", at, field.name)
			}
		}
	}
	for i, e := range d.Flow.Edges {
		if ids[e.ID] {
			return fmt.Errorf("$.flow.edges[%d].id: 重复", i)
		}
		ids[e.ID] = true
		if !flow[e.From] {
			return fmt.Errorf("$.flow.edges[%d].from: 未知节点", i)
		}
		if !flow[e.To] {
			return fmt.Errorf("$.flow.edges[%d].to: 未知节点", i)
		}
	}
	for i, b := range d.Binds {
		if !nodes[b.Theory] && !edges[b.Theory] {
			return fmt.Errorf("$.binds[%d].theory: 未知对象", i)
		}
		if !flow[b.Flow] {
			return fmt.Errorf("$.binds[%d].flow: 未知节点", i)
		}
		if !one(b.Relation, "measured_by", "cleaned_by", "transformed_by", "estimated_by") {
			return fmt.Errorf("$.binds[%d].relation: 未知关系", i)
		}
	}
	return nil
}
