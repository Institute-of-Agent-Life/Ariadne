package inventory

import (
	"encoding/csv"
	iofs "io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Class is what a file is to a study.
type Class string

const (
	Literature Class = "literature"
	Script     Class = "script"
	Dictionary Class = "dictionary"
	Raw        Class = "raw"
	Derived    Class = "derived"
	Result     Class = "result"
	Manuscript Class = "manuscript"
	Unknown    Class = "unknown"
)

func (c Class) valid() bool {
	return slices.Contains([]Class{Literature, Script, Dictionary, Raw, Derived, Result, Manuscript, Unknown}, c)
}

var byExtension = map[Class][]string{
	Literature: strings.Fields(".bib .ris .enw .nbib .caj .epub"),
	Script:     strings.Fields(".r .rmd .qmd .py .ipynb .do .ado .jl .sas .sps .m .sql .sh"),
	Result:     strings.Fields(".png .jpg .jpeg .gif .tif .tiff .bmp .svg .eps .webp .pbm .pgm .ppm .smcl .ster"),
	Manuscript: strings.Fields(".doc .docx .odt .rtf .pages"),
}

var (
	dataFiles  = strings.Fields(".csv .tsv .tab .dta .xls .xlsx .parquet .feather .rds .rda .rdata .sav .sas7bdat .json .jsonl .db .sqlite")
	rawNames   = strings.Fields("raw original 原始 原始数据 原數 原数 原始資料")
	madeNames  = strings.Fields("derived processed clean cleaned interim 派生 清洗后 清洗後 中间数据")
	bookNames  = regexp.MustCompile(`(?i)codebook|data[-_ ]?dictionary|variable[-_ ]?list|字典|码本|碼本|变量说明|變量說明`)
	variables  = regexp.MustCompile(`(?i)^(variable|variable name|varname|field|变量|变量名|字段)$`)
	meanings   = regexp.MustCompile(`(?i)^(label|description|definition|meaning|unit|含义|说明|定义|单位)$`)
	termNames  = regexp.MustCompile(`(?i)^(term|variable|coefficient|parameter|变量|系数)$`)
	errorNames = regexp.MustCompile(`(?i)^(se|std\.? ?err(or)?\.?|standard error|标准误)([ _.-].*)?$`)
)

// classify goes by the extension and by fixed marks in the first bytes. The
// basis is shown with the class, and without one the class is unknown.
func classify(rel string, x reading) (Class, string) {
	ext := strings.ToLower(path.Ext(rel))
	if bookNames.MatchString(path.Base(rel)) && !slices.Contains(byExtension[Script], ext) {
		return Dictionary, "文件名含字典或码本字样"
	}
	for _, c := range []Class{Literature, Script, Result, Manuscript} {
		if slices.Contains(byExtension[c], ext) {
			return c, "扩展名 " + ext
		}
	}
	head := string(x.head)
	switch ext {
	case ".pdf":
		return Unknown, "PDF 可能是文献、稿件或结果，扩展名不足以区分"
	case ".tex":
		if strings.Contains(head, `\documentclass`) {
			return Manuscript, `含 \documentclass`
		}
		if strings.Contains(head, `\begin{tabular`) || strings.Contains(head, `\begin{longtable`) {
			return Result, `含 tabular 且没有 \documentclass`
		}
	case ".html", ".htm":
		if strings.Contains(strings.ToLower(head), "<table") {
			return Result, "网页中有表格"
		}
	case ".csv", ".tsv", ".tab":
		fields := header(head, ext)
		if any2(fields, variables, meanings) {
			return Dictionary, "表头有变量名列与说明列"
		}
		if any2(fields, termNames, errorNames) {
			return Result, "表头有估计项列与标准误列"
		}
	}
	if slices.Contains(dataFiles, ext) {
		return data(rel)
	}
	return Unknown, "没有可依据的扩展名或内容特征"
}

// data goes by the names of the folders. The scripts may say more.
func data(rel string) (Class, string) {
	for part := range strings.SplitSeq(strings.ToLower(path.Dir(rel)), "/") {
		if slices.Contains(rawNames, part) {
			return Raw, "位于文件夹 " + part
		}
		if slices.Contains(madeNames, part) {
			return Derived, "位于文件夹 " + part
		}
	}
	return Unknown, noData
}

const noData = "数据文件，没有依据区分原始与派生"

func header(head, ext string) []string {
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(head, "\ufeff")))
	if ext != ".csv" {
		r.Comma = '\t'
	}
	r.LazyQuotes = true
	fields, _ := r.Read()
	for i, f := range fields {
		fields[i] = strings.TrimSpace(f)
	}
	return fields
}

func any2(fields []string, one, other *regexp.Regexp) bool {
	return slices.ContainsFunc(fields, one.MatchString) && slices.ContainsFunc(fields, other.MatchString)
}

const clip = 200 // characters of a quoted line

var (
	quotedPath = regexp.MustCompile("([\"'`])\\s*(?:/|~|[A-Za-z]:[\\\\/]|\\\\\\\\|(?i:file:))[^\"'`]*")
	// Without a space before it, only what cannot be anything else is a place.
	gluedPath = regexp.MustCompile(`(^|[^\w./\\:~-])((?:/(?i:Users|home|Volumes|mnt|media|tmp|var|private|opt|root|srv)/|//[\w.-]+/\w|~/|~[a-z_][\w-]*/|[A-Za-z]:[\\/]|\\{2,}[\w.-]|(?i:file:/))[^\s"',;)]*)`)
	barePath  = regexp.MustCompile(`(^|[\s=(,;:\[{>|&])((?:/[^/\s"',;)]|~/|[A-Za-z]:[\\/]|\\{2,}[\w.-]|(?i:file:/))[^\s"',;)]*)`)
)

const cut = "<绝对路径>"

// excerpt is one line of a file as it may be stored: short, and without the
// place of anything on the disk.
func (p *project) excerpt(line []byte) string {
	if !utf8.Valid(line) {
		return ""
	}
	return clipped(p.redact(string(line)))
}

func clipped(s string) string {
	r := []rune(strings.TrimRight(s, "\r\n"))
	if len(r) > clip {
		return string(r[:clip]) + "…"
	}
	return string(r)
}

func (p *project) redact(s string) string {
	for _, at := range []string{p.path, p.given} {
		if at != "/" {
			s = strings.ReplaceAll(s, at, cut)
		}
	}
	return redact(s)
}

func redact(s string) string {
	for _, place := range []*regexp.Regexp{quotedPath, barePath, gluedPath} {
		s = place.ReplaceAllString(s, "${1}"+cut)
	}
	return s
}

// clean and relative judge everything that the researcher types in: free text
// names no place on a disk, and a path stays below its folder on every system.
func clean(texts ...string) bool {
	return !slices.ContainsFunc(texts, func(s string) bool { return redact(s) != s })
}

func (p *project) clean(texts ...string) bool {
	return !slices.ContainsFunc(texts, func(s string) bool { return p.redact(s) != s })
}

func relative(name string) bool {
	return iofs.ValidPath(name) && name != "." && !drive.MatchString(name) && !strings.Contains(name, `\`) && !strings.HasPrefix(name, "~") && clean(name)
}
