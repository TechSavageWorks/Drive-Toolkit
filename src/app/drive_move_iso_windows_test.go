//go:build drivetoolkit

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMoveISOForReal makes ISO files from folders of its own in
// DRIVE_TOOLKIT_FOLDER, opens them, and copies them again as if they were
// discs.
func TestMoveISOForReal(t *testing.T) {
	folder := os.Getenv("DRIVE_TOOLKIT_FOLDER")
	if folder == "" {
		t.Skip("only on a throwaway machine")
	}
	m := mvLabApp(t)
	at := t.TempDir()
	when := time.Date(2024, 7, 15, 13, 30, 20, 0, time.Local)
	noise := rand.New(rand.NewSource(1))
	put := func(root, name string, size int) string {
		t.Helper()
		p := filepath.Join(root, name)
		raw := make([]byte, size)
		noise.Read(raw)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(ask bkAsk) bkStatus {
		t.Helper()
		if err := m.Backup(ask); err != nil {
			t.Fatal(err)
		}
		for until := time.Now().Add(8 * time.Minute); ; time.Sleep(50 * time.Millisecond) {
			if st := m.BackupStatus(); !st.Running {
				t.Logf("%s: %+v", ask.File, st)
				return st
			}
			if time.Now().After(until) {
				t.Fatal("it did not end")
			}
		}
	}
	sum := func(p string) string {
		t.Helper()
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%x", h.Sum(nil))
	}
	clean := func() {
		t.Helper()
		if left, _ := filepath.Glob(filepath.Join(folder, "*.partial*")); len(left) > 0 {
			t.Fatal("left behind:", left)
		}
	}

	plain := filepath.Join(at, "plain")
	names := []string{"note.txt", "Größe 測試.txt", `a folder\deeper\photo with a longer name than eight.jpeg`, `a folder\.hidden`, "empty.dat", "x;1 & [y] + z,=.txt"}
	for i, n := range names {
		put(plain, n, []int{7, 2048, 3<<20 + 5, 1, 0, 2049}[i])
	}
	for i := 0; i < 1500; i++ {
		put(plain, fmt.Sprintf(`many\%02d\file %04d.bin`, i%30, i), i*7)
	}
	if err := os.MkdirAll(filepath.Join(plain, "nothing in it"), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(plain, "elsewhere"), at).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	if out, err := exec.Command("attrib", "+h", filepath.Join(plain, `a folder\.hidden`)).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}

	hard := filepath.Join(at, "hard")
	for _, n := range []string{"name.txt", "names.txt", "other.txt"} {
		put(hard, strings.Repeat("long ", 30)+n, 5000)
	}
	put(hard, strings.Repeat("測試", 60)+".txt", 5000)
	put(hard, strings.Repeat("n", 120)+".txt", 5000)
	put(hard, strings.Repeat("folder ", 28)+`end\in it.txt`, 5000)
	put(hard, `1\2\3\4\5\6\7\8\9\10\deep.txt`, 5000)
	put(hard, strings.Repeat(`a rather long folder name\`, 11)+"far.txt", 5000)
	big, err := os.Create(put(hard, "big.bin", 10))
	if err != nil {
		t.Fatal(err)
	}
	if err := big.Truncate(4*growGiB + 12345); err != nil { // more than FAT32 and ISO 9660 can hold
		t.Fatal(err)
	}
	if _, err := big.WriteAt([]byte("the end"), 4*growGiB+12000); err != nil {
		t.Fatal(err)
	}
	big.Close()

	for _, c := range []struct{ from, label string }{{plain, "A label that has 32 characters.."}, {hard, "Größe 測試"}} {
		file := filepath.Join(folder, filepath.Base(c.from)+".iso")
		ask := bkAsk{Do: bkFolderISO, From: c.from, Label: c.label, File: file}
		st := run(ask)
		if !st.Done || st.Size == 0 {
			t.Fatal(st.Error)
		}
		clean()
		notes := strings.Join(st.Notes, " ")
		if c.from == plain && !strings.Contains(notes, "elsewhere") || c.from == hard && !strings.Contains(notes, "UDF") {
			t.Fatal(notes)
		}
		if st := run(ask); st.Done || !strings.Contains(st.Error, "already a file") {
			t.Fatal("written over an earlier one:", st.Error)
		}
		image, err := m.ImageOpen(file, false)
		if err != nil || len(image.Letters) != 1 {
			t.Fatal(image, err)
		}
		letter := image.Letters[0]
		if list, err := os.ReadDir(letter + `:\`); c.from == hard {
			for _, e := range list {
				t.Logf("%d %s", len([]rune(e.Name())), e.Name())
			}
			t.Log(err)
		}
		if c.from == plain {
			for _, n := range names {
				made, err := os.ReadFile(letter + `:\` + n)
				if err != nil {
					t.Fatal(err)
				}
				was, err := os.ReadFile(filepath.Join(plain, n))
				if err != nil || !bytes.Equal(made, was) {
					t.Fatal(n, "differs", err)
				}
			}
			info, err := os.Stat(letter + `:\note.txt`)
			if err != nil {
				t.Fatal(err)
			}
			if d := info.ModTime().Sub(when); d < -2*time.Second || d > 2*time.Second {
				t.Errorf("the date is %v instead of %v", info.ModTime(), when)
			}
			if info, err = os.Stat(letter + `:\a folder\.hidden`); err != nil || !dscHidden(info) {
				t.Error("the hidden file is not hidden", err)
			}
			if _, err := os.Stat(letter + `:\nothing in it`); err != nil {
				t.Error("the empty folder is missing:", err)
			}
			if _, err := os.Lstat(letter + `:\elsewhere`); err == nil {
				t.Error("the link was followed")
			}
		}
		// The open image is a disc like any other.
		discs, err := m.Discs()
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%+v", discs)
		found := false
		for _, d := range discs {
			if d.Letter == letter {
				found = d.Why == "" && d.Bytes == st.Size && d.Label == c.label
			}
		}
		if !found {
			t.Errorf("the disc in %s: is not as it was made: %+v", letter, discs)
		}
		if c.from == plain { // the large one takes minutes and shows nothing more
			copied := filepath.Join(folder, "copy of "+filepath.Base(file))
			if st := run(bkAsk{Do: bkDiscISO, From: letter, File: copied}); !st.Done {
				t.Fatal(st.Error)
			}
			clean()
			if sum(copied) != sum(file) {
				t.Fatal("the copy of the disc differs")
			}
		}
		if err := m.ImageClose(image); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}

	// A file in use is named, and nothing is left behind.
	busy, err := os.OpenFile(filepath.Join(plain, "note.txt"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	st := run(bkAsk{Do: bkFolderISO, From: plain, File: filepath.Join(folder, "busy.iso")})
	busy.Close()
	if st.Done || !strings.Contains(st.Error, "note.txt") {
		t.Fatal(st.Error)
	}
	clean()
	if st := run(bkAsk{Do: bkFolderISO, From: plain, File: filepath.Join(plain, "inside.iso")}); st.Done || !strings.Contains(st.Error, "folder it is made of") {
		t.Fatal(st.Error)
	}
	// Stopped halfway.
	if err := m.Backup(bkAsk{Do: bkFolderISO, From: hard, File: filepath.Join(folder, "stopped.iso")}); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(time.Minute); m.BackupStatus().Copied == 0 && time.Now().Before(until); {
		time.Sleep(5 * time.Millisecond)
	}
	m.BackupStop()
	for until := time.Now().Add(time.Minute); m.BackupStatus().Running; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("it did not stop")
		}
	}
	if st := m.BackupStatus(); !st.Canceled {
		t.Fatalf("%+v", st)
	}
	clean()
	if _, err := os.Stat(filepath.Join(folder, "stopped.iso")); err == nil {
		t.Fatal("a stopped file got its name")
	}
}
