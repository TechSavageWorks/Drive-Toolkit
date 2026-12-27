//go:build drivetoolkit

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// rsTestFacts is the same computer, started from a rescue drive.
func rsTestFacts() mvFacts {
	f := mvTestFacts()
	f.Letter = "X"
	for i := range f.Disks {
		f.Disks[i].Boot, f.Disks[i].System, f.Disks[i].PageFile = false, f.Disks[i].Number == 3, false
	}
	return f
}

func TestMoveRescueBlocks(t *testing.T) {
	f := mvTestFacts()
	stick := *f.disk(3)
	if why := rsBlock(f, stick); why != "" {
		t.Fatal(why)
	}
	for name, change := range map[string]func(*mvDisk){
		"Not a USB drive": func(d *mvDisk) { d.Bus = "NVMe" },
		"Too small":       func(d *mvDisk) { d.Bytes = growGiB },
		"Windows runs":    func(d *mvDisk) { d.Parts = []mvPart{{Letter: f.Letter}} },
		"starts from":     func(d *mvDisk) { d.System = true },
		"read-only":       func(d *mvDisk) { d.ReadOnly = true },
		"4096-byte":       func(d *mvDisk) { d.Sector = 4096 },
	} {
		d := stick
		change(&d)
		if why := rsBlock(f, d); !strings.Contains(why, name) {
			t.Errorf("%s: %q", name, why)
		}
	}
}

func TestMoveRescueSearch(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"one.vhdx", "Backups/two.VHDX", "a/b/c/d/three.vhdx", "a/b/c/d/e/deep.vhdx", "Windows/own.vhdx", "$Recycle.Bin/gone.vhdx", "Backups/other.txt", "Backups/half.vhdx.partial"} {
		p = filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	find := func(stop bool) {
		got = nil
		rsSearch(root, func() bool { return stop }, func(p string) { got = append(got, filepath.Base(p)) })
		sort.Strings(got)
	}
	if find(false); !reflect.DeepEqual(got, []string{"one.vhdx", "three.vhdx", "two.VHDX"}) {
		t.Fatal(got)
	}
	if find(true); got != nil {
		t.Fatal("it went on:", got)
	}
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	all := []rsFound{{File: "old"}, {File: "new"}}
	all[0].Info.Record.At, all[1].Info.Record.At = day, day.AddDate(0, 0, 5)
	if rsNewest(all); all[0].File != "new" {
		t.Fatal(all)
	}
}

func TestMoveRescueKinds(t *testing.T) {
	b := bkTestGPT()
	table, err := bkReadTable(&bkMem{b: b}, bkTestBytes)
	if err != nil {
		t.Fatal(err)
	}
	kinds, style := table.kinds()
	if want := map[int64]string{2048 * 512: "start", 10240 * 512: "reserved", 12288 * 512: "data"}; style != "GPT" || !reflect.DeepEqual(kinds, want) {
		t.Fatal(style, kinds)
	}
	for id, want := range map[string]string{"5808C8AA-7E8F-42E0-85D2-E1E90434CFB3": "Dynamic", "E75CAF8F-F680-4CEE-AFA3-B001E56EFC2D": "Spaces"} {
		kind := vhdxGUID(id)
		copy(table.Head[table.entries:], kind[:])
		if _, style := table.kinds(); style != want {
			t.Fatal(id, style)
		}
	}
	if table, err = bkReadTable(&bkMem{b: bkTestMBR()}, bkTestBytes); err != nil {
		t.Fatal(err)
	}
	if kinds, style = table.kinds(); style != "MBR" || len(kinds) != 3 {
		t.Fatal(style, kinds)
	}
	table.Head[446+4] = 0x42
	if _, style = table.kinds(); style != "Dynamic" {
		t.Fatal(style)
	}
}

func TestMoveWindowRescueDrive(t *testing.T) {
	rest := mvRest
	mvRest = func(time.Duration) { time.Sleep(time.Millisecond) }
	t.Cleanup(func() { mvRest = rest })
	e := &mvFakeEngine{facts: mvTestFacts()}
	m := mvOpen(t, e)
	h := &m.s.backup
	m.s.tabs.Pick(mvTabBackup)
	m.view("Rescue USB drive")
	if e.reads > 0 {
		t.Fatal("a drive was read before a button was pressed")
	}
	m.press("Read the drives")
	m.until("the drives", func() bool { return m.s.facts != nil && !m.s.reading })
	m.shows("Example USB Stick")
	if strings.Contains(m.text(), mvDriveName(m.s.facts.Disks[0])) {
		t.Fatal("a drive that is no USB drive is offered")
	}
	h.stick = 3
	m.s.render()
	m.shows("Everything on Example USB Stick is erased")
	if !m.button("Erase and make it").Disabled {
		t.Fatal("erased without the tick")
	}
	h.agreed = true
	m.s.render()
	m.shot("14-rescue")
	m.press("Erase and make it")
	if len(e.saves) != 1 || e.saves[0].Do != bkStick || e.saves[0].Disk.Number != 3 {
		t.Fatalf("%+v", e.saves)
	}
	e.with(func() { e.save.Step = rsStepImage })
	m.until("the image", func() bool { return h.st.Step == rsStepImage })
	m.shows("Prepare a copy of Windows Recovery", "Cancel waits")
	e.with(func() { e.save.Running, e.save.Done, e.save.Erased = false, true, true })
	m.until("the end", func() bool { return h.ended && !m.s.reading })
	m.shows("The rescue drive is ready", "start menu")
	if h.agreed {
		t.Fatal("the tick stayed")
	}
	m.press("Done")
	m.s.facts.UEFI = false
	m.s.render()
	m.shows("older BIOS way")
}

func TestMoveWindowInRescue(t *testing.T) {
	rest := mvRest
	mvRest = func(time.Duration) { time.Sleep(time.Millisecond) }
	t.Cleanup(func() { mvRest = rest })
	e := &mvFakeEngine{facts: rsTestFacts()}
	m := mvOpenWith(t, e, func(h *mvShell) { h.Rescue = true })
	h := &m.s.backup
	if e.reads > 0 {
		t.Fatal("a drive was read before a button was pressed")
	}
	for _, other := range []string{"Partitions", "Disk images", "Back up a drive"} {
		if strings.Contains(m.text(), other) {
			t.Fatal("it shows", other)
		}
	}
	m.press("Find my backups")
	m.until("the backups", func() bool { return h.searched && !m.s.reading })
	m.shows("Example.vhdx on Example USB drive")
	m.shot("14-rescue-start")
	m.press("Use this backup")
	m.until("the backup", func() bool { return h.info != nil })
	m.shows("Restore it to", "This computer starts from this drive")
	h.target, h.agreed = m.s.facts.Disks[0].Number, true
	m.s.render()
	m.shot("14-rescue-restore")
	m.press("Erase and restore")
	if a := e.saves[0]; a.Do != bkRestore || a.Disk.Number != h.target && a.Disk.Number != m.s.facts.Disks[0].Number {
		t.Fatalf("%+v", a)
	}
	if strings.Contains(m.text(), "[Restart]") {
		t.Fatal("it could restart while it restores")
	}
	e.with(func() { e.save.Running, e.save.Done, e.save.Erased = false, true, true })
	m.until("the end", func() bool { return h.ended && !m.s.reading })
	m.shows("take the rescue drive out")
	if m.s.mayClose("") {
		t.Fatal("the computer restarts without a question")
	}
	m.s.shell.asking.Close()
	m.press("Restart")
	m.press("Turn off")
	if !reflect.DeepEqual(e.gone, []bool{true, false}) {
		t.Fatal(e.gone)
	}
}
