//go:build drivetoolkit

package main

// Explorer is closed and brought back (rule 1001). The Restart Manager closes
// it properly, but from a program with administrator rights it does not start
// a desktop that runs without them. So the rights of the running desktop are
// kept before it closes, and Explorer is started with exactly those.

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ulStartAs = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateProcessWithTokenW")

	ulByItself = 4 * time.Second  // for Windows to bring the desktop back
	ulByHand   = 20 * time.Second // after Explorer was started here
)

// ulDesktopRights are the rights Explorer had, 0 without administrator rights.
var ulDesktopRights struct {
	sync.Mutex
	token windows.Token
}

func ulSessionOf(pid uint32) uint32 {
	var session uint32
	if windows.ProcessIdToSessionId(pid, &session) != nil {
		return ^uint32(0)
	}
	return session
}

// ulDesktop gives the process that shows the desktop and the taskbar.
func ulDesktop() (pid uint32) {
	if w := windows.GetShellWindow(); w != 0 {
		_, _ = windows.GetWindowThreadProcessId(w, &pid)
	}
	return pid
}

func ulDesktopIn(limit time.Duration, not map[uint32]bool) bool {
	for end := time.Now().Add(limit); ; time.Sleep(100 * time.Millisecond) {
		if pid := ulDesktop(); pid != 0 && !not[pid] {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// ulKeepRights copies the rights of the desktop, so that it can come back with
// them. Without administrator rights Explorer simply starts with ours.
func ulKeepRights() error {
	if !isAdministrator() {
		return nil
	}
	if ulSecondaryLogonOff() {
		return errors.New("the service Secondary Logon is turned off")
	}
	pid := ulDesktop()
	if pid == 0 {
		return errors.New("no desktop is shown")
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var theirs, ours windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &theirs); err != nil {
		return err
	}
	defer theirs.Close()
	const rights = windows.TOKEN_QUERY | windows.TOKEN_ASSIGN_PRIMARY | windows.TOKEN_DUPLICATE | windows.TOKEN_ADJUST_DEFAULT | windows.TOKEN_ADJUST_SESSIONID
	if err := windows.DuplicateTokenEx(theirs, rights, nil, windows.SecurityImpersonation, windows.TokenPrimary, &ours); err != nil {
		return err
	}
	ulDesktopRights.Lock()
	defer ulDesktopRights.Unlock()
	if ulDesktopRights.token != 0 {
		ulDesktopRights.token.Close()
	}
	ulDesktopRights.token = ours
	return nil
}

// ulSecondaryLogonOff says that Windows cannot start a program with other
// rights, because the service for it is disabled.
func ulSecondaryLogonOff() bool {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(manager)
	name, _ := windows.UTF16PtrFromString("seclogon")
	service, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST)
	}
	defer windows.CloseServiceHandle(service)
	b := make([]uint64, 1024) // at most 8 KB, says Windows
	config, size := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&b[0])), uint32(0)
	return windows.QueryServiceConfig(service, config, uint32(len(b)*8), &size) == nil && config.StartType == windows.SERVICE_DISABLED
}

// ulNewDesktop closes Explorer and waits until the desktop is back. It says
// whether Windows brought it back by itself.
func ulNewDesktop(s ulWindowsSystem, p ulProgram) (byItself bool, err error) {
	if err := ulKeepRights(); err != nil {
		return false, errors.New("Drive Toolkit cannot bring the desktop back from here, so it was left open (" + flWords(err) + "). Close the folder windows by hand, or restart Windows Explorer in Task Manager")
	}
	session, err := ulSession(p)
	if err != nil {
		return false, ulRights(err)
	}
	old := map[uint32]bool{}
	for _, q := range p.Procs {
		old[q.PID] = true
	}
	r, _, _ := ulShutdown.Call(uintptr(session), 0, 0)
	ulRestart.Call(uintptr(session), 0, 0) // whether it worked shows below
	ulFinish.Call(uintptr(session))
	if !ulGone(s, p) {
		if ulDesktopIn(ulByItself, nil) {
			return true, errors.New("Windows could not close it")
		}
	} else if ulDesktopIn(ulByItself, old) {
		return true, nil
	}
	if err := ulStartDesktop(); err != nil {
		return false, err
	}
	if r != 0 && !ulGone(s, p) {
		return false, errors.New("Windows could not close it")
	}
	return false, nil
}

// ulStartDesktop starts Explorer with the rights the desktop had, and waits
// for the taskbar.
func ulStartDesktop() error {
	if ulDesktop() != 0 { // it came back meanwhile; another one would only open a folder
		return nil
	}
	windir, err := windows.GetWindowsDirectory()
	if err != nil {
		return ulNoDesktop{}
	}
	ulDesktopRights.Lock()
	token := ulDesktopRights.token
	if token == 0 {
		c := exec.Command(windir + `\explorer.exe`)
		if err = c.Start(); err == nil {
			_ = c.Process.Release()
		}
	} else {
		err = ulRunAs(token, windir+`\explorer.exe`, windir)
	}
	ulDesktopRights.Unlock()
	if err != nil || !ulDesktopIn(ulByHand, nil) {
		return ulNoDesktop{}
	}
	return nil
}

func ulRunAs(token windows.Token, program, folder string) error {
	name, err := windows.UTF16PtrFromString(program)
	if err != nil {
		return err
	}
	line, _ := windows.UTF16FromString(`"` + program + `"`) // Windows may write into it
	in, _ := windows.UTF16PtrFromString(folder)
	desktop, _ := windows.UTF16PtrFromString(`winsta0\default`)
	var block *uint16
	if err := windows.CreateEnvironmentBlock(&block, token, false); err != nil {
		return err
	}
	defer windows.DestroyEnvironmentBlock(block)
	start := windows.StartupInfo{Desktop: desktop}
	start.Cb = uint32(unsafe.Sizeof(start))
	var made windows.ProcessInformation
	ok, _, err := ulStartAs.Call(uintptr(token), 0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&line[0])), windows.CREATE_UNICODE_ENVIRONMENT,
		uintptr(unsafe.Pointer(block)), uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&made)))
	if ok == 0 {
		if err == syscall.Errno(0) {
			err = errors.New("Windows gave no reason")
		}
		return err
	}
	windows.CloseHandle(made.Process)
	windows.CloseHandle(made.Thread)
	return nil
}
