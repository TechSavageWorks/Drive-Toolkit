//go:build drivetoolkit

package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// What lies in the other folder before a sync.
var flSyncStart = []string{`E:\Copy\2.txt=old two`, `E:\Copy\3.txt=three`, `E:\Copy\in\more\6.txt=six`, `E:\Copy\7.txt=seven`, `E:\Copy\none`}

func flSynced(t *testing.T, f *flFake, how int, exact bool) (flPlan, error, flStatus) {
	t.Helper()
	j := &flJob{}
	ctx, _ := j.begin(flStatus{Looking: true})
	j.finish(ctx, j.look(ctx, f, flAsk{Root: `D:\S`, To: `E:\Copy`, Do: flSyncTo, Exact: exact}))
	st := j.status()
	if st.Error != "" {
		t.Fatal(st.Error)
	}
	p, err := flPlanSync(*st.Look, *st.Other, flTestGuard(), how, st.Differ, flNow)
	return p, err, st
}

func TestMoveSyncAddsAndUpdates(t *testing.T) {
	f := flStart(append([]string{`D:\S\2.txt=two`, `D:\S\3.txt=three`, `D:\S\in\5.txt=five`, `D:\S\void`}, flSyncStart...)...)
	before, folder := f.copy(), t.TempDir()
	p, err, _ := flSynced(t, f, flIdentical, false)
	fresh, changed, gone := p.syncs()
	if fresh != 1 || changed != 1 || gone != 2 || p.Bytes != 7 {
		t.Fatalf("%d %d %d %d", fresh, changed, gone, p.Bytes)
	}
	st := flDo(t, f, folder, p, err).status()
	if !st.Done || len(st.Failed) > 0 || !st.Checked || st.Left != 0 || st.Bytes != st.OfBytes {
		t.Fatalf("%+v", st)
	}
	aside := `E:\Copy\` + flSyncAside + `\` + flNow.Format("2006-01-02 15.04.05")
	for at, want := range map[string]string{`E:\Copy\2.txt`: "two", `E:\Copy\in\5.txt`: "five", `E:\Copy\void`: "/", aside + `\2.txt`: "old two", aside + `\in\more\6.txt`: "six", aside + `\7.txt`: "seven", `D:\S\2.txt`: "two"} {
		if f.all[at] != want {
			t.Errorf("%s: %q", at, f.all[at])
		}
	}
	for _, at := range []string{`E:\Copy\in\more`, `E:\Copy\none`, `E:\Copy\7.txt`} {
		if f.key(at) != "" {
			t.Errorf("%s is left", at)
		}
	}
	if again, _, _ := flSynced(t, f, flIdentical, true); again.hasSync() {
		t.Errorf("not finished: %+v", again)
	}
	journal, head, _ := flLast(folder)
	if !strings.Contains(flWhat(head, 1), `D:\S`) || !strings.Contains(dlFiles(p), "Copy and sync") {
		t.Error(flWhat(head, 1), dlFiles(p))
	}
	if back := flTakeBack(t, f, journal); len(back.Failed) > 0 || !reflect.DeepEqual(before, f.all) {
		t.Fatalf("%+v\n%v\n%v", back, before, f.all)
	}
	// What was not ticked is no difference.
	p, err, _ = flSynced(t, f, flIdentical, false)
	st = flDo(t, f, folder, p.without(map[string]bool{`E:\Copy\7.txt`: true}), err).status()
	if st.Left != 0 || f.all[`E:\Copy\7.txt`] != "seven" {
		t.Fatalf("%+v", st)
	}
}

func TestMoveSyncLeavesAloneWhatItCannotKnow(t *testing.T) {
	item := func(path string, write int64) flItem { return flItem{Path: path, Bytes: 5, Write: write} }
	link := func(path string) flItem { return flItem{Path: path, Dir: true, Why: flWhyLink} }
	const day = 864e9
	from := flLook{`D:\S`, []flItem{item("older", day), item("newer", 3*day), item("same", 2*day+1e7), item(`Both`, 2*day),
		{Path: "closed", Dir: true, Why: "Windows does not allow reading it"}, {Path: "in", Dir: true}, item(`in\a`, 1),
		{Path: "kind", Dir: true}, item(`kind\a`, 1), {Path: flSyncAside, Dir: true, Why: "x"}, {Path: "online", Bytes: 5, Why: "It is kept online only"}}}
	to := flLook{`E:\T`, []flItem{item("older", 2*day), item("newer", 2*day), item("same", 2*day), item(`both`, 2*day), {Path: "closed", Dir: true}, item(`closed\keep`, 1),
		link("in"), item("kind", 1), item("online", 1), item("only", 1), link("their link")}}
	p, err := flPlanSync(from, to, flTestGuard(), flAddUpdate, map[string]bool{"both": true}, flNow)
	if err != nil || flMoves(p) != "newer>newer both>both" && len(p.Steps) != 2 {
		t.Fatalf("%v %+v", err, p.Steps)
	}
	if p.Steps[0].To != `E:\T\both` {
		t.Error(p.Steps[0])
	}
	p, err = flPlanSync(from, to, flTestGuard(), flIdentical, nil, flNow)
	if err != nil {
		t.Fatal(err)
	}
	_, changed, gone := p.syncs()
	if changed != 2 || gone != 1 || len(p.Folders)+len(p.Old) != 0 {
		t.Errorf("%+v", p)
	}
	for _, s := range p.Steps {
		for _, never := range []string{"keep", "online", `in\`, `kind`} {
			if strings.Contains(s.From, never) {
				t.Errorf("touches %+v", s)
			}
		}
	}
	// An empty or unreadable folder never empties the other one.
	if _, err := flPlanSync(flLook{Root: `D:\S`}, to, flTestGuard(), flIdentical, nil, flNow); err == nil {
		t.Error("it would empty the other folder")
	}
	for _, pair := range [][2]string{{`D:\S`, `D:\S\in`}, {`D:\S\in`, `D:\S`}, {`D:\S`, `D:\s`}, {`C:\`, `D:\S`}, {`D:\S`, `C:\`}, {`D:\S`, `C:\Windows\x`}, {`D:\S`, `C:\Users`}} {
		if flSyncPlaces(flTestGuard(), flSync{From: pair[0], To: pair[1]}) == nil {
			t.Errorf("%v is allowed", pair)
		}
	}
	if err := flSyncPlaces(flTestGuard(), flSync{From: `D:\S`, To: `E:\`}); err != nil {
		t.Error(err)
	}
}

func TestMoveSyncFailsSafely(t *testing.T) {
	start := func() *flFake {
		return flStart(append([]string{`D:\S\2.txt=two`, `D:\S\5.txt=five`}, flSyncStart...)...)
	}
	// The copy fails after the old file was set aside: that one comes back.
	f, folder := start(), t.TempDir()
	p, err, _ := flSynced(t, f, flAddUpdate, false)
	f.all[`D:\S\2.txt`] = "changed since"
	st := flDo(t, f, folder, p, err).status()
	if len(st.Failed) != 1 || f.all[`E:\Copy\2.txt`] != "old two" || f.all[`E:\Copy\5.txt`] != "five" || st.Left != 1 {
		t.Fatalf("%+v %v", st, f.all)
	}
	// Undoing keeps the only copy there is.
	delete(f.all, `D:\S\5.txt`)
	journal, _, _ := flLast(folder)
	if back := flTakeBack(t, f, journal); len(back.Failed) == 0 || f.all[`E:\Copy\5.txt`] != "five" {
		t.Fatalf("%+v %v", back, f.all)
	}
	f = start()
	f.free = 10
	p, err, _ = flSynced(t, f, flAddUpdate, false)
	if st := flDo(t, f, t.TempDir(), p, err).status(); !strings.Contains(st.Error, "Nothing was copied") {
		t.Fatalf("%+v", st)
	}
	// Alike by size and date, but not inside.
	j := &flJob{}
	ctx, _ := j.begin(flStatus{})
	d := &flAlike{start()}
	d.all[`E:\Copy\2.txt`], d.all[`D:\S\2.txt`] = "abc", "abd"
	_, _, differ, err := j.lookBoth(ctx, d, `D:\S`, `E:\Copy`, true)
	if err != nil || !differ["2.txt"] || len(differ) != 1 {
		t.Fatal(differ, err)
	}
}

// flAlike gives every file the same date.
type flAlike struct{ *flFake }

func (f *flAlike) Look(ctx context.Context, root string, closed func(string) string, count func(int)) (flLook, error) {
	l, err := f.flFake.Look(ctx, root, closed, count)
	for i := range l.Items {
		l.Items[i].Write = 1
	}
	return l, err
}

func TestMoveWindowSync(t *testing.T) {
	e := &mvFakeEngine{facts: ptTestFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabFiles)
	h := &m.s.files
	h.do = flSyncTo
	m.s.pickRoot(`C:\Users\Jim\Pictures\Trips`)
	if e.files.Running {
		t.Fatal("it looks before both folders are chosen")
	}
	m.shows("No folder chosen yet")
	give := func(gone bool) {
		t.Helper()
		m.until("the look", func() bool { return e.files.Running && e.files.Looking })
		var from, to []flItem
		for i, n := range []string{"Beach.jpg", "Birthday.jpg", "Garden.jpg", `Lake\Boat.jpg`, `Lake\Dock.jpg`} {
			it := flFile(n, int64(i+2)*growMiB, i)
			it.Write = int64(i+1) * 1e12
			from = append(from, it)
			if i == 1 {
				it.Write -= 5e11
				to = append(to, it)
			}
		}
		from = append(from, flItem{Path: "Lake", Dir: true})
		if gone {
			to = append(to, flFile("Old.jpg", growMiB, 3))
		}
		e.files = flStatus{Looking: true, Done: true, Do: flSyncTo, Look: &flLook{Root: e.ask.Root, Items: from}, Other: &flLook{Root: e.ask.To, Items: to}}
		m.until("the look to end", func() bool { return !h.st.Running })
	}
	h.sync.to = `E:\Backup\Trips`
	m.s.lookFiles()
	give(true)
	if e.ask.To != h.sync.to || e.ask.Do != flSyncTo {
		t.Fatalf("%+v", e.ask)
	}
	m.shows("4 new files, 1 changed file, 1 new folder", "read back and compared", "5 files")
	m.shot("13-sync")
	m.link("Save this pair")
	var kept []flSync
	if m.s.shell.Prefs.get(flPrefPairs, &kept); len(kept) != 1 || kept[0].name() != "Trips to Trips" {
		t.Fatalf("%+v", kept)
	}
	h.sync.how = flIdentical
	m.s.replan()
	m.shows("1 file is only in the other folder", "Yes, take 1 item out of the other folder")
	m.shot("13-sync-identical")
	if !m.button("Copy").Disabled {
		t.Fatal("it takes files out without a yes")
	}
	if m.s.runFiles(); e.ran != nil {
		t.Fatal("it ran without a yes")
	}
	h.sync.sure = true
	m.s.filesTotal()
	m.press("Copy")
	if e.ran == nil || e.ran.How != flIdentical || len(e.ran.Steps) != 6 || len(h.touched) != 1 || h.touched[0] != h.sync.to {
		t.Fatalf("%+v %v", e.ran, h.touched)
	}
	do := flSyncTo
	e.lastPath, e.last = "12", flLine{Do: &do, Root: h.root, Dest: h.sync.to, At: "2026-12-24T05:00:00Z"}
	e.files = flStatus{Done: true, Do: flSyncTo, Of: 6, Steps: 6, Checked: true}
	m.until("the end", func() bool { return !m.s.busy() })
	m.shows("Both folders were compared again", "Last change: Copied from", "Undo")
	m.shot("13-sync-done")
}
