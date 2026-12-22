package contrast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

type SweepEvidence struct {
	ID            string            `json:"id"`
	Version       int               `json:"version"`
	SweepSHA256   string            `json:"sweep_sha256"`
	SummarySHA256 string            `json:"summary_sha256"`
	Status        string            `json:"status"`
	Expected      []string          `json:"expected"`
	Runs          []branch.SweepRow `json:"runs"`
	Completed     int               `json:"completed"`
	Reversed      int               `json:"reversed"`
	Issues        []string          `json:"issues"`
}

// Read a pinned run or sweep file without opening any referenced evidence.
func readFile(rootDir, name string) ([]byte, error) {
	root, e := os.OpenRoot(rootDir)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		info, e := root.Lstat(dir)
		if e != nil || !info.IsDir() {
			return nil, fmt.Errorf("證據目錄無效")
		}
	}
	f, e := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("證據不是一般檔")
	}
	return io.ReadAll(f)
}

// Dispatcher.Summary publishes a new version. Read only the named file here.
func (src reader) readSummary(workspace, id string, n int) (*branch.Summary, error) {
	raw, e := src.file(workspace, fmt.Sprintf("sweeps/%s/summary-%d.json", id, n))
	if e != nil {
		return nil, e
	}
	var s branch.Summary
	if e = json.Unmarshal(raw, &s); e != nil {
		return nil, e
	}
	return &s, checkDigest(raw, s, "summary_sha256", s.SummarySHA256)
}

func checkDigest(raw []byte, value any, key, want string) error {
	encoded, e := json.Marshal(value)
	if e != nil || !bytes.Equal(encoded, raw) {
		return fmt.Errorf("%s 格式不符", key)
	}
	// branch hashes sorted JSON keys, omitting the digest itself.
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if e = dec.Decode(&obj); e != nil {
		return e
	}
	delete(obj, key)
	canonical, e := json.Marshal(obj)
	if e != nil || digest(canonical) != want {
		return fmt.Errorf("%s 雜湊不符", key)
	}
	return nil
}

func (s *SweepEvidence) issue(key, reason string) {
	s.Issues = append(s.Issues, key+" "+reason)
}
func (s *SweepEvidence) keys(got []string) {
	seen := map[string]bool{}
	for _, k := range got {
		if seen[k] {
			s.issue(k, "重複鍵")
		}
		if _, ok := slices.BinarySearch(s.Expected, k); !ok {
			s.issue(k, "額外鍵")
		}
		seen[k] = true
	}
	for _, k := range s.Expected {
		if !seen[k] {
			s.issue(k, "缺少鍵")
		}
	}
}

func parseSweep(pin string) (string, int, error) {
	id, v, ok := strings.Cut(pin, ":")
	n, e := strconv.Atoi(v)
	if !ok || !identifier.MatchString(id) || e != nil || n < 1 {
		return "", 0, fmt.Errorf("請指定掃描 id:版本")
	}
	return id, n, nil
}
func (src reader) checkSweep(d *branch.Dispatcher, runs, workspace, pin string, base *observation) (*SweepEvidence, error) {
	id, n, e := parseSweep(pin)
	if e != nil {
		return nil, e
	}
	out := &SweepEvidence{ID: id, Version: n, Status: "invalid", Issues: []string{}, Runs: []branch.SweepRow{}}
	for _, key := range base.SampleKeys {
		if !slices.Contains(base.Levers["restore"], key) {
			out.Expected = append(out.Expected, key)
		}
	}
	s := src.plan
	if s == nil {
		s, e = d.Sweep(id)
	}
	if e != nil {
		out.issue(id, "掃描基準、槓桿、鍵集合或摘要無效")
		// Keep invalid even if the damaged plan still decodes. Only use it to
		// identify the offending keys against the sample and the pinned summary.
		raw, err := src.file(workspace, "sweeps/"+id+"/sweep.json")
		s = new(branch.Sweep)
		if err != nil || json.Unmarshal(raw, s) != nil {
			return out, nil
		}
	}
	out.SweepSHA256 = s.SweepSHA256
	if s.Base.Run != base.Run || s.Base.RunSHA256 != base.RunSHA256 || s.Lever != "restore" {
		out.issue(id, "掃描祖先或槓桿不符")
	}
	out.keys(s.Expected)
	m := src.summary
	if m == nil {
		m, e = src.readSummary(workspace, id, n)
	}
	if e != nil {
		out.issue(pin, "掃描摘要無效")
		if m == nil {
			return out, nil
		}
	}
	out.SummarySHA256 = m.SummarySHA256
	if m.Sweep != id || m.Version != n || m.Schema != "ariadne.sweep-summary/v1" || m.SweepSHA256 != s.SweepSHA256 {
		out.issue(pin, "摘要版本或掃描綁定不符")
	}
	out.keys(m.Expected)
	entryKeys := []string{}
	entries := map[string]branch.SweepEntry{}
	for _, x := range s.Entries {
		entries[x.Key] = x
		entryKeys = append(entryKeys, x.Key)
	}
	out.keys(entryKeys)
	seen := map[string]string{}
	var keys []string
	for i, group := range [][]branch.SweepRow{m.Rows, m.Failed, m.Unrun} {
		for _, row := range group {
			key := row.Key
			keys = append(keys, key)
			out.Runs = append(out.Runs, row)
			entry, ok := entries[key]
			if !ok || entry != row.SweepEntry || entry.BaseRunSHA256 != base.RunSHA256 {
				out.issue(key, "掃描提案或預覽綁定不符")
				continue
			}
			p, e := pinned(d, entry.Proposal, entry.ContentSHA256, entry.Version, entry.PreviewSHA256)
			if e != nil || !p.Generated || p.Scope != "sweep" || p.Base != s.Base || len(p.Changes) != 1 || p.Changes[0].Lever != "restore" || !slices.Equal(p.Changes[0].Base, base.Levers["restore"]) || !slices.Equal(p.Changes[0].Add, []string{key}) || len(p.Changes[0].Remove) != 0 {
				out.issue(key, "提案增量或預覽無效")
				continue
			}
			if row.Run == "" {
				if !(i == 2 && row.Status == "not_run" || i == 1 && row.Status == "interrupted") || row.RunSHA256 != "" || row.Estimate != "" || row.Reversed {
					out.issue(key, "缺少運行")
				}
				continue
			}
			if prior, ok := seen[row.Run]; ok {
				out.issue(prior+"、"+key, "重複運行 "+row.Run)
			}
			seen[row.Run] = key
			if e := d.CheckQuarantine(row.Run); e != nil {
				return nil, e
			}
			r, e := src.readRun(runs, row.Run, "")
			if e != nil || r.RunSHA256 != row.RunSHA256 || !reflect.DeepEqual(r.Eligibility, row.Eligibility) || r.RunStatus != row.Status || !child(base, r) || r.Run == base.Run || len(incompatible(base, base, r)) > 0 {
				out.issue(key, "運行封存、資格或可比性不符")
				continue
			}
			x := r.Derivation
			want := maps.Clone(base.Levers)
			want["restore"] = append(slices.Clone(want["restore"]), key)
			slices.Sort(want["restore"])
			if !reflect.DeepEqual(r.Levers, want) {
				out.issue(key, "實際 restore 增量不符")
				continue
			}
			if x == nil || x.Mode != "run" || x.SweepKey != key || x.Proposal != entry.Proposal || r.Branch != entry.Proposal || x.ContentSHA256 != entry.ContentSHA256 || x.Preview.Version != entry.Version || x.Preview.SHA256 != entry.PreviewSHA256 || x.Authorization != m.Authorization || x.Item != 0 || !reflect.DeepEqual(x.Changes, p.Changes) {
				out.issue(key, "運行派生綁定不符")
				continue
			}
			if err := d.CheckRunEvidence(row.Run, row.RunSHA256, r.RunStatus, x); err != nil {
				return nil, err
			}
			if i == 1 && r.RunStatus != "succeeded" {
				continue
			}
			if i != 0 || !r.Eligibility.OK() || len(r.Reasons) > 0 || row.Changed != (r.unitHash != base.unitHash) || r.x == nil || row.Estimate != *r.Estimate || row.SE != *r.SE {
				out.issue(key, "資格或係數不符")
				continue
			}
			reversed := r.x.Sign()*base.x.Sign() < 0
			if reversed != row.Reversed {
				out.issue(key, "變號不符")
				continue
			}
			out.Completed++
			if reversed {
				out.Reversed++
			}
		}
	}
	out.keys(keys)
	status := "partial"
	if out.Completed == len(out.Expected) {
		status = "complete"
	} else if len(m.Unrun) == len(out.Expected) {
		status = "not_run"
	}
	if m.Status != status {
		out.issue(pin, "完成狀態不符")
	}
	if len(out.Issues) == 0 {
		out.Status = status
	}
	return out, nil
}
