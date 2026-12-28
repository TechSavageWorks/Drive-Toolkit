//go:build drivetoolkit

package main

import (
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The entries are written to a key of the test's own, read and removed, and
// Windows splits their commands the way the program expects.
func TestMoveExplorerKeys(t *testing.T) {
	const classes = `Software\DriveToolkitTest`
	clean := func() {
		_ = exDrop(classes)
	}
	clean()
	defer clean()
	if on, _, _ := exRead(classes); on {
		t.Fatal("on before it was turned on")
	}
	program := `D:\My tools\Drive Toolkit.exe`
	for _, old := range exOld { // what 0.9.2 wrote
		k, _, err := registry.CreateKey(registry.CURRENT_USER, classes+`\`+old+`\command`, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		_ = k.SetStringValue("", exCommand(program, exSpaceArg, "%1"))
		k.Close()
	}
	if on, at, made := exRead(classes); !on || at != program || made != "" {
		t.Fatal("the entries of 0.9.2:", on, at, made)
	}
	if err := exWrite(classes, program); err != nil {
		t.Fatal(err)
	}
	other, _, err := registry.CreateKey(registry.CURRENT_USER, classes+`\Directory\shell\Other`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	other.Close()
	_, want := exValues(program)
	if on, at, made := exRead(classes); !on || at != program || made != want {
		t.Fatal(on, at, made)
	}
	if err := exRemove(classes); err != nil {
		t.Fatal(err)
	}
	if on, _, _ := exRead(classes); on {
		t.Fatal("still on")
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, classes+`\Directory\shell`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		t.Fatal(err)
	}
	names, _ := k.ReadSubKeyNames(-1)
	k.Close()
	if len(names) != 1 || names[0] != "Other" {
		t.Fatal(names)
	}
	if err := exRemove(classes); err != nil {
		t.Fatal("removing nothing:", err)
	}
	for _, old := range exOld {
		if k, err := registry.OpenKey(registry.CURRENT_USER, classes+`\`+old, registry.QUERY_VALUE); err == nil {
			k.Close()
			t.Error("left behind:", old)
		}
	}
	for _, path := range []string{`C:\`, `D:\My files\100% & more`, `C:\a.txt`} {
		args, err := windows.DecomposeCommandLine(`"` + program + `" ` + exSpaceArg + ` "` + path + `"`)
		if err != nil {
			t.Fatal(err)
		}
		if a := exFrom(args[1:]); a.Path != path || a.tab() != mvTabSpace {
			t.Errorf("%s: %+v", path, a)
		}
	}
}
