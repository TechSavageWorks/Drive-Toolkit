//go:build drivetoolkit

package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

// bkFiles is every file of a drive with its content, by partition. Windows'
// own notes on a volume are left out.
func bkFiles(t *testing.T, number int) map[string]string {
	t.Helper()
	out := map[string]string{}
	list, err := vmDiskVolumes(number)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range list {
		root := strings.TrimSuffix(v.Name, `\`) + `\`
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			name := strings.TrimPrefix(path, root)
			if name == "System Volume Information" || name == "$RECYCLE.BIN" {
				return filepath.SkipDir
			}
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			h := sha256.New()
			if _, err := io.Copy(h, f); err != nil {
				return err
			}
			out[fmt.Sprintf("%d %s", v.Start, name)] = fmt.Sprintf("%x", h.Sum(nil))
			return nil
		})
		if err != nil {
			t.Fatalf("%s on disk %d: %v", v.Name, number, err)
		}
	}
	return out
}

func bkSameFiles(t *testing.T, what string, want, got map[string]string) {
	t.Helper()
	if len(want) == 0 || len(want) != len(got) {
		t.Fatalf("%s: %d files, not %d", what, len(got), len(want))
	}
	for name, sum := range want {
		if got[name] != sum {
			t.Fatalf("%s: %s differs", what, name)
		}
	}
	t.Logf("%s: %d files are the same", what, len(want))
}

func bkLabWait(t *testing.T, m *mvWindows, each func(bkStatus)) bkStatus {
	t.Helper()
	for {
		st := m.BackupStatus()
		if each != nil {
			each(st)
		}
		if !st.Running {
			if raw, err := os.ReadFile(st.Log); err == nil {
				t.Log(string(raw))
			}
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func bkLabDisk(t *testing.T, m *mvWindows, number int) (mvFacts, mvDisk) {
	t.Helper()
	f, err := m.fresh()
	if err != nil {
		t.Fatal(err)
	}
	d := f.disk(number)
	if d == nil {
		t.Fatalf("disk %d is gone", number)
	}
	return f, *d
}

// TestMoveBackupForReal backs the virtual disk DRIVE_TOOLKIT_SOURCE up to
// DRIVE_TOOLKIT_FOLDER, looks at the file as Windows shows it, and restores it
// to the virtual disk DRIVE_TOOLKIT_TARGET, stopped halfway once.
func TestMoveBackupForReal(t *testing.T) {
	source, target := mvLabNumber(t, "DRIVE_TOOLKIT_SOURCE"), mvLabNumber(t, "DRIVE_TOOLKIT_TARGET")
	folder := os.Getenv("DRIVE_TOOLKIT_FOLDER")
	m := mvLabApp(t)
	f, d := bkLabDisk(t, m, source)
	_, to := bkLabDisk(t, m, target)
	if d.Bus != "File Backed Virtual" || to.Bus != "File Backed Virtual" {
		t.Fatal("only virtual disks")
	}
	want := bkFiles(t, source)
	file := filepath.Join(folder, fmt.Sprintf("backup-%d.vhdx", source))
	run := func(ask bkAsk, each func(bkStatus)) bkStatus {
		t.Helper()
		if err := m.Backup(ask); err != nil {
			t.Fatal(err)
		}
		return bkLabWait(t, m, each)
	}

	// Not onto itself, and a stopped one leaves nothing behind.
	for _, p := range d.Parts {
		if p.Letter != "" {
			if st := run(bkAsk{Do: bkBackup, File: p.Letter + `:\self.vhdx`, Disk: d}, nil); st.Done || !strings.Contains(st.Error, "on the drive that is backed up") {
				t.Fatalf("%+v", st)
			}
		}
	}
	if st := run(bkAsk{Do: bkBackup, File: file, Disk: d}, func(st bkStatus) {
		if st.Copied > 0 {
			m.BackupStop()
		}
	}); !st.Canceled {
		t.Fatalf("%+v", st)
	}
	if left, _ := filepath.Glob(file + "*"); len(left) != 0 {
		t.Fatal("left behind:", left)
	}

	st := run(bkAsk{Do: bkBackup, File: file, Disk: d}, nil)
	if !st.Done || st.Copied != st.Total || st.Checked != st.Total || st.Size == 0 {
		t.Fatalf("%+v", st)
	}
	if st := run(bkAsk{Do: bkBackup, File: file, Disk: d}, nil); st.Done || !strings.Contains(st.Error, "already a file") {
		t.Fatalf("an earlier backup was not protected: %+v", st)
	}
	info, err := m.BackupInfo(file)
	if err != nil || info.Need > to.Bytes || len(info.Record.Parts) != len(d.Parts) || len(info.On) == 0 {
		t.Fatalf("%+v %v", info, err)
	}
	t.Logf("%s of %s used, the file takes %s", vmFormatBytes(info.Bytes), vmFormatBytes(d.Bytes), vmFormatBytes(info.Size))
	if st := run(bkAsk{Do: bkVerify, File: file}, nil); !st.Done || st.Checked != info.Bytes {
		t.Fatalf("%+v", st)
	}

	// The file as a drive, for reading only.
	if _, err := m.ImageOpen(file, true); err == nil {
		t.Fatal("a backup was opened for changes")
	}
	image, err := m.ImageOpen(file, false)
	if err != nil {
		t.Fatal(err)
	}
	n, ok := imNumber(image.Device)
	if !ok {
		t.Fatal(image)
	}
	bkSameFiles(t, "The opened backup", want, bkFiles(t, n))
	if again, err := m.BackupInfo(file); err != nil || again.Record.ID != info.Record.ID {
		t.Fatal("a backup that is open for reading cannot be chosen:", err)
	}
	if err := m.ImageClose(image); err != nil {
		t.Fatal(err)
	}
	if err := bkLabSound(m, file); err != nil {
		t.Fatal("opening it changed the backup:", err)
	}

	// Never onto the drive that Windows runs from.
	if sys, _ := f.source(); sys != nil {
		if st := run(bkAsk{Do: bkRestore, File: file, Disk: *sys}, nil); st.Done || st.Erased {
			t.Fatalf("%+v", st)
		}
	}
	st = run(bkAsk{Do: bkRestore, File: file, Disk: to, Check: true}, func(st bkStatus) {
		if st.Erased && st.Copied > st.Total/3 {
			m.BackupStop()
		}
	})
	if !st.Canceled || !st.Erased {
		t.Fatalf("%+v", st)
	}
	begun := bkBegun(target, info.Record.ID)
	if begun < 1 {
		t.Fatalf("nothing is kept: %d", begun)
	}
	_, to = bkLabDisk(t, m, target)
	st = run(bkAsk{Do: bkRestore, File: file, Disk: to}, nil)
	if !st.Done || st.Checked != st.Total || st.Held != "" {
		t.Fatalf("%+v", st)
	}
	raw, _ := os.ReadFile(st.Log)
	if !strings.Contains(string(raw), fmt.Sprintf("%d of ", begun)) {
		t.Fatal("it started over")
	}
	time.Sleep(3 * time.Second)
	bkSameFiles(t, "The restored drive", want, bkFiles(t, target))
	bkSameFiles(t, "The old drive", want, bkFiles(t, source))
	_, now := bkLabDisk(t, m, target)
	if now.Style != d.Style || now.Offline || len(now.Parts) != len(d.Parts) {
		t.Fatalf("%+v", now)
	}
	for i, p := range now.Parts {
		if was := d.Parts[i]; p.Offset != was.Offset || p.Bytes != was.Bytes || p.FS != was.FS || p.Kind != was.Kind || p.Label != was.Label {
			t.Fatalf("%+v is not like %+v", p, was)
		}
	}

	// What makes a restored Windows start on another connection.
	for _, v := range d.Parts {
		hive := `Windows\System32\config\SYSTEM`
		root := strings.TrimSuffix(v.Volume, `\`) + `\`
		if _, err := os.Stat(root + hive); v.Volume == "" || err != nil {
			continue
		}
		if err := bkReady(target, v.Offset, func(s string, a ...any) { t.Logf(s, a...) }); err != nil {
			t.Fatal(err)
		}
		if err := bkOnline(target); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		list, _ := vmDiskVolumes(target)
		for _, w := range list {
			if w.Start != v.Offset {
				continue
			}
			if err := mvWithLetter(w.Name, func(root string) error {
				return mvWithHive(root+hive, func(name string) error {
					set, err := mvControlSet(name)
					if err != nil {
						return err
					}
					k, err := registry.OpenKey(registry.LOCAL_MACHINE, name+`\`+set+`\Services\storahci`, registry.QUERY_VALUE)
					if err != nil {
						return err
					}
					defer k.Close()
					if start, _, err := k.GetIntegerValue("Start"); err != nil || start != 0 {
						return fmt.Errorf("storahci starts with %d, %v", start, err)
					}
					return nil
				})
			}); err != nil {
				t.Fatal(err)
			}
			t.Log("The storage drivers start with the restored Windows")
		}
	}
}

func bkLabSound(m *mvWindows, file string) error {
	if err := m.Backup(bkAsk{Do: bkVerify, File: file}); err != nil {
		return err
	}
	for m.BackupStatus().Running {
		time.Sleep(20 * time.Millisecond)
	}
	if st := m.BackupStatus(); !st.Done {
		return fmt.Errorf("%s", st.Error)
	}
	return nil
}

// TestMoveImagesForReal makes, opens and closes disk images in
// DRIVE_TOOLKIT_FOLDER. DRIVE_TOOLKIT_ISO is an ISO file with a file in it.
func TestMoveImagesForReal(t *testing.T) {
	folder := os.Getenv("DRIVE_TOOLKIT_FOLDER")
	if folder == "" {
		t.Skip("only on a throwaway machine")
	}
	m := mvLabApp(t)
	find := func(file string) *imImage {
		t.Helper()
		all, err := m.Images()
		if err != nil {
			t.Fatal(err)
		}
		here, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		for i := range all {
			// Windows gives the long name of a file that was opened by a short one.
			if there, err := os.Stat(all[i].File); err == nil && os.SameFile(here, there) {
				return &all[i]
			}
		}
		t.Logf("open: %+v", all)
		files, err := imFiles()
		t.Log(files, err)
		for _, file := range files {
			image, err := imFind(file)
			t.Logf("%+v %v", image, err)
		}
		return nil
	}
	f, err := m.fresh()
	if err != nil {
		t.Fatal(err)
	}
	letters := ptLetters(f, nil)
	for i, n := range []imNew{{File: "one.vhdx", Bytes: growGiB}, {File: "two.vhd", Bytes: growGiB, Whole: true}} {
		n.File, n.Letter, n.Label = filepath.Join(folder, n.File), letters[len(letters)-1-i], "Example"
		if _, err := m.ImageCreate(n); err != nil {
			t.Fatal(n.File, err)
		}
		if _, err := m.ImageCreate(n); err == nil || !strings.Contains(err.Error(), "already a file") {
			t.Fatal("made over an earlier one:", err)
		}
		open := find(n.File)
		if open == nil || open.ReadOnly || strings.Join(open.Letters, "") != n.Letter {
			t.Fatalf("%+v", open)
		}
		note := n.Letter + `:\note.txt`
		if err := os.WriteFile(note, []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
		held, err := os.Open(note)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.ImageClose(*open); err == nil || !strings.Contains(err.Error(), "still use files") {
			t.Fatal("closed while a file was open:", err)
		}
		held.Close()
		if err := m.ImageClose(*open); err != nil {
			t.Fatal(err)
		}
		if find(n.File) != nil {
			t.Fatal("still open")
		}
		again, err := m.ImageOpen(n.File, false)
		if err != nil || len(again.Letters) == 0 {
			t.Fatal(again, err)
		}
		if open = find(n.File); open == nil || !open.ReadOnly {
			t.Fatalf("%+v", open)
		}
		note = again.Letters[0] + `:\note.txt`
		if raw, err := os.ReadFile(note); err != nil || string(raw) != "example" {
			t.Fatal(string(raw), err)
		}
		if os.WriteFile(note, []byte("changed"), 0600) == nil {
			t.Fatal("changed for reading only")
		}
		if err := m.ImageClose(*open); err != nil {
			t.Fatal(err)
		}
	}
	bad := filepath.Join(folder, "bad.vhdx")
	if err := os.WriteFile(bad, make([]byte, 5<<20), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = m.ImageOpen(bad, false)
	if err == nil {
		t.Fatal("a file that is no image was opened")
	}
	t.Log(err)
	iso := os.Getenv("DRIVE_TOOLKIT_ISO")
	if iso == "" {
		return
	}
	if _, err := m.ImageOpen(iso, true); err == nil {
		t.Fatal("an ISO file was opened for changes")
	}
	disc, err := m.ImageOpen(iso, false)
	if err != nil || len(disc.Letters) != 1 {
		t.Fatal(disc, err)
	}
	if raw, err := os.ReadFile(disc.Letters[0] + `:\note.txt`); err != nil || !strings.Contains(string(raw), "example") {
		t.Fatal(string(raw), err)
	}
	open := find(iso)
	if open == nil || !open.ReadOnly {
		t.Fatalf("%+v", open)
	}
	if err := m.ImageClose(*open); err != nil {
		t.Fatal(err)
	}
	if find(iso) != nil {
		t.Fatal("still open")
	}
}

// TestMoveBackupWholeWindows backs the running Windows of a test VM up to
// DRIVE_TOOLKIT_FOLDER and restores it to the disk DRIVE_TOOLKIT_VM_TARGET.
func TestMoveBackupWholeWindows(t *testing.T) {
	target := mvLabNumber(t, "DRIVE_TOOLKIT_VM_TARGET")
	m := mvLabApp(t)
	if !strings.Contains(mvLabModel(t), "Virtual Machine") {
		t.Fatal("this is not a virtual machine")
	}
	f, to := bkLabDisk(t, m, target)
	source, _ := f.source()
	if source == nil {
		t.Fatal("Windows' drive was not found")
	}
	file := filepath.Join(os.Getenv("DRIVE_TOOLKIT_FOLDER"), "windows.vhdx")
	for _, ask := range []bkAsk{{Do: bkBackup, File: file, Disk: *source}, {Do: bkRestore, File: file, Disk: to, Check: true}} {
		if err := m.Backup(ask); err != nil {
			t.Fatal(err)
		}
		st := bkLabWait(t, m, nil)
		if !st.Done || len(st.Notes) != 0 || (st.Held != "") != (ask.Do == bkRestore) {
			t.Fatalf("%+v", st)
		}
		t.Logf("%+v", st)
	}
	if _, now := bkLabDisk(t, m, target); !now.Offline {
		t.Fatal("two drives with the same Windows are in use")
	}
}
