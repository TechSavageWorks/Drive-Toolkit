//go:build drivetoolkit && windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ulRun starts a program that keeps something busy and waits until it does.
func ulRun(t *testing.T, dir, name string, args ...string) *exec.Cmd {
	t.Helper()
	ready := filepath.Join(t.TempDir(), "ready")
	c := exec.Command(name, args...)
	if name == "cmd.exe" { // it reads quotes in its own way
		c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + args[0] + `"`}
	}
	c.Dir, c.Env = dir, append(os.Environ(), "UNLOCK_READY="+ready)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			return c
		}
	}
	t.Fatal(name, "did not get ready")
	return nil
}

const (
	ulTestReady  = `[IO.File]::WriteAllText($env:UNLOCK_READY,'x');`
	ulTestWindow = `Add-Type -AssemblyName System.Windows.Forms; $f=New-Object Windows.Forms.Form; $f.Text='Example'; $f.add_Shown({` + ulTestReady + `});`
)

// TestMoveUnlockForReal keeps files busy in the ways that happen, on a
// throwaway machine, and frees them. It touches only programs it started.
func TestMoveUnlockForReal(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_SPACE") == "" {
		t.Skip("needs a throwaway machine")
	}
	root, err := os.MkdirTemp(`C:\`, "unlock test ")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	file := func(parts ...string) string {
		p := filepath.Join(append([]string{root}, parts...)...)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("Example"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	report, sub, deep := file("Report 2026.txt"), file("sub", "x.txt"), file("held", "notes.txt")
	for i := 0; i < 1500; i++ {
		file("many", fmt.Sprintf("%d.txt", i))
	}
	const shell = "powershell.exe"
	hold := func(p, share string) string {
		return `$h=[IO.File]::Open('` + p + `','Open','ReadWrite','` + share + `');`
	}
	window := ulRun(t, `C:\`, shell, "-NoProfile", "-Command", hold(report, "None")+ulTestWindow+`[void]$f.ShowDialog()`)
	silent := ulRun(t, `C:\`, "cmd.exe", `(echo x>"%UNLOCK_READY%" & ping -n 600 127.0.0.1 >nul) 9>>"`+deep+`"`)
	folder := ulRun(t, filepath.Dir(sub), "cmd.exe", `echo x>"%UNLOCK_READY%" & ping -n 600 127.0.0.1 >nul`)
	exe, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	image := file("tool", "example tool.exe")
	os.WriteFile(image, exe, 0o755)
	runs := exec.Command(image, "-n", "600", "127.0.0.1")
	if err := runs.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runs.Process.Kill(); _ = runs.Wait() }()

	if err := os.Remove(report); err == nil {
		t.Fatal("the test file is not in use")
	}
	sys, j := ulWindowsSystem{}, &ulJob{}
	look := func(path string) ulStatus {
		t.Helper()
		began := time.Now()
		if err := j.look(sys, path); err != nil {
			t.Fatal(err)
		}
		st := ulStatus{Running: true}
		for st.Running {
			if time.Since(began) > 2*time.Minute {
				t.Fatal("it takes too long")
			}
			time.Sleep(5 * time.Millisecond)
			st = j.status()
		}
		t.Logf("%s: %d places in %v, %d not seen, %s", path, st.Of, time.Since(began).Round(time.Millisecond), st.Unseen, st.Error)
		for _, p := range st.Programs {
			t.Logf("   %s | %s | %v | %v", p.Name, p.what(), p.Procs, p.Files)
		}
		return st
	}
	of := func(st ulStatus, c *exec.Cmd) *ulProgram {
		for i := range st.Programs {
			for _, q := range st.Programs[i].Procs {
				if int(q.PID) == c.Process.Pid {
					return &st.Programs[i]
				}
			}
		}
		return nil
	}
	closed := func() ulStatus {
		t.Helper()
		for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if st := j.status(); !st.Acting {
				return st
			}
		}
		t.Fatal("it does not end")
		return ulStatus{}
	}

	st := look(root)
	if p := of(st, window); p == nil || p.Kind != ulWindow || !strings.Contains(strings.Join(p.Files, "|"), report) {
		t.Errorf("the program with a window: %+v", p)
	}
	if p := of(st, silent); p == nil || p.Kind != ulBackground {
		t.Errorf("the program without a window: %+v", p)
	}
	if p := of(st, folder); p == nil || !strings.Contains(strings.Join(p.Files, "|"), filepath.Dir(sub)) {
		t.Errorf("the open folder: %+v", p)
	}
	if p := of(st, runs); p == nil {
		t.Error("the program that runs from the folder is not found")
	}
	if st.Unseen > 0 || !st.Done {
		t.Errorf("%+v", st)
	}

	// Ask the one with a window, then delete its file into the recycle bin.
	st = look(report)
	p := of(st, window)
	if p == nil {
		t.Fatal("nobody uses the file")
	}
	if err := ulRecycle(report); err == nil {
		t.Error("a file in use was deleted")
	} else {
		t.Log("in use:", err)
	}
	if err := j.close(sys, []string{p.key()}, t.Logf); err != nil {
		t.Fatal(err)
	}
	if st = closed(); st.held() != 0 {
		t.Fatalf("%+v", st.Programs)
	}
	if err := ulRecycle(report); err != nil {
		t.Error("recycle:", err)
	}
	if _, err := os.Stat(report); err == nil {
		t.Error("it is still there")
	}

	// End the one without.
	st = look(deep)
	if p = of(st, silent); p == nil {
		t.Fatal("nobody uses it")
	}
	if p.canAsk() || !p.canEnd() {
		t.Fatalf("%+v", p)
	}
	if err := j.end(sys, p.key(), t.Logf); err != nil {
		t.Fatal(err)
	}
	closed()

	// One that asks whether to save stays open.
	asks := file("asks.txt")
	stays := ulRun(t, `C:\`, shell, "-NoProfile", "-Command", hold(asks, "None")+ulTestWindow+`$f.add_FormClosing({$_.Cancel=$true}); [void]$f.ShowDialog()`)
	patient := ulPatient
	ulPatient = 3 * time.Second
	defer func() { ulPatient = patient }()
	st = look(asks)
	if p = of(st, stays); p == nil {
		t.Fatal("nobody uses it")
	}
	j.close(sys, []string{p.key()}, t.Logf)
	if p = of(closed(), stays); p == nil || p.State != ulStays || !p.canEnd() {
		t.Fatalf("%+v", p)
	}
	if err := j.end(sys, p.key(), t.Logf); err != nil {
		t.Fatal(err)
	}
	if st = closed(); st.held() != 0 {
		t.Errorf("%+v", st.Programs)
	}

	// Windows' own programs are never offered for closing.
	for pid, e := range ulProcesses() {
		q, ok := sys.Who(pid)
		if !ok {
			continue
		}
		switch strings.ToLower(e.image) {
		case "csrss.exe", "lsass.exe", "services.exe", "wininit.exe", "winlogon.exe", "smss.exe", "svchost.exe", "msmpeng.exe":
			if q.canAsk() || q.canEnd() {
				t.Errorf("%s could be closed: %+v", e.image, q)
			}
		}
	}

	// A service stops and comes back.
	t.Run("service", func(t *testing.T) {
		state := func() string {
			out, _ := exec.Command(shell, "-NoProfile", "-Command", "(Get-Service Spooler).Status").Output()
			return strings.TrimSpace(string(out))
		}
		if was := state(); was != "Running" {
			if out, err := exec.Command(shell, "-NoProfile", "-Command", "Set-Service Spooler -StartupType Manual; Start-Service Spooler").CombinedOutput(); err != nil {
				t.Fatalf("Spooler was %s and does not start: %s", was, out)
			}
		}
		st := look(filepath.Join(os.Getenv("SystemRoot"), "System32", "spoolsv.exe"))
		var p *ulProgram
		for i := range st.Programs {
			if st.Programs[i].Service == "Spooler" {
				p = &st.Programs[i]
			}
		}
		if p == nil {
			t.Fatal("the service is not found by its program")
		}
		key := p.key()
		if err := j.close(sys, []string{key}, t.Logf); err != nil {
			t.Fatal(err)
		}
		closed()
		if got := state(); got != "Stopped" {
			t.Fatal(got, j.status().Programs)
		}
		if err := j.again(sys, key, t.Logf); err != nil {
			t.Fatal(err)
		}
		if got := state(); got != "Running" {
			t.Fatal(got)
		}
	})

	// Later: files first, then the folders from the deepest up.
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	before, _, _ := k.GetStringsValue("PendingFileRenameOperations")
	n, err := ulLater(filepath.Join(root, "sub"))
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	after, _, err := k.GetStringsValue("PendingFileRenameOperations")
	t.Log(len(before), "names before,", len(after), "after:", after, err)
	all := strings.ToLower(strings.Join(after, "|"))
	a, b := strings.Index(all, strings.ToLower(sub)), strings.LastIndex(all, strings.ToLower(filepath.Dir(sub)))
	if a < 0 || b < a {
		t.Error("the order is wrong")
	}
	if _, err := ulLater(filepath.Join(os.Getenv("SystemRoot"), "System32")); err == nil {
		t.Fatal("Windows' own folder would be deleted")
	}

	// How long one question takes.
	places, _, _, _ := sys.Places(context.Background(), filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers"), func(int) {})
	began := time.Now()
	for _, p := range places {
		sys.Using(p)
	}
	if len(places) > 0 {
		t.Logf("one question takes %v, over %d places", time.Since(began)/time.Duration(len(places)), len(places))
	}
}

// TestMoveUnlockDesktopForReal restarts Explorer, also from a program with
// administrator rights while the desktop runs without them. It needs someone
// signed in at the desktop of a throwaway machine. With DRIVE_TOOLKIT_DESKTOP
// set to "plain" it first gives the desktop fewer rights than this test has.
func TestMoveUnlockDesktopForReal(t *testing.T) {
	how := os.Getenv("DRIVE_TOOLKIT_DESKTOP")
	if how == "" {
		t.Skip("needs the desktop of a throwaway machine")
	}
	shown := func(not uint32) (pid uint32) {
		t.Helper()
		for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if pid = ulDesktop(); pid != 0 && pid != not {
				return pid
			}
		}
		t.Fatal("no desktop is shown")
		return 0
	}
	// What a process may do: whether it is elevated, and its integrity level.
	rights := func(pid uint32) string {
		t.Helper()
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		var token windows.Token
		if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
			t.Fatal(err)
		}
		defer token.Close()
		level, size := make([]uint64, 16), uint32(0)
		if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&level[0])), 128, &size); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint("elevated ", token.IsElevated(), ", level ", (*windows.Tokenmandatorylabel)(unsafe.Pointer(&level[0])).Label.Sid)
	}
	sys := ulWindowsSystem{}
	old := shown(0)
	restart := func(p ulProgram) (bool, error) { return ulNewDesktop(sys, p) }
	if how == "plain" {
		away := ulPlainDesktop(t)
		// The Restart Manager may refuse to close the desktop of another
		// person, so only what comes before and after that is tested here.
		restart = func(ulProgram) (bool, error) {
			if err := ulKeepRights(); err != nil {
				return false, err
			}
			if err := away(); err != nil {
				return false, err
			}
			began := time.Now()
			err := ulStartDesktop()
			t.Log("started in", time.Since(began))
			return false, err
		}
		time.Sleep(3 * time.Second)
		old = shown(0)
	}
	mine, before := rights(uint32(os.Getpid())), rights(old)
	t.Log("this test:", mine, "| the desktop:", before)
	if how == "plain" && mine == before {
		t.Fatal("the desktop has the rights of this test, so this proves nothing")
	}
	for round := 1; round <= 2; round++ {
		p, ok := sys.Who(old)
		if !ok || p.Kind != ulExplorer || !p.canAsk() || p.canEnd() {
			t.Fatalf("%+v", p)
		}
		began := time.Now()
		byItself, err := restart(p)
		if err != nil {
			t.Fatal("restart:", err)
		}
		now := shown(old)
		t.Logf("round %d: %d became %d after %v, by Windows itself: %v, %s", round, old, now, time.Since(began), byItself, rights(now))
		if got := rights(now); got != before {
			t.Errorf("the desktop had %s and has %s", before, got)
		}
		if how != "plain" && time.Since(began) > 10*time.Second {
			t.Error("it took too long")
		}
		time.Sleep(3 * time.Second)
		if old = shown(0); !sys.Alive(ulProc{PID: old}) {
			t.Fatal("it went away again")
		}
	}
}

// ulPlainDesktop gives the desktop to a person who is no administrator, and
// at the end gives it back to the one of this test again. A token of an administrator with
// rights taken away is not enough: the desktop still came up with all of them.
func ulPlainDesktop(t *testing.T) (away func() error) {
	t.Helper()
	// away closes Explorer in a way after which Windows does not start its
	// own: the Restart Manager's, or the one of its hidden menu.
	away = func() error {
		tray := windows.NewLazySystemDLL("user32.dll").NewProc("FindWindowW")
		class, _ := windows.UTF16PtrFromString("Shell_TrayWnd")
		for _, how := range []string{"Restart Manager", "menu"} {
			p, ok := (ulWindowsSystem{}).Who(ulDesktop())
			if !ok {
				return nil
			}
			if how == "menu" {
				w, _, _ := tray.Call(uintptr(unsafe.Pointer(class)), 0)
				ulPost.Call(w, 0x5B4, 0, 0)
			} else if session, err := ulSession(p); err == nil {
				r, _, _ := ulShutdown.Call(uintptr(session), 0, 0)
				ulFinish.Call(uintptr(session))
				t.Log("closed by the Restart Manager:", r)
			}
			now := ulDesktop()
			for end := time.Now().Add(15 * time.Second); now != 0 && time.Now().Before(end); now = ulDesktop() {
				time.Sleep(time.Second)
			}
			time.Sleep(3 * time.Second) // whether Windows starts its own
			now = ulDesktop()
			t.Logf("%s: the desktop was %d and is %d", how, p.Procs[0].PID, now)
			if now == 0 {
				return nil
			}
		}
		return fmt.Errorf("Windows starts its own desktop again")
	}
	const user = "dtplain"
	password := fmt.Sprintf("Dt!%010d", time.Now().UnixNano()/100%1e10) // at most 14 characters, or net.exe asks
	if out, err := exec.Command("net.exe", "user", user, password, "/add").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	windir := os.Getenv("SystemRoot")
	t.Cleanup(func() {
		defer exec.Command("net.exe", "user", user, "/delete").Run()
		var mine, again windows.Token
		if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &mine); err != nil {
			t.Error(err)
			return
		}
		defer mine.Close()
		if err := windows.DuplicateTokenEx(mine, 0xF01FF, nil, windows.SecurityImpersonation, windows.TokenPrimary, &again); err != nil {
			t.Error(err)
			return
		}
		defer again.Close()
		if err := away(); err != nil {
			t.Error(err)
		} else if err := ulRunAs(again, windir+`\explorer.exe`, windir); err != nil || !ulDesktopIn(60*time.Second, nil) {
			t.Error("the desktop of before did not come back:", err)
		}
	})
	if err := away(); err != nil {
		t.Fatal(err)
	}
	var keep []*uint16
	text := func(s string) uintptr {
		p, err := windows.UTF16PtrFromString(s)
		if err != nil {
			t.Fatal(err)
		}
		keep = append(keep, p)
		return uintptr(unsafe.Pointer(p))
	}
	start := windows.StartupInfo{}
	start.Cb = uint32(unsafe.Sizeof(start))
	var made windows.ProcessInformation
	ok, _, err := windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateProcessWithLogonW").Call(text(user), text("."), text(password), 1, // with a profile
		text(windir+`\explorer.exe`), 0, 0, 0, text(windir), uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&made)))
	runtime.KeepAlive(keep)
	if ok == 0 {
		t.Fatal("Explorer of another person:", err)
	}
	windows.CloseHandle(made.Thread)
	windows.CloseHandle(made.Process)
	if !ulDesktopIn(120*time.Second, nil) {
		t.Fatal("the desktop of a person without administrator rights did not open")
	}
	time.Sleep(30 * time.Second) // the first start of a new person
	return away
}

// TestMoveUnlockLaterForReal has two parts with a restart between them.
func TestMoveUnlockLaterForReal(t *testing.T) {
	const root = `C:\unlock later test`
	switch os.Getenv("DRIVE_TOOLKIT_LATER") {
	case "prepare":
		for _, p := range []string{`a.txt`, `sub\b.txt`, `sub\deep\ü c.txt`} {
			p = filepath.Join(root, p)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("Example"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if n, err := ulLater(root); err != nil || n != 6 {
			t.Fatal(n, err)
		}
		if _, err := os.Stat(root); err != nil {
			t.Fatal("it is gone before the restart")
		}
	case "check":
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Fatal("it is still there:", err)
		}
	default:
		t.Skip("needs a restart of a throwaway machine")
	}
}
