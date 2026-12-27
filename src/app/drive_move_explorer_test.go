//go:build drivetoolkit

package main

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

func TestMoveExplorerAsks(t *testing.T) {
	for _, c := range []struct {
		args []string
		want exAsk
	}{
		{[]string{ulPathArg, `D:\A b\c.txt`}, exAsk{Arg: ulPathArg, Path: `D:\A b\c.txt`}},
		{[]string{mvTabArg, "3", exOrganizeArg, `D:\A`}, exAsk{Arg: exOrganizeArg, Path: `D:\A`}},
		{[]string{exSpaceArg, `C:"`}, exAsk{Arg: exSpaceArg, Path: `C:\`}},
		{[]string{exSpaceArg}, exAsk{}},
		{nil, exAsk{}},
	} {
		if got := exFrom(c.args); got != c.want {
			t.Errorf("%v: %+v", c.args, got)
		}
	}
	if p := exProgram(exCommand(`D:\My tools\x.exe`, exSpaceArg)); p != `D:\My tools\x.exe` {
		t.Error(p)
	}
	raw := func(a exAsk) []byte { b, _ := json.Marshal(a); return b }
	now := time.Now()
	if _, ok := exHanded(raw(exAsk{exSpaceArg, `C:\`, now.Unix()}), now); !ok {
		t.Error("a fresh one")
	}
	for _, bad := range [][]byte{raw(exAsk{exSpaceArg, `C:\`, now.Unix() - 60}), raw(exAsk{"--download-update", "x", now.Unix()}), raw(exAsk{exSpaceArg, "", now.Unix()}), []byte("x")} {
		if _, ok := exHanded(bad, now); ok {
			t.Errorf("%s opens something", bad)
		}
	}
}

func TestMoveWindowExplorer(t *testing.T) {
	on, broken := false, false
	open := func(a exAsk) (*mvFakeEngine, *mvUITest) {
		e := &mvFakeEngine{facts: ptTestFacts()}
		return e, mvOpenWith(t, e, func(h *mvShell) {
			h.Limited, h.Ask, h.First = true, a, a.tab()+1
			h.Menu = func() (bool, string) { return on, "" }
			h.SetMenu = func(now bool) error {
				if broken {
					return errors.New("Access is denied.")
				}
				on = now
				return nil
			}
		})
	}
	e, m := open(exAsk{Arg: exSpaceArg, Path: `D:\Photos`})
	m.until("the folder", func() bool { return m.s.space.letter == `D:\Photos` && e.ScanStatus().Running })
	m.s.openAsked(exAsk{Arg: exSpaceArg, Path: `D:\Other`}) // from a second copy
	if m.s.space.letter != `D:\Other` {
		t.Fatal(m.s.space.letter)
	}
	m.s.openAsked(exAsk{Arg: exOrganizeArg, Path: `D:\Photos`})
	if m.s.tab != mvTabFiles || m.s.files.root != `D:\Photos` {
		t.Fatal(m.s.tab, m.s.files.root)
	}
	m.s.openAsked(exAsk{Arg: ulPathArg, Path: `D:\Photos\a.jpg`})
	if m.s.tab != mvTabUnlock || m.s.lock.path != `D:\Photos\a.jpg` {
		t.Fatal(m.s.tab, m.s.lock.path)
	}
	_, m = open(exAsk{Arg: exOrganizeArg, Path: `D:\Music`})
	if m.s.tab != mvTabFiles || m.s.files.root != `D:\Music` {
		t.Fatal(m.s.tab, m.s.files.root)
	}

	m.s.openSettings()
	m.shot("14-settings")
	box := func() (found *ui.Checkbox) {
		for _, w := range m.s.explorerSettings() {
			if b, ok := w.(*ui.Checkbox); ok {
				found = b
			}
		}
		return found
	}
	b := box()
	if b.Checked {
		t.Fatal("on before it was turned on")
	}
	b.OnChange(true)
	if !on || !box().Checked {
		t.Fatal("not turned on")
	}
	broken = true
	b = box()
	b.Checked = false
	b.OnChange(false)
	if !b.Checked {
		t.Fatal("it looks off, and the entries are still there")
	}
}
