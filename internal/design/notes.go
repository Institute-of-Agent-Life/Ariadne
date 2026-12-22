package design

// Note is a finding with the words that are shown for it.
type Note struct {
	Code string `json:"code"`
	Item string `json:"item,omitempty"`
	Text string `json:"text"`
}

var texts = map[string]string{
	"no_differing_observation": "去掉重复测量后，没有一项观测能让各机制给出不同预期",
	"no_own_measure":           "预期不同的观测没有自己的题项或行为测量",
	"mediators_share_items":    "各机制的中介构念没有各自的题项",
	"discriminant_not_passed":  "中介构念之间的区分证据尚未通过",
	"discriminant_elsewhere":   "区分证据针对的是别的构念或题项，不适用于当前的测量",
	"rule_incomplete":          "这项观测没有写全显著性水平或等价界限，或单尾方向给不出预期的符号，无法按预期判定结果",
	"single_correlation":       "保留的组之间没有只改变一个因子、且实际做法或材料确有不同的操纵对照，各机制的测量时点也没有全部分开，差异只来自一次相关",
	"material_unknown":         "这两组中有一组没有写明材料，无法判断两组看到的内容是否不同，不能当作操纵对照",
	"copied":                   "不能靠复制字段区分机制",
	"recall":                   "测量晚于刺激，属回忆性报告，不能当作刺激前的特征",
	"prompt":                   "操纵检查早于结果测量，可能产生提示效应",
	"assumed":                  "假设：没有给出依据",
	"cost_free":                "成本不构成限制",
	"normal":                   "正态近似",
	"needs_simulation":         "超出解析公式的适用范围，须用模拟估计",
	"infeasible":               "在给定的上限内达不到",
	"minimum":                  "取可行范围内的最小数量，公式值不适用",
	"simulation":               "改用模拟，在较小的数量上求功效",
	"approximate":              "比例只是近似，不保证正查与反查互逆",
	"below":                    "已无法区分两种机制",
	"undecided":                "未定",
	"behaviour_intention":      "一项是行为，一项是意愿，不构成直接矛盾",
	"not_randomized":           "非随机分配",
	"not_executed":             "系统不会执行：这里只记录决定，不会联系被试，也不会付款",
	"hypothesis_not_tested":    "预试不能推翻核心假设，只能指向材料或测量",
	"overlap":                  "与已见过的样本重叠",
	"overlap_undecided":        "与已见过的样本重叠，须由研究者知情决定后才能锁定",
	"overlap_unverified":       "样本键无法对齐，不能称为独立样本",
	"comprehension":            "材料没有被理解：重做材料",
	"manipulation":             "操纵没有生效：重做操纵材料",
	"presentation":             "呈现方式有问题：重做材料的呈现",
	"scale":                    "量表有问题：重做测量",
	"sample":                   "预试样本不合适：换样本重做预试，材料与测量暂不改",
	"exclusion_ignored":        "只按事先锁定的规则排除，未依分配接受处置不是排除理由，已忽略",
}

func note(code, item string) Note { return Note{code, item, texts[code]} }
