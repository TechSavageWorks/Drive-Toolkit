//go:build drivetoolkit

package main

// New names from a list, and other dates for files (rule 1010).

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const flListMost = 4 << 20

// flNameList is a list of old and new names from a CSV or text file.
type flNameList struct {
	rows  []flListRow
	by    map[string]int
	twice int // rows whose old name was there already
}

type flListRow struct{ old, to string }

var (
	flListOld = map[string]bool{"old": true, "oldname": true, "now": true, "from": true, "name": true, "filename": true, "file": true, "current": true, "currentname": true, "original": true, "originalname": true}
	flListNew = map[string]bool{"new": true, "newname": true, "to": true, "rename": true, "renameto": true, "target": true, "newfilename": true}
)

func flReadList(raw []byte) (*flNameList, error) {
	if len(raw) > flListMost {
		return nil, errors.New("The list is too large. It can have up to 4 MB")
	}
	text := ""
	switch {
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}):
		text = flWide(raw[2:], binary.LittleEndian)
	case bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		text = flWide(raw[2:], binary.BigEndian)
	case utf8.Valid(raw):
		text = strings.TrimPrefix(string(raw), "\ufeff")
	default:
		text = flLatin(raw) // as Excel saves it in western languages
	}
	if strings.ContainsRune(text, 0) {
		return nil, errors.New("This is not a list. Choose a CSV or text file with the old and the new names")
	}
	var best [][]string
	most := 0
	for _, sep := range []rune{',', ';', '\t'} {
		r := csv.NewReader(strings.NewReader(text))
		r.Comma, r.FieldsPerRecord, r.LazyQuotes = sep, -1, true
		all, err := r.ReadAll()
		if err != nil {
			continue
		}
		two := 0
		for _, row := range all {
			if len(row) == 2 {
				two += 2
			} else if len(row) > 2 {
				two++
			}
		}
		if two > most {
			best, most = all, two
		}
	}
	if best == nil {
		return nil, errors.New("The list needs two columns: the name now and the new name")
	}
	old, to := 0, 1
	title := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, s)
	}
	a, b := -1, -1
	for i, cell := range best[0] {
		if t := title(cell); a < 0 && flListOld[t] {
			a = i
		} else if b < 0 && flListNew[t] {
			b = i
		}
	}
	if a >= 0 && b >= 0 {
		old, to, best = a, b, best[1:]
	}
	out := &flNameList{by: map[string]int{}}
	for _, row := range best {
		if len(row) <= old || len(row) <= to {
			continue
		}
		r := flListRow{strings.TrimSpace(row[old]), strings.TrimSpace(row[to])}
		if r.old == "" || r.to == "" {
			continue
		}
		key := strings.ToLower(strings.ReplaceAll(r.old, "/", `\`))
		if _, has := out.by[key]; has {
			out.twice++
			continue
		}
		out.by[key] = len(out.rows)
		out.rows = append(out.rows, r)
	}
	if len(out.rows) == 0 {
		return nil, errors.New("The list has no row with an old and a new name")
	}
	return out, nil
}

// find looks for an item by its path in the folder or its name, each also
// without the ending.
func (l *flNameList) find(i flItem) int {
	if l == nil {
		return -1
	}
	stem, end := i.split()
	for _, key := range []string{i.Path, strings.TrimSuffix(i.Path, end), i.name(), stem} {
		if n, has := l.by[strings.ToLower(key)]; has {
			return n
		}
	}
	return -1
}

var flEndingLike = regexp.MustCompile(`^\.[A-Za-z0-9]*[A-Za-z][A-Za-z0-9]*$`)

// name gives an item its name in the list. One without an ending keeps the
// ending that the file has.
func (l *flNameList) name(i flItem, stem, end string) (string, string) {
	n := l.find(i)
	if n < 0 {
		return stem, end
	}
	to := l.rows[n].to
	if e := path.Ext(to); !i.Dir && len(e) <= 8 && len(e) < len(to) && flEndingLike.MatchString(e) {
		return strings.TrimSuffix(to, e), e
	}
	return to, end
}

// unfit names the rows that no item belongs to.
func (l *flNameList) unfit(items []flItem) (out []string) {
	fits := map[int]bool{}
	for _, i := range items {
		fits[l.find(i)] = true
	}
	for n, r := range l.rows {
		if !fits[n] {
			out = append(out, r.old)
		}
	}
	return out
}

// Other dates.

const (
	flLater = iota
	flEarlier
	flSetTo
	flSetPhoto
)

var flUnits = []struct {
	Name string
	Each time.Duration
}{{"hours", time.Hour}, {"minutes", time.Minute}, {"days", 24 * time.Hour}}

// flDated is a change of a file's dates, in Windows' own count. Born values
// are 0 when that date stays.
type flDated struct {
	Was     int64 `json:"was"`
	Now     int64 `json:"now"`
	BornWas int64 `json:"bornWas,omitempty"`
	BornNow int64 `json:"bornNow,omitempty"`
}

func (d flDated) back() flDated { return flDated{d.Now, d.Was, d.BornNow, d.BornWas} }

const flEpoch = 11644473600 // seconds from 1601, where Windows begins, to 1970

func flTicksOf(t time.Time) int64 { return (t.Unix()+flEpoch)*1e7 + int64(t.Nanosecond()/100) }
func flTimeOf(ticks int64) time.Time {
	return time.Unix(ticks/1e7-flEpoch, ticks%1e7*100)
}

func flReadDate(text string) (time.Time, error) {
	text = strings.TrimSpace(text)
	for _, form := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02 3:04 PM", "2006-01-02", "1/2/2006 3:04 PM", "1/2/2006 15:04", "1/2/2006"} {
		if t, err := time.ParseInLocation(form, text, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("The date %s cannot be read. Write it like 2026-12-24 15:30", text)
}

// date works out what one change makes of a file's dates.
func (w *flWork) date(i flItem, d flDated) flDated {
	shift := int64(w.N) * int64(flUnits[w.Form%len(flUnits)].Each/100)
	if w.Where == flEarlier {
		shift = -shift
	}
	set := func(was int64) int64 {
		switch w.Where {
		case flSetTo:
			if w.when.IsZero() {
				return was
			}
			return flTicksOf(w.when)
		case flSetPhoto:
			return flTicksOf(i.Taken)
		}
		return was + shift
	}
	d.Now = set(d.Now)
	if w.Born && i.Birth != 0 {
		if d.BornNow == 0 {
			d.BornWas, d.BornNow = i.Birth, i.Birth
		}
		d.BornNow = set(d.BornNow)
	}
	return d
}

// flDateFits says whether every kind of drive can keep a date.
func flDateFits(ticks int64) bool {
	y := flTimeOf(ticks).Year()
	return y >= 1980 && y < 2108
}
