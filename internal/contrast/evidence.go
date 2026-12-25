// Package contrast compares immutable P01 archives using P02 paths and pinned P03 proposals.
package contrast

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

var identifier = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]*$")

type reader struct {
	// Non-nil only after preflight. Reuse the verified versions during replay.
	plan    *branch.Sweep
	summary *branch.Summary
	hashes  map[string]string
	file    func(root, name string) ([]byte, error)
	open    func(dir string) (*baseline.VerifiedRun, error)
}

func newReader() reader { return reader{file: readFile, open: baseline.OpenVerified} }

type observation struct {
	Row
	leversHash string
	unitHash   string
	proposal   *branch.Proposal
	paths      *lineage.Run
	unitKey    string
	normalized [][]string
	models     map[string]string // the flags of the levers that turn the model
	exempt     map[string]bool
	x          *big.Rat
	kept       []string
	ratios     map[string]Ratio
	imprecise  bool
}

type Ratio struct {
	Numerator   string  `json:"numerator"`
	Denominator string  `json:"denominator"`
	Value       *string `json:"value"`
}

func ratio(u *lineage.Unit) *Ratio {
	if u == nil || u.Numerator == nil || u.Denominator == nil {
		return nil
	}
	return &Ratio{u.Numerator.Value, u.Denominator.Value, u.Value}
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Validate the proposal and the exact preview, never the latest version.
func pinned(d *branch.Dispatcher, id, content string, n int, hash string) (*branch.Proposal, error) {
	p, e := d.Proposal(id)
	if e != nil || p.ContentSHA256 != content {
		return nil, fmt.Errorf("提案摘要不符 %s", id)
	}
	v, e := d.ReadPreview(id, n)
	if e != nil || v.ContentSHA256 != content || !v.InScope || v.Status != "succeeded" && v.Status != "gap" {
		return nil, fmt.Errorf("預覽無效 %s:%d", id, n)
	}
	b, e := json.Marshal(v)
	if e != nil || digest(b) != hash {
		return nil, fmt.Errorf("預覽摘要不符 %s:%d", id, n)
	}
	return p, nil
}

func (r *observation) bind(d *branch.Dispatcher) error {
	x := r.Derivation
	if x == nil {
		return nil
	}
	p, e := pinned(d, x.Proposal, x.ContentSHA256, x.Preview.Version, x.Preview.SHA256)
	if e != nil {
		return e
	}
	if x.Mode != "run" || p.Base.Run != x.BaseRun || p.Base.RunSHA256 != x.BaseRunSHA256 || !reflect.DeepEqual(p.Changes, x.Changes) || p.ID != r.Branch {
		return fmt.Errorf("派生綁定不符 %s", r.Run)
	}
	r.proposal = p
	return nil
}

// Remove only declared lever arguments, preserving stage boundaries and argv order.
func (r *observation) command(m baseline.Manifest, l branch.Levers) error {
	r.Levers = map[string][]string{}
	r.exempt, r.models = map[string]bool{}, map[string]string{}
	if l.Batch != nil {
		r.exempt[l.Batch.File] = true
	}
	for _, step := range m.Steps {
		if step.Role != "original" {
			continue
		}
		r.Commands = step.Pipeline
		r.Workdir = step.Workdir
		r.normalized = slices.Clone(step.Pipeline)
		if l.Step != step.Name || l.Stage < 0 || l.Stage >= len(step.Pipeline) {
			return fmt.Errorf("估計步驟不符")
		}
		args := step.Pipeline[l.Stage]
		flags := map[string]branch.Lever{}
		positions := map[int]bool{}
		for _, lever := range l.Levers {
			for _, v := range lever.Values {
				if v.File != "" {
					r.exempt[v.File] = true
				}
			}
			switch lever.Kind {
			case "enum":
				i := lever.Position
				if i < 1 || i >= len(args) {
					return fmt.Errorf("槓桿位置無效")
				}
				positions[i] = true
				for id, v := range lever.Values {
					if args[i] == v.Argv.Word {
						r.Levers[lever.ID] = append(r.Levers[lever.ID], id)
					}
				}
				if len(r.Levers[lever.ID]) != 1 {
					return fmt.Errorf("槓桿值無效 %s", lever.ID)
				}
			case "model":
				value, at, e := lever.Setting(args)
				if e != nil {
					return e
				}
				r.Levers[lever.ID], r.models[lever.ID] = []string{value}, lever.Flag
				if at >= 0 {
					positions[at] = true
					if !strings.Contains(args[at], "=") {
						positions[at+1] = true
					}
				}
			case "set", "option":
				flags[lever.Flag] = lever
				r.Levers[lever.ID] = []string{}
				if lever.Kind == "option" {
					r.Levers[lever.ID] = []string{lever.Default}
				}
			default:
				return fmt.Errorf("未知槓桿 %s", lever.ID)
			}
		}
		var fixed []string
		for i := 0; i < len(args); i++ {
			if positions[i] {
				continue
			}
			flag, value, eq := strings.Cut(args[i], "=")
			lever, ok := flags[flag]
			if !ok || i == 0 {
				fixed = append(fixed, args[i])
				continue
			}
			if !eq {
				i++
				if i >= len(args) || positions[i] {
					return fmt.Errorf("缺少參數 %s", flag)
				}
				value = args[i]
			}
			if lever.Kind == "option" {
				r.Levers[lever.ID] = []string{value}
			} else {
				r.Levers[lever.ID] = append(r.Levers[lever.ID], value)
			}
		}
		for _, values := range r.Levers {
			slices.Sort(values)
		}
		r.normalized[l.Stage] = fixed
		return nil
	}
	return fmt.Errorf("缺少估計步驟")
}

func (src reader) readRun(runs, id, focus string) (*observation, error) {
	if !identifier.MatchString(id) {
		return nil, fmt.Errorf("無效運行 id %q", id)
	}
	dir := filepath.Join(runs, id)
	v, err := src.open(dir)
	if err != nil {
		return nil, fmt.Errorf("運行 %s 封存核驗失敗: %w", id, err)
	}
	defer v.Close()
	if src.hashes != nil && src.hashes[id] != v.RunSHA256() {
		return nil, fmt.Errorf("運行 %s 的 run_sha256 在預檢後改變", id)
	}
	m := v.Manifest
	r := &observation{paths: lineage.Open(dir), ratios: map[string]Ratio{}}
	r.Derivation = v.Record.Derivation
	r.Run = id
	r.RunSHA256 = v.RunSHA256()
	r.RunStatus = v.Record.Status
	r.Term = m.Target.Term
	r.Synthetic = m.Synthetic
	if m.Spec != nil {
		r.Model = m.Spec.Model
	}
	r.Eligibility = r.paths.Eligibility
	decl := r.paths.Declaration
	// A gap produces no sample, so P02 cannot validate all declared paths.
	// Use the archived identifiers for display only. Never grant eligibility.
	if decl == nil && r.RunStatus != "succeeded" {
		for _, f := range m.Files {
			if f.Role != "support" || !strings.HasSuffix(f.Path, ".lineage.json") {
				continue
			}
			data, err := v.Evidence("evidence/files/" + f.Path)
			var meta lineage.Declaration
			if err != nil || decl != nil || json.Unmarshal(data, &meta) != nil || meta.Schema != "ariadne.lineage/v1" || meta.Synthetic != m.Synthetic || meta.Coefficient.Term != m.Target.Term {
				return nil, fmt.Errorf("派生聲明識別資料無效 %s", id)
			}
			decl = &meta
		}
	}
	if decl != nil {
		r.Study = decl.Study.ID
		r.Branch = decl.Branch.ID
		r.BranchLabel = decl.Branch.Label
		if unit, ok := decl.Levels["unit"]; ok {
			r.unitKey = unit.Key + "\x00" + decl.Levels["sample"].Key
			for _, entry := range v.Record.Inventory {
				if entry.Path == unit.File {
					r.unitHash = entry.SHA256
				}
			}
		}
	}
	if !reflect.DeepEqual(m.Derivation, r.Derivation) {
		return nil, fmt.Errorf("清單與運行派生資料不同 %s", id)
	}
	r.Inputs = map[string]string{}
	for _, f := range v.Record.Files {
		if f.Role == "input" {
			r.Inputs[f.Path] = f.SHA256
		}
	}
	var l branch.Levers
	data, e := v.Evidence("evidence/files/levers.json")
	r.leversHash = digest(data)
	if e == nil {
		_, e = DecodeUnique(data, &l)
	}
	if e != nil || l.Schema != "ariadne.levers/v1" || l.Study != r.Study {
		r.Reasons = append(r.Reasons, "缺少有效槓桿聲明")
	} else if e = r.command(m, l); e != nil {
		r.Reasons = append(r.Reasons, e.Error())
	}
	for _, step := range v.Record.Steps {
		if step.Name != l.Step || l.Stage < 0 || l.Stage >= len(step.Stages) {
			continue
		}
		actual := make([][]string, len(step.Stages))
		for i, stage := range step.Stages {
			actual[i] = stage.Argv
		}
		if !reflect.DeepEqual(actual, r.Commands) || step.Workdir != r.Workdir {
			return nil, fmt.Errorf("運行 %s 的實際命令與清單不符", id)
		}
		stage := step.Stages[l.Stage]
		r.ExitCode = stage.ExitCode
		if r.RunStatus == "failed" && r.ExitCode != nil && l.GapExit > 0 && *r.ExitCode == l.GapExit {
			log, err := v.Evidence(stage.Stderr)
			if err != nil {
				return nil, err
			}
			line, _, _ := strings.Cut(string(log), "\n")
			r.Gap = strings.TrimSpace(line)
		}
	}
	if r.RunStatus != "succeeded" {
		switch {
		case r.Gap != "":
			r.Status = []string{"gap"}
			r.Reasons = append(r.Reasons, r.Gap)
		case r.RunStatus == "failed" || r.RunStatus == "timed_out":
			r.Status = []string{"run_failed"}
			r.Reasons = append(r.Reasons, "運行失敗")
		default:
			r.Status = []string{"ineligible"}
			r.Reasons = append(r.Reasons, r.RunStatus)
		}
		return r, nil
	}
	c, e := r.paths.Coefficient()
	if e != nil {
		r.Status = []string{"ineligible"}
		r.Reasons = append(r.Reasons, "未通過路徑資格核驗")
		return r, nil
	}
	r.N = &c.N
	r.Estimate = &c.Estimate
	r.SE = &c.SE
	r.x, _ = new(big.Rat).SetString(c.Estimate)
	se, _ := new(big.Rat).SetString(c.SE)
	if r.x == nil || se == nil {
		return nil, fmt.Errorf("係數或標準誤無效")
	}
	r.Interval, r.imprecise = interval(r.x, se)
	r.Estimate15 = new(big.Float).SetPrec(256).SetRat(r.x).Text('e', 14)
	r.SampleKeys = []string{}
	for _, s := range c.Units {
		r.SampleKeys = append(r.SampleKeys, s.Unit)
		u, e := r.paths.Unit(s.Unit)
		a := ratio(u)
		if e != nil || a == nil || u.Status == "stopped" {
			r.Reasons = append(r.Reasons, "單位無法證實 "+s.Unit)
			continue
		}
		r.kept = append(r.kept, u.Denominator.Members...)
		r.ratios[s.Unit] = *a
	}
	slices.Sort(r.SampleKeys)
	slices.Sort(r.kept)
	if len(r.ratios) == len(r.SampleKeys) {
		n := len(r.kept)
		r.Participants = &n
	}
	if focus != "" {
		u, _ := r.paths.Unit(focus)
		r.Focus = ratio(u)
	}
	return r, nil
}
