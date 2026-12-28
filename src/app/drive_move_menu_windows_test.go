//go:build drivetoolkit

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const exEchoTo = "DRIVE_TOOLKIT_MENU_ECHO"

// In place of the program, this file writes down what Explorer gave it.
func init() {
	if file := os.Getenv(exEchoTo); file != "" && len(os.Args) == 3 && exPages != nil && exFrom(os.Args[1:]).tab() >= 0 {
		raw, _ := json.Marshal(os.Args[1:])
		_ = os.WriteFile(file+".tmp", raw, 0600)
		_ = os.Rename(file+".tmp", file)
		os.Exit(0)
	}
}

type exMenuCOM struct{ at unsafe.Pointer }

func (c exMenuCOM) call(method int, args ...uintptr) uintptr {
	table := *(*unsafe.Pointer)(c.at)
	fn := *(*uintptr)(unsafe.Add(table, uintptr(method)*unsafe.Sizeof(uintptr(0))))
	code, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(c.at)}, args...)...)
	return code & 0xffffffff
}

type exShown struct {
	name, below string
	id          uint32
}

// TestMoveExplorerForReal turns the menu on, asks Windows for the right-click
// menu of real files, folders and a drive, and presses every entry.
func TestMoveExplorerForReal(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_SPACE") == "" {
		t.Skip("DRIVE_TOOLKIT_SPACE is not set")
	}
	if on, _, _ := exRead(exClasses); on {
		t.Skip("the menu is in use here")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	shell, user, ole := windows.NewLazySystemDLL("shell32.dll"), windows.NewLazySystemDLL("user32.dll"), windows.NewLazySystemDLL("ole32.dll")
	ole.NewProc("OleInitialize").Call(0)
	defer ole.NewProc("OleUninitialize").Call()
	folder := filepath.Join(t.TempDir(), "My files & 100% more")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a b.txt", "Setup.iso", "Old.vhd", "PC.vhdx"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	echo := filepath.Join(t.TempDir(), "echo.json")
	t.Setenv(exEchoTo, echo)
	defer exSetMenu(false)
	if err := exSetMenu(true); err != nil { // this test program takes the place of the app
		t.Fatal(err)
	}
	folderID := windows.GUID{Data1: 0x000214E6, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	menuID := windows.GUID{Data1: 0x000214E4, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	menu2ID := windows.GUID{Data1: 0x000214F4, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	name := func(menu uintptr, i int) string {
		var text [256]uint16
		user.NewProc("GetMenuStringW").Call(menu, uintptr(i), uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), 0x400)
		return strings.ReplaceAll(windows.UTF16ToString(text[:]), "&", "")
	}
	// ask gives what stands under "Drive Toolkit", and how to press it.
	ask := func(path string, inside bool) (shown []exShown, press func(uint32) uintptr) {
		var pidl, child, parent, menu, menu2 unsafe.Pointer
		at, _ := windows.UTF16PtrFromString(path)
		if code, _, _ := shell.NewProc("SHParseDisplayName").Call(uintptr(unsafe.Pointer(at)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0); code != 0 {
			t.Fatalf("%s: %x", path, code)
		}
		if inside {
			if code, _, _ := shell.NewProc("SHBindToObject").Call(0, uintptr(pidl), 0, uintptr(unsafe.Pointer(&folderID)), uintptr(unsafe.Pointer(&parent))); code != 0 {
				t.Fatalf("%s: %x", path, code)
			}
			if code := (exMenuCOM{parent}).call(8, 0, uintptr(unsafe.Pointer(&menuID)), uintptr(unsafe.Pointer(&menu))); code != 0 {
				t.Fatalf("%s: %x", path, code)
			}
		} else {
			if code, _, _ := shell.NewProc("SHBindToParent").Call(uintptr(pidl), uintptr(unsafe.Pointer(&folderID)), uintptr(unsafe.Pointer(&parent)), uintptr(unsafe.Pointer(&child))); code != 0 {
				t.Fatalf("%s: %x", path, code)
			}
			if code := (exMenuCOM{parent}).call(10, 0, 1, uintptr(unsafe.Pointer(&child)), uintptr(unsafe.Pointer(&menuID)), 0, uintptr(unsafe.Pointer(&menu))); code != 0 {
				t.Fatalf("%s: %x", path, code)
			}
		}
		com := exMenuCOM{menu}
		popup, _, _ := user.NewProc("CreatePopupMenu").Call()
		if code := com.call(3, popup, 0, 1, 0x7fff, 0); code>>31 != 0 {
			t.Fatalf("%s: %x", path, code)
		}
		if com.call(0, uintptr(unsafe.Pointer(&menu2ID)), uintptr(unsafe.Pointer(&menu2))) != 0 {
			t.Fatal("no menu with a second level")
		}
		count, _, _ := user.NewProc("GetMenuItemCount").Call(popup)
		usual, _, _ := user.NewProc("GetMenuDefaultItem").Call(popup, 1, 0)
		found := 0
		for i := 0; i < int(int32(count)); i++ {
			if name(popup, i) != mvAppName {
				continue
			}
			found++
			if int(int32(usual)) == i {
				t.Errorf("%s: a double-click would open Drive Toolkit", path)
			}
			below, _, _ := user.NewProc("GetSubMenu").Call(popup, uintptr(i))
			if below == 0 {
				t.Fatalf("%s: the entry has no menu", path)
			}
			(exMenuCOM{menu2}).call(6, 0x117, below, uintptr(i)) // it is filled when it opens
			n, _, _ := user.NewProc("GetMenuItemCount").Call(below)
			line := false
			for j := 0; j < int(int32(n)); j++ {
				id, _, _ := user.NewProc("GetMenuItemID").Call(below, uintptr(j))
				if text := name(below, j); text == "" {
					line = true
				} else {
					shown = append(shown, exShown{name: text, below: map[bool]string{true: "line"}[line], id: uint32(id)})
					line = false
				}
			}
		}
		if found != 1 {
			t.Errorf("%s: Drive Toolkit stands %d times in the menu", path, found)
		}
		return shown, func(id uint32) uintptr {
			var info struct {
				size, mask        uint32
				window            uintptr
				verb, args, place uintptr
				show              int32
				hot               uint32
				icon              uintptr
			}
			info.size, info.mask, info.verb, info.show = uint32(unsafe.Sizeof(info)), 0x400, uintptr(id-1), 1 // no question of its own
			return com.call(4, uintptr(unsafe.Pointer(&info)))
		}
	}
	for _, c := range []struct {
		path   string
		inside bool
		want   []exEntry
	}{
		{filepath.Join(folder, "a b.txt"), false, exOfFile},
		{folder, false, exOfFolder},
		{folder, true, exOfInside},
		{`C:\`, false, exOfDrive},
		{filepath.Join(folder, "Setup.iso"), false, exOfImage},
		{filepath.Join(folder, "Old.vhd"), false, exOfImage},
		{filepath.Join(folder, "PC.vhdx"), false, exOfBackup},
	} {
		shown, press := ask(c.path, c.inside)
		t.Logf("%s (inside %v): %+v", c.path, c.inside, shown)
		if len(shown) != len(c.want) {
			t.Errorf("%s: %d entries, not %d", c.path, len(shown), len(c.want))
			continue
		}
		for i, e := range c.want {
			if shown[i].name != e.Name || (shown[i].below != "") != e.Line {
				t.Errorf("%s: %+v in the place of %+v", c.path, shown[i], e)
			}
			_ = os.Remove(echo)
			if code := press(shown[i].id); code != 0 {
				t.Errorf("%s, %s: %x", c.path, e.Name, code)
				continue
			}
			var args []string
			for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
				if raw, err := os.ReadFile(echo); err == nil && json.Unmarshal(raw, &args) == nil {
					break
				}
			}
			if a := exFrom(args); a.Arg != e.Arg || !strings.EqualFold(a.Path, c.path) {
				t.Errorf("%s, %s started %q", c.path, e.Name, args)
			}
		}
	}
	if err := exSetMenu(false); err != nil {
		t.Fatal(err)
	}
	if on, _, _ := exRead(exClasses); on {
		t.Error("the menu is still there")
	}
}

func TestMoveMenuKeepForPicture(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_MENU_KEEP") != "" {
		here, _ := os.Executable()
		t.Log(exWrite(exClasses, filepath.Join(filepath.Dir(here), "Drive-Toolkit.exe")))
		exTell()
	}
}
