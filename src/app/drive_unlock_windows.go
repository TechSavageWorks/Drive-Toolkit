//go:build drivetoolkit

package main

// The unlocker's questions to Windows (rule 1001). A place is opened only to
// ask about it, with everyone else free to use it. Programs are closed the way
// a person does it, services by the Restart Manager. The handles of other
// programs are never listed, copied or closed.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	ulProcessesUsing = 47         // FileProcessIdsUsingFileInformation
	ulTooShort       = 0xC0000004 // STATUS_INFO_LENGTH_MISMATCH
	ulCloseWindow    = 0x10       // WM_CLOSE
	ulMostLater      = 20000      // names Windows is asked to delete at its next start
)

var (
	ulManager  = windows.NewLazySystemDLL("rstrtmgr.dll")
	ulBegin    = ulManager.NewProc("RmStartSession")
	ulFinish   = ulManager.NewProc("RmEndSession")
	ulRegister = ulManager.NewProc("RmRegisterResources")
	ulShutdown = ulManager.NewProc("RmShutdown")
	ulRestart  = ulManager.NewProc("RmRestart")
	ulCancel   = ulManager.NewProc("RmCancelCurrentTask")
	ulAskFile  = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationFile")
	ulPost     = windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW")
	ulFileOp   = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")
)

type ulWindowsSystem struct{}

func (ulWindowsSystem) Places(ctx context.Context, path string, count func(int)) ([]string, int64, bool, error) {
	p, err := flLong(path)
	if err != nil {
		return nil, 0, false, err
	}
	var info windows.Win32FileAttributeData
	if err := windows.GetFileAttributesEx(p, windows.GetFileExInfoStandard, (*byte)(unsafe.Pointer(&info))); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil, 0, false, errors.New("Windows does not allow looking at it. Restart as administrator and try again")
		}
		return nil, 0, false, errors.New(flWords(err))
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return []string{path}, int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow), false, nil
	}
	out := []string{path + `\`}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return out, 0, true, nil // what the link leads to is another place
	}
	buffer, queue := make([]uint64, 64<<10/8), []string{path}
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return nil, 0, true, ctx.Err()
		}
		folder := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		items, _ := flList(folder, buffer) // a closed folder is still asked about itself
		for _, i := range items {
			place := flJoin(folder, i.Path)
			if i.Dir {
				out = append(out, place+`\`)
				if i.Why != flWhyLink {
					queue = append(queue, place)
				}
			} else {
				out = append(out, place)
			}
		}
		count(len(out))
	}
	return out, 0, true, nil
}

// Using asks Windows which processes have a place open. It opens the place
// for nothing but its attributes, which keeps no one from using it.
func (ulWindowsSystem) Using(place string) ([]uint32, error) {
	p, err := flLong(strings.TrimSuffix(place, `\`))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, flReadAll|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	for size := 64; size <= 1<<16; size *= 4 {
		var answer [2]uintptr // IO_STATUS_BLOCK
		b := make([]uintptr, size)
		r, _, _ := ulAskFile.Call(uintptr(h), uintptr(unsafe.Pointer(&answer[0])), uintptr(unsafe.Pointer(&b[0])), uintptr(size)*unsafe.Sizeof(b[0]), ulProcessesUsing)
		if uint32(r) == ulTooShort {
			continue
		}
		if int32(r) < 0 {
			return nil, windows.NTStatus(uint32(r))
		}
		var out []uint32
		for i, n := 0, int(uint32(b[0])); i < n && i+1 < size; i++ {
			out = append(out, uint32(b[i+1]))
		}
		return out, nil
	}
	return nil, errors.New("Too many programs use it")
}

func ulOpen(pid, rights uint32) (windows.Handle, uint64, error) {
	h, err := windows.OpenProcess(rights|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0, err
	}
	var born, end, a, b windows.Filetime
	if err := windows.GetProcessTimes(h, &born, &end, &a, &b); err != nil {
		windows.CloseHandle(h)
		return 0, 0, err
	}
	return h, uint64(born.HighDateTime)<<32 | uint64(born.LowDateTime), nil
}

// ulNeeded says that Windows stops when the process ends, or that it lets
// nobody end it.
func ulNeeded(h windows.Handle) (critical, guarded bool) {
	var stops uint32
	if windows.NtQueryInformationProcess(h, windows.ProcessBreakOnTermination, unsafe.Pointer(&stops), 4, nil) == nil {
		critical = stops != 0
	}
	var level byte
	if windows.NtQueryInformationProcess(h, windows.ProcessProtectionInformation, unsafe.Pointer(&level), 1, nil) == nil {
		guarded = level != 0
	}
	return critical, guarded
}

var ulWindowsOwn = map[string]bool{"svchost.exe": true, "csrss.exe": true, "wininit.exe": true, "winlogon.exe": true, "services.exe": true, "lsass.exe": true, "lsaiso.exe": true, "smss.exe": true,
	"dwm.exe": true, "fontdrvhost.exe": true, "sihost.exe": true, "ctfmon.exe": true, "userinit.exe": true, "logonui.exe": true, "runtimebroker.exe": true, "startmenuexperiencehost.exe": true, "shellexperiencehost.exe": true, "dllhost.exe": true, "taskhostw.exe": true, "conhost.exe": true, "wmiprvse.exe": true, "msmpeng.exe": true}

func (ulWindowsSystem) Who(pid uint32) (ulProgram, bool) {
	if pid == 0 || pid == uint32(os.Getpid()) {
		return ulProgram{}, false
	}
	p := ulProgram{Procs: []ulProc{{PID: pid}}, Kind: ulOwn, Name: "Windows"}
	if pid == acSystem {
		return p, true
	}
	image := ulProcesses()[pid].image
	h, born, err := ulOpen(pid, 0)
	if err != nil {
		if image == "" { // it has ended
			return p, false
		}
		p.Name, p.Kind = image, ulHidden
		if isAdministrator() {
			p.Kind = ulGuarded
		}
		return p, true
	}
	defer windows.CloseHandle(h)
	p.Procs[0].Started = born
	critical, guarded := ulNeeded(h)
	path, name := acProgramOf(pid)
	if path == "" {
		path = image
	}
	services := acRunning()[pid]
	about := acProg{pid: pid, Image: acFileName(path), Name: name}
	for _, s := range services {
		about.Services = append(about.Services, s[1])
	}
	p.Path, p.Name = path, about.label()
	windir, _ := windows.GetWindowsDirectory()
	own := flInside(path, windir) && ulWindowsOwn[strings.ToLower(acFileName(path))]
	switch {
	case critical || own && !strings.EqualFold(acFileName(path), "msmpeng.exe"):
		p.Kind = ulOwn
	case guarded || strings.EqualFold(acFileName(path), "msmpeng.exe"):
		p.Kind = ulGuarded
	case strings.EqualFold(path, windir+`\explorer.exe`):
		if p.Kind = ulExplorer; ulSessionOf(pid) != ulSessionOf(uint32(os.Getpid())) {
			// Only from their own desktop could it be brought back.
			p.Kind, p.Note = ulOwn, "It is the desktop of another person who is signed in. It can be freed from there."
		}
	case len(services) == 1:
		p.Kind, p.Service = ulService, services[0][0]
	case len(services) > 1:
		p.Kind = ulOwn
	case len(ulWindowsOf(p.Procs)) > 0:
		p.Kind = ulWindow
	default:
		p.Kind = ulBackground
	}
	return p, true
}

type ulEntry struct {
	image  string
	parent uint32
}

func ulProcesses() map[uint32]ulEntry {
	out := map[uint32]ulEntry{}
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(h)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		out[e.ProcessID] = ulEntry{windows.UTF16ToString(e.ExeFile[:]), e.ParentProcessID}
	}
	return out
}

var (
	ulLook    sync.Mutex // one list of windows at a time
	ulShown   map[uint32][]windows.HWND
	ulCollect = syscall.NewCallback(func(w windows.HWND, _ uintptr) uintptr {
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(w, &pid); err == nil && windows.IsWindowVisible(w) {
			ulShown[pid] = append(ulShown[pid], w)
		}
		return 1
	})
)

// ulWindowsOf lists the windows of a program. A helper without one of its own
// is closed with the program that started it, when both are the same.
func ulWindowsOf(procs []ulProc) []windows.HWND {
	ulLook.Lock()
	ulShown = map[uint32][]windows.HWND{}
	_ = windows.EnumWindows(ulCollect, nil)
	shown := ulShown
	ulLook.Unlock()
	all := ulProcesses()
	done, out := map[uint32]bool{}, []windows.HWND{}
	for _, p := range procs {
		image := all[p.PID].image
		for pid, up := p.PID, 0; up < 8 && pid != 0 && strings.EqualFold(all[pid].image, image); pid, up = all[pid].parent, up+1 {
			if len(shown[pid]) > 0 {
				if !done[pid] {
					done[pid] = true
					out = append(out, shown[pid]...)
				}
				break
			}
		}
	}
	return out
}

func (ulWindowsSystem) Alive(p ulProc) bool {
	h, born, err := ulOpen(p.PID, windows.SYNCHRONIZE)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return false
		}
		_, there := ulProcesses()[p.PID]
		return there
	}
	defer windows.CloseHandle(h)
	if p.Started != 0 && born != p.Started {
		return false
	}
	event, err := windows.WaitForSingleObject(h, 0)
	return err != nil || event != windows.WAIT_OBJECT_0
}

func (s ulWindowsSystem) Ask(p ulProgram) error {
	list := ulWindowsOf(p.Procs)
	if len(list) == 0 {
		if ulGone(s, p) {
			return nil
		}
		return errors.New("It has no window anymore")
	}
	var refused error
	sent := 0
	for _, w := range list {
		if ok, _, err := ulPost.Call(uintptr(w), ulCloseWindow, 0, 0); ok == 0 {
			refused = err
		} else {
			sent++
		}
	}
	if sent == 0 && refused != nil {
		return ulRights(refused)
	}
	return nil
}

// ulRights says what helps when Windows refuses for want of rights.
func ulRights(err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		if !isAdministrator() {
			return errors.New("It runs with more rights. Restart as administrator and try again")
		}
		return errors.New("Windows does not allow it, also not for an administrator")
	}
	return err
}

func (s ulWindowsSystem) End(p ulProgram) error {
	for _, q := range p.Procs {
		h, born, err := ulOpen(q.PID, windows.PROCESS_TERMINATE|windows.SYNCHRONIZE)
		if err != nil {
			if !s.Alive(q) {
				continue
			}
			return ulRights(err)
		}
		critical, guarded := ulNeeded(h)
		switch {
		case born != q.Started: // the number belongs to another one now
		case critical || guarded:
			err = errors.New("Windows needs it")
		default:
			if err = windows.TerminateProcess(h, 1); err != nil && !s.Alive(q) {
				err = nil
			}
			if err == nil {
				if event, _ := windows.WaitForSingleObject(h, 10000); event != windows.WAIT_OBJECT_0 {
					err = errors.New("It has not ended yet. Look again in a moment")
				}
			}
		}
		windows.CloseHandle(h)
		if err != nil {
			return ulRights(err)
		}
	}
	return nil
}

// ulSession is a session of the Restart Manager about one program.
func ulSession(p ulProgram) (uint32, error) {
	var session uint32
	var key [33]uint16
	if r, _, _ := ulBegin.Call(uintptr(unsafe.Pointer(&session)), 0, uintptr(unsafe.Pointer(&key[0]))); r != 0 {
		return 0, syscall.Errno(r)
	}
	var r uintptr
	if p.Service != "" {
		name, err := windows.UTF16PtrFromString(p.Service)
		if err != nil {
			return 0, err
		}
		names := []*uint16{name}
		r, _, _ = ulRegister.Call(uintptr(session), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&names[0])))
		runtime.KeepAlive(names)
	} else {
		type unique struct{ pid, low, high uint32 } // RM_UNIQUE_PROCESS
		var list []unique
		for _, q := range p.Procs {
			list = append(list, unique{q.PID, uint32(q.Started), uint32(q.Started >> 32)})
		}
		r, _, _ = ulRegister.Call(uintptr(session), 0, 0, uintptr(len(list)), uintptr(unsafe.Pointer(&list[0])), 0, 0)
		runtime.KeepAlive(list)
	}
	if r != 0 {
		ulFinish.Call(uintptr(session))
		return 0, syscall.Errno(r)
	}
	return session, nil
}

// ulStopped are the sessions that can start again what they stopped.
var ulStopped = struct {
	sync.Mutex
	by map[string]uint32
}{by: map[string]uint32{}}

func (s ulWindowsSystem) Stop(ctx context.Context, p ulProgram) error {
	if p.Kind == ulExplorer {
		_, err := ulNewDesktop(s, p)
		return err
	}
	session, err := ulSession(p)
	if err != nil {
		return ulRights(err)
	}
	ended := make(chan struct{})
	defer close(ended)
	go func() {
		select {
		case <-ctx.Done():
			ulCancel.Call(uintptr(session))
		case <-ended:
		}
	}()
	r, _, _ := ulShutdown.Call(uintptr(session), 0, 0)
	if r == 0 {
		ulStopped.Lock()
		if old, ok := ulStopped.by[p.key()]; ok {
			ulFinish.Call(uintptr(old))
		}
		ulStopped.by[p.key()] = session
		ulStopped.Unlock()
	} else {
		ulRestart.Call(uintptr(session), 0, 0) // what it did stop
		ulFinish.Call(uintptr(session))
	}
	switch syscall.Errno(r) {
	case 0:
		return nil
	case 351, windows.ERROR_SEM_TIMEOUT: // ERROR_FAIL_SHUTDOWN
		if p.Kind == ulService && !isAdministrator() {
			return ulRights(windows.ERROR_ACCESS_DENIED)
		}
		return errors.New("Windows could not stop it")
	case windows.ERROR_CANCELLED:
		return errors.New("You stopped it")
	}
	return ulRights(syscall.Errno(r))
}

func (ulWindowsSystem) Start(p ulProgram) error {
	if p.Kind == ulExplorer {
		return ulStartDesktop()
	}
	ulStopped.Lock()
	defer ulStopped.Unlock()
	session, ok := ulStopped.by[p.key()]
	if !ok {
		return errors.New("Start it in Windows' list of services")
	}
	if r, _, _ := ulRestart.Call(uintptr(session), 0, 0); r != 0 {
		return ulRights(syscall.Errno(r))
	}
	ulFinish.Call(uintptr(session))
	delete(ulStopped.by, p.key())
	return nil
}

// The engine's part.

// ulWork is the one look the program has at a time.
var ulWork ulJob

func (m *mvWindows) UnlockLook(path string) error { return ulWork.look(ulWindowsSystem{}, path) }
func (m *mvWindows) UnlockStop()                  { ulWork.halt() }
func (m *mvWindows) UnlockStatus() ulStatus {
	ulWork.tick(ulWindowsSystem{})
	return ulWork.status()
}
func (m *mvWindows) UnlockClose(keys []string) error {
	return ulWork.close(ulWindowsSystem{}, keys, m.unlockLog)
}
func (m *mvWindows) UnlockEnd(key string) error {
	return ulWork.end(ulWindowsSystem{}, key, m.unlockLog)
}
func (m *mvWindows) UnlockAgain(key string) error {
	return ulWork.again(ulWindowsSystem{}, key, m.unlockLog)
}
func (m *mvWindows) unlockLog(format string, args ...any) {
	m.record().note("Unlock %s: %s", ulWork.status().Path, fmt.Sprintf(format, args...))
}

// PickBusy asks for a file, also one that another program has open.
func (m *mvWindows) PickBusy(title, at string) (string, error) {
	const shareAware = 0x4000 // OFN_SHAREAWARE
	path, ok, err := chooseFileWith(title, "All files (*.*)\x00*.*\x00\x00", at, shareAware)
	if err != nil || !ok {
		return "", err
	}
	return path, nil
}

// ulMine refuses what must stay, right before it is changed.
func ulMine(path string) (dir bool, err error) {
	p, err := flLong(path)
	if err != nil {
		return false, err
	}
	attributes, err := windows.GetFileAttributes(p)
	if err != nil {
		return false, errors.New(flWords(err))
	}
	dir = attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	if why := ulKeep((flWindows{}).Guard(), path, dir); why != "" {
		return dir, errors.New(why)
	}
	return dir, nil
}

// Recycle puts a file or folder into the recycle bin. On a drive without one
// Windows asks first whether to delete it for good.
func (m *mvWindows) Recycle(path string) error {
	if !m.app.beginCriticalOperation() {
		return errors.New("An update is being installed")
	}
	defer m.app.endCriticalOperation()
	return m.noted("Delete "+path+" (recycle bin)", ulRecycle(path))
}

func ulRecycle(path string) error {
	if _, err := ulMine(path); err != nil {
		return err
	}
	if len(path) >= windows.MAX_PATH {
		return errors.New("Its path is too long for the recycle bin")
	}
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(1) {
		defer windows.CoUninitialize()
	}
	op := struct { // SHFILEOPSTRUCTW
		window   uintptr
		do       uint32
		from, to *uint16
		flags    uint16
		aborted  int32
		names    uintptr
		title    *uint16
	}{window: findApplicationWindow(), do: 3, from: &from[0],
		// Recycle, no window of its own, but a warning when it is for good.
		flags: 0x40 | 0x10 | 0x400 | 0x4 | 0x4000}
	r, _, _ := ulFileOp.Call(uintptr(unsafe.Pointer(&op)))
	runtime.KeepAlive(from)
	switch {
	case !(flWindows{}).Exists(path):
		return nil
	case op.aborted != 0 || r == uintptr(windows.ERROR_CANCELLED):
		return errors.New("It was not deleted")
	case r == uintptr(windows.ERROR_SHARING_VIOLATION) || r == 0:
		return errors.New("A program is still using it")
	case r == uintptr(windows.ERROR_ACCESS_DENIED), r == 0x78:
		return ulRights(windows.ERROR_ACCESS_DENIED)
	}
	return fmt.Errorf("Windows could not delete it (0x%X)", r)
}

// RecycleLater lets Windows delete it at its next start, before any program
// can open it. There is no recycle bin then.
func (m *mvWindows) RecycleLater(path string) error {
	n, err := ulLater(path)
	return m.noted(fmt.Sprintf("Delete %s at the next start of Windows (%s)", path, spCount(int64(n), "item")), err)
}

func ulLater(path string) (int, error) {
	dir, err := ulMine(path)
	if err != nil {
		return 0, err
	}
	if !isAdministrator() {
		return 0, ulRights(windows.ERROR_ACCESS_DENIED)
	}
	places := []string{path}
	if dir {
		if places, _, _, err = (ulWindowsSystem{}).Places(context.Background(), path, func(int) {}); err != nil {
			return 0, err
		}
	}
	if len(places) > ulMostLater {
		return 0, fmt.Errorf("There are more than %s files in it. Choose a smaller folder", hpNumber(ulMostLater))
	}
	// Files first, then folders from the deepest up: Windows removes only
	// empty ones.
	sort.SliceStable(places, func(a, b int) bool {
		x, y := strings.HasSuffix(places[a], `\`), strings.HasSuffix(places[b], `\`)
		if x != y {
			return y
		}
		return x && strings.Count(places[a], `\`) > strings.Count(places[b], `\`)
	})
	for i, place := range places {
		p, err := flLong(strings.TrimSuffix(place, `\`))
		if err != nil {
			return i, err
		}
		if err := windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT); err != nil {
			return i, ulRights(err)
		}
	}
	return len(places), nil
}
