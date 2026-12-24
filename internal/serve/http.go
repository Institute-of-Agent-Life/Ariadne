package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type problem struct {
	Code    string               `json:"code"`
	Message string               `json:"message"`
	Run     *lineage.Eligibility `json:"run"`
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func reject(w http.ResponseWriter, status int, code, message string, q *lineage.Eligibility) {
	reply(w, status, map[string]problem{"error": {code, message, q}})
}

func failure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, lineage.ErrBadRequest):
		reject(w, 400, "bad_request", "请求内容或语境无效", nil)
	case errors.Is(err, lineage.ErrNotFound):
		reject(w, 404, "not_found", "找不到请求的对象", nil)
	case errors.Is(err, errConflict):
		reject(w, 409, "conflict", "同一请求编号已有不同内容或选区已损坏", nil)
	case errors.Is(err, errUnconfirmed):
		reject(w, 500, "internal", "选区已写入但未确认持久，请沿用原请求编号重试", nil)
	default:
		reject(w, 500, "internal", "无法读取证据或保存选区", nil)
	}
}

// Check the entire wire shape, including required zero-valued fields such as
// start, and distinguish an omitted field from an explicitly nullable field.
func decode(data []byte, dst any) bool {
	if !utf8.Valid(data) || json.Unmarshal(data, dst) != nil {
		return false
	}
	encoded, err := json.Marshal(dst)
	var expected any
	return err == nil && json.Unmarshal(encoded, &expected) == nil && matches(json.NewDecoder(bytes.NewReader(data)), expected)
}

// Consume each expected key once. json.Unmarshal alone merges duplicates,
// including conflicting run IDs, and silently accepts case aliases.
func matches(d *json.Decoder, expected any) bool {
	token, err := d.Token()
	if err != nil {
		return false
	}
	switch v := expected.(type) {
	case map[string]any:
		if token != json.Delim('{') {
			return false
		}
		for d.More() {
			name, err := d.Token()
			if err != nil {
				return false
			}
			key, ok := name.(string)
			value, found := v[key]
			if !ok || !found || !matches(d, value) {
				return false
			}
			delete(v, key)
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}') && len(v) == 0
	case []any:
		if token != json.Delim('[') {
			return false
		}
		for _, entry := range v {
			if !d.More() || !matches(d, entry) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	default:
		return token == expected
	}
}

const maxBody = 8 << 20

func requestBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength <= maxBody {
		if r.Body == nil || r.Body == http.NoBody {
			return nil, true
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err == nil {
			return data, true
		}
		var limit *http.MaxBytesError
		if !errors.As(err, &limit) {
			failure(w, lineage.ErrBadRequest)
			return nil, false
		}
	}
	reject(w, 413, "payload_too_large", "请求体超过 8 MiB", nil)
	return nil, false
}

func validName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\\x00")
}

// Open a fresh archive per request. Never join a user-supplied path to the
// runs tree without checking both the component and the pinned parent.
func (a *api) openRun(id string) (*lineage.Run, error) {
	if !validName(id) {
		return nil, lineage.ErrBadRequest
	}
	info, err := a.runs.Lstat(id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, lineage.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, lineage.ErrNotFound
	}
	root, err := a.runs.Stat(".")
	if err != nil {
		return nil, err
	}
	now, err := os.Stat(a.runs.Name())
	if err != nil || !os.SameFile(root, now) {
		return nil, errors.New("运行根目录已改变")
	}
	return lineage.Open(filepath.Join(a.runs.Name(), id)), nil
}

func entries(root *os.Root) ([]os.DirEntry, error) {
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func (a *api) tree(w http.ResponseWriter) {
	dirs, err := entries(a.runs)
	if err != nil {
		failure(w, err)
		return
	}
	var runs []*lineage.Run
	for _, d := range dirs {
		if !d.IsDir() || !validName(d.Name()) {
			continue
		}
		run, err := a.openRun(d.Name())
		if errors.Is(err, lineage.ErrNotFound) {
			continue
		}
		if err != nil {
			failure(w, err)
			return
		}
		runs = append(runs, run)
	}
	estimated := []string{}
	for _, run := range runs {
		if run.Eligibility.OK() {
			estimated = append(estimated, run.ID)
		}
	}
	if a.shown(w, "tree", estimated...) {
		reply(w, 200, lineage.BuildTree(runs))
	}
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, a.token) {
		reject(w, 401, "unauthorized", "令牌缺失或错误", nil)
		return
	}
	if r.Host != a.host || len(r.Header.Values("Origin")) != 0 {
		reject(w, 403, "forbidden", "不允许此主机或来源", nil)
		return
	}
	data, ok := requestBody(w, r)
	if !ok {
		return
	}
	// Split before unescaping so record and unit keys remain opaque.
	path := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	for i, p := range path {
		key, err := url.PathUnescape(p)
		if err != nil || key == "" || !utf8.ValidString(key) {
			failure(w, lineage.ErrNotFound)
			return
		}
		path[i] = key
	}
	if len(path) < 2 || path[0] != "v1" {
		failure(w, lineage.ErrNotFound)
		return
	}
	// A client may send its body slowly. It is admitted only now, so nothing
	// changes any more once the core ends.
	if a.desk != nil && r.Method != "GET" {
		leave, e := a.desk.engine.enter()
		if e != nil {
			refuse(w, e)
			return
		}
		defer leave()
	}
	if a.desk != nil {
		if e := a.store.checkLocation(); e != nil {
			failure(w, e)
			return
		}
		if a.desk.serve(w, r, path[1:], data) {
			return
		}
	}
	switch {
	case r.Method == "GET" && path[1] == "core" && len(path) == 2:
		reply(w, 200, a.core)
	case r.Method == "GET" && path[1] == "tree" && len(path) == 2:
		a.tree(w)
	case r.Method == "GET" && path[1] == "runs" && len(path) == 4 && path[3] == "levers":
		a.branch(w, r, path, data)
	case r.Method == "GET" && path[1] == "runs" && len(path) >= 4:
		a.paths(w, r.URL.Query(), path[2], path[3:])
	case r.Method == "POST" && path[1] == "locate" && len(path) == 2:
		a.locate(w, data)
	case r.Method == "POST" && path[1] == "selections" && len(path) == 2:
		a.create(w, data)
	case r.Method == "GET" && path[1] == "selections" && len(path) == 2:
		a.list(w)
	case r.Method == "GET" && path[1] == "selections" && len(path) == 3:
		a.get(w, path[2])
	default:
		a.branch(w, r, path, data)
	}
}

func (a *api) eligible(w http.ResponseWriter, id string) *lineage.Run {
	run, err := a.openRun(id)
	if err != nil {
		failure(w, err)
		return nil
	}
	if !run.Eligibility.OK() {
		reject(w, 409, "ineligible", "运行未通过资格核验", &run.Eligibility)
		return nil
	}
	return run
}

func (a *api) paths(w http.ResponseWriter, q url.Values, id string, parts []string) {
	run := a.eligible(w, id)
	if run == nil {
		return
	}
	var result any
	var err error
	switch {
	case len(parts) == 1 && parts[0] == "maps":
		var maps *lineage.Maps
		if maps, err = run.Maps(); err == nil {
			result, err = a.withBound(id, maps)
		}
	case len(parts) == 1 && parts[0] == "coefficient":
		if !a.shown(w, "coefficient", id) {
			return
		}
		result, err = run.Coefficient()
	case len(parts) == 2 && parts[0] == "units":
		var unit *lineage.Unit
		unit, err = run.Unit(parts[1])
		// The wire enum uses stopped for partial sources, like the distribution.
		if err == nil && unit.Status == "partial" {
			unit.Status = "stopped"
		}
		result = unit
	case len(parts) == 2 && parts[0] == "records":
		result, err = run.Record(parts[1])
	case len(parts) == 1 && parts[0] == "trace":
		if len(q["from"]) != 1 || len(q["direction"]) != 1 {
			err = lineage.ErrBadRequest
		} else {
			result, err = run.Trace(q.Get("from"), q.Get("direction"))
		}
	default:
		err = lineage.ErrNotFound
	}
	if err != nil {
		failure(w, err)
		return
	}
	reply(w, 200, result)
}

func (a *api) locate(w http.ResponseWriter, data []byte) {
	var input struct {
		Context lineage.Context `json:"context"`
		To      string          `json:"to"`
		Theory  string          `json:"theory,omitempty"`
	}
	if !decode(data, &input) || !validContext(input.Context) || !slices.Contains([]string{"", "declared", "bound"}, input.Theory) {
		failure(w, lineage.ErrBadRequest)
		return
	}
	ctx := input.Context
	run := a.eligible(w, ctx.Run)
	if run == nil {
		return
	}
	if input.Theory == "bound" {
		a.locateBound(w, ctx, input.To)
		return
	}
	var records []string
	if ctx.Object.Kind == "selection" {
		s, err := a.store.read(ctx.Object.ID)
		if err != nil {
			failure(w, err)
			return
		}
		if s.Context.Run != ctx.Run || s.Context.Study != ctx.Study || s.Context.Branch != ctx.Branch || *s.Synthetic != run.Declaration.Synthetic {
			failure(w, lineage.ErrBadRequest)
			return
		}
		if err := a.refreshItems(s, run); err != nil {
			failure(w, err)
			return
		}
		if input.To == "tree" && s.Status != "ok" {
			reply(w, 200, s.blockedLocation(ctx))
			return
		}
		for _, item := range s.Items {
			records = append(records, item.Record)
		}
	}
	result, err := run.Locate(ctx, input.To, records)
	if err != nil {
		failure(w, err)
		return
	}
	reply(w, 200, result)
}
