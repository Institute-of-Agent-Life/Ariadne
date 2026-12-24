package baseline

import (
	"fmt"
	"reflect"
	"strings"
)

const (
	pass    = "pass"
	fail    = "fail"
	missing = "missing"
)

type Comparison struct {
	Schema            string             `json:"schema"`
	RunJSONSHA256     string             `json:"run_json_sha256"`
	ManifestSHA256    string             `json:"manifest_sha256"`
	ResidualRisks     []string           `json:"residual_risks"`
	Runs              string             `json:"runs"`
	Numeric           string             `json:"numeric"`
	Provenance        string             `json:"provenance"`
	Membership        string             `json:"membership"`
	NumericDetails    *NumericDetails    `json:"numeric_details,omitempty"`
	ProvenanceDetails map[string]string  `json:"provenance_details,omitempty"`
	MembershipDetails *MembershipDetails `json:"membership_details,omitempty"`
	Reproduced        bool               `json:"reproduced"`
	Gaps              []string           `json:"gaps"`
}

func combine(a, b string) string {
	if a == fail || b == fail {
		return fail
	}
	if a == missing || b == missing {
		return missing
	}
	return pass
}

func (c *Comparison) gap(part, format string, args ...any) {
	c.Gaps = append(c.Gaps, part+"　"+fmt.Sprintf(format, args...)+"。")
}

func (a *archive) collected(p string) bool {
	if a.lost("outputs/" + p) {
		return false
	}
	for _, o := range a.record.Outputs {
		if o.Path == p {
			return o.Error == "" && o.SHA256 != "" && a.inventory["outputs/"+p] != ""
		}
	}
	return false
}

func (a *archive) recompute() (*Comparison, error) {
	r := &a.record
	c := &Comparison{Schema: "ariadne.comparison/v1", RunJSONSHA256: a.runHash, ManifestSHA256: r.ManifestSHA256,
		ResidualRisks: []string{
			"不能證明程式沒有讀取登記檔以外的本機檔案。",
			"文字輸出按位置定位目標區塊，整個區塊在容差內與參考相同、且兩側區塊總數相同時視為同一模型。",
			"同一使用者可整體改寫運行目錄與回執檔，確認摘要也可被重算。",
			"採納檔建立後、完成回執寫入前中斷，隨後又刪除採納檔，此時與未完成的嘗試無法區分。",
		}, Gaps: []string{}, Runs: fail, Numeric: missing, Provenance: missing, Membership: missing}
	for _, f := range r.Files {
		if f.Role == "input" && f.Rows == nil {
			c.gap("rows", "%s 的輸入行數無法核對（%s）", f.Path, f.RowsReason)
		}
	}
	if r.Status == "refused" {
		if r.Refusal == nil {
			return nil, fmt.Errorf("拒絕記錄缺少原因")
		}
		reason := r.Refusal.Kind + "，" + r.Refusal.Reason
		if len(r.Refusal.Paths) > 0 {
			reason += "，涉及 " + strings.Join(r.Refusal.Paths, "、")
		}
		for _, part := range []string{"runs", "numeric", "provenance", "membership"} {
			c.gap(part, "運行被拒絕，%s", reason)
		}
		return c, nil
	}
	raw, err := a.evidence("manifest.json")
	if err != nil {
		return nil, err
	}
	m, digest, err := decode(raw)
	if err != nil {
		return nil, err
	}
	if problem := validate(&m, nil); problem != nil {
		return nil, fmt.Errorf("固定清單無效，%s", problem.Reason)
	}
	switch r.Status {
	case "succeeded":
		c.Runs = pass
	case "not_run":
		c.Runs = missing
		c.gap("runs", "未執行原分析")
	case "failed", "timed_out":
		c.gap("runs", "運行狀態為 %s", r.Status)
	default:
		return nil, fmt.Errorf("無效的運行狀態 %q", r.Status)
	}
	for _, step := range m.Steps {
		for _, p := range step.products() {
			if !a.collected(p) {
				c.Runs = fail
				c.gap("runs", "未成功收集 %s", p)
			}
		}
	}
	if m.Reference.Kind == "transcribed" {
		c.gap("numeric", "只有轉錄值，無法核對原始輸出區塊")
		c.gap("membership", "缺少可核對的樣本名單")
	} else {
		if err = a.numeric(m, c); err != nil {
			return nil, err
		}
		if err = a.membership(m, c); err != nil {
			return nil, err
		}
	}
	if err = a.provenance(m, digest, c); err != nil {
		return nil, err
	}
	c.Reproduced = m.Reference.Kind == "output" && c.Runs == pass && c.Numeric == pass && c.Provenance == pass && c.Membership == pass
	return c, nil
}

func (a *archive) provenance(m Manifest, digest string, c *Comparison) error {
	r := &a.record
	ref := m.Reference
	parts := map[string]string{"confirmation": pass, "spec": pass, "files": pass, "commands": pass, "env": pass, "work_integrity": pass, "originals": pass}
	c.ProvenanceDetails = parts
	c.Provenance = pass
	issue := func(part, status, reason string, args ...any) {
		parts[part] = combine(parts[part], status)
		c.Provenance = combine(c.Provenance, status)
		c.gap("provenance."+part, reason, args...)
	}
	if m.Confirmation == nil {
		issue("confirmation", missing, "清單尚未經研究者確認")
	} else if m.Confirmation.Digest != digest {
		issue("confirmation", fail, "研究者確認的摘要與目前清單不同")
	}
	completeSpec := func(s *Spec) bool {
		return s != nil && strings.TrimSpace(s.Model) != "" && strings.TrimSpace(s.Parameters) != "" && strings.TrimSpace(s.Sample) != ""
	}
	if !completeSpec(m.Spec) || !completeSpec(ref.Spec) {
		issue("spec", missing, "運行或參考規格缺少樣本、模型或參數")
	} else if *m.Spec != *ref.Spec {
		issue("spec", fail, "運行與參考的樣本、模型或參數不同")
	}

	files := map[string]string{}
	for _, f := range r.Files {
		files[f.Path] = f.SHA256
	}
	var script, input bool
	for _, f := range m.Files {
		script = script || f.Role == "script"
		input = input || f.Role == "input"
		old, actual := ref.FileSHA256[f.Path], files[f.Path]
		if old == "" {
			issue("files", missing, "未提供 %s 的歷史雜湊", f.Path)
		}
		if actual == "" {
			issue("files", missing, "缺少 %s 的運行雜湊", f.Path)
		} else if old != "" && old != actual {
			issue("files", fail, "%s 的雜湊與歷史記錄不同", f.Path)
		}
	}
	if !script {
		issue("files", missing, "未登記原分析腳本")
	}
	if !input {
		issue("files", missing, "未登記輸入檔")
	}

	if len(m.Steps) == 0 {
		issue("commands", missing, "沒有原分析命令")
	}
	for _, step := range m.Steps {
		if step.Role != "original" {
			continue
		}
		prior, known := ref.Commands[step.Name]
		if !known {
			issue("commands", missing, "未提供 %s 的歷史命令", step.Name)
			continue
		}
		var actual Command
		for _, s := range r.Steps {
			if s.Name == step.Name && s.Role == "original" {
				actual.Workdir = s.Workdir
				for _, stage := range s.Stages {
					actual.Pipeline = append(actual.Pipeline, stage.Argv)
				}
			}
		}
		if len(actual.Pipeline) == 0 {
			issue("commands", missing, "缺少 %s 的實際命令", step.Name)
		} else if !reflect.DeepEqual(actual, prior) {
			issue("commands", fail, "%s 的工作目錄或管線與歷史記錄不同", step.Name)
		}
	}
	if len(m.EnvProbes) == 0 {
		issue("env", missing, "未登記環境探測")
	}
	probes := map[string]ProbeRecord{}
	for _, p := range r.EnvProbes {
		probes[p.Name] = p
	}
	for _, probe := range m.EnvProbes {
		name := probe.Name
		expected := strings.TrimSpace(ref.Env[name])
		if expected == "" {
			issue("env", missing, "未提供 %s 的歷史環境值", name)
		}
		p, ok := probes[name]
		if !ok {
			issue("env", missing, "缺少 %s 的環境探測結果", name)
			continue
		}
		if p.ExitCode == nil || *p.ExitCode != 0 || p.TimedOut || p.Error != "" {
			issue("env", fail, "%s 探測失敗或超時", name)
			continue
		}
		if a.lost(p.Stdout) {
			issue("env", missing, "%s 的探測輸出在發布前已遺失", name)
			continue
		}
		if expected != "" {
			b, err := a.evidence(p.Stdout)
			if err != nil {
				return err
			}
			if strings.TrimSpace(string(b)) != expected {
				issue("env", fail, "%s 的探測輸出與歷史環境不同", name)
			}
		}
	}
	for _, s := range r.Steps {
		for _, changes := range [][]Change{s.Before, s.After} {
			for _, ch := range changes {
				issue("work_integrity", fail, "步驟 %s 重驗時發現 %s 變動或無法讀取", s.Name, ch.Path)
			}
		}
	}
	for _, p := range r.UndeclaredFiles {
		issue("work_integrity", fail, "執行區出現未登記檔案 %s", p)
	}
	for _, ch := range r.EvidenceChanged {
		issue("work_integrity", fail, "固定證據 %s 已變動或無法讀取", ch.Path)
	}
	for _, ch := range r.OriginalsUnchanged {
		issue("originals", fail, "研究副本的 %s 已變動或無法讀取", ch.Path)
	}
	return nil
}
