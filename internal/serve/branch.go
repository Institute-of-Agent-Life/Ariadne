package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bounds"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

var errBoundsLimit = errors.New("未定项超过 20 个，拒绝穷举")

// Branch inputs allow omitted optional fields. Still require exact names
// and a single value for every supplied key, especially confirm and limit.
func input(data []byte, dst any) bool {
	if !utf8.Valid(data) || json.Unmarshal(data, dst) != nil {
		return false
	}
	return inputFields(json.NewDecoder(bytes.NewReader(data)), reflect.TypeOf(dst).Elem())
}
func inputFields(d *json.Decoder, t reflect.Type) bool {
	nullable := t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[json.RawMessage]() {
		return d.Decode(new(json.RawMessage)) == nil
	}
	v, e := d.Token()
	if e != nil {
		return false
	}
	switch v {
	case json.Delim('{'):
		fields := map[string]reflect.Type{}
		if t.Kind() == reflect.Struct {
			for _, f := range reflect.VisibleFields(t) {
				key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if key != "" && key != "-" {
					fields[key] = f.Type
				}
			}
		}
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			name, ok := k.(string)
			if e != nil || !ok || seen[name] {
				return false
			}
			seen[name] = true
			typ := fields[name]
			if t.Kind() == reflect.Map {
				typ = t.Elem()
			}
			if typ == nil || !inputFields(d, typ) {
				return false
			}
		}
	case json.Delim('['):
		for d.More() {
			if !inputFields(d, t.Elem()) {
				return false
			}
		}
	default:
		return v != nil || nullable
	}
	_, e = d.Token()
	return e == nil
}

func (a *api) branch(w http.ResponseWriter, r *http.Request, p []string, data []byte) {
	if err := a.store.checkLocation(); err != nil {
		failure(w, err)
		return
	}
	runs, work := a.runs.Name(), a.store.work.Name()
	d, err := branch.Open(runs, work)
	if err != nil {
		failure(w, err)
		return
	}
	defer d.Close()
	var value any
	switch r.Method {
	case http.MethodGet:
		value, err = readBranch(d, p, r)
	case http.MethodPost:
		value, err = postBranch(d, p, data, runs, work)
	default:
		err = lineage.ErrNotFound
	}
	if err == nil && a.desk != nil {
		if e := a.desk.bench.Shown.Quoted("", value); e != nil {
			refuse(w, e)
			return
		}
	}
	switch {
	case err == nil:
		if v, ok := value.(*branch.Preview); ok && strings.Contains(v.Error, "/") {
			v.Error = "预览失败，请核对脚本与产物"
		}
		reply(w, 200, value)
	case explain(err) != nil:
		if err = because(a.store.work, err); a.desk != nil { // a reason can quote a result too
			_, err = a.desk.bench.Shown.Said("task", About{}, nil, err)
		}
		refuse(w, err)
	case errors.Is(err, branch.ErrUnauthorized):
		reject(w, 403, "unauthorized", branch.ErrUnauthorized.Error(), nil)
	case errors.Is(err, branch.ErrConflict):
		reject(w, 409, "conflict", branch.ErrConflict.Error(), nil)
	case errors.Is(err, branch.ErrStale):
		reject(w, 409, "stale", branch.ErrStale.Error(), nil)
	case errors.Is(err, branch.ErrScope) && r.Method == http.MethodPost && len(p) == 4 && p[3] == "runs":
		reject(w, 403, "unauthorized", branch.ErrScope.Error(), nil)
	case errors.Is(err, errBoundsLimit):
		reject(w, 400, "bad_request", errBoundsLimit.Error(), nil)
	case errors.Is(err, branch.ErrScope):
		reject(w, 400, "bad_request", branch.ErrScope.Error(), nil)
	case errors.Is(err, branch.ErrPreviewName):
		reject(w, 400, "bad_request", branch.ErrPreviewName.Error(), nil)
	case errors.Is(err, branch.ErrInvalid):
		failure(w, lineage.ErrBadRequest)
	case errors.Is(err, lineage.ErrIneligible):
		reject(w, 409, "ineligible", "运行未通过资格核验", nil)
	case errors.Is(err, os.ErrNotExist):
		failure(w, lineage.ErrNotFound)
	case errors.Is(err, branch.ErrNoLevers):
		reject(w, 404, "not_found", branch.ErrNoLevers.Error(), nil)
	default:
		// The work layer refuses for its own reasons: a missing permission, a
		// takeover, a limit.
		if code, _ := status(err); code != 500 {
			refuse(w, err)
			return
		}
		failure(w, err)
	}
}

func readBranch(d *branch.Dispatcher, p []string, r *http.Request) (any, error) {
	switch {
	case p[1] == "runs" && len(p) == 4 && p[3] == "levers":
		return d.Levers(p[2])
	case p[1] == "judgments" && len(p) == 2:
		sel := r.URL.Query()["selection"]
		if len(sel) != 1 {
			return nil, branch.ErrInvalid
		}
		js, e := d.Judgments(sel[0])
		if js == nil {
			js = []branch.Judgment{}
		}
		return map[string]any{"judgments": js}, e
	case p[1] == "proposals" && len(p) == 2:
		ps, e := d.ProposalStatuses()
		return map[string]any{"proposals": ps}, e
	case p[1] == "proposals" && len(p) == 3:
		return d.ProposalStatus(p[2])
	case p[1] == "proposals" && len(p) == 5 && p[3] == "previews":
		n, e := strconv.Atoi(p[4])
		if e != nil {
			return nil, branch.ErrInvalid
		}
		return d.ReadPreview(p[2], n)
	case p[1] == "sweeps" && len(p) == 3:
		return d.LatestSweep(p[2])
	case p[1] == "refusals" && len(p) == 2:
		rs, e := d.Refusals()
		for i, r := range rs {
			if strings.Contains(r.Reason, "/") {
				rs[i].Reason = "证据或工作区读取失败"
			}
		}
		return map[string]any{"refusals": rs}, e
	case p[1] == "adoptions" && len(p) == 2:
		as, e := d.Adoptions()
		return map[string]any{"adoptions": as}, e
	}
	return nil, lineage.ErrNotFound
}

type writeID struct {
	RequestID string `json:"request_id"`
}

func postBranch(d *branch.Dispatcher, p []string, data []byte, runs, work string) (any, error) {
	switch {
	case p[1] == "judgments" && len(p) == 2:
		var in struct {
			writeID
			branch.JudgmentInput
		}
		if !input(data, &in) {
			return nil, branch.ErrInvalid
		}
		return d.JudgeRequest(in.RequestID, in.JudgmentInput)
	case p[1] == "proposals" && len(p) == 2:
		var in branch.Input
		if !input(data, &in) || in.RequestID == "" {
			return nil, branch.ErrInvalid
		}
		return d.Propose(in)
	case p[1] == "proposals" && len(p) == 4 && p[3] == "previews":
		var in writeID
		if !input(data, &in) {
			return nil, branch.ErrInvalid
		}
		return d.PreviewRequest(in.RequestID, p[2])
	case p[1] == "authorizations" && len(p) == 2:
		var in struct {
			writeID
			Items   []branch.Item `json:"items"`
			Note    string        `json:"note"`
			Confirm string        `json:"confirm"`
			By      string        `json:"by"`
			Limit   int           `json:"limit"`
		}
		if !input(data, &in) || in.Confirm != "我授权运行这些提案" {
			return nil, branch.ErrInvalid
		}
		if in.By == "" {
			in.By = "desktop"
		}
		return d.AuthorizeRequest(in.RequestID, in.By, in.Note, in.Items, in.Limit)
	case (p[1] == "proposals" || p[1] == "sweeps") && len(p) == 4 && p[3] == "runs":
		var in struct {
			writeID
			Authorization string `json:"authorization"`
			RequestedBy   string `json:"requested_by"`
		}
		if !input(data, &in) || in.RequestID == "" {
			return nil, branch.ErrInvalid
		}
		if p[1] == "sweeps" {
			return d.RunSweep(p[2], in.Authorization, in.RequestID)
		}
		return d.Run(branch.Request{Proposal: p[2], RequestID: in.RequestID, Authorization: in.Authorization, RequestedBy: in.RequestedBy})
	case p[1] == "sweeps" && len(p) == 2:
		var in struct {
			writeID
			Base  string `json:"base"`
			Lever string `json:"lever"`
			Each  string `json:"each"`
		}
		if !input(data, &in) {
			return nil, branch.ErrInvalid
		}
		return d.CreateSweepRequest(in.RequestID, in.Base, in.Lever, in.Each)
	case p[1] == "adoptions" && len(p) == 2:
		var in struct {
			writeID
			Proposal string `json:"proposal"`
			Run      string `json:"run"`
			By       string `json:"by"`
		}
		if !input(data, &in) {
			return nil, branch.ErrInvalid
		}
		return d.AdoptRequest(in.RequestID, in.Proposal, in.Run, in.By)
	case p[1] == "contrast" && len(p) == 2:
		var in contrast.Request
		if !input(data, &in) {
			return nil, branch.ErrInvalid
		}
		v, e := contrast.Generate(runs, work, in)
		if e != nil {
			return nil, branch.ErrInvalid
		}
		return v, nil
	case p[1] == "contrast" && len(p) == 3 && p[2] == "verify":
		diff, e := contrast.Verify(runs, work, data)
		if e != nil {
			return nil, branch.ErrInvalid
		}
		for i, s := range diff {
			if strings.HasPrefix(s, "evidence:") {
				diff[i] = "证据核验失败"
			}
		}
		return map[string]any{"verified": len(diff) == 0, "differences": diff}, nil
	case p[1] == "bounds" && len(p) == 2:
		var in bounds.Spec
		if !input(data, &in) {
			return nil, branch.ErrInvalid
		}
		v, e := bounds.Calculate(in)
		if e != nil {
			// Other calculation errors can include user-supplied strings.
			if e.Error() == errBoundsLimit.Error() {
				return nil, errBoundsLimit
			}
			return nil, branch.ErrInvalid
		}
		return v, nil
	}
	return nil, lineage.ErrNotFound
}
