//go:build drivetoolkit

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestMoveFullForReal fills virtual drives completely, reads them back, and
// looks for anything left behind.
//
//	DRIVE_TOOLKIT_OTHER the letters of empty virtual drives
func TestMoveFullForReal(t *testing.T) {
	letters := os.Getenv("DRIVE_TOOLKIT_OTHER")
	if letters == "" {
		t.Skip("DRIVE_TOOLKIT_OTHER is not set")
	}
	t.Setenv("TMP", t.TempDir()) // where the results and the record go
	for _, letter := range strings.Split(letters, ",") {
		m := &mvWindows{}
		free := func() int64 {
			d, h, err := sdLook(letter)
			if err != nil {
				t.Fatal(err)
			}
			if h != 0 {
				windows.CloseHandle(h)
			}
			return d.Free
		}
		left := func() {
			t.Helper()
			if all, _ := filepath.Glob(letter + `:\` + fdFolder + "*"); len(all) > 0 {
				t.Fatalf("left behind: %v", all)
			}
			if _, err := os.Stat(m.speedFile(fdRecordFile)); !os.IsNotExist(err) {
				t.Fatal("the record is still there")
			}
		}
		before := free()
		ask := sdAsk{Letter: letter, Full: true}
		if err := m.SpeedStart(ask); err != nil {
			t.Fatal(err)
		}
		least := before
		for end := time.Now().Add(5 * time.Minute); m.SpeedStatus().Running && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if n := free(); n < least {
				least = n
			}
		}
		st := sdFinish(t, m, time.Second)
		r := st.Result.Full
		if st.Error != "" || r == nil {
			t.Fatalf("%+v", st)
		}
		if level, title, _ := r.verdict(); level != sdGood || !r.complete() || r.bad() > 0 || r.Read != r.Wrote || r.Read < before-32*growMiB || title != "The drive keeps everything written to it" {
			t.Fatalf("%s: %+v", title, r)
		}
		if least > 64*growMiB {
			t.Fatalf("%s: was never filled, %s stayed free", letter, fdSay(least))
		}
		left()
		if n := free(); n < before-growMiB {
			t.Fatalf("%s of %s are free again", fdSay(n), fdSay(before))
		}
		var text strings.Builder
		_ = st.Result.write(&text)
		t.Log(text.String())
		// Stopped while it writes, and while it reads.
		for _, doing := range []string{"Writing", "Reading back"} {
			if err := m.SpeedStart(ask); err != nil {
				t.Fatal(err)
			}
			for m.SpeedStatus().Doing != doing && m.SpeedStatus().Running {
				time.Sleep(5 * time.Millisecond)
			}
			m.SpeedStop()
			if st := sdFinish(t, m, 10*time.Second); !st.Canceled {
				t.Fatalf("%s: %+v", doing, st)
			}
			left()
		}
		// A power cut leaves files; the next start removes them and nothing else.
		dir := letter + `:\` + fdFolder + "0A1B2C3D"
		mine := filepath.Join(dir, "mine.txt")
		_ = os.Mkdir(dir, 0700)
		for _, p := range []string{fdJoin(dir, 1), mine} {
			if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.fullRecord(dir, true); err != nil {
			t.Fatal(err)
		}
		m.speedSweep()
		if _, err := os.Stat(mine); err != nil {
			t.Fatal("somebody else's file was removed")
		}
		if _, err := os.Stat(fdJoin(dir, 1)); !os.IsNotExist(err) {
			t.Fatal("the test file is still there")
		}
		_ = os.Remove(mine)
		m.speedSweep()
		left()
	}
}

// TestMoveWatchForReal turns the background check on, lets Windows run it,
// and turns it off again. It also shows a message and clicks it.
//
//	DRIVE_TOOLKIT_APP the program
func TestMoveWatchForReal(t *testing.T) {
	program := os.Getenv("DRIVE_TOOLKIT_APP")
	if program == "" {
		t.Skip("DRIVE_TOOLKIT_APP is not set")
	}
	at := filepath.Join(os.Getenv("LOCALAPPDATA"), updateDataFolder, "Settings", hhWatchFile)
	if err := os.MkdirAll(filepath.Dir(at), 0700); err != nil {
		t.Fatal(err)
	}
	if err := hhSetTask(program, 6); err != nil {
		t.Fatal(err)
	}
	if err := hhSetTask(program, 24); err != nil {
		t.Fatal("it could not be changed", err)
	}
	begun := time.Now()
	if err := hhRunTask(); err != nil {
		t.Fatal(err)
	}
	for !hhLoadWatch(at).At.After(begun) {
		if time.Since(begun) > time.Minute {
			t.Fatal("the check did not run")
		}
		time.Sleep(200 * time.Millisecond)
	}
	w := hhLoadWatch(at)
	if w.Drives < 1 || w.Error != "" {
		t.Fatalf("%+v", w)
	}
	text, _ := w.text(time.Now())
	t.Log(text)
	if err := hhSetTask(program, 0); err != nil {
		t.Fatal(err)
	}
	if hhRunTask() == nil {
		t.Fatal("it is still there")
	}
	if err := hhSetTask(program, 0); err != nil {
		t.Fatal("turning it off twice is no fault", err)
	}

	// What a drive answers without any rights to it.
	for number := 0; number < 16; number++ {
		if who, bus, ok := hhIdentify(number); who.Name != "" {
			t.Logf("disk %d: %s, %s, known %v, %d bytes, asleep %v, %s", number, who.Name, lkBuses[int64(bus)], ok,
				hhLength(fmt.Sprintf(`\\.\PhysicalDrive%d`, number)), hhSleeps(fmt.Sprintf(`\\.\PhysicalDrive%d`, number)), hpLine(hpReadDrive(number, lkBuses[int64(bus)], "")))
		}
	}

	clicked := make(chan bool, 1)
	go func() { clicked <- hhTell("Example Disk: 3 more places cannot be read reliably.") }()
	class, _ := windows.UTF16PtrFromString("TechSavageDriveToolkitHealth")
	for i := 0; i < 100; i++ {
		if hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), 0); hwnd != 0 {
			time.Sleep(300 * time.Millisecond)
			user32.NewProc("PostMessageW").Call(hwnd, 0x8001, 1, 0x0405)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	select {
	case ok := <-clicked:
		if !ok {
			t.Fatal("Windows did not show the message, or the click was lost")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the click on the message did nothing")
	}
}
