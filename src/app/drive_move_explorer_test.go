//go:build drivetoolkit

package main

import (
	"encoding/json"
	"errors"
	"strings"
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
	if p := exProgram(exCommand(`D:\My tools\x.exe`, exSpaceArg, "%1")); p != `D:\My tools\x.exe` {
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

// Every entry opens a page, stands once in its menu and passes on a path.
func TestMoveExplorerMenus(t *testing.T) {
	values, made := exValues(`D:\My tools\x.exe`)
	seen := map[string]bool{}
	commands := 0
	for _, v := range values {
		if key := v.Key + "|" + v.Name; seen[key] {
			t.Error("twice:", key)
		} else {
			seen[key] = true
		}
		if !strings.Contains(v.Key, `\shell\`+exMenuKey) {
			t.Error("not our own key:", v.Key)
		}
		if strings.HasPrefix(v.Key, `Directory\Background`) && v.Name == "MultiSelectModel" {
			t.Error("Explorer does not show it where nothing is selected:", v.Key)
		}
		if strings.HasSuffix(v.Key, `\command`) {
			commands++
		}
	}
	used, count := map[string]bool{}, 0
	for _, m := range exMenus {
		for _, e := range m.Entries {
			used[e.Arg] = true
			count++
			if _, ok := exPages[e.Arg]; !ok {
				t.Errorf("%s: %s opens nothing", m.Of, e.Name)
			}
		}
	}
	if commands != count || len(used) != len(exPages) {
		t.Error(commands, count, len(used), len(exPages))
	}
	if _, other := exValues(`D:\x.exe`); other == made {
		t.Error("another place has the same mark")
	}
}

// Each entry shows its page with what was clicked, and starts nothing.
func TestMoveWindowExplorerEntries(t *testing.T) {
	open := func(arg, path string, limited bool) (*mvFakeEngine, *mvUITest, *[]string) {
		e, asked := &mvFakeEngine{facts: ptTestFacts()}, &[]string{}
		return e, mvOpenWith(t, e, func(h *mvShell) {
			a := exAsk{Arg: arg, Path: path}
			h.Limited, h.Ask, h.First = limited, a, a.tab()+1
			h.Elevate = func(args ...string) error { *asked = args; return errors.New("You said no") }
		}), asked
	}
	letter := ""
	for _, d := range ptTestFacts().Disks {
		for _, p := range d.Parts {
			if p.Letter != "" && bkSourceBlock(ptTestFacts(), d) == "" {
				letter = p.Letter
			}
		}
	}
	for arg, do := range map[string]int{exSyncArg: flSyncTo, exMoveArg: flMove, exRenameArg: flRename, exTwinsArg: flTwins} {
		_, m, _ := open(arg, `D:\Photos`, true)
		if h := m.s.files; m.s.tab != mvTabFiles || h.do != do || h.root != `D:\Photos` {
			t.Fatal(arg, m.s.tab, h.do, h.root)
		}
	}
	_, m, _ := open(exLinkArg, `D:\Photos\a.jpg`, true)
	if k := m.s.files.links; k.way != flwMake || k.to != `D:\Photos\a.jpg` {
		t.Fatal(k)
	}
	_, m, _ = open(exSyncArg, `D:\Photos`, true)
	m.s.files.sync.to = `E:\Copy`
	m.s.openAsked(exAsk{Arg: exSyncArg, Path: `D:\Music`})
	if m.s.files.sync.to != "" {
		t.Fatal("the folder to copy into belongs to another one")
	}
	_, m, _ = open(exSpeedArg, letter+`:\`, true)
	m.until("the letters", func() bool { return len(m.s.speed.letters) > 0 })
	if h := m.s.speed; h.view != sdViewSpeed || h.letter != letter || h.st.Running {
		t.Fatal(h.view, h.letter)
	}

	_, m, _ = open(exBackupArg, letter+`:\`, false)
	m.until("the drive", func() bool { return m.s.facts != nil && !m.s.reading })
	d := m.s.facts.disk(m.s.backup.disk)
	if d == nil || m.s.backup.name.Value == "" || m.s.backup.st.Running {
		t.Fatal(m.s.backup.disk)
	}
	m.shot("15-menu-backup")
	_, m, _ = open(exHealthArg, letter+`:\`, false)
	m.until("the health", func() bool { return m.s.facts != nil && !m.s.reading })
	if m.s.aimed != d.Number+1 || m.s.aimCard == nil || m.s.speed.view != sdViewHealth {
		t.Fatal(m.s.aimed)
	}
	m.shot("15-menu-health")
	m.s.openAsked(exAsk{Arg: exPartsArg, Path: letter + `:\`}) // the drives are known now
	if _, p, ok := m.s.chosenPart(); !ok || p.Letter != letter {
		t.Fatal(p.Letter)
	}
	_, m, _ = open(exPartsArg, `Y:\`, false)
	m.until("the answer", func() bool { return strings.HasPrefix(m.s.say, "Y: is not one of these drives") })

	_, m, _ = open(exCleanArg, letter+`:\`, false)
	m.until("the clean-up", func() bool { return m.s.space.clean.Letter == letter })
	if m.s.space.view != spViewClean || m.s.space.clean.Cleaning {
		t.Fatal(m.s.space.view)
	}

	_, m, _ = open(exImageArg, `D:\Setup.iso`, false)
	m.until("the image", func() bool { return strings.HasPrefix(m.s.backup.news, "Setup.iso is open") })
	if m.s.backup.view != bkViewImages {
		t.Fatal(m.s.backup.view)
	}
	e, m, _ := open(exISOArg, `D:\Photos`, false)
	if h := m.s.backup; m.s.tab != mvTabBackup || !h.iso.open || h.iso.disc || h.iso.folder != `D:\Photos` || h.iso.title.Value != "Photos" || len(e.saves) > 0 {
		t.Fatalf("%+v", h.iso)
	}
	m.s.openAsked(exAsk{Arg: exImageArg, Path: `D:\Setup.iso`}) // the form makes room for it
	m.until("the image", func() bool { return strings.HasPrefix(m.s.backup.news, "Setup.iso is open") })
	m.shows("Setup.iso is open")
	_, m, _ = open(exRestoreArg, `D:\PC.vhdx`, false)
	m.until("the backup", func() bool { return !m.s.backup.opening })
	if h := m.s.backup; h.view != bkViewRestore || h.file != `D:\PC.vhdx` || h.st.Running {
		t.Fatal(h.view, h.file)
	}

	// Without administrator rights nothing is tried, and the copy that has
	// them is told what was asked for.
	for arg, page := range exPages {
		if !page.Admin {
			continue
		}
		e, m, asked := open(arg, `D:\x.iso`, true)
		if m.s.tab != page.Tab || e.ScanStatus().Running || m.s.reading {
			t.Fatal(arg, m.s.tab)
		}
		m.s.elevate()
		m.until("the question", func() bool { return !m.s.shell.asked })
		if a := exFrom(*asked); a.Arg != arg || a.Path != `D:\x.iso` {
			t.Errorf("%s: %v", arg, *asked)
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
