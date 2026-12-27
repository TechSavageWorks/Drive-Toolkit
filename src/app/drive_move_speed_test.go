//go:build drivetoolkit

package main

import (
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// sdExample is what a test of an example drive found.
func sdExample(ask sdAsk) *sdResult {
	r := &sdResult{ID: "1", At: time.Date(2026, 12, 20, 15, 4, 0, 0, time.Local), App: "0.9.0", Ask: ask, Hottest: 52, Scores: make([][sdWays]sdScore, len(ask.Tests)),
		Drive: sdDrive{Number: 0, Name: "Example NVMe 1TB", Bus: "NVMe", Kind: sdNVMe, Disks: 1, Bytes: 900 * growGiB, Free: 300 * growGiB, Link: sdLink{4, 4, 4, 4}}}
	if ask.Full {
		r.Drive = sdDrive{Number: 3, Name: "Example USB Stick", Bus: "USB", Kind: sdUSB, Disks: 1, Bytes: 119 * growGiB, Free: 119 * growGiB}
		r.Ask.Letter, r.Hottest, r.Full = "E", hpNone, fdExample(ask.Part, ask.Part > 0)
		return r
	}
	if ask.Through {
		c := newSdCourse(200 * growGiB)
		at, now := int64(0), 0.0
		for at < 200*growGiB {
			waited, step := 2.0, 64*growMiB
			took := float64(step) / 2.4e9 * (1 + .15*math.Sin(float64(at)/3e10))
			if at == 100*growGiB {
				waited, took = 8400, 8.4
			}
			now += took
			c.took(at, step, now, waited, false)
			at += step
		}
		c.end(now)
		r.Way = c.way
		return r
	}
	for i, t := range ask.Tests {
		for _, way := range ask.ways() {
			mb := 6900.0
			if t.Queue == 1 {
				mb = 3400
			}
			if t.Random {
				if mb = 82; t.Queue > 1 {
					mb = 840
				}
			}
			if way != sdRead {
				mb *= .8
			}
			for run := 0; run < ask.Runs; run++ {
				v := mb * (1 - .01*float64(run))
				n := v * 1e6 / float64(t.Block)
				r.Scores[i][way] = append(r.Scores[i][way], sdRun{Bytes: int64(v * 5e6), Count: int64(n * 5), Time: 5, Avg: float64(t.Queue*t.Threads) / n * 1e3, P99: 2, Max: 9, Beside: true})
			}
		}
	}
	return r
}

func (e *evEngine) SpeedStart(a sdAsk) error {
	e.did("speed")
	if e.runs {
		return e.mvFakeEngine.SpeedStart(a)
	}
	e.with(func() {
		r := sdExample(a)
		e.speed = sdStatus{Result: r, Part: 1, Error: e.wrong()}
		e.tested = []sdResult{*r}
	})
	return nil
}
func (e *evEngine) SpeedStop() { e.did("speed stop"); e.mvFakeEngine.SpeedStop() }

func sdUsual() sdAsk {
	return sdAsk{Letter: "C", Size: growGiB, Runs: 5, Seconds: sdSeconds, Tests: sdSets[sdSetUsual].tests}
}

func TestMoveSpeedNumbers(t *testing.T) {
	r := sdRun{Bytes: 5e9, Count: 1000, Time: 2}
	if r.speed() != 2500 || r.iops() != 500 {
		t.Fatal(r.speed(), r.iops())
	}
	if c := sdSets[sdSetUsual].tests[2].code(); c != "RND4K Q32T1" {
		t.Fatal(c)
	}
	s := sdScore{{Bytes: 1e9, Time: 1}, {Bytes: 3e9, Time: 1}, {Bytes: 2e9, Time: 1}}
	if b, _ := s.best(); b.speed() != 3000 || s.middle() != 2000 || math.Abs(s.spread()-2.0/3) > 1e-9 || !strings.Contains(s.doubt(), "differ a lot") {
		t.Fatal(b.speed(), s.middle(), s.spread(), s.doubt())
	}
	for _, c := range []struct {
		run  sdRun
		want string
	}{
		{sdRun{Bytes: 1e9, Time: 1, Beside: true, Kept: .5}, "cache"},
		{sdRun{Bytes: 1e9, Time: 1, Beside: true, Others: 2e8}, "Other programs"},
		{sdRun{Bytes: 1e9, Time: 1, CPU: 1}, "processor"},
		{sdRun{Bytes: 1e9, Time: 1, Beside: true, Others: 1e6}, ""},
	} {
		if d := (sdScore{c.run}).doubt(); (c.want == "") != (d == "") || !strings.Contains(d, c.want) {
			t.Errorf("%+v: %q", c.run, d)
		}
	}
	usual, most := sdUsual().writes()
	if usual != 21*growGiB || most <= usual {
		t.Fatal(usual, most)
	}
	a := sdUsual()
	if a.NoWrite = true; len(a.ways()) != 1 {
		t.Fatal(a.ways())
	}
	if n, _ := a.writes(); n != 0 {
		t.Fatal(n)
	}
	a.Size = 64 * growMiB
	a.Tests = []sdTest{{growMiB, false, 128, 1}}
	if a.check() == nil {
		t.Fatal("more is asked for at once than the file holds")
	}
}

// The waits are counted in steps; what comes out must be right to about 3%.
func TestMoveSpeedWaits(t *testing.T) {
	dice, w, o := rand.New(rand.NewSource(1)), &sdWaits{}, &sdWaits{}
	var all []float64
	sum := 0.0
	for i := 0; i < 50000; i++ {
		ns := int64(math.Exp(dice.Float64()*18 + 3))
		all, sum = append(all, float64(ns)), sum+float64(ns)
		if i%2 == 0 {
			w.add(ns)
		} else {
			o.add(ns)
		}
	}
	w.join(o)
	sort.Float64s(all)
	if math.Abs(w.sum/sum-1) > 1e-9 || float64(w.max) != all[len(all)-1] || w.seen != 50000 {
		t.Fatal(w.sum, sum, w.max, w.seen)
	}
	for _, part := range []float64{.5, .9, .99, .999} {
		want := all[int(math.Ceil(part*float64(len(all))))-1]
		if got := float64(w.within(part)); got < want || got > want*1.04 {
			t.Errorf("%v: %v, not %v", part, got, want)
		}
	}
	// Random places are spread evenly.
	d, seen := sdDice(7), [16]int{}
	for i := 0; i < 160000; i++ {
		seen[d.below(16)]++
	}
	for i, n := range seen {
		if n < 9600 || n > 10400 {
			t.Errorf("place %d was picked %d times", i, n)
		}
	}
}

func TestMoveSpeedVerdict(t *testing.T) {
	r := sdExample(sdUsual())
	if level, title, _ := r.verdict(); level != sdGood || title != "Normal for an NVMe SSD" {
		t.Fatal(level, title)
	}
	slow := *r
	slow.Drive.Kind, slow.Drive.Link = sdSSD, sdLink{}
	slow.Scores = make([][sdWays]sdScore, 4)
	slow.Scores[0][sdRead] = sdScore{{Bytes: 26e7, Time: 1}}
	if level, title, text := slow.verdict(); level != sdSlow || title != "Slower than a SATA SSD should be" || !strings.Contains(text, "3 Gb/s") {
		t.Fatal(level, title, text)
	}
	slow.Drive.Kind = sdVirtual
	if level, _, text := slow.verdict(); level != sdCannotSay || !strings.Contains(text, "cache") {
		t.Fatal(level, text)
	}
	r.Drive.Link = sdLink{3, 2, 4, 4}
	r.Hottest = 81
	if n := strings.Join(r.notes(), " "); !strings.Contains(n, "PCIe 3.0 x2") || !strings.Contains(n, "81 °C") {
		t.Fatal(n)
	}
	var b strings.Builder
	if err := r.write(&b); err != nil || !strings.Contains(b.String(), "RND4K Q1T1") || !strings.Contains(b.String(), "6,900 MB/s") {
		t.Fatal(b.String())
	}
	later := *r
	later.ID, later.At = "2", r.At.Add(time.Hour)
	if p := later.earlier([]sdResult{later, *r}); p == nil || p.ID != "1" || !strings.Contains(later.since(p), "large files +0%") {
		t.Fatal(p, later.since(p))
	}
	later.Ask.Size *= 4
	if later.earlier([]sdResult{*r}) != nil {
		t.Fatal("another size of test is not the same test")
	}
}

func TestMoveSpeedCourse(t *testing.T) {
	r := sdExample(sdAsk{Letter: "C", Through: true})
	w := r.Way
	if w.Stopped != 1 || w.Stops[0].At != 100*growGiB || w.Read != 200*growGiB || w.Failed != 0 {
		t.Fatalf("%+v", *w)
	}
	if level, title, text := w.verdict(); level != sdSlow || title != "The drive stopped answering once" || !strings.Contains(text, "8.4 s") {
		t.Fatal(level, title, text)
	}
	c := newSdCourse(growGiB)
	c.took(0, sdPieceLen, .1, 3, false)
	c.took(sdPieceLen, sdPieceLen, .2, 5, true)
	c.end(.2)
	if level, title, _ := c.way.verdict(); level != sdSlow || !strings.Contains(title, "could not be read") {
		t.Fatal(level, title)
	}
}

func TestMoveSpeedKeeps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "speed-tests.json")
	if len(sdPast(path)) != 0 {
		t.Fatal("nothing was kept yet")
	}
	r := sdExample(sdUsual())
	if err := sdKeep(path, []sdResult{*r}); err != nil {
		t.Fatal(err)
	}
	got := sdPast(path)
	if len(got) != 1 || got[0].speed(false, sdRead, false) != r.speed(false, sdRead, false) || got[0].Drive != r.Drive {
		t.Fatalf("%+v", got)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if len(sdPast(path)) != 0 {
		t.Fatal("a broken file is no result")
	}
	// Only a folder this program made may ever be removed.
	for p, want := range map[string]bool{
		`C:\Drive Toolkit speed test 0a1b2c3d\test.tmp`:       true,
		`C:\Drive Toolkit speed test 0a1b2c3d\other.tmp`:      false,
		`C:\Users\Drive Toolkit speed test 0a1b2c3d\test.tmp`: false,
		`C:\Windows\test.tmp`:                                 false,
		`C:\Drive Toolkit speed test ..\test.tmp`:             false,
	} {
		if sdOurs(p) != want {
			t.Error(p, !want)
		}
	}
}

func (m *mvUITest) view(name string) {
	m.t.Helper()
	found := false
	mvWalk(m.s, func(w ui.Widget) {
		if sw, ok := w.(*ui.SegSwitch); ok && !found {
			for i, o := range sw.Items {
				if o == name {
					found = true
					sw.OnPick(i)
					return
				}
			}
		}
	})
	if !found {
		m.t.Fatalf("no view %q", name)
	}
}

func TestMoveWindowSpeed(t *testing.T) {
	rest := mvRest
	mvRest = func(time.Duration) { time.Sleep(time.Millisecond) }
	t.Cleanup(func() { mvRest = rest })
	e := &mvFakeEngine{facts: ptTestFacts()}
	m := mvOpen(t, e)
	m.s.tabs.OnPick(mvTabHealth)
	m.view("Speed test")
	m.until("the letters", func() bool { return m.s.speed.letter != "" })
	m.shows("Writes a test file and removes it afterwards", "RND4K Q32T1")
	if len(e.tried) > 0 || e.reads > 0 {
		t.Fatal("a drive was read before a button was pressed")
	}
	m.shot("12-speed")
	m.press("Start the test")
	if len(e.tried) != 1 || e.tried[0].Size != growGiB || e.tried[0].Runs != 5 || e.tried[0].NoWrite {
		t.Fatalf("%+v", e.tried)
	}
	if !m.s.busy() {
		t.Fatal("other work could start meanwhile")
	}
	full := sdExample(e.tried[0])
	half := full.copy()
	for i := range half.Scores {
		if half.Scores[i][sdWrite] = nil; i > 1 {
			half.Scores[i][sdRead] = nil
		}
	}
	e.with(func() {
		e.speed.Result, e.speed.Test, e.speed.Way, e.speed.Doing = half, 2, sdRead, "Run 2 of 5"
		e.speed.Part, e.speed.Speed, e.speed.Left = .3, 812, 100*time.Second
	})
	m.until("the progress", func() bool { return m.s.speed.st.Test == 2 })
	m.shows("Read: small pieces, many at once", "812 MB/s", "[Stop]")
	m.shot("12-speed-runs")
	// It goes on while another page is open, and says so there.
	m.s.tabs.OnPick(mvTabSpace)
	m.shows("Testing the speed of a drive")
	m.s.tabs.OnPick(mvTabHealth)
	e.with(func() {
		e.speed = sdStatus{Result: full, Part: 1}
		e.tested = []sdResult{*full}
	})
	m.until("the result", func() bool { return !m.s.speed.st.Running })
	m.shows("Normal for an NVMe SSD", "Each run: 6,900", "[Test again]", "[Copy the result]", "[Run only this test]")
	m.shot("12-speed-result")
	m.press("Run only this test")
	if a := e.tried[1]; len(a.Tests) != 1 || a.Tests[0].code() != "SEQ1M Q8T1" {
		t.Fatalf("%+v", a)
	}
	m.press("Stop")
	m.until("the end", func() bool { return !m.s.speed.st.Running })
	if m.s.speed.err[0] != "" {
		t.Fatal(m.s.speed.err[0])
	}
	old := sdExample(sdAsk{Letter: "D", Through: true})
	old.ID, old.At = "0", old.At.Add(-time.Hour)
	e.with(func() { e.tested = append(e.tested, *old) })
	m.view("Read test")
	m.shows("Nothing is written")
	m.press("Start reading")
	if a := e.tried[2]; !a.Through {
		t.Fatalf("%+v", a)
	}
	e.with(func() { e.speed = sdStatus{Result: old, Part: 1} })
	m.until("the read test", func() bool { return !m.s.speed.st.Running })
	m.shows("The drive stopped answering once")
	m.shot("12-speed-read")
	m.view("Earlier results")
	m.shot("12-speed-earlier")
	m.s.speed.list.OnSelect("0")
	m.press("Remove")
	if len(m.s.speed.past) != 1 {
		t.Fatal(len(m.s.speed.past))
	}
	m.s.speed.list.OnSelect("1")
	m.press("Open")
	m.shows("Result from", "Normal for an NVMe SSD", "[New test]")
}

func TestMoveWindowSpeedPlain(t *testing.T) {
	m := mvOpenWith(t, &mvFakeEngine{facts: ptTestFacts()}, func(h *mvShell) { h.Limited = true })
	m.s.tabs.OnPick(mvTabHealth)
	m.shows("Reading the health of drives needs administrator rights")
	m.view("Read test")
	m.shows("administrator rights")
	m.view("Speed test")
	m.until("the letters", func() bool { return m.s.speed.letter != "" })
	if m.button("Start the test").Disabled {
		t.Fatal("a speed test needs no administrator rights")
	}
	m.shot("12-speed-plain")
}
