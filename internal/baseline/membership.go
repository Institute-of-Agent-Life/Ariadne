package baseline

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"
)

type SampleDetails struct {
	File       string     `json:"file"`
	Rows       int        `json:"rows"`
	Reason     string     `json:"reason,omitempty"`
	EmptyRows  []int      `json:"empty_rows,omitempty"`
	EmptyKeys  [][]string `json:"empty_keys,omitempty"`
	Duplicates [][]string `json:"duplicates,omitempty"`
}

type MembershipDetails struct {
	Run          SampleDetails `json:"run"`
	Reference    SampleDetails `json:"reference"`
	AddedCount   int           `json:"added_count"`
	RemovedCount int           `json:"removed_count"`
	Added        [][]string    `json:"added"`
	Removed      [][]string    `json:"removed"`
}

type keySet struct {
	keys  map[string][]string
	order []string
}

// NewCSVReader uses the same field-preserving parser as P01 membership.
// A bare carriage return outside quotes is invalid and yields nil.
func NewCSVReader(b []byte) *csv.Reader { return sampleCSV(b) }

// encoding/csv normally skips blank records and converts embedded CRLF
// to LF. A one-column blank record is an empty key, and line endings
// inside quoted fields are part of the key bytes. Preserve both while
// leaving quote validation and field splitting to the CSV reader.
func sampleCSV(b []byte) *csv.Reader {
	var data bytes.Buffer
	quoted := false
	for len(b) > 0 {
		line, rest, newline := bytes.Cut(b, []byte{'\n'})
		// encoding/csv silently discards a final CR and permits bare CR
		// in unquoted fields. Escaped quote pairs toggle twice.
		for i, b := range line {
			switch b {
			case '"':
				quoted = !quoted
			case '\r':
				if !quoted && (!newline || i != len(line)-1) {
					return nil
				}
			}
		}
		if !quoted && newline && (len(line) == 0 || bytes.Equal(line, []byte{'\r'})) {
			data.WriteString("\"\"")
		} else {
			data.Write(line)
		}
		if newline {
			if quoted && bytes.HasSuffix(line, []byte{'\r'}) {
				data.WriteByte('\r')
			}
			data.WriteByte('\n')
		}
		b = rest
	}
	return csv.NewReader(&data)
}

func parseSample(b []byte, cols []string, d *SampleDetails) keySet {
	set := keySet{keys: map[string][]string{}}
	reader := sampleCSV(b)
	if reader == nil {
		d.Reason = "名單 CSV 在引號外含孤立的 CR"
		return set
	}
	header, err := reader.Read()
	if err != nil {
		d.Reason = "名單表頭無法解析，" + err.Error()
		return set
	}
	index := make(map[string]int, len(header))
	for i, name := range header {
		if _, exists := index[name]; exists {
			d.Reason = fmt.Sprintf("名單表頭的欄名 %q 重複", name)
			return set
		}
		index[name] = i
	}
	positions := make([]int, len(cols))
	for i, col := range cols {
		pos, ok := index[col]
		if !ok {
			d.Reason = fmt.Sprintf("名單表頭缺少鍵欄 %q", col)
			return set
		}
		positions[i] = pos
	}
	duplicates := map[string]bool{}
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			d.Reason = "名單 CSV 無法解析，" + err.Error()
			break
		}
		d.Rows++
		key := make([]string, len(cols))
		var encoded strings.Builder
		empty := false
		for i, j := range positions {
			key[i] = row[j]
			if row[j] == "" {
				empty = true
			}
			// A byte length prefix keeps tuples unambiguous even with embedded
			// separators, newlines or NUL bytes in a CSV field.
			encoded.WriteString(strconv.Itoa(len(row[j])))
			encoded.WriteByte(':')
			encoded.WriteString(row[j])
		}
		if empty {
			d.EmptyRows = append(d.EmptyRows, d.Rows)
			d.EmptyKeys = append(d.EmptyKeys, key)
			continue
		}
		id := encoded.String()
		if _, ok := set.keys[id]; ok {
			if !duplicates[id] {
				d.Duplicates = append(d.Duplicates, key)
				duplicates[id] = true
			}
			continue
		}
		set.keys[id] = key
		set.order = append(set.order, id)
	}
	return set
}

func (a *archive) sample(m Manifest, reference bool, d *SampleDetails) (keySet, error) {
	sample := m.Extract.Sample
	if sample == nil {
		d.Reason = "未登記名單"
		return keySet{}, nil
	}
	if reference {
		if m.Reference.SampleFile == nil {
			d.Reason = "未提供參考名單"
			return keySet{}, nil
		}
		d.File = "evidence/reference/" + *m.Reference.SampleFile
		if a.lost(d.File) {
			d.Reason = "參考名單在發布前已遺失"
			return keySet{}, nil
		}
	} else {
		d.File = "outputs/" + sample.File
		if !a.collected(sample.File) {
			d.Reason = "運行未產生名單"
			return keySet{}, nil
		}
	}
	b, err := a.evidence(d.File)
	if err != nil {
		return keySet{}, err
	}
	return parseSample(b, sample.KeyCols, d), nil
}

func keyDifference(a, b keySet) (int, [][]string) {
	keys := [][]string{}
	total := 0
	for _, id := range a.order {
		if _, ok := b.keys[id]; !ok {
			total++
			if len(keys) < 50 {
				keys = append(keys, a.keys[id])
			}
		}
	}
	return total, keys
}

func (a *archive) membership(m Manifest, c *Comparison) error {
	d := &MembershipDetails{}
	c.MembershipDetails = d
	left, err := a.sample(m, false, &d.Run)
	if err != nil {
		return err
	}
	right, err := a.sample(m, true, &d.Reference)
	if err != nil {
		return err
	}
	if d.Run.Reason != "" || d.Reference.Reason != "" {
		if d.Run.Reason != "" {
			c.gap("membership", "運行側%s", d.Run.Reason)
		}
		if d.Reference.Reason != "" {
			c.gap("membership", "參考側%s", d.Reference.Reason)
		}
		c.Membership = missing
		return nil
	}
	d.AddedCount, d.Added = keyDifference(left, right)
	d.RemovedCount, d.Removed = keyDifference(right, left)
	c.Membership = pass
	check := func(side string, s SampleDetails, n Reading) {
		if len(s.EmptyRows) != 0 || len(s.Duplicates) != 0 {
			c.Membership = fail
			c.gap("membership", "%s名單有 %d 行空鍵、%d 組重複鍵", side, len(s.EmptyRows), len(s.Duplicates))
		}
		if n.Reason != "" {
			c.Membership = combine(c.Membership, missing)
			c.gap("membership", "%s缺少有效的 n，無法核對名單行數", side)
		} else if decimal(n.Raw).Cmp(big.NewRat(int64(s.Rows), 1)) != 0 {
			c.Membership = fail
			c.gap("membership", "%s名單有 %d 行，與 n = %s 不符", side, s.Rows, n.Raw)
		}
	}
	check("運行", d.Run, c.NumericDetails.N.Run)
	check("參考", d.Reference, c.NumericDetails.N.Reference)
	if d.AddedCount+d.RemovedCount > 0 {
		c.Membership = fail
		c.gap("membership", "運行名單新增 %d 個鍵，減少 %d 個鍵", d.AddedCount, d.RemovedCount)
	}
	return nil
}
