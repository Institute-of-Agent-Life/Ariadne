package serve

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// fieldName is what the stores say about invalid content. Anything else stays here.
var fieldName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,200}$`)

// told is a refusal that says what the researcher can do next, and hands on what
// there is now.
type told struct {
	error
	status     int
	code, text string
	more       map[string]any
}

func (t *told) Unwrap() error { return t.error }

// tell refuses for a reason of the core's own.
func tell(status int, code, text string, more map[string]any) error {
	return &told{errors.New(text), status, code, text, more}
}

// explain puts an error into words, or returns nil for one that has none here.
func explain(e error) *told {
	var (
		known *told
		scene *session.Conflict
		note  *notes.Conflict
		file  *agent.BrokenFile
	)
	switch {
	case errors.Is(e, errUnrecorded):
		return nil // whatever kept the log from being written
	case errors.As(e, &known):
		return known
	case errors.As(e, &scene):
		text := "现场在这期间有了变化，这次的操作没有生效。请先看现在的标记和设置，再操作一次"
		if scene.Latest != nil {
			text = "这份草稿已有更新的版本，这次没有覆盖它；没写进去的内容已另存一份。请先看现在的版本，再决定用哪一份"
		}
		return &told{e, 409, "conflict", text,
			map[string]any{"latest": scene.Latest, "mark": scene.Mark, "mark_version": scene.MarkVersion, "classes_version": scene.ClassesVersion}}
	case errors.As(e, &note):
		return &told{e, 409, "conflict", "这份笔记已有更新的版本，这次没有覆盖它；没写进去的内容已另存一份。请先看现在的版本，再决定用哪一份",
			map[string]any{"latest": note.Latest}}
	case errors.Is(e, jobs.ErrHeld):
		return &told{e, 409, "held", "研究者已暂缓或否决这个方向。要继续，请先撤回那个决定，再用新的请求编号重新提出", nil}
	case errors.Is(e, agent.ErrExecutor):
		return &told{e, 409, "executor_changed", agent.ErrExecutor.Error(), nil}
	case errors.Is(e, agent.ErrMaterial):
		return &told{e, 409, "material_changed", e.Error() + "。没有送出，请核对差异，更新材料后再发送", nil}
	case errors.Is(e, session.ErrInvalid):
		text, more := "请求内容无效", map[string]any(nil)
		if _, field, _ := strings.Cut(e.Error(), ": "); fieldName.MatchString(field) {
			text, more = text+"："+field, map[string]any{"field": field}
		}
		return &told{e, 400, "bad_request", text, more}
	case errors.As(e, &file):
		return &told{e, 409, "damaged", "工作区里的 " + file.Name + " 不见了，或被改动过、不完整，核心不会在它之上继续写。请先用备份恢复它，再重试", map[string]any{"file": file.Name, "job_id": file.Job}}
	case errors.Is(e, record.ErrDamaged):
		return &told{e, 409, "damaged", "工作区里的记录被改动过或不完整，核心不会在它们之上继续写。请先用备份恢复这些记录，再重试", nil}
	}
	return nil
}

func (t *told) send(w http.ResponseWriter) {
	out := map[string]any{"error": problem{Code: t.code, Message: t.text}}
	for name, v := range t.more {
		out[name] = v
	}
	reply(w, t.status, out)
}
