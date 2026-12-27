//go:build drivetoolkit

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const rsLabStart = "-test.run=^TestMoveRescueInside$"

// rsLabBuses lets the virtual disks of a test VM stand for USB drives.
func rsLabBuses(t *testing.T) {
	rsBuses["SAS"] = true
	t.Cleanup(func() { delete(rsBuses, "SAS") })
}

// TestMoveRescueMake backs the running Windows of a test VM up to
// DRIVE_TOOLKIT_FOLDER and makes the disk DRIVE_TOOLKIT_VM_TARGET a rescue
// drive, which then runs TestMoveRescueInside.
func TestMoveRescueMake(t *testing.T) {
	target := mvLabNumber(t, "DRIVE_TOOLKIT_VM_TARGET")
	if !strings.Contains(mvLabModel(t), "Virtual Machine") {
		t.Fatal("this is not a virtual machine")
	}
	rsLabBuses(t)
	rsStart = rsLabStart
	t.Cleanup(func() { rsStart = rsArg })
	m := mvLabApp(t)
	f, stick := bkLabDisk(t, m, target)
	source, _ := f.source()
	if source == nil {
		t.Fatal("Windows' drive was not found")
	}
	file := filepath.Join(os.Getenv("DRIVE_TOOLKIT_FOLDER"), "Backups", "windows.vhdx")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	for _, ask := range []bkAsk{{Do: bkBackup, File: file, Disk: *source}, {Do: bkStick, Disk: stick}} {
		if err := m.Backup(ask); err != nil {
			t.Fatal(err)
		}
		st := bkLabWait(t, m, nil)
		if !st.Done || st.Copied != st.Total || st.Checked != st.Total {
			t.Fatalf("%+v", st)
		}
		t.Logf("%+v", st)
	}
	f, stick = bkLabDisk(t, m, target)
	if len(stick.Parts) != 1 || stick.Parts[0].FS != "FAT32" || stick.Parts[0].Label != rsLabel {
		t.Fatalf("%+v", stick)
	}
	// Nothing of this Windows' own start or recovery was changed, and the work
	// folder is gone.
	if left, _ := filepath.Glob(filepath.Join(m.app.update.appDataRoot, "Rescue-Drive", "*")); len(left) != 0 {
		t.Fatal("left behind:", left)
	}
	if source, _ := f.source(); rsBlock(f, *source) == "" {
		t.Fatal("Windows' own drive could become a rescue drive")
	}
	low := rsLabLook(t, f)
	if d := low.disk(target); !d.System {
		t.Fatal("the rescue drive could be erased when started from it")
	}
}

// rsLabLook checks that what the rescue drive reads without PowerShell is what
// Windows says.
func rsLabLook(t *testing.T, f mvFacts) mvFacts {
	t.Helper()
	low, err := rsLook()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Disks {
		now := low.disk(d.Number)
		if now == nil || now.Bytes != d.Bytes || now.Sector != d.Sector || now.Bus != d.Bus || now.Offline != d.Offline || len(now.Parts) != len(d.Parts) || now.Style != d.Style {
			t.Errorf("%+v is not like %+v", now, d)
			continue
		}
		for i, p := range d.Parts {
			if q := now.Parts[i]; q.Offset != p.Offset || q.Bytes != p.Bytes || q.Kind != p.Kind || q.Letter != p.Letter || q.FS != p.FS {
				t.Errorf("%+v is not like %+v", q, p)
			}
		}
	}
	return low
}

// TestMoveRescueReads compares the two ways to read the drives on a throwaway
// machine, and writes to a drive the way a rescue drive is written: by the name
// of its volume, on the first drive of DRIVE_TOOLKIT_OTHER.
func TestMoveRescueReads(t *testing.T) {
	letter := strings.Split(os.Getenv("DRIVE_TOOLKIT_OTHER"), ",")[0]
	if letter == "" {
		t.Skip("DRIVE_TOOLKIT_OTHER is not set")
	}
	m := mvLabApp(t)
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	low := rsLabLook(t, f)
	root := ""
	for _, d := range low.Disks {
		for _, p := range d.Parts {
			if p.Letter == letter {
				root = p.Volume
			}
		}
	}
	if !strings.HasPrefix(root, `\\?\Volume{`) {
		t.Fatalf("no volume for %s: %+v", letter, low)
	}
	from := filepath.Join(t.TempDir(), "file.bin")
	if err := os.WriteFile(from, []byte(strings.Repeat("example ", 300000)), 0600); err != nil {
		t.Fatal(err)
	}
	none := func(string, int64) {}
	for _, name := range []string{`\Rescue test\one\two\file.bin`, `\Rescue test\one\again.bin`, `\Rescue test.bin`} {
		to := strings.TrimSuffix(root, `\`) + name
		if err := rsCopy(context.Background(), from, to, none); err != nil {
			t.Fatal(err)
		}
		if err := rsSame(context.Background(), from, to, none); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(letter + `:\Rescue test.bin`); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(letter + `:\Rescue test`); err != nil {
		t.Fatal(err)
	}
}

// TestMoveRescueInside is what a rescue drive of a test VM runs in place of
// the program: it restores the backup it finds to the one empty drive, says how
// it went in rescue.txt beside the backup, shows the window for a picture and
// turns the computer off.
func TestMoveRescueInside(t *testing.T) {
	if err := rsStarted(); err != nil {
		t.Skip(err)
	}
	if !strings.Contains(mvLabModel(t), "Virtual Machine") {
		t.Fatal("this is not a virtual machine")
	}
	rsLabBuses(t)
	a, err := newDriveToolkit()
	if err != nil {
		t.Fatal(err)
	}
	m := &mvWindows{app: a}
	defer m.Leave(false)
	said := []string{}
	place := ""
	say := func(s string, args ...any) {
		said = append(said, fmt.Sprintf(s, args...))
		if place != "" {
			_ = os.WriteFile(filepath.Join(filepath.Dir(place), "rescue.txt"), []byte(strings.Join(said, "\r\n")+"\r\n"), 0600)
		}
	}
	f, err := rsEngine{m}.Look(false, nil)
	say("drives: %+v %v", f, err)
	found, err := m.FindBackups()
	say("backups: %d %v", len(found), err)
	if len(found) == 1 {
		place = found[0].File
	}
	var to *mvDisk
	for i := range f.Disks {
		if len(f.Disks[i].Parts) == 0 {
			to = &f.Disks[i]
		}
	}
	if to != nil && place != "" {
		for _, d := range f.Disks {
			if why := bkTargetBlock(f, d, found[0].Info.Need); d.System && why == "" {
				say("the rescue drive could be erased")
			}
		}
		if err := m.Backup(bkAsk{Do: bkRestore, File: place, Disk: *to, Check: true}); err != nil {
			say("%v", err)
		}
		for m.BackupStatus().Running {
			time.Sleep(time.Second)
		}
		st := m.BackupStatus()
		raw, _ := os.ReadFile(st.Log)
		say("%s\n%+v", raw, st)
		if st.Done && len(st.Notes) == 0 && st.Held == "" {
			say("RESTORED")
		}
	}
	done := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- fmt.Errorf("panic: %v", p)
			}
		}()
		done <- runDriveToolkit()
	}()
	select {
	case err := <-done:
		say("the window ended: %v", err)
	case <-time.After(90 * time.Second):
		say("WINDOW")
	}
}
