package manuscript

import (
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
)

func TestNumbersAsWritten(t *testing.T) {
	for text, want := range map[string][]string{ // text of the number, its kind and its key
		"增加 1 個百分點":               {"1 個百分點|value|1point"},
		"相對增加 5%":                 {"5%|value|5percent"},
		"占 20\\% 与 ２１％":           {"20\\%|value|20percent", "２１％|value|21percent"},
		"为 −0.21***（0.04）":        {"−0.21|value|-0.21", "0.04|value|0.04"},
		"[0.10, 0.30] 与 0.1-0.3":  {"0.10|value|0.10", "0.30|value|0.30", "0.1|value|0.1", "0.3|value|0.3"},
		"20%–30%":                 {"20%|value|20percent", "30%|value|30percent"},
		"−0.3 至 -.21":             {"−0.3|value|-0.3", "-.21|value|-0.21"},
		"共 1,234 与 1{,}234 户":     {"1,234|value|1234", "1{,}234|value|1234"},
		"p<0.05，p ≤ .1":           {"0.05|bound|0.05", ".1|bound|0.1"},
		"见表 2、Figure 3 和 [4, 5]":  {"2|label|2", "3|label|3", "4|label|4", "5|label|5"},
		"2020 年（李，2021）":          {"2020|date|2020", "2021|date|2021"},
		"H1 与 COVID-19 和 β2":      {},
		"百分之 5，百分之五，三成":           {"百分之 5|value|5percent", "百分之五|unclear|百分之五", "三成|unclear|三成"},
		"0.2\u200b1":              {"0.2|unclear|0.2", "1|unclear|1"},
		"1,23 与 1234,567 与 1.2.3": {"1|unclear|1", "23|unclear|23", "1234,567|unclear|1234567", "1.2|unclear|1.2", ".3|unclear|0.3"},
		"–0.21 与 1.2e-3 与 10^3":   {"0.21|unclear|0.21", "1.2|unclear|1.2", "10|unclear|10", "3|unclear|3"},
		"１，２３４ 户，１，２":             {"１|unclear|1", "２３４|value|234", "１|value|1", "２|value|2"},
		"5 percentage points":     {"5 percentage points|value|5point"},
		"3rd and ٣":               {"3|unclear|3", "٣|unclear|٣"},
	} {
		got := []string{}
		for _, n := range numbers(text) {
			got = append(got, n.Text+"|"+n.Kind+"|"+n.key())
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: %q", text, got)
		}
	}
}

func TestRounding(t *testing.T) {
	for _, x := range []struct {
		value  string
		digits int
		want   string
	}{{"0.215", 2, "0.22"}, {"-0.215", 2, "-0.22"}, {"2.5", 0, "3"}, {"0.2149999999999999999999", 2, "0.21"}, {"-0.001", 2, "0.00"}, {"1e-3", 3, "0.001"}, {"1234.5", 1, "1234.5"}} {
		if got := rounded(decimal(x.value), x.digits); got != x.want {
			t.Error(x, got)
		}
	}
	for _, s := range []string{"NaN", "Inf", "1/2", "", "1e999999999", "0x10", "1_000", "abc"} {
		if decimal(s) != nil {
			t.Error(s)
		}
	}
}

func TestQuotedSpans(t *testing.T) {
	text := "𠮷增 −0.21 e\u0301。"
	must(t, quoted(text, Span{0, 2}, "𠮷增"))
	must(t, quoted(text, Span{3, 8}, "−0.21"))
	refused(t, quoted(text, Span{0, 3}, "𠮷增"), library.QuoteMismatch)
	refused(t, quoted(text, Span{0, 99}, text), library.QuoteMismatch)
	refused(t, quoted(text, Span{-1, 2}, "𠮷增"), library.QuoteMismatch)
	refused(t, quoted(text, Span{2, 2}, ""), library.QuoteMismatch)
	refused(t, quoted(text, Span{3, 6}, "−0."), "span_cuts_number")
	refused(t, quoted(text, Span{4, 8}, "0.21"), "span_cuts_number")
	refused(t, quoted(text, Span{9, 10}, "e"), "span_cuts_character")
	// A client that counts UTF-16 units points at other words.
	refused(t, quoted(text, Span{4, 9}, "−0.21"), library.QuoteMismatch)
}

func TestSigns(t *testing.T) {
	for _, x := range []struct {
		a, b string
		same bool
	}{
		{"速度和意愿相关。", "速度和意愿不相关。", false},
		{"系数提高。", "系数上升。", true},
		{"系数提高。", "系数下降。", false},
		{"为 0.20。", "为 ０.20。", true},
		{"为 0.20。", "为 0.21。", false},
		{"非常明显。", "明显。", true},
		{"It holds.", "It does not hold.", false},
		{"p < 0.05。", "p > 0.05。", false}, {"p < 0.05。", "p ＜ 0.05。", true}, {"p < 0.05。", "p = 0.05。", false}, {"p ≤ 0.05。", "p ≥ 0.05。", false},
		{"p 小于 0.05。", "p 大于 0.05。", false}, {"p 小于 0.05。", "p 低于 0.05。", true}, {"至少 5 人。", "至多 5 人。", false}, {"不超过 5 人。", "至多 5 人。", true}, {"超过 5 人。", "多于 5 人。", true}, {"超过 5 人。", "不少于 5 人。", false}, {`p \leq 0.05.`, `p \geq 0.05.`, false},
		{"甲组下降，乙组上升。", "乙组下降，甲组上升。", false}, {"甲组下降，乙组上升。", "在甲组中下降，在乙组中上升。", true},
		{"甲组为 0.20，乙组为 0.21。", "甲组为 0.21，乙组为 0.20。", false}, {"甲组下降，乙组上升。", "甲组下降，乙组下降。", false},
	} {
		if differ(x.a, x.b) == x.same || differ(x.b, x.a) == x.same {
			t.Error(x)
		}
	}
	if s := norm("  Ａ\u3000B\r\n c "); s != "a b c" {
		t.Fatal(s)
	}
	if n, at := normalized("甲 \t乙"); string(n) != "甲 乙" || at[1] != (Span{1, 3}) || at[2] != (Span{3, 4}) {
		t.Fatal(at)
	}
	for text, want := range map[string]string{"手寫推理": "han", "Other explanations": "other", "采用 OLS 估计": "han", "0.21": ""} {
		if got := language(text); got != want {
			t.Error(text, got)
		}
	}
	if len(strings.Fields(norm(strings.Repeat("a ", 9)))) != 9 {
		t.Fatal()
	}
}

func TestNumbersBesideUnknownCommands(t *testing.T) {
	for text, want := range map[string][]string{
		`提升 5\pct。`: {"5 unclear"}, `提升 \neg 5%。`: {"5% unclear"}, `提升 \textbf{5}%。`: {"5 value"}, `提升 5\%。`: {`5\% value`}, `提升 5\pm 1。`: {"5 value", "1 value"},
		`\foo{甲。乙 7}提升，共 5 个。`: {"5 value"}, `\foo[3]{4} {5}，共 6 个。`: {"6 value"}, `\foo{5`: {}, `\foo，共 6 个。`: {"6 value"},
		"\\foo[opt,\nmore]{42}，共 6 个。": {"6 value"}, "\\foo[a={x]y},\n b]{42}，共 6 个。": {"6 value"}, `\foo[` + strings.Repeat("长", 200) + `]{42}，共 6 个。`: {}, `共 6 个\foo[opt{42}，共 7 个。`: {"6 value"},
		"\\foo[opt,\n\n共 6 个。": {"6 value"},
	} {
		got := []string{}
		for _, n := range numbers(text) {
			got = append(got, n.Text+" "+n.Kind)
		}
		equal(t, []any{text, got}, []any{text, want})
	}
	equal(t, len(sentences(`前文\foo{甲。乙 7}后文。第二句。`)), 2)
	equal(t, len(sentences(`前文\emph{甲。乙 7}后文。第二句。`)), 3)
	// A change of what nobody can read is a change of the sentence.
	_, _, x := next(t, Latex, `说明 \foo{5} 的句子在这里。`, `说明 \foo{6} 的句子在这里。`)
	equal(t, x.Pairs[0].How, Edited)
}

// apart compares two whole texts.
func apart(a, b string) (was, is []Word) {
	x, y := readingOf(a), readingOf(b)
	return contrast(x.in(x.whole()), y.in(y.whole()))
}

func differ(a, b string) bool {
	was, is := apart(a, b)
	return len(was)+len(is) > 0
}
