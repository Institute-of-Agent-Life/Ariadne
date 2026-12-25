package serve

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

// reasons are the words for the codes of a refusal.
var reasons = map[string]string{
	"already_adopted":            "已经采纳过",
	"ambiguous_variable":         "同一变量有多个候选，请先指明是哪一个",
	"association_only":           "唯一依据是数据中的相关，只能留在资料线索区",
	"base_run_ineligible":        "基准运行未通过资格核验",
	"base_run_quarantined":       "基准运行已被隔离",
	"binding_pending":            "重算提案的绑定还没有写完，请稍后再试",
	"collinear":                  "变量共线，无法分别估计",
	"contrast_missing":           "找不到这个对照",
	"control_exists":             "这个控制变量已经存在",
	"control_missing":            "找不到这个控制变量",
	"duplicate_factor":           "同一因素出现了两次",
	"duplicate_term":             "两个项目对应运行中的同一项",
	"edge_exists":                "这条箭头已经存在",
	"edge_missing":               "找不到这条箭头",
	"edges_do_not_meet":          "这两条箭头没有相接",
	"element_missing":            "图中没有这个元素",
	"focal_by_researcher_only":   "焦点路径只能由研究者指定",
	"full_not_allowed":           "这篇文献没有允许全文外发",
	"group_names_clash":          "组合后的分组名称重复",
	"interview_share":            "访谈中的比例不能当作统计量",
	"joint_exists":               "这个联合调节已经存在",
	"joint_missing":              "找不到这个联合调节",
	"measure_of_other_construct": "这个测量属于另一个构念",
	"mediator_on_another_path":   "这个中介已在另一条路径上",
	"mismatch":                   "这次运行估计的不是图中的方程",
	"missing_fields":             "推荐还有空白栏位，只能留在资料线索区",
	"model_lever_missing":        "核心还没有能改动模型的杠杆，无法建立重算提案",
	"moderation_exists":          "这条调节已经存在",
	"moderation_missing":         "找不到这条调节",
	"moderation_not_active":      "这条调节目前不生效",
	"moderations_not_joinable":   "这两条调节不能合为联合调节",
	"need_target":                "请先选定重算的目标",
	"no_difference":              "两版之间没有找到差异",
	"no_model_declaration":       "这次运行没有模型声明",
	"no_passage":                 "没有指明依据的段落",
	"no_support":                 "所引的段落都不是支持性的",
	"node_exists":                "这个变量已经在图中",
	"node_is_endpoint":           "这个变量是箭头的端点",
	"node_missing":               "图中没有这个变量",
	"not_adopted":                "主张还没有采纳",
	"not_executable":             "这个模型目前不能写成可以估计的方程",
	"not_kept":                   "覆核时没有保留这一部分",
	"original_changed":           "原话不能改写，请另记一句",
	"out_of_scope":               "这个数据库或学科不在授权范围内",
	"page_without_text":          "这一页没有文字层，无法比较",
	"passage_affected":           "所引段落受到更正或撤稿影响",
	"phenomenon_incomplete":      "现象还缺场景、观察或可以否定它的条件",
	"quote_mismatch":             "引文与原文不符",
	"review_open":                "这条主张还有未完成的覆核",
	"revised":                    "覆核认定这条主张需要改写",
	"run_unavailable":            "找不到可用的运行",
	"searched_missing":           "没有写明已经找过的范围",
	"source_corrected":           "文献已有更正",
	"source_retracted":           "文献已撤稿",
	"synthetic_library":          "合成的数据库只能用于合成研究",
	"table_unverified":           "表格位置还没有核对",
	"value_mismatch":             "统计量与原文不符",
	"withheld_text":              "内容带有文献原文，超出可以外发的范围",
	"sample_unknown":             "样本范围未知",
	"graph":                      "运行的模型图与声明不符",
}

// unchecked names the runs that keep a query from leaving, because nobody can tell
// whether it holds text of their records.
type unchecked struct {
	runs []string
	why  string
}

func (u *unchecked) Error() string {
	return fmt.Sprintf("%v：运行 %s %s", egress.ErrRestricted, strings.Join(u.runs, "、"), u.why)
}
func (u *unchecked) Unwrap() error { return egress.ErrRestricted }

// detail returns what a refusal lets the researcher do next: what is wrong, and
// what there is now where somebody was faster.
func detail(e error) (text string, more map[string]any) {
	var (
		no        *library.Refused
		final     *refs.Refusal
		stale     *refs.Stale
		preview   *causal.PreviewStale
		changed   *suggest.Changed
		field     *refs.FieldError
		uploading *incomplete
		runs      *unchecked
		open      *jobs.OpenSearch
		limits    *lostLimits
		gone      *jobs.Loss
	)
	if x := explain(e); x != nil {
		return x.text, x.more
	}
	switch {
	case errors.As(e, &no):
		words := []string{}
		for _, code := range no.Reasons {
			words = append(words, reason(code))
		}
		return strings.Join(words, "；"), map[string]any{"reasons": no.Reasons}
	case errors.As(e, &final):
		return reason(final.Reason), map[string]any{"reasons": []string{final.Reason}}
	case errors.As(e, &stale):
		return stale.Error(), map[string]any{"latest": stale.Latest}
	case errors.As(e, &preview):
		return preview.Error(), map[string]any{"now": preview.Now}
	case errors.As(e, &changed):
		return changed.Error(), map[string]any{"now": changed.Now}
	case errors.As(e, &field):
		return field.Error(), map[string]any{"fields": field.Fields}
	case errors.As(e, &uploading):
		return uploading.Error(), map[string]any{"upload": uploading.State, "missing": uploading.Missing}
	case errors.As(e, &runs):
		return runs.Error(), map[string]any{"runs": runs.runs}
	case errors.As(e, &open):
		return open.Error(), map[string]any{"open_job": open.Job}
	case errors.As(e, &limits):
		return limits.Error(), map[string]any{"loss": limits.Loss, "name": limits.name}
	case errors.As(e, &gone):
		return gone.Error(), map[string]any{"loss": gone}
	case errors.Is(e, errWhoseStudy):
		return "请写明研究的编号，以及它是不是合成研究", map[string]any{}
	case errors.Is(e, refs.ErrInvalid):
		return e.Error(), map[string]any{} // names the field
	}
	return "", nil
}

// detailed is the code of a refusal that says what there is to do.
func detailed(e error) string {
	_, more := detail(e)
	for member, code := range map[string]string{"reasons": "refused", "latest": "stale", "now": "preview_stale", "upload": "incomplete"} {
		if more[member] != nil {
			return code
		}
	}
	return ""
}

// reason keeps the place that follows some codes.
func reason(code string) string {
	name, place, _ := strings.Cut(code, ":")
	text := reasons[name]
	if text == "" {
		return code
	}
	if place != "" {
		text += "（" + place + "）"
	}
	return text
}

// Explain puts an error of the bench into words for the command line.
func Explain(e error) string {
	if text, _ := detail(e); text != "" {
		return text
	}
	return e.Error()
}
