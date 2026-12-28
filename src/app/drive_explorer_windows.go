//go:build drivetoolkit

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The entries are kept for this Windows account only.
const exClasses = `Software\Classes`

func exMissing(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)
}

// exRead gives the program that the entries start, and which entries they are.
func exRead(classes string) (on bool, program, made string) {
	read := func(key, name string) (string, bool) {
		k, err := registry.OpenKey(registry.CURRENT_USER, classes+`\`+key, registry.QUERY_VALUE)
		if err != nil {
			return "", false
		}
		defer k.Close()
		text, _, _ := k.GetStringValue(name)
		return text, true
	}
	for _, m := range exMenus {
		top := m.Of + `\shell\` + exMenuKey
		icon, is := read(top, "Icon")
		if !is {
			continue
		}
		on = true
		if program == "" {
			program = exProgram(icon)
		}
		if made == "" {
			made, _ = read(top, exMadeValue)
		}
	}
	for _, old := range exOld {
		if command, is := read(old+`\command`, ""); is {
			if on = true; program == "" {
				program = exProgram(command)
			}
		}
	}
	return on, program, made
}

func exWrite(classes, program string) error {
	if err := exRemove(classes); err != nil {
		return err
	}
	values, made := exValues(program)
	for _, m := range exMenus {
		// Last, so that a write that was cut short is made good at the next start.
		values = append(values, exValue{Key: m.Of + `\shell\` + exMenuKey, Name: exMadeValue, Text: made})
	}
	for _, v := range values {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, classes+`\`+v.Key, registry.SET_VALUE)
		if err != nil {
			return err
		}
		if v.Flags != 0 {
			err = k.SetDWordValue(v.Name, v.Flags)
		} else {
			err = k.SetStringValue(v.Name, v.Text)
		}
		k.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// exRemove takes away the keys of our own names and what is below them.
func exRemove(classes string) error {
	var first error
	drop := func(key string) {
		if err := exDrop(classes + `\` + key); err != nil && !exMissing(err) && first == nil {
			first = err
		}
	}
	for _, m := range exMenus {
		drop(m.Of + `\shell\` + exMenuKey)
	}
	for _, old := range exOld {
		drop(old)
	}
	return first
}

func exDrop(key string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return err
	}
	names, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := exDrop(key + `\` + n); err != nil {
			return err
		}
	}
	return registry.DeleteKey(registry.CURRENT_USER, key)
}

func exTell() { // Explorer reads its menus again
	const changed = 0x08000000
	windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(changed, 0, 0, 0)
}

// exMenu says whether the entries are there, and the program they start when
// it is another one than this.
func exMenu() (bool, string) {
	on, program, _ := exRead(exClasses)
	if here, err := os.Executable(); err == nil && strings.EqualFold(here, program) {
		program = ""
	}
	return on, program
}

func exSetMenu(on bool) error {
	defer exTell()
	if !on {
		return exRemove(exClasses)
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	if err := exWrite(exClasses, program); err != nil {
		_ = exRemove(exClasses)
		return err
	}
	return nil
}

// exFollow corrects the entries after the program was moved, and brings them up
// to date after an update. While they start another copy that is still there,
// they stay as they are.
func exFollow() {
	here, err := os.Executable()
	on, program, made := exRead(exClasses)
	if err != nil || !on {
		return
	}
	stale := false
	if strings.EqualFold(here, program) {
		_, now := exValues(here)
		stale = made != now
	} else {
		_, gone := os.Stat(program)
		stale = errors.Is(gone, os.ErrNotExist)
	}
	if stale {
		_ = exSetMenu(true)
	}
}

// exOnServer gives the place on the server for a path on a network drive: the
// copy with administrator rights does not have the letters of those drives.
func exOnServer(path string) string {
	if len(path) < 3 || path[1] != ':' {
		return path
	}
	device, err := windows.UTF16PtrFromString(path[:2])
	if err != nil {
		return path
	}
	var name [1024]uint16
	size := uint32(len(name))
	code, _, _ := windows.NewLazySystemDLL("mpr.dll").NewProc("WNetGetConnectionW").Call(uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&size)))
	if code != 0 {
		return path
	}
	return strings.TrimRight(windows.UTF16ToString(name[:]), `\`) + path[2:]
}

func exHandFile() string {
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return ""
	}
	return filepath.Join(base, updateDataFolder, "Settings", "open.json")
}

// exHandOver leaves what this copy was asked for to the one that is open.
func exHandOver(a exAsk) {
	file := exHandFile()
	if a.tab() < 0 || file == "" {
		return
	}
	if a.At = time.Now().Unix(); a.needsAdmin() {
		a.Path = exOnServer(a.Path)
	}
	raw, _ := json.Marshal(a)
	if temp := file + ".tmp"; os.WriteFile(temp, raw, 0600) == nil {
		_ = os.Rename(temp, file)
	}
}

// exListen opens what other copies hand over, until the window closes.
func exListen(end <-chan struct{}, open func(exAsk)) {
	file := exHandFile()
	if file == "" {
		return
	}
	for {
		select {
		case <-end:
			return
		case <-time.After(500 * time.Millisecond):
		}
		if i, err := os.Lstat(file); err != nil || !i.Mode().IsRegular() || i.Size() > 128<<10 {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil || os.Remove(file) != nil {
			continue
		}
		if a, ok := exHanded(raw, time.Now()); ok {
			open(a)
		}
	}
}
