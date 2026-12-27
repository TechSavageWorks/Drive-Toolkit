//go:build drivetoolkit && windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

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

// TestMoveUnlockDesktopForReal restarts Explorer. It needs someone signed in
// at the desktop of a throwaway machine.
func TestMoveUnlockDesktopForReal(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_DESKTOP") == "" {
		t.Skip("needs the desktop of a throwaway machine")
	}
	explorers := func() (out []uint32) {
		for pid, e := range ulProcesses() {
			if strings.EqualFold(e.image, "explorer.exe") {
				out = append(out, pid)
			}
		}
		return out
	}
	before := explorers()
	if len(before) == 0 {
		t.Fatal("no Explorer runs")
	}
	sys := ulWindowsSystem{}
	p, ok := sys.Who(before[0])
	if !ok || p.Kind != ulExplorer || !p.canAsk() || p.canEnd() {
		t.Fatalf("%+v", p)
	}
	began := time.Now()
	if err := sys.Stop(context.Background(), p); err != nil {
		t.Error("restart:", err)
	}
	t.Log("it took", time.Since(began))
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if now := explorers(); len(now) > 0 && !sys.Alive(p.Procs[0]) {
			t.Log("before", before, "now", now)
			return
		}
	}
	t.Fatal("Explorer did not come back; now", explorers())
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
