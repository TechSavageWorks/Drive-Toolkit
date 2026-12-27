//go:build drivetoolkit

package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestMoveSortByRules(t *testing.T) {
	l := flLook{Root: `D:\In`, Items: []flItem{flFile("Invoice May.pdf", 5, 1), flFile("Scan.pdf", 3*growMiB, 1), flFile("old.txt", 5, 900), flFile("movie.mp4", 2*growGiB, 1), flFile("stay.bin", 5, 1),
		{Path: "Scans", Dir: true}, flFile(`Scans\Scan.pdf`, 9, 1), flFile("Kept.pdf", 5, 1), {Path: "used.txt", Why: "It is a link"}}}
	p, err := flPlanRules(l, flTestGuard(), []flSortRule{
		{Text: "*.pdf invoice", To: "Papers/Invoices "},
		{Text: "kept", To: `d:\in\`},
		{Text: "*.pdf", To: "Scans"},
		{Text: "*.bin"}, // not finished
		{Text: "*.txt", To: "Text"},
		{Size: 4, To: `E:\Films`},
	}, flNow)
	if err != nil || flMoves(p) != `Invoice May.pdf > Papers\Invoices\Invoice May.pdf, old.txt > Text\old.txt, movie.mp4 > E:\Films\movie.mp4` {
		t.Fatal(flMoves(p), err)
	}
	if fmt.Sprint(p.Took) != "[1 1 0 0 1 1]" || p.Rest != 1 || len(p.Skips) != 3 || !p.away() {
		t.Fatal(p.Took, p.Rest, p.Skips)
	}
	for to, why := range map[string]string{`..\Out`: "cannot be used", `C:\Windows\x`: "belongs to Windows", `\\server\x`: "drive with a letter", "a:b": "cannot hold", `Duplicates set aside`: "cannot be used", `a\\b`: "empty"} {
		if _, err := flPlanRules(l, flTestGuard(), []flSortRule{{To: to}}, flNow); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", to, err)
		}
	}
	// Without room on the other drive nothing at all moves.
	f := flStart(`D:\In\a.jpg=A`, `D:\In\b.txt=B`, `E:\x=x`)
	before := fmt.Sprint(f.copy())
	f.free = 5
	j := &flJob{}
	ctx, _ := j.begin(flStatus{})
	look, _ := f.Look(ctx, `D:\In`, func(string) string { return "" }, func(int) {})
	p, _ = flPlanRules(look, flTestGuard(), []flSortRule{{Text: "*.jpg", To: "Pictures"}, {To: `E:\Rest`}}, flNow)
	if err := j.run(ctx, f, p, t.TempDir(), flNow); err == nil || !strings.Contains(err.Error(), "Nothing was moved") || fmt.Sprint(f.copy()) != before {
		t.Fatal(err, f.copy())
	}
}

func TestMoveWindowRulesAndNames(t *testing.T) {
	e := &mvFakeEngine{facts: ptTestFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabFiles)
	h := &m.s.files
	items := []flItem{{Path: "2019", Dir: true}}
	for i, n := range []string{"Beach.mp4", "Garden.jpg", "Invoice May.pdf", "Invoice June.pdf", "Notes.txt", "Track 1.mp3", "Track 2.mp3"} {
		it := flFile(n, int64(i*i+1)*137*growMiB, 40*i)
		it.Write = flTicksOf(it.When)
		if strings.HasSuffix(n, "mp3") {
			it.Music = &flMusic{Title: []string{"Morning", "Evening"}[i-5], Artist: "The Lanterns", Track: i - 4}
		}
		items = append(items, it)
	}
	give := func() {
		t.Helper()
		m.until("the look to start", func() bool { return e.files.Running && e.files.Looking })
		e.files = flStatus{Looking: true, Done: true, Do: e.ask.Do, Look: &flLook{Root: e.ask.Root, Items: items}}
		m.until("the look", func() bool { return !h.st.Running })
	}
	h.do = flSort
	m.s.pickRoot(`C:\Users\Jim\Downloads`)
	give()
	h.by = flByRules
	m.s.replan()
	m.shows("Add a rule", "No rule fits a file yet")
	m.press("Add a rule")
	h.fields[fmt.Sprintf("rule %d", h.rules[0].id)].OnChange("*.pdf invoice")
	h.fields[fmt.Sprintf("rule to %d", h.rules[0].id)].OnChange("Invoices")
	m.press("Add a rule")
	h.rules[1].Kind = 1 + int(spKindOf([]byte("a.mp4")))
	h.fields[fmt.Sprintf("rule to %d", h.rules[1].id)].OnChange(`E:\Media\Videos`)
	m.s.replan()
	m.shows("2 files", "1 file", "Some files go to another drive.", "4 files that no rule fits")
	for _, r := range h.rules {
		h.fields[fmt.Sprintf("rule %d", r.id)].SetValue(r.Text)
		h.fields[fmt.Sprintf("rule to %d", r.id)].SetValue(r.To)
	}
	m.shot("14-rules")
	h.rules = nil // as after a start
	m.s.replan()
	if len(h.rules) != 2 || h.rules[0].To != "Invoices" || len(h.plan.Steps) != 3 {
		t.Fatalf("%+v %+v", h.rules, h.plan)
	}

	h.do, h.st = flRename, flStatus{}
	h.rule = flRule{Changes: []flChange{m.s.newChange(flcMusic)}}
	m.s.lookFiles()
	if e.ask.Music != flTakenHere {
		t.Fatalf("%+v", e.ask)
	}
	give()
	m.shows("Name from music tags", "Files without these tags keep their name.")
	m.shot("14-music")
	h.rule.Changes = []flChange{m.s.newChange(flcList)}
	m.s.renames()
	e.picks = []string{`C:\Users\Jim\names.csv`}
	m.press("Choose a list…")
	m.until("the list", func() bool { return h.rule.Changes[0].list != nil })
	m.shows("names.csv: 3 names. No file here for 1 of them, such as gone.txt.")
	m.shot("14-list")
	h.rule.Changes = []flChange{m.s.newChange(flcDates)}
	m.s.renames()
	m.shows("The date of creation too")
	m.shot("14-dates")
}
