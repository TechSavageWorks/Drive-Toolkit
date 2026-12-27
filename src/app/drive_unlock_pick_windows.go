//go:build drivetoolkit

package main

import (
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// chooseFileWith is chooseFile of the shared code with more flags. It stands
// here so that the unlocker needs no change there (rule 1001).
func chooseFileWith(title, filter, initialDir string, more uint32) (string, bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, _, _ = procCoInitializeEx.Call(0, coinitApartmentThreaded)
	defer procCoUninitialize.Call()
	owner := findApplicationWindow()
	bringWindowToFront(owner)
	buffer := make([]uint16, 32768)
	filterUnits := utf16.Encode([]rune(filter))
	dialog := openFileNameW{
		owner:   owner,
		filter:  &filterUnits[0],
		file:    &buffer[0],
		maxFile: uint32(len(buffer)),
		title:   utf16Ptr(title),
		flags:   ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnHideReadOnly | ofnNoChangeDir | ofnDontAddToRecent | more,
	}
	dialog.structSize = uint32(unsafe.Sizeof(dialog))
	if initialDir != "" {
		dialog.initialDir = utf16Ptr(initialDir)
	}
	if result, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&dialog))); result == 0 {
		return "", false, nil
	}
	selected := strings.TrimSpace(syscall.UTF16ToString(buffer))
	return selected, selected != "", nil
}
