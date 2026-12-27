//go:build drivetoolkit

package main

import (
	"encoding/csv"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func hhBare(at time.Time) hhPoint {
	return hhPoint{At: at, Celsius: 38, Used: 4, Hours: 5000, Starts: 300, Read: 40e12, Written: 20e12, Errors: 0, Replaced: hpNone, Waiting: hpNone, Cable: hpNone, Spare: 100, Cuts: 9}
}

// hhExample is half a year of two example drives, one of which gets worse.
func hhExample() []hhDrive {
	end := time.Date(2026, 12, 20, 15, 4, 0, 0, time.Local)
	good, bad := hhDrive{Key: "1", Name: "Example NVMe 1TB", Tail: "4A21", Bytes: 931 * growGiB}, hhDrive{Key: "2", Name: "Example Disk 4TB", Tail: "K7QX", Bytes: 3726 * growGiB}
	for i := 0; i < 26; i++ {
		at := end.Add(time.Duration(i-25) * 7 * 24 * time.Hour)
		p := hhBare(at)
		p.Celsius, p.Hours, p.Written, p.Used = 36+(i*7)%9, 5000+int64(i)*60, p.Written+int64(i)*250e9, 4+i/9
		good.Points = append(good.Points, p)
		q := hhBare(at)
		q.Used, q.Spare, q.Written, q.Read = hpNone, hpNone, hpNone, hpNone
		q.Replaced, q.Waiting, q.Cable, q.Celsius = 0, 0, 2, 33+(i*5)%6
		if i > 17 {
			q.Replaced, q.Level = int64((i-17)*8), hpWatch
		}
		if i > 23 {
			q.Waiting, q.Level = 3, hpBad
		}
		bad.Points = append(bad.Points, q)
	}
	return []hhDrive{good, bad}
}

func TestMoveHistoryKnowsWorse(t *testing.T) {
	now := time.Now()
	a := hhBare(now)
	for _, c := range []struct {
		change func(*hhPoint)
		want   string
		alert  bool
	}{
		{func(p *hhPoint) {}, "", false},
		{func(p *hhPoint) { p.Errors = 2 }, "2 times more it could not", true},
		{func(p *hhPoint) { p.Level = hpBad }, "failing", true},
		{func(p *hhPoint) { p.Used = 91 }, "91% of its rated life", true},
		{func(p *hhPoint) { p.Used = 5 }, "", false},
		{func(p *hhPoint) { p.Spare = 99 }, "from 100% to 99%", false},
		{func(p *hhPoint) { p.Celsius = 84 }, "84 °C hot", true},
		{func(p *hhPoint) { p.Replaced = 40 }, "", false}, // it was not known before
		{func(p *hhPoint) { p.Errors = hpNone }, "", false},
	} {
		b := a
		c.change(&b)
		got := hhWorse(a, b)
		if (c.want == "") != (len(got) == 0) || c.want != "" && (!strings.Contains(got[0].Text, c.want) || got[0].Alert != c.alert) {
			t.Errorf("%q: %+v", c.want, got)
		}
	}
	disk := hhBare(now)
	disk.Cable, disk.Waiting = 0, 0
	b := disk
	b.Cable = 3
	if got := hhWorse(disk, b); len(got) != 1 || got[0].Alert {
		t.Fatal("a few transfer errors are no message", got)
	}
	b.Waiting = 1
	if text := hhAlert("Disk", hhWorse(disk, b)); text != "Disk: 1 more place cannot be read reliably." {
		t.Fatal(text)
	}
}

func TestMoveHistoryKeeps(t *testing.T) {
	now := time.Now()
	who := hhDrive{Key: "1", Name: "Example"}
	all, worse := hhAdd(nil, who, hhBare(now))
	if len(all) != 1 || worse != nil {
		t.Fatal(all, worse)
	}
	all, _ = hhAdd(all, who, hhBare(now.Add(10*time.Minute)))
	if len(all[0].Points) != 1 {
		t.Fatal("the same again after ten minutes is not kept")
	}
	p := hhBare(now.Add(11 * time.Minute))
	p.Errors = 1
	if all, worse = hhAdd(all, who, p); len(all[0].Points) != 2 || len(worse) != 1 {
		t.Fatal("a new error is kept at once")
	}
	p.At = now.Add(2 * time.Hour)
	if all, worse = hhAdd(all, who, p); len(all[0].Points) != 3 || len(worse) != 0 {
		t.Fatal(len(all[0].Points), worse)
	}
	// Two years of a check every hour stay small, and nothing important goes.
	var many []hhPoint
	for i := 0; i < 2*365*24; i++ {
		q := hhBare(now.Add(time.Duration(i-2*365*24) * time.Hour))
		if i > 1000 {
			q.Errors = 5
		}
		many = append(many, q)
	}
	thin := hhThin(many, now)
	d := hhDrive{Points: thin}
	if len(thin) > 1600 || len(d.events()) != 1 || thin[len(thin)-1] != many[len(many)-1] {
		t.Fatal(len(thin), d.events())
	}
	// Serial numbers tell two drives of one model apart, and are not kept.
	k1, tail := hhWho("Example  1TB", " SECRET-1234 ")
	k2, _ := hhWho("Example 1TB", "SECRET-1235")
	k3, _ := hhWho("Example 1TB", "SECRET-1234")
	if none, _ := hhWho("Example", ""); k1 == k2 || k1 != k3 || tail != "1234" || none != "" {
		t.Fatal(k1, k2, k3, tail)
	}
	path := filepath.Join(t.TempDir(), "Settings", hhFile)
	if err := hhSave(path, all); err != nil || len(hhLoad(path)) != 1 {
		t.Fatal(err)
	}
	_ = os.WriteFile(path, []byte("{broken"), 0600)
	if hhLoad(path) != nil {
		t.Fatal("a broken file is no history")
	}
	if _, err := os.Stat(path + ".broken"); err != nil {
		t.Fatal("it was not put aside")
	}
	ex := hhExample()
	if text, bad := ex[0].since(); bad || !strings.Contains(text, "Nothing got worse.") || !strings.Contains(text, "written") {
		t.Fatal(text)
	}
	if text, bad := ex[1].since(); !bad || !strings.Contains(text, "3 more places cannot be read reliably") {
		t.Fatal(text)
	}
	var b strings.Builder
	if err := ex[1].write(&b); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(b.String(), "\ufeff"))).ReadAll()
	if err != nil || len(rows) != 27 || rows[1][3] != "" || rows[26][1] != "Failing" {
		t.Fatal(err, rows)
	}
}

func TestMoveHistoryReadsReports(t *testing.T) {
	if _, ok := hhPointOf(hpEmpty(), time.Now()); ok {
		t.Fatal("no report is no point")
	}
	log := make([]byte, 512)
	log[1], log[2], log[3], log[5], log[112], log[128], log[144] = 0x36, 1, 97, 12, 9, 200, 7
	h, ok := hpNVMe(log)
	p, ok2 := hhPointOf(h, time.Now())
	if !ok || !ok2 || p.Spare != 97 || p.Cuts != 7 || p.Used != 12 || p.Celsius != 37 || p.Replaced != hpNone {
		t.Fatalf("%+v", p)
	}
	smart := make([]byte, 512)
	for i, a := range [][2]byte{{9, 200}, {5, 3}, {197, 1}, {199, 44}, {192, 6}} {
		smart[2+12*i], smart[2+12*i+3], smart[2+12*i+5] = a[0], 100, a[1]
	}
	h, _ = hpSATA(smart, false)
	if p, ok := hhPointOf(h, time.Now()); !ok || p.Replaced != 3 || p.Waiting != 1 || p.Cable != 44 || p.Cuts != 6 || p.Spare != hpNone {
		t.Fatalf("%+v", p)
	}
}

func TestMoveHistoryTask(t *testing.T) {
	text := hhTask("S-1-5-21-1", `C:\Tools & more\Drive Toolkit.exe`, 6, time.Now())
	var out struct {
		Every string `xml:"Triggers>TimeTrigger>Repetition>Interval"`
		Level string `xml:"Principals>Principal>RunLevel"`
		Run   string `xml:"Actions>Exec>Command"`
		With  string `xml:"Actions>Exec>Arguments"`
	}
	if err := xml.Unmarshal([]byte(strings.Replace(text, "UTF-16", "UTF-8", 1)), &out); err != nil {
		t.Fatal(err)
	}
	if out.Every != "PT6H" || out.Level != "LeastPrivilege" || out.Run != `"C:\Tools & more\Drive Toolkit.exe"` || out.With != hhWatchArg {
		t.Fatalf("%+v", out)
	}
	now := time.Now()
	if s, bad := (hhWatch{Hours: 6, At: now.Add(-time.Hour), Drives: 3, Answered: 1, Asleep: 1}).text(now); bad || !strings.Contains(s, "1 of 3") || !strings.Contains(s, "1 drive asleep and was left so") {
		t.Fatal(s)
	}
	if s, bad := (hhWatch{Hours: 6, At: now.Add(-100 * time.Hour), Drives: 1, Answered: 1}).text(now); !bad {
		t.Fatal(s)
	}
}

func TestMoveWindowHistory(t *testing.T) {
	rest := mvRest
	mvRest = func(time.Duration) { time.Sleep(time.Millisecond) }
	t.Cleanup(func() { mvRest = rest })
	e := &mvFakeEngine{facts: ptTestFacts()}
	m := mvOpenWith(t, e, func(h *mvShell) { h.Limited = true })
	m.s.tabs.OnPick(mvTabHealth)
	m.view("Health history")
	m.until("the empty page", func() bool { return m.s.speed.hh.loaded })
	m.shows("No history yet", "Off. Drives are read only when you open Condition.")
	e.with(func() {
		e.health = hhExample()
		e.guard = hhWatch{Alert: "Example Disk 4TB: 3 more places cannot be read reliably.", AlertAt: time.Date(2026, 12, 20, 15, 4, 0, 0, time.Local)}
	})
	m = mvOpen(t, e)
	m.shows("A drive got worse", "3 more places cannot be read reliably")
	m.s.tabs.OnPick(mvTabHealth)
	m.view("Health history")
	m.until("the history", func() bool { return m.s.speed.hh.loaded })
	m.shows("Nothing got worse", "26 reports", "Found by the background check")
	m.press("I have seen this")
	if e.guard.Alert != "" || e.reads > 0 {
		t.Fatal("the message stays, or a drive was asked")
	}
	m.shot("14-history")
	m.s.speed.hh.key, m.s.speed.hh.metric = "2", 5
	m.s.render()
	m.shows("3 more places cannot be read reliably")
	m.shot("14-history-worse")
	m.s.setWatch(6)
	m.until("the background check", func() bool { return !m.s.speed.hh.changing })
	m.shows("Last check:", "2 of 2 drives gave a report")
	m.press("Save as a table…")
	m.press("Remove this history")
	if len(e.health) != 1 || m.s.speed.hh.key != "1" {
		t.Fatal(len(e.health), m.s.speed.hh.key)
	}
}
