//go:build drivetoolkit

package main

// Keeps the health history, and checks the drives in the background when a
// person turned that on (rules 1007 and 1008).

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var hhLock sync.Mutex

// hhIdentify asks a drive for its name and serial number, the same way in the
// window and in the background, so that both know it as the same one.
func hhIdentify(number int) (hhDrive, uint32, bool) {
	h, err := acOpenDevice(fmt.Sprintf(`\\.\PhysicalDrive%d`, number))
	if err != nil {
		return hhDrive{}, 0, false
	}
	defer windows.CloseHandle(h)
	b := sdProperty(h, 0) // STORAGE_DEVICE_DESCRIPTOR
	if len(b) < 32 {
		return hhDrive{}, 0, false
	}
	serial := ""
	if at := int(binary.LittleEndian.Uint32(b[24:])); at > 0 && at < len(b) {
		serial, _, _ = strings.Cut(string(b[at:]), "\x00")
	}
	d := hhDrive{Name: vmNonEmpty(acModel(h), fmt.Sprintf("Drive %d", number))}
	d.Key, d.Tail = hhWho(d.Name, serial)
	return d, binary.LittleEndian.Uint32(b[28:]), d.Key != ""
}

// keepHealth adds what the window just read.
func (m *mvWindows) keepHealth(disks []mvDisk) {
	if m.app == nil {
		return
	}
	hhLock.Lock()
	defer hhLock.Unlock()
	path, now := m.speedFile(hhFile), time.Now()
	all := hhLoad(path)
	for i, d := range disks {
		if d.Check == nil {
			continue
		}
		if p, ok := hhPointOf(*d.Check, now); ok {
			if who, _, ok := hhIdentify(d.Number); ok {
				who.Bytes = d.Bytes
				all, _ = hhAdd(all, who, p)
				for k := range all {
					if all[k].Key == who.Key {
						past := all[k]
						check := *d.Check // the window may be reading the old one
						check.Past = &past
						disks[i].Check = &check
					}
				}
			}
		}
	}
	if err := hhSave(path, all); err != nil {
		m.record().note("The health history could not be kept: %v", err)
	}
}

func (m *mvWindows) HealthPast() []hhDrive {
	hhLock.Lock()
	defer hhLock.Unlock()
	return hhLoad(m.speedFile(hhFile))
}

func (m *mvWindows) HealthForget(key string) error {
	hhLock.Lock()
	defer hhLock.Unlock()
	path := m.speedFile(hhFile)
	left := []hhDrive{}
	for _, d := range hhLoad(path) {
		if d.Key != key {
			left = append(left, d)
		}
	}
	return hhSave(path, left)
}

func (m *mvWindows) HealthWatch() hhWatch { return hhLoadWatch(m.speedFile(hhWatchFile)) }

func (m *mvWindows) HealthSeen() error {
	w := m.HealthWatch()
	if w.Alert == "" {
		return nil
	}
	w.Alert = ""
	return hhSave(m.speedFile(hhWatchFile), w)
}

func hhPerson() (name, sid string, err error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", "", err
	}
	account, _, _, err := u.User.Sid.LookupAccount("")
	if err != nil {
		account = u.User.Sid.String()
	}
	return account, u.User.Sid.String(), nil
}

func hhTaskName(person string) string { return "Drive Toolkit health check (" + person + ")" }

// SetHealthWatch turns the check in the background on, changes how often it
// runs, or turns it off with 0.
func (m *mvWindows) SetHealthWatch(hours int) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	w := m.HealthWatch()
	if err := hhSetTask(program, hours); err != nil {
		m.record().note("The background health check could not be changed: %v", err)
		return err
	}
	w.Hours, w.Program, w.Error = hours, program, ""
	if err := hhSave(m.speedFile(hhWatchFile), w); err != nil {
		return err
	}
	if hours == 0 {
		m.record().note("Background health check: turned off.")
		return nil
	}
	m.record().note("Background health check: %s.", strings.ToLower(hhEveryName(hours)))
	return hhRunTask()
}

func hhSetTask(program string, hours int) error {
	person, sid, err := hhPerson()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	name := hhTaskName(person)
	if hours == 0 {
		if _, err := mvRun(ctx, "schtasks.exe", "/Query", "/TN", name); err != nil {
			return nil // it is not there
		}
		if _, err := mvRun(ctx, "schtasks.exe", "/Delete", "/F", "/TN", name); err != nil {
			return hhRefused(err)
		}
		return nil
	}
	file, err := os.CreateTemp("", "health-check-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	raw := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(strings.ReplaceAll(hhTask(sid, program, hours, time.Now().Add(time.Duration(hours)*time.Hour)), "\n", "\r\n"))) {
		raw = append(raw, byte(u), byte(u>>8))
	}
	_, err = file.Write(raw)
	if e := file.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if _, err := mvRun(ctx, "schtasks.exe", "/Create", "/F", "/TN", name, "/XML", file.Name()); err != nil {
		return hhRefused(err)
	}
	return nil
}

func hhRefused(err error) error {
	if !isAdministrator() {
		return fmt.Errorf("Windows did not let its Task Scheduler be changed. Restart Drive Toolkit as administrator and try again. %w", err)
	}
	return fmt.Errorf("Windows did not let its Task Scheduler be changed. %w", err)
}

func hhRunTask() error {
	person, _, err := hhPerson()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = mvRun(ctx, "schtasks.exe", "/Run", "/TN", hhTaskName(person))
	return err
}

// renewWatch follows the program when it was moved to another folder.
func (m *mvWindows) renewWatch() {
	w := m.HealthWatch()
	program, err := os.Executable()
	if err != nil || w.Hours == 0 || strings.EqualFold(program, w.Program) {
		return
	}
	if err := hhSetTask(program, w.Hours); err != nil {
		m.record().note("The background health check still looks for Drive Toolkit in %s: %v", w.Program, err)
		return
	}
	w = m.HealthWatch()
	w.Program = program
	_ = hhSave(m.speedFile(hhWatchFile), w)
}

// hhBackground is the whole life of the program when Windows' Task Scheduler
// starts it: read, keep, tell when something got worse, end.
func hhBackground() {
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return
	}
	dir := filepath.Join(base, updateDataFolder, "Settings")
	if vsCheckPlainPath(dir) != nil {
		return
	}
	text := hhCheckNow(dir, hhReadNow)
	if text != "" && hhTell(text) {
		at := filepath.Join(dir, hhWatchFile)
		w := hhLoadWatch(at)
		w.Alert = ""
		_ = hhSave(at, w)
		if program, err := os.Executable(); err == nil {
			_ = startNormally(program, mvTabArg, fmt.Sprint(mvTabHealth))
		}
	}
}

type hhAnswer struct {
	who hhDrive
	p   hhPoint
	ok  bool
}

// hhReadNow asks every drive that is awake.
func hhReadNow() (answers []hhAnswer, drives, asleep int) {
	type task struct{ out chan hhAnswer }
	var waiting []task
	for number := 0; number < 64; number++ {
		who, bus, ok := hhIdentify(number)
		if who.Name == "" {
			continue
		}
		if drives++; !ok {
			continue
		}
		path := fmt.Sprintf(`\\.\PhysicalDrive%d`, number)
		if hhSleeps(path) {
			asleep++
			continue
		}
		t := task{make(chan hhAnswer, 1)}
		waiting = append(waiting, t)
		number := number
		go func() {
			p, ok := hhPointOf(hpReadDrive(number, lkBuses[int64(bus)], ""), time.Now())
			p.Auto = true
			who.Bytes = hhLength(path)
			t.out <- hhAnswer{who, p, ok}
		}()
	}
	limit := time.After(hpPatience)
	for _, t := range waiting {
		select {
		case a := <-t.out:
			if a.ok {
				answers = append(answers, a)
			}
		case <-limit:
			limit = time.After(0)
		}
	}
	return answers, drives, asleep
}

// hhCheckNow makes one check and gives the message that nobody has seen yet.
func hhCheckNow(dir string, read func() ([]hhAnswer, int, int)) string {
	answers, drives, asleep := read()
	path, at := filepath.Join(dir, hhFile), filepath.Join(dir, hhWatchFile)
	all := hhLoad(path)
	var news []string
	for _, a := range answers {
		var worse []hhChange
		all, worse = hhAdd(all, a.who, a.p)
		if text := hhAlert(a.who.Name, worse); text != "" {
			news = append(news, text)
		}
	}
	err := hhSave(path, all)
	w := hhLoadWatch(at)
	w.At, w.Drives, w.Answered, w.Asleep, w.Error = time.Now(), drives, len(answers), asleep, ""
	if err != nil {
		w.Error = err.Error()
	}
	if len(news) > 0 {
		w.Alert, w.AlertAt = strings.TrimSpace(strings.Join(append(news, w.Alert), " ")), w.At
	}
	_ = hhSave(at, w)
	return w.Alert
}

var (
	hhPowerState = mvKernel.NewProc("GetDevicePowerState")
	hhShell      = windows.NewLazySystemDLL("shell32.dll")
	hhNotify     = hhShell.NewProc("Shell_NotifyIconW")
)

func hhSleeps(path string) bool {
	h, err := acOpenDevice(path)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	on := int32(1)
	ok, _, _ := hhPowerState.Call(uintptr(h), uintptr(unsafe.Pointer(&on)))
	return ok != 0 && on == 0
}

func hhLength(path string) int64 {
	h, err := acOpenDevice(path)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var b [256]byte // DISK_GEOMETRY_EX, which needs no rights
	var n uint32
	if windows.DeviceIoControl(h, 0x700A0, nil, 0, &b[0], uint32(len(b)), &n, nil) != nil || n < 32 {
		return 0
	}
	return int64(binary.LittleEndian.Uint64(b[24:]))
}

func startNormally(program string, args ...string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(program)
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, line, nil, windows.SW_SHOWNORMAL)
}

// hhIconData is NOTIFYICONDATAW.
type hhIconData struct {
	size       uint32
	hwnd       uintptr
	id         uint32
	flags      uint32
	callback   uint32
	icon       uintptr
	tip        [128]uint16
	state      uint32
	stateMask  uint32
	info       [256]uint16
	version    uint32
	title      [64]uint16
	infoFlags  uint32
	item       windows.GUID
	balloonPic uintptr
}

// hhTell shows a message in the corner of the screen and says whether it was
// clicked. Its icon stays for a while, so that the message can still be opened.
func hhTell(text string) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const (
		wmTray, wmTimer, wmQuit                   = 0x8001, 0x0113, 0x0012
		clicked, balloonClicked, balloonDismissed = 0x0202, 0x0405, 0x0404
	)
	opened := false
	quit, define := user32.NewProc("PostQuitMessage"), user32.NewProc("DefWindowProcW")
	proc := windows.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch {
		case msg == wmTray && (lp&0xFFFF == clicked || lp&0xFFFF == balloonClicked):
			opened = true
			quit.Call(0)
			return 0
		case msg == wmTimer:
			quit.Call(0)
			return 0
		}
		r, _, _ := define.Call(hwnd, msg, wp, lp)
		return r
	})
	name, _ := windows.UTF16PtrFromString("TechSavageDriveToolkitHealth")
	var module windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &module)
	class := struct {
		size, style                        uint32
		proc                               uintptr
		classExtra, windowExtra            int32
		instance, icon, cursor, background uintptr
		menu, name                         *uint16
		small                              uintptr
	}{proc: proc, instance: uintptr(module), name: name}
	class.size = uint32(unsafe.Sizeof(class))
	if atom, _, _ := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return false
	}
	hwnd, _, _ := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, 0, uintptr(module), 0)
	if hwnd == 0 {
		return false
	}
	defer user32.NewProc("DestroyWindow").Call(hwnd)
	d := hhIconData{hwnd: hwnd, id: 1, flags: 1 | 2 | 4 | 0x10, callback: wmTray, infoFlags: 2}
	d.size = uint32(unsafe.Sizeof(d))
	d.icon, _, _ = user32.NewProc("LoadIconW").Call(uintptr(module), 1)
	put := func(to []uint16, s string) {
		u := utf16.Encode([]rune(s))
		if len(u) >= len(to) {
			u = append(u[:len(to)-2], '…')
		}
		copy(to, u)
	}
	put(d.tip[:], "Drive Toolkit: a drive got worse")
	put(d.title[:], "A drive got worse")
	put(d.info[:], text)
	if ok, _, _ := hhNotify.Call(0, uintptr(unsafe.Pointer(&d))); ok == 0 {
		return false
	}
	defer hhNotify.Call(2, uintptr(unsafe.Pointer(&d)))
	user32.NewProc("SetTimer").Call(hwnd, 1, 20*60*1000, 0)
	var msg [48]byte
	get, translate, dispatch := user32.NewProc("GetMessageW"), user32.NewProc("TranslateMessage"), user32.NewProc("DispatchMessageW")
	for {
		r, _, _ := get.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		translate.Call(uintptr(unsafe.Pointer(&msg[0])))
		dispatch.Call(uintptr(unsafe.Pointer(&msg[0])))
	}
	return opened
}
