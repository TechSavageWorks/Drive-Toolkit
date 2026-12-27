//go:build drivetoolkit

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// fdSim is a drive in memory that can lie or be broken.
type fdSim struct {
	claims, real int64 // bytes
	data         []byte
	next         int64
	most         int64 // the largest file it takes, 0 for any
	drops        bool  // writes beyond real vanish, instead of going round
	flip         int64 // one bit of the byte here is always wrong, -1 for none
	badRead      [2]int64
	badWrite     [2]int64
	goneAt       int64 // reading here finds the drive disconnected
	files        int
}

type fdSimFile struct {
	d        *fdSim
	at, size int64
}

func newFdSim(claims, real int64) *fdSim {
	return &fdSim{claims: claims, real: real, data: make([]byte, real), flip: -1, goneAt: -1}
}

func (d *fdSim) Make(_ int, size int64) (fdFile, error) {
	if d.next+size > d.claims || d.most > 0 && size > d.most {
		return nil, errFdFull
	}
	f := &fdSimFile{d, d.next, size}
	d.next += size
	d.files++
	return f, nil
}

func fdIn(at, n int64, bad [2]int64) bool { return at < bad[1] && at+n > bad[0] }

func (f *fdSimFile) Write(at int64, b []byte) error {
	at += f.at
	if fdIn(at, int64(len(b)), f.d.badWrite) {
		return errors.New("a write error")
	}
	for i := 0; i < len(b); i += fdBlock {
		if to := at + int64(i); to < f.d.real || !f.d.drops {
			copy(f.d.data[to%f.d.real:], b[i:i+fdBlock])
		}
	}
	return nil
}

func (f *fdSimFile) Read(at int64, b []byte) error {
	at += f.at
	n := int64(len(b))
	if f.d.goneAt >= 0 && at+n > f.d.goneAt {
		return errFdGone
	}
	if fdIn(at, n, f.d.badRead) {
		return errors.New("a read error")
	}
	for i := 0; i < len(b); i += fdBlock {
		if from := at + int64(i); from < f.d.real || !f.d.drops {
			copy(b[i:i+fdBlock], f.d.data[from%f.d.real:])
		} else {
			copy(b[i:i+fdBlock], make([]byte, fdBlock))
		}
	}
	if x := f.d.flip; x >= at && x < at+n {
		b[x-at] ^= 1
	}
	return nil
}
func (f *fdSimFile) Flush() error { return nil }

func fdTry(d *fdSim, of int64) (*fdResult, error) {
	r := &fdResult{Of: of, Size: d.claims, Map: make([]int, fdParts)}
	t := &fdRun{drive: d, seed: 77, stopped: func() bool { return false }, change: func(f func(*fdResult)) { f(r) }, log: func(string, ...any) {}, each: func() {}, now: time.Now}
	return r, t.do(of)
}

func TestMoveFullFindsDrivesThatLie(t *testing.T) {
	const mb = growMiB
	for _, c := range []struct {
		name  string
		drive func() *fdSim
		kind  int
		bytes int64 // of that kind
		title string
		real  int64
	}{
		{"honest", func() *fdSim { return newFdSim(64*mb, 64*mb) }, fdGood, 64 * mb, "The drive keeps everything written to it", 64 * mb},
		{"goes round", func() *fdSim { return newFdSim(64*mb, 24*mb) }, fdOther, 40 * mb, "This drive holds less than it says", 24 * mb},
		{"forgets", func() *fdSim { d := newFdSim(64*mb, 24*mb); d.drops = true; return d }, fdLost, 40 * mb, "Part of this drive does not keep data", 24 * mb},
		{"one bit", func() *fdSim { d := newFdSim(64*mb, 64*mb); d.flip = 9*mb + 700; return d }, fdBits, fdBlock, "Some data came back changed", 64 * mb},
		{"unreadable", func() *fdSim { d := newFdSim(64*mb, 64*mb); d.badRead = [2]int64{10*mb + 5, 10*mb + 6}; return d }, fdUnread, fdSmall, "The drive is damaged", 64*mb - fdSmall},
	} {
		d := c.drive()
		r, err := fdTry(d, 64*mb)
		if err != nil {
			t.Fatal(c.name, err)
		}
		_, title, text := r.verdict()
		if r.Kinds[c.kind] != c.bytes || title != c.title || r.real() != c.real || r.Read != 64*mb || r.Wrote != 64*mb {
			t.Errorf("%s: %+v, %s. %s", c.name, r, title, text)
		}
		if (c.kind != fdGood) != (len(r.Bad) > 0) || c.kind == fdOther && !strings.Contains(text, "It says 64 MB, but only about 24 MB") {
			t.Errorf("%s: %v %s", c.name, r.Bad, text)
		}
		found := false
		for _, k := range r.Map {
			found = found || k == c.kind
		}
		if !found {
			t.Errorf("%s: not on the map", c.name)
		}
	}
}

func TestMoveFullGoesOnAfterFaults(t *testing.T) {
	const mb = growMiB
	// Another program took room: the file does not fit, so smaller ones follow.
	d := newFdSim(50*mb, 50*mb)
	r, err := fdTry(d, 64*mb)
	if err != nil || r.Of != 50*mb || r.Kinds[fdGood] != 50*mb || !r.complete() || d.files < 2 {
		t.Fatalf("%v %+v", err, r)
	}
	// A place that cannot be written costs the rest of its file, not the test.
	d = newFdSim(64*mb, 64*mb)
	d.most, d.badWrite = 8*mb, [2]int64{17 * mb, 18 * mb}
	r, err = fdTry(d, 64*mb)
	if _, title, _ := r.verdict(); err != nil || r.Kinds[fdUnwritten] == 0 || r.Kinds[fdUnwritten] > 8*mb || r.Kinds[fdUnwritten]+r.Kinds[fdGood] != 64*mb || title != "The drive is damaged" {
		t.Fatalf("%v %+v", err, r)
	}
	// A drive that is broken from some place on is not asked forever.
	d = newFdSim(256*mb, 256*mb)
	d.badRead = [2]int64{16 * mb, 256 * mb}
	if r, err = fdTry(d, 256*mb); err != nil || r.GaveUp == "" || r.complete() || r.Kinds[fdUnread] != fdGiveUp*fdPiece || r.Spans != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	d = newFdSim(64*mb, 64*mb)
	d.goneAt = 32 * mb
	if r, err = fdTry(d, 64*mb); err != errFdGone || r.Read == 0 || r.Read >= 64*mb {
		t.Fatal(err, r.Read)
	}
	// Stopped.
	n := 0
	run := &fdRun{drive: newFdSim(64*mb, 64*mb), stopped: func() bool { n++; return n > 6 }, change: func(f func(*fdResult)) { f(&fdResult{Of: 64 * mb}) }, log: func(string, ...any) {}, each: func() {}, now: time.Now}
	if err := run.do(64 * mb); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestMoveFullPlansAndCleansUp(t *testing.T) {
	if n, err := fdPlan(100*growGiB, 50*growGiB, 0, false); err != nil || n != 50*growGiB-16*growMiB {
		t.Fatal(n, err)
	}
	if n, err := fdPlan(1000*growGiB, 150*growGiB, 0, true); err != nil || n != 50*growGiB {
		t.Fatal(n, err)
	}
	if n, err := fdPlan(100*growGiB, 50*growGiB, 8*growGiB, true); err != nil || n != 8*growGiB {
		t.Fatal(n, err)
	}
	if _, err := fdPlan(100*growGiB, 9*growGiB, growGiB, true); err == nil || !strings.Contains(err.Error(), "leaves 10 GB free") {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{
		`E:\Drive Toolkit full test 0A1B2C3D`:        true,
		`E:\Drive Toolkit full test 0A1B2C3D\x`:      false,
		`E:\Drive Toolkit full test ..`:              false,
		`E:\Users\Drive Toolkit full test 0A1B2C3D`:  false,
		`\\pc\d\Drive Toolkit full test 0A1B2C3D`:    false,
		`E:\Drive Toolkit speed test 0a1b2c3d`:       false,
		"E:\\Drive Toolkit full test 0A1B2C3D\nE:\\": false,
	} {
		if fdOurs(p) != want {
			t.Error(p, !want)
		}
	}
	a, b := `E:\Drive Toolkit full test 0A1B2C3D`, `F:\Drive Toolkit full test 11111111`
	list := fdRecord(fdRecord("C:\\Windows\n", a, true), b, true)
	if list != a+"\n"+b || fdRecord(list, a, false) != b || fdRecord(b, b, false) != "" {
		t.Fatalf("%q", list)
	}
}

// fdExample is what the test found on a drive that claims 128 GB.
func fdExample(part int64, honest bool) *fdResult {
	r := &fdResult{Of: 119 * growGiB, Size: 119 * growGiB, Map: make([]int, fdParts), WriteTime: 119 * 1024 / 22.0, ReadTime: 119 * 1024 / 88.0}
	if part > 0 {
		r.Of, r.Part = part, true
	}
	r.Wrote, r.Read = r.Of, r.Of
	cut := r.Of
	if !honest {
		cut = 29 * growGiB
	}
	r.mark(0, cut, fdGood)
	r.mark(cut, r.Of, fdOther)
	return r
}

func TestMoveWindowFull(t *testing.T) {
	rest := mvRest
	mvRest = func(time.Duration) { time.Sleep(time.Millisecond) }
	t.Cleanup(func() { mvRest = rest })
	e := &mvFakeEngine{facts: ptTestFacts()}
	m := mvOpenWith(t, e, func(h *mvShell) { h.Limited = true }) // it needs no rights
	m.s.tabs.OnPick(mvTabHealth)
	m.view("Full test")
	m.until("the letters", func() bool { return m.s.speed.letter != "" })
	m.shows("fills all the free space", "Your files are not touched")
	if !m.button("Start the test").Disabled || len(e.tried) > 0 || e.reads > 0 {
		t.Fatal("it could start without a tick, or a drive was asked")
	}
	tick := func() {
		mvWalk(m.s, func(w ui.Widget) {
			if x, ok := w.(*ui.ConfirmTick); ok {
				x.OnChange(true)
			}
		})
	}
	tick()
	m.shot("13-full")
	m.press("Start the test")
	if len(e.tried) != 1 || !e.tried[0].Full || e.tried[0].check() != nil {
		t.Fatalf("%+v", e.tried)
	}
	done := sdExample(e.tried[0])
	done.Full = fdExample(0, false)
	half := done.copy()
	half.Full.Read, half.Full.Kinds = 40*growGiB, [fdKinds]int64{fdGood: 29 * growGiB, fdOther: 11 * growGiB}
	for i := range half.Full.Map {
		if i >= 81 {
			half.Full.Map[i] = fdWritten
		}
	}
	e.with(func() {
		e.speed.Result, e.speed.Doing, e.speed.Part, e.speed.Speed, e.speed.Left = half, "Reading back", .6, 88, 20*time.Minute
	})
	m.until("the progress", func() bool { return m.s.speed.st.Doing == "Reading back" })
	m.shows("Reading back", "40 GB of 119 GB read back", "11 GB not as written", "[Stop]")
	m.shot("13-full-runs")
	m.s.tabs.OnPick(mvTabSpace)
	m.shows("Testing a whole drive")
	m.s.tabs.OnPick(mvTabHealth)
	e.with(func() { e.speed, e.tested = sdStatus{Result: done, Part: 1}, []sdResult{*done} })
	m.until("the result", func() bool { return !m.s.speed.st.Running })
	m.shows("This drive holds less than it says", "only about 29 GB keeps", "[Copy the result]")
	if !m.button("Test again").Disabled {
		t.Fatal("a new test needs a new tick")
	}
	m.shot("13-full-result")
	m.view("Earlier results")
	m.s.speed.list.OnSelect(done.ID)
	m.press("Open")
	m.shows("Result from", "This drive holds less than it says")
	var text strings.Builder
	if err := done.write(&text); err != nil || !strings.Contains(text.String(), "full test of a drive") || strings.Count(text.String(), "holds less than it says") != 1 {
		t.Fatal(text.String())
	}
}
