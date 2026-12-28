//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// dscBadDisc fails at some sectors, a few of them only at first.
type dscBadDisc struct {
	*bytes.Reader
	bad map[int64]int // by sector: how often it fails
}

func (d *dscBadDisc) ReadAt(b []byte, at int64) (int, error) {
	for s := at / dscSector; s*dscSector < at+int64(len(b)); s++ {
		if d.bad[s] > 0 {
			d.bad[s]--
			return 0, errors.New("a bad place")
		}
	}
	return d.Reader.ReadAt(b, at)
}

func dscExample(sectors, ends int) []byte {
	b := make([]byte, sectors*dscSector)
	for i := range b {
		b[i] = byte(i/dscSector + i)
	}
	pvd := b[16*dscSector:]
	copy(pvd, "\x01CD001\x01")
	binary.LittleEndian.PutUint32(pvd[80:], uint32(ends))
	binary.LittleEndian.PutUint16(pvd[128:], dscSector)
	return b
}

func TestMoveISODisc(t *testing.T) {
	raw := dscExample(300, 298)
	size := int64(len(raw))
	for _, c := range []struct {
		name string
		bad  map[int64]int
		ends int64
		want int64 // sectors, or -1 for a refusal
	}{
		{"a sound one", nil, 298 * dscSector, 300},
		{"a place that reads the second time", map[int64]int{70: 2}, 298 * dscSector, 300},
		{"a scratch", map[int64]int{70: 99}, 298 * dscSector, -1},
		{"an end that holds nothing", map[int64]int{298: 99, 299: 99}, 298 * dscSector, 298},
		{"a scratch at the end of the files", map[int64]int{297: 99}, 298 * dscSector, -1},
		{"an end nothing is known of", map[int64]int{298: 99}, 0, -1},
	} {
		var out bytes.Buffer
		counted := int64(0)
		n, err := dscCopy(context.Background(), &dscBadDisc{bytes.NewReader(raw), c.bad}, size, c.ends, &out, func(n int64) { counted += n })
		if c.want < 0 {
			if err == nil || !strings.Contains(err.Error(), "cannot be read at") {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if err != nil || n != c.want*dscSector || counted != n || !bytes.Equal(out.Bytes(), raw[:n]) {
			t.Errorf("%s: %d bytes, %v", c.name, n, err)
		}
	}
	if got := dscHolds(bytes.NewReader(raw)); got != 298*dscSector {
		t.Fatal(got)
	}
	if got := dscHolds(bytes.NewReader(make([]byte, 40*dscSector))); got != 0 {
		t.Fatal(got)
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	if _, err := dscCopy(stopped, bytes.NewReader(raw), size, 0, io.Discard, func(int64) {}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// Track 1 with files, track 2 with sound, and the end of the disc.
	toc := []byte{0, 26, 1, 2, 0, 0x14, 1, 0, 0, 0, 2, 0, 0, 0x10, 2, 0, 0, 9, 0, 0, 0, 0x14, 0xAA, 0, 0, 20, 0, 0}
	if sound, data := dscTracks(toc); sound != 1 || data != 1 {
		t.Fatal(sound, data)
	}
}

func TestMoveISOFolder(t *testing.T) {
	dir := t.TempDir()
	put := func(name string, size int) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
	look := func(drive bool) dscTree {
		t.Helper()
		got, err := dscLook(context.Background(), os.DirFS(dir), drive, func(fs.FileInfo) bool { return false })
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if _, err := dscLook(context.Background(), os.DirFS(dir), false, func(fs.FileInfo) bool { return false }); err == nil {
		t.Fatal("an empty folder was accepted")
	}
	put("a.txt", 1)
	put("b/c.txt", dscSector+1)
	put("b/empty.txt", 0)
	put("$RECYCLE.BIN/x", 5)
	if got := look(false); got.Files != 4 || got.Bytes != 4*dscSector || got.Plain != "" || len(got.files()) != 4 {
		t.Fatalf("%+v", got)
	}
	got := look(true)
	if got.Files != 3 || got.files()[1].Path != `b\c.txt` {
		t.Fatalf("%+v", got)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("/", filepath.Join(dir, "b", "root")); err != nil {
			t.Fatal(err)
		}
		if got := look(true); len(got.Links) != 1 || got.Links[0] != `b\root` || got.Files != 3 {
			t.Fatalf("a link was followed: %+v", got.Links)
		}
	}
	put(strings.Repeat("n", 65)+".txt", 1)
	if got := look(true); got.Plain == "" {
		t.Fatal("a long name does not fit the older file system")
	}
	sep := string(filepath.Separator)
	at := sep + filepath.Join("data", "Photos")
	for folder, want := range map[string]bool{at: true, at + sep + "2024": true, at + " old": false, sep + "data": false} {
		if dscInside(folder, at) != want {
			t.Error(folder)
		}
	}
	if !dscInside(at, sep) {
		t.Error("a folder is not in its drive")
	}
}

func TestMoveWindowISO(t *testing.T) {
	rest := mvRest
	mvRest = func(time.Duration) { time.Sleep(time.Millisecond) }
	t.Cleanup(func() { mvRest = rest })
	e := &mvFakeEngine{facts: mvTestFacts(), discs: []dscDisc{{Letter: "E", Label: "HOLIDAY", Bytes: 4 * growGiB}, {Letter: "F", Why: "This disc is copy-protected. Drive Toolkit does not copy such discs"}}}
	m := mvOpen(t, e)
	m.s.tabs.Pick(mvTabBackup)
	m.view("Disk images")
	h := &m.s.backup
	m.press("New ISO file…")
	if !m.button("Make the ISO file").Disabled {
		t.Fatal("it could start without a folder")
	}
	h.folder = `D:\Images`
	m.s.isoFrom(`D:\`)
	if h.iso.title.Value != "Drive D" {
		t.Fatal(h.iso.title.Value)
	}
	m.s.isoFrom(`C:\Users\Example\Holiday photos`)
	if h.iso.title.Value != "Holiday photos" || h.iso.label.Value != "Holiday photos" || len(e.saves) > 0 {
		t.Fatal(h.iso.title.Value, h.iso.label.Value, e.saves)
	}
	m.shot("15-iso-folder")
	h.iso.label.SetValue(strings.Repeat("x", 33))
	m.s.render()
	m.shows("at most 32 characters")
	if !m.button("Make the ISO file").Disabled {
		t.Fatal("a disc name that is too long was accepted")
	}
	h.iso.label.SetValue("Holiday")
	m.s.render()
	m.press("Make the ISO file")
	if a := e.saves[0]; a.Do != bkFolderISO || a.From != `C:\Users\Example\Holiday photos` || a.Label != "Holiday" || !strings.HasSuffix(a.File, "Holiday photos.iso") {
		t.Fatalf("%+v", a)
	}
	e.with(func() { e.save.Step, e.save.Total, e.save.Copied = dscStepWrite, 700*growMiB, 350*growMiB })
	m.until("the progress", func() bool { return h.st.Copied > 0 })
	m.shows("Making Holiday photos.iso", "Written 350 MB of 700 MB", "25%", "[Cancel]")
	m.shot("15-iso-runs")
	m.s.tabs.Pick(mvTabSpace)
	m.press("Show")
	m.shows("Written 350 MB")
	e.with(func() { e.save.Running, e.save.Done, e.save.Size = false, true, 701*growMiB })
	m.until("the end", func() bool { return h.ended })
	m.shows("Every file in it is the same", "701 MB", "[Show the file]")
	m.press("Done")

	m.view("From a disc")
	m.until("the discs", func() bool { return h.iso.listed && !h.iso.looking })
	m.shows("E: HOLIDAY", "4.0 GB to copy", "copy-protected")
	if h.iso.letter != "E" || h.iso.title.Value != "HOLIDAY" {
		t.Fatal(h.iso.letter, h.iso.title.Value)
	}
	m.shot("15-iso-disc")
	m.press("Make the ISO file")
	if a := e.saves[1]; a.Do != bkDiscISO || a.From != "E" || a.Label != "" {
		t.Fatalf("%+v", a)
	}
	e.with(func() { e.save.Running, e.save.Error = false, "The disc cannot be read at 1.0 GB of 4.0 GB" })
	m.until("the end", func() bool { return h.ended })
	m.shows("cannot be read at", "no unfinished file is left")
	m.press("Back")
	m.press("Back")
	m.shows("[Open a disk image…]")
}
