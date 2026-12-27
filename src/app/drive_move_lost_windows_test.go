//go:build drivetoolkit

package main

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ptEmptyLab(t *testing.T, name string) *ptLab {
	t.Helper()
	if os.Getenv("DRIVE_TOOLKIT_PART") != name {
		t.Skip("only on a throwaway machine")
	}
	l := &ptLab{t: t, m: mvLabApp(t), disk: mvLabNumber(t, "DRIVE_TOOLKIT_TARGET")}
	if d := l.read(); !d.empty() {
		t.Fatalf("not empty: %+v", d)
	}
	return l
}

func ptChkdsk(t *testing.T, letter string) {
	t.Helper()
	out, err := exec.Command(mvSystemTool("chkdsk.exe"), letter+":").CombinedOutput()
	if err != nil {
		t.Fatalf("chkdsk: %v\n%s", err, out)
	}
}

// TestMoveFAT32ForReal makes FAT32 partitions of both kinds on a virtual disk
// of 100 GB, with both partition tables, and has Windows judge them.
func TestMoveFAT32ForReal(t *testing.T) {
	l := ptEmptyLab(t, "fat32")
	d := l.do(ptChange{Do: ptSetUp, Disk: l.read(), Table: "MBR"})
	if d.Style != "MBR" {
		t.Fatalf("%+v", d)
	}
	free := ptLetters(l.f, nil)
	one, two := free[len(free)-1], free[len(free)-2]
	big := make([]byte, 30<<20)
	rand.New(rand.NewSource(2)).Read(big)
	for _, table := range []string{"MBR", "GPT"} {
		if table == "GPT" {
			if d = l.do(ptChange{Do: ptErase, Disk: l.read(), Table: table}); d.Style != table || len(ptData(d)) != 0 {
				t.Fatalf("%+v", d)
			}
		}
		d = l.do(ptChange{Do: ptCreate, Disk: d, Part: ptFree(d)[0], Bytes: 70 * growGiB, Letter: one, Label: "BIG CARD", FS: ptFAT32})
		d = l.do(ptChange{Do: ptCreate, Disk: d, Part: ptFree(d)[0], Bytes: 2 * growGiB, Letter: two, Label: "SMALL", FS: ptFAT32})
		p := ptData(d)
		if len(p) != 2 || p[0].FS != ptFAT32 || p[0].Label != "BIG CARD" || p[0].Letter != one || p[0].Bytes != 70*growGiB || p[1].FS != ptFAT32 || p[1].Label != "SMALL" {
			t.Fatalf("%s: %+v", table, p)
		}
		for _, letter := range []string{one, two} {
			name := letter + `:\Folder with a long name\pictures.bin`
			if err := os.Mkdir(filepath.Dir(name), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, big, 0600); err != nil {
				t.Fatal(err)
			}
			ptChkdsk(t, letter)
			if back, err := os.ReadFile(name); err != nil || !bytes.Equal(back, big) {
				t.Fatal("the file changed", err)
			}
		}
		// An existing partition, and back again.
		d = l.do(ptChange{Do: ptFormat, Disk: d, Part: ptData(d)[0], FS: ptNTFS})
		d = l.do(ptChange{Do: ptFormat, Disk: d, Part: ptData(d)[0], FS: ptFAT32})
		if p := ptData(d)[0]; p.FS != ptFAT32 || p.Label != "" || p.Letter != one {
			t.Fatalf("%+v", p)
		}
		ptChkdsk(t, one)
		if table == "MBR" {
			out, err := exec.Command("powershell.exe", "-NoProfile", "-Command", fmt.Sprintf("(Get-Partition -DiskNumber %d).MbrType -join ' '", l.disk)).CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != "12 12" {
				t.Fatalf("the types in the table are %s (%v)", out, err)
			}
		}
	}
}

// TestMoveWipeForReal fills a small virtual disk and erases it for good.
func TestMoveWipeForReal(t *testing.T) {
	l := ptEmptyLab(t, "wipe")
	d := l.do(ptChange{Do: ptSetUp, Disk: l.read()})
	letters := ptLetters(l.f, nil)
	letter := letters[len(letters)-1]
	d = l.do(ptChange{Do: ptCreate, Disk: d, Part: ptFree(d)[0], Bytes: ptFree(d)[0].Bytes, Letter: letter, FS: ptNTFS})
	mark := bytes.Repeat([]byte("a private letter "), 1<<20/17+1)[:1<<20]
	for i := 0; i < 200; i++ {
		f, err := os.Create(fmt.Sprintf(`%s:\letter%d.txt`, letter, i))
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.Write(mark)
		// Windows would write them to the drive some seconds later.
		if serr := f.Sync(); err != nil || serr != nil {
			t.Fatal(err, serr)
		}
		f.Close()
	}
	holds := func() (marks, other int) {
		v, err := shOpenDisk(l.disk)
		if err != nil {
			t.Fatal(err)
		}
		defer v.Close()
		buf := mvBuffer(growMiB)
		for at := int64(0); at < d.Bytes; at += growMiB {
			b := buf[:mvLeast(growMiB, d.Bytes-at)]
			if n, err := v.ReadAt(b, at); n != len(b) {
				t.Fatal(err)
			}
			if bytes.Contains(b, []byte("a private letter")) {
				marks++
			}
			if !bytes.Equal(b, make([]byte, len(b))) {
				other++
			}
		}
		return marks, other
	}
	if marks, _ := holds(); marks < 150 {
		t.Fatal("the files are not on the drive yet")
	}
	// A quick erase leaves the files behind, which is why this exists.
	d = l.do(ptChange{Do: ptErase, Disk: d, Table: "GPT"})
	if marks, _ := holds(); marks < 150 {
		t.Log("Windows cleared the files of its own accord")
	}
	d = l.do(ptChange{Do: ptErase, Disk: d, How: wpAll})
	if marks, other := holds(); marks+other != 0 || !d.empty() {
		t.Fatalf("%d places still hold text, %d are not zero; %+v", marks, other, d)
	}
	// Once more on the empty drive, stopped early.
	c := ptChange{Do: ptErase, Disk: d, How: wpAll}
	if err := l.m.Part(c); err != nil {
		t.Fatal(err)
	}
	l.m.PartStop()
	for l.m.PartStatus().Running {
		time.Sleep(20 * time.Millisecond)
	}
	if st := l.m.PartStatus(); !st.Wipe.Canceled || !strings.Contains(st.Error, "You stopped") {
		t.Fatalf("%+v", st)
	}
	if st := l.try(ptChange{Do: ptErase, Disk: l.read(), How: wpOwn}); st.Error == "" {
		t.Fatal("a virtual disk has no erase of its own")
	}
	d = l.do(ptChange{Do: ptSetUp, Disk: l.read()})
	if len(ptFree(d)) != 1 {
		t.Fatalf("%+v", d)
	}
}

// TestMoveLostForReal deletes partitions with files on them, finds them again
// and copies the files to the computer's own drive.
func TestMoveLostForReal(t *testing.T) {
	l := ptEmptyLab(t, "lost")
	d := l.do(ptChange{Do: ptSetUp, Disk: l.read()})
	letters := ptLetters(l.f, nil)
	kinds := []string{ptNTFS, ptExFAT, ptFAT32}
	random := rand.New(rand.NewSource(8))
	want := make([]map[string][]byte, len(kinds))
	for i, fs := range kinds {
		letter := letters[len(letters)-1-i]
		label := "LOST" + fs
		d = l.do(ptChange{Do: ptCreate, Disk: d, Part: ptFree(d)[0], Bytes: 600 * growMiB, Letter: letter, Label: label, FS: fs})
		want[i] = map[string][]byte{}
		put := func(name string, b []byte) {
			full := letter + `:\` + name
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, b, 0600); err != nil {
				t.Fatal(err)
			}
			want[i][name] = b
		}
		if fs == ptNTFS {
			packed := letter + `:\packed`
			if err := os.Mkdir(packed, 0700); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(mvSystemTool("compact.exe"), "/c", packed).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		}
		for n := 0; n < 40; n++ {
			b := make([]byte, random.Intn(3<<20))
			random.Read(b)
			put(fmt.Sprintf(`Pictures\Größe %d\picture.jpg`, n), b)
			put(fmt.Sprintf(`packed\text %d.txt`, n), append(bytes.Repeat([]byte("Drive Toolkit "), 5000*n), b[:len(b)/8]...))
			put(fmt.Sprintf("note%d.txt", n), []byte(fmt.Sprint("note ", n)))
		}
		// Room between the files, so that a large one is scattered.
		for n := 0; n < 40; n += 2 {
			name := fmt.Sprintf(`Pictures\Größe %d\picture.jpg`, n)
			if err := os.Remove(letter + `:\` + name); err != nil {
				t.Fatal(err)
			}
			delete(want[i], name)
		}
		b := make([]byte, 90<<20)
		random.Read(b)
		put("scattered.bin", b)
	}
	for range kinds {
		d = l.do(ptChange{Do: ptDelete, Disk: l.read(), Part: ptData(l.read())[0]})
	}
	if len(ptData(d)) != 0 {
		t.Fatalf("%+v", d.Parts)
	}
	wait := func(start error) lpStatus {
		t.Helper()
		if start != nil {
			t.Fatal(start)
		}
		for l.m.LostStatus().Running {
			time.Sleep(20 * time.Millisecond)
		}
		st := l.m.LostStatus()
		if st.Error != "" || st.Canceled {
			t.Fatalf("%+v", st)
		}
		return st
	}
	before := time.Now()
	st := wait(l.m.LostLook(l.read(), false))
	t.Logf("quick: %.1f s", time.Since(before).Seconds())
	quick := st.Finds
	before = time.Now()
	st = wait(l.m.LostLook(l.read(), true))
	t.Logf("thorough: %.1f s", time.Since(before).Seconds())
	if len(quick) != 3 || len(st.Finds) < 3 {
		t.Fatalf("quick %+v thorough %+v", quick, st.Finds)
	}
	out := t.TempDir()
	for i, fs := range kinds {
		at := -1
		for n, f := range st.Finds {
			if strings.EqualFold(f.Kind, fs) && f.Label == "LOST"+fs && f.Offset == quick[i].Offset {
				at = n
			}
		}
		if at < 0 {
			t.Fatalf("%s was not found: %+v", fs, st.Finds)
		}
		opened := wait(l.m.LostOpen(at))
		copied := wait(l.m.LostCopy([]int32{opened.Index.root}, out))
		r := copied.Result
		for _, s := range r.Skips {
			t.Errorf("%s: %s: %s", fs, s.Path, s.Why)
		}
		for name, b := range want[i] {
			if got, err := os.ReadFile(filepath.Join(r.Folder, name)); err != nil || !bytes.Equal(got, b) {
				t.Errorf("%s: %s differs (%v)", fs, name, err)
			}
		}
		t.Logf("%s: %d files, %d bytes", fs, r.Files, r.Bytes)
	}

	// Nothing goes to the drive with the lost files.
	d = l.read()
	letter := letters[len(letters)-1]
	l.do(ptChange{Do: ptCreate, Disk: d, Part: ptFree(d)[0], Bytes: 200 * growMiB, Letter: letter, FS: ptNTFS})
	if err := l.m.LostCopy([]int32{0}, letter+`:\`); err == nil || !strings.Contains(err.Error(), "same drive") {
		t.Fatalf("copied to the same drive: %v", err)
	}
}
