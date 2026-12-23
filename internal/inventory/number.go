package inventory

import (
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// field is what a cell should hold. It decides what may stand there.
type field string

const (
	fieldEstimate field = "estimate"
	fieldSE       field = "se"
	fieldN        field = "n"
	fieldR2       field = "r2"
)

// shown is a number as a table prints it.
type shown struct {
	text     string // sign, digits and point only
	decimals int
	stars    string
}

type reads int

const (
	blank   reads = iota // the cell says nothing
	clear                // one number, and no doubt which
	unclear              // kept as it is written, and not guessed at
)

const (
	marks     = "*∗＊⁎†‡+"
	minus     = "-−－–‐‑﹣" // print uses a short dash for the sign as well
	mostPlace = 40
)

var (
	nothing = strings.Fields("- – — − . .. … NA N/A n.a. n/a")
	digits  = regexp.MustCompile(`^(?:(0|[1-9][0-9]*)|([1-9][0-9]{0,2}(?:,[0-9]{3})+|[1-9][0-9]{0,2}(?:[\x{2009}\x{202f}\x{a0}][0-9]{3})+|[1-9][0-9]{0,2}(?:['’][0-9]{3})+)|())(?:\.([0-9]+))?$`)
	pairs   = map[rune]rune{'(': ')', '[': ']', '（': '）', '［': '］'}
)

// readNumber reads the number in a cell. Several things are left unclear because
// tables use them in more than one way: an estimate in brackets, a comma with
// three digits behind it and no point, percent signs, powers and letters.
func readNumber(cell string, as field) (shown, reads) {
	s := strings.TrimFunc(cell, unicode.IsSpace)
	if s == "" || slices.Contains(nothing, s) {
		return shown{}, blank
	}
	var x shown
	cut := func() {
		rest := strings.TrimRight(s, marks+" \u00a0\u2009\u202f")
		x.stars = strings.Join(strings.FieldsFunc(s[len(rest):], unicode.IsSpace), "") + x.stars
		s = rest
	}
	cut()
	r := []rune(s)
	bracketed := len(r) > 2 && pairs[r[0]] != 0 && pairs[r[0]] == r[len(r)-1]
	if bracketed {
		s = strings.TrimFunc(string(r[1:len(r)-1]), unicode.IsSpace)
		cut()
	}
	sign := ""
	if r = []rune(s); len(r) > 1 && strings.ContainsRune(minus+"+＋", r[0]) {
		if strings.ContainsRune(minus, r[0]) {
			sign = "-"
		}
		s = strings.TrimFunc(string(r[1:]), unicode.IsSpace)
		if as == fieldN || as == fieldSE {
			return shown{}, unclear
		}
	}
	m := digits.FindStringSubmatch(s)
	if m == nil || m[1]+m[2]+m[4] == "" || len(m[4]) > mostPlace || len(s) > 2*mostPlace {
		return shown{}, unclear
	}
	whole := m[1] + strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, m[2])
	switch {
	case as == fieldN && (bracketed || x.stars != "" || m[4] != ""),
		as != fieldN && m[2] != "" && m[4] == "",
		as != fieldSE && bracketed:
		return shown{}, unclear
	}
	if whole == "" {
		whole = "0"
	}
	x.text, x.decimals = sign+whole, len(m[4])
	if x.decimals > 0 {
		x.text += "." + m[4]
	}
	return x, clear
}

var plainNumber = regexp.MustCompile(`^-?[0-9]{1,400}(?:\.[0-9]{1,400})?(?:[eE]([+-]?[0-9]{1,3}))?$`)

// round gives a value of a run with as many decimals as the table shows. An
// exact half goes away from zero, and tie says that it was one, because other
// programs round it to the even digit. The sign stays when only zeros are left.
func round(value string, decimals int) (text string, tie, ok bool) {
	m := plainNumber.FindStringSubmatch(value)
	if m == nil || decimals < 0 || decimals > mostPlace {
		return "", false, false
	}
	if e, _ := strconv.Atoi(m[1]); e > 400 || e < -400 {
		return "", false, false
	}
	size, ok := new(big.Rat).SetString(strings.TrimPrefix(value, "-"))
	if !ok {
		return "", false, false
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	size.Mul(size, new(big.Rat).SetInt(scale))
	whole, rest := new(big.Int).QuoRem(size.Num(), size.Denom(), new(big.Int))
	half := rest.Lsh(rest, 1).Cmp(size.Denom())
	if half >= 0 {
		whole.Add(whole, big.NewInt(1))
	}
	text = whole.String()
	if decimals > 0 {
		if len(text) <= decimals {
			text = strings.Repeat("0", decimals+1-len(text)) + text
		}
		text = text[:len(text)-decimals] + "." + text[len(text)-decimals:]
	}
	if strings.HasPrefix(value, "-") {
		text = "-" + text
	}
	return text, half == 0, true
}
