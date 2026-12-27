//go:build drivetoolkit

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The entries are kept for this Windows account only.
const exClasses = `Software\Classes`

func exMissing(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)
}

// exRead gives the program that the entries under a key start.
func exRead(classes string) (on bool, program string) {
	for _, e := range exEntries {
		for _, of := range e.Of {
			k, err := registry.OpenKey(registry.CURRENT_USER, classes+`\`+of+`\shell\`+e.Key+`\command`, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			command, _, _ := k.GetStringValue("")
			k.Close()
			if on = true; program == "" {
				program = exProgram(command)
			}
		}
	}
	return on, program
}

func exWrite(classes, program string) error {
	for _, e := range exEntries {
		for _, of := range e.Of {
			at := classes + `\` + of + `\shell\` + e.Key
			for _, v := range [][3]string{{"", "MUIVerb", e.Name}, {"", "Icon", `"` + program + `",0`}, {"", "MultiSelectModel", "Single"}, {`\command`, "", exCommand(program, e.Arg)}} {
				k, _, err := registry.CreateKey(registry.CURRENT_USER, at+v[0], registry.SET_VALUE)
				if err != nil {
					return err
				}
				err = k.SetStringValue(v[1], v[2])
				k.Close()
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// exRemove takes away exactly the keys that exWrite makes.
func exRemove(classes string) error {
	var first error
	for _, e := range exEntries {
		for _, of := range e.Of {
			at := classes + `\` + of + `\shell\` + e.Key
			for _, key := range []string{at + `\command`, at} {
				if err := registry.DeleteKey(registry.CURRENT_USER, key); err != nil && !exMissing(err) && first == nil {
					first = err
				}
			}
		}
	}
	return first
}

func exTell() { // Explorer reads its menus again
	const changed = 0x08000000
	windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(changed, 0, 0, 0)
}

// exMenu says whether the entries are there, and the program they start when
// it is another one than this.
func exMenu() (bool, string) {
	on, program := exRead(exClasses)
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

// exFollow corrects the entries after the program was moved. While the program
// they start is still there, they stay as they are.
func exFollow() {
	if on, program := exMenu(); on && program != "" {
		if _, err := os.Stat(program); errors.Is(err, os.ErrNotExist) {
			_ = exSetMenu(true)
		}
	}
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
	a.At = time.Now().Unix()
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
