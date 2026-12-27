//go:build drivetoolkit

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// ftFile is a volume in a file that takes only the room of what was written.
type ftFile struct{ *os.File }

func (f ftFile) Flush() error { return nil }

func TestMoveFAT32Layout(t *testing.T) {
	for _, size := range []int64{ftLeast, 259 * growMiB, 260 * growMiB, growGiB, 8 * growGiB, 8*growGiB + growMiB, 16 * growGiB, 31 * growGiB, 33 * growGiB, 128 * growGiB, 1000 * growGiB, 2048*growGiB - 2*growMiB} {
		for _, sector := range []int64{512, 4096} {
			p, err := ftLayout(size, sector, growMiB, 1)
			if sector == 4096 && size < ftLarge {
				if err == nil {
					t.Errorf("%d with sectors of 4096 has too few clusters", size)
				}
				continue
			}
			if err != nil {
				t.Errorf("%d/%d: %v", size, sector, err)
				continue
			}
			data := p.Reserved + 2*p.Table
			if p.Clusters < 65525 || p.Clusters >= 1<<28-16 || p.Each > 128 || p.Each*sector > 64<<10 || p.Reserved < 32 || p.Reserved > 65535 {
				t.Errorf("%d/%d: %+v", size, sector, p)
			}
			if data*sector%growMiB != 0 || (p.Clusters+2)*4 > p.Table*sector || data+p.Clusters*p.Each > p.Total {
				t.Errorf("%d/%d does not fit: %+v", size, sector, p)
			}
		}
	}
	if ftFits(ftLeast-1, 512) || ftFits(2<<40, 512) || !ftFits(2<<40, 4096) || ftFits(3<<40, 4096) || ftFits(ftLeast, 4096) || !ftFits(ftLeast, 0) {
		t.Error("the limits are wrong")
	}
}

// TestMoveFAT32IsSound has fsck.vfat judge the volumes where it is installed.
func TestMoveFAT32IsSound(t *testing.T) {
	judge, err := exec.LookPath("fsck.vfat")
	for _, size := range []int64{ftLeast, growGiB, 64 * growGiB, 256 * growGiB} {
		// Windows gives a file all its room at once. TestMoveFAT32ForReal
		// makes the large ones there.
		if err != nil && size > growGiB {
			break
		}
		name := filepath.Join(t.TempDir(), "volume")
		f, ferr := os.Create(name)
		if ferr != nil {
			t.Fatal(ferr)
		}
		t.Cleanup(func() { f.Close() })
		if ferr = f.Truncate(size); ferr != nil {
			t.Skip("no room for a large file:", ferr)
		}
		// What an earlier format left must not shine through.
		old := []byte("left from before")
		p, perr := ftLayout(size, 512, growMiB, 0x12345678)
		if perr != nil {
			t.Fatal(perr)
		}
		for _, at := range []int64{0, 3 * 512, p.Reserved*512 + 4096, (p.Reserved+p.Table)*512 + 700, p.size() - 100} {
			if _, ferr = f.WriteAt(old, at); ferr != nil {
				t.Fatal(ferr)
			}
		}
		if werr := ftWrite(context.Background(), ftFile{f}, p); werr != nil {
			t.Fatal(werr)
		}
		f.Close()
		if err != nil {
			continue
		}
		if out, jerr := exec.Command(judge, "-n", "-v", name).CombinedOutput(); jerr != nil {
			t.Errorf("%d: %v\n%s", size, jerr, out)
		} else {
			t.Logf("%s", out)
		}
	}
}

func TestMoveFAT32StartComesLastAndIsReadBack(t *testing.T) {
	p, err := ftLayout(ftLeast, 512, growMiB, 1)
	if err != nil {
		t.Fatal(err)
	}
	m := &mvMemory{data: make([]byte, ftLeast)}
	if err := ftWrite(context.Background(), m, p); err != nil {
		t.Fatal(err)
	}
	if n := len(m.writes); m.writes[0] != 0 || m.writes[n-1] != 0 || m.flushes < 2 {
		t.Fatalf("%v, %d flushes", m.writes, m.flushes)
	}
	m = &mvMemory{data: make([]byte, ftLeast), damage: p.Reserved*512 + 9000}
	if ftWrite(context.Background(), m, p) == nil {
		t.Fatal("damage was not noticed")
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if ftWrite(ctx, &mvMemory{data: make([]byte, ftLeast)}, p) == nil {
		t.Fatal("went on after Stop")
	}
}

func TestMoveWindowFAT32(t *testing.T) {
	f := ptTestFacts()
	e := &mvFakeEngine{facts: f}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabParts)

	// An empty drive, with the table older devices read.
	m.pick(7, growMiB)
	m.press("Set up this drive…")
	m.shows("The usual partition table")
	m.s.part.c.Table = "MBR"
	m.s.part.agreed = true
	m.s.render()
	m.shows("Only the first 2 TB")
	m.shot("13-table")
	m.press("Set up")
	if e.change == nil || e.change.Do != ptSetUp || e.change.Table != "MBR" {
		t.Fatalf("%+v", e.change)
	}
	e.finish(ptStatus{Do: ptSetUp, Done: "ok"})
	m.until("the end", func() bool { return !m.s.part.st.Running && !m.s.reading })

	free := ptFree(*f.disk(2))[0]
	m.pick(2, free.Offset)
	m.press("New partition…")
	m.s.part.c.FS = ptFAT32
	m.fill(m.s.part.size, "128")
	m.shows("One file can be at most 4 GB", "has a GPT table")
	m.shot("13-fat32")
	m.press("Create")
	if c := e.change; c.Do != ptCreate || c.FS != ptFAT32 || c.Bytes != 128*growGiB {
		t.Fatalf("%+v", c)
	}
	e.finish(ptStatus{Do: ptCreate, Done: "ok"})
	m.until("the end", func() bool { return !m.s.part.st.Running && !m.s.reading })

	// Too large for FAT32.
	m.pick(6, f.disk(6).Parts[1].Offset)
	if ftFits(f.disk(6).Parts[1].Bytes, 512) {
		t.Fatal("4 TB is too large")
	}
}
