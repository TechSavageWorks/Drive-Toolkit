//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"errors"
	"hash/maphash"
	"math/rand"
	"strings"
	"testing"
)

// wpWorn is a drive with places that cannot be written, or that keep what
// they hold without saying so.
type wpWorn struct {
	mvMemory
	bad, stuck map[int64]bool // by place of 4 KB
}

func (d *wpWorn) hit(which map[int64]bool, p []byte, off int64) bool {
	for at := off / 4096; at*4096 < off+int64(len(p)); at++ {
		if which[at] {
			return true
		}
	}
	return false
}
func (d *wpWorn) WriteAt(p []byte, off int64) (int, error) {
	if d.hit(d.bad, p, off) {
		return 0, errors.New("write fault")
	}
	for at := int64(0); at < int64(len(p)); at += 4096 {
		if end := mvLeast(at+4096, int64(len(p))); !d.stuck[(off+at)/4096] {
			copy(d.data[off+at:], p[at:end])
		}
	}
	return len(p), nil
}

func wpDrive(size int64) *wpWorn {
	d := &wpWorn{mvMemory: mvMemory{data: make([]byte, size)}, bad: map[int64]bool{}, stuck: map[int64]bool{}}
	rand.New(rand.NewSource(3)).Read(d.data)
	return d
}

func TestMoveWipeOverwritesEverythingAndSaysWhatIsLeft(t *testing.T) {
	// An odd end, as drives have.
	size := 3*mvChunk + 100*4096 + 512
	quiet := func(int) {}
	d := wpDrive(size)
	done := map[string]int64{}
	steps := []int{}
	bad, err := wpOverwrite(context.Background(), d, size, func(s int) { steps = append(steps, s) }, func(half string, n int64) { done[half] += n })
	if err != nil || bad != 0 || done["copy"] != size || done["check"] != size || len(steps) != 2 || d.flushes == 0 {
		t.Fatalf("%d %v %v %v", bad, err, done, steps)
	}
	if !bytes.Equal(d.data, make([]byte, size)) {
		t.Fatal("not everything is zero")
	}

	d = wpDrive(size)
	d.bad[5], d.bad[2000], d.stuck[900] = true, true, true
	if bad, err = wpOverwrite(context.Background(), d, size, quiet, func(string, int64) {}); err != nil || bad != 3*4096 {
		t.Fatalf("%d %v", bad, err)
	}
	for at := int64(0); at < size; at++ {
		if place := at / 4096; d.data[at] != 0 && place != 5 && place != 2000 && place != 900 {
			t.Fatalf("byte %d was left out", at)
		}
	}

	// A drive that is pulled out does not keep it busy for hours.
	d = wpDrive(size)
	for at := int64(1024); at < 2200; at++ {
		d.bad[at] = true
	}
	if _, err = wpOverwrite(context.Background(), d, size, quiet, func(string, int64) {}); !errors.Is(err, errWipeGone) {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	n := int64(0)
	_, err = wpOverwrite(ctx, wpDrive(size), size, quiet, func(_ string, more int64) { n += more; stop() })
	if !errors.Is(err, context.Canceled) || n != mvChunk {
		t.Fatalf("%d %v", n, err)
	}
}

func TestMoveWipeChecksTheDrivesOwnErase(t *testing.T) {
	seed, ctx := maphash.MakeSeed(), context.Background()
	d := wpDrive(64 * growMiB)
	copy(d.data, make([]byte, growMiB)) // empty places prove nothing
	before, err := wpSamplesOf(ctx, d, 64*growMiB, seed)
	if err != nil || len(before) < 3900 || len(before) > 4096-60 {
		t.Fatal(len(before), err)
	}
	if kept := wpKept(before, before); kept != len(before) {
		t.Fatal(kept)
	}
	rand.New(rand.NewSource(4)).Read(d.data[:63*growMiB]) // as after a new key
	after, _ := wpSamplesOf(ctx, d, 64*growMiB, seed)
	if kept := wpKept(before, after); kept != 64 {
		t.Fatal(kept)
	}
	page := make([]byte, 4096)
	for can, want := range map[byte]uint32{0: 0, 1: 2, 2: 1, 3: 1, 4: 0} {
		if page[328] = can; wpMethod(page) != want {
			t.Errorf("%d gives %d", can, wpMethod(page))
		}
	}
	if wpMethod(nil) != 0 {
		t.Error("a drive that says nothing has no erase of its own")
	}
}

func TestMoveWipeNeedsTheReviewedDrive(t *testing.T) {
	was := *ptTestFacts().disk(6)
	good := func() mvFacts {
		f := ptTestFacts()
		d := f.disk(6)
		d.Style, d.Parts, d.UniqueID = "RAW", nil, "changed with the table"
		return f
	}
	if err := wpSame(good(), was); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*mvFacts){
		"gone":       func(f *mvFacts) { f.Disks = f.Disks[:1] },
		"serial":     func(f *mvFacts) { f.disk(6).Serial = "other" },
		"size":       func(f *mvFacts) { f.disk(6).Bytes++ },
		"name":       func(f *mvFacts) { f.disk(6).Name = "other" },
		"partitions": func(f *mvFacts) { *f.disk(6) = *ptTestFacts().disk(6) },
		"read-only":  func(f *mvFacts) { f.disk(6).ReadOnly = true },
		"system":     func(f *mvFacts) { f.disk(6).System = true },
	} {
		f := good()
		change(&f)
		if wpSame(f, was) == nil {
			t.Errorf("%s was let through", name)
		}
	}
	st := mvStatus{Step: wpStepWrite, Copied: growGiB, Total: 8 * growGiB}
	if s := wpEnded(st, context.Canceled); !strings.Contains(s, "can still be recovered") || !strings.Contains(s, "of 4") {
		t.Error(s)
	}
	if s, warn := wpDone(ptChange{Disk: was}, 4096); !warn || !strings.Contains(s, "Do not give") {
		t.Error(s)
	}
}

func TestMoveWindowWipe(t *testing.T) {
	f := ptTestFacts()
	f.disk(6).Bus = "NVMe"
	e := &mvFakeEngine{facts: f}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabParts)
	m.pick(6, f.disk(6).Parts[1].Offset)
	m.press("Erase the whole drive…")
	m.shows("Takes seconds", "The usual partition table")
	how := func(way string) {
		m.s.part.c.How, m.s.part.c.Table = way, ""
		m.s.render()
	}
	how(wpOwn)
	m.shows("Not every drive can", "cannot be stopped")
	m.shot("13-erase-own")
	how(wpAll)
	m.shows("Overwrites everything", "written once and read back once")
	if !m.button("Erase for good").Disabled {
		t.Fatal("erases without the tick")
	}
	m.shot("13-erase-good")
	m.s.part.agreed = true
	m.s.render()
	m.press("Erase for good")
	if c := e.change; c.Do != ptErase || c.How != wpAll || c.Disk.Number != 6 {
		t.Fatalf("%+v", c)
	}
	size := f.disk(6).Bytes
	e.finish(ptStatus{Running: true, Do: ptErase, Wipe: mvStatus{Running: true, Step: wpStepWrite, Copied: size / 2, Total: 2 * size, Rate: 5e8}})
	m.until("the numbers", func() bool { return m.s.part.st.Wipe.Step == wpStepWrite })
	m.shows("25%", "Overwritten", "Read everything back", "left")
	m.shot("13-erasing")
	if m.s.mayClose("") {
		t.Fatal("closes without a question")
	}
	m.s.shell.asking.Close()
	m.press("Stop")
	if !e.stopped {
		t.Fatal("does not stop")
	}
	st := mvStatus{Canceled: true, Step: wpStepWrite, Copied: size / 2, Total: 2 * size}
	e.finish(ptStatus{Do: ptErase, Wipe: st, Error: wpEnded(st, context.Canceled)})
	m.until("the end", func() bool { return !m.s.part.st.Running && !m.s.reading })
	m.shows("You stopped after", "can still be recovered")

	// An empty drive can still hold old files.
	m.pick(7, growMiB)
	m.press("Erase the whole drive…")
	if m.s.part.c.How != wpAll {
		t.Fatal("an empty drive is offered a quick erase")
	}
}
