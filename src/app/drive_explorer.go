//go:build drivetoolkit

package main

// Drive Toolkit in the right-click menu of Explorer (rule 1012). It is off
// until the person turns it on in Settings, and turning it off removes every
// entry again. An entry only opens a page of the window; it changes nothing.

import (
	"encoding/json"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

const (
	exSpaceArg    = "--space"
	exOrganizeArg = "--organize"
	exKeyBegin    = "DriveToolkit."
	exHandFresh   = 30 * time.Second
)

// exEntries are the entries, each with the kinds of things that show it.
var exEntries = []struct {
	Key, Name, Arg string
	Of             []string
}{
	{exKeyBegin + "Unlock", "What uses this?", ulPathArg, []string{"*", "Directory"}},
	{exKeyBegin + "Space", "Show what fills this folder", exSpaceArg, []string{"Directory", "Drive"}},
	{exKeyBegin + "Organize", "Organize this folder", exOrganizeArg, []string{"Directory"}},
}

// exCommand is what Explorer runs. It puts the path in the place of %1.
func exCommand(program, arg string) string { return `"` + program + `" ` + arg + ` "%1"` }

// exProgram is the program a command starts.
func exProgram(command string) string {
	if rest, quoted := strings.CutPrefix(command, `"`); quoted {
		program, _, _ := strings.Cut(rest, `"`)
		return program
	}
	return ""
}

// exAsk is a page to open and what it is to be about.
type exAsk struct {
	Arg  string `json:"arg"`
	Path string `json:"path"`
	At   int64  `json:"at,omitempty"`
}

func exFrom(args []string) exAsk {
	for i := 0; i+1 < len(args); i++ {
		if a := (exAsk{Arg: args[i], Path: args[i+1]}); a.tab() >= 0 && a.Path != "" {
			// Explorer gives a drive as "C:\", and \" stands for a quote.
			if strings.HasSuffix(a.Path, `"`) {
				a.Path = strings.TrimSuffix(a.Path, `"`) + `\`
			}
			return a
		}
	}
	return exAsk{}
}

func (a exAsk) tab() int {
	switch a.Arg {
	case ulPathArg:
		return mvTabUnlock
	case exSpaceArg:
		return mvTabSpace
	case exOrganizeArg:
		return mvTabFiles
	}
	return -1
}

// exHanded reads what another copy handed over. One that is not from just now
// was left behind and opens nothing.
func exHanded(raw []byte, now time.Time) (exAsk, bool) {
	var a exAsk
	if len(raw) > 128<<10 || json.Unmarshal(raw, &a) != nil {
		return a, false
	}
	age := now.Sub(time.Unix(a.At, 0))
	return a, a.tab() >= 0 && a.Path != "" && age < exHandFresh && age > -exHandFresh
}

// openAsked opens the page that an entry of Explorer's menu is about.
func (s *mvScreen) openAsked(a exAsk) {
	if s.shell.asking != nil || s.settling || a.tab() < 0 {
		return
	}
	switch a.Arg {
	case ulPathArg:
		s.unlock(a.Path)
	case exOrganizeArg:
		if s.files.st.changing() {
			s.tabs.Pick(mvTabFiles)
			s.shell.toast.Notice("Wait until the work on "+s.files.root+" is finished.", true)
			return
		}
		s.organize(s.files.do, a.Path)
	case exSpaceArg:
		h := &s.space
		if s.tab != mvTabSpace {
			s.tabs.Pick(mvTabSpace)
		}
		if h.clean.Cleaning {
			s.shell.toast.Notice("Wait until the clean-up is finished.", true)
		} else if h.loading {
			h.want = a.Path // once the drives are listed
		} else {
			s.showFolder(a.Path)
		}
	}
	s.render()
}

// explorerSettings is the part of Settings about the menu.
func (s *mvScreen) explorerSettings() []ui.Widget {
	h := s.shell
	if h.Menu == nil {
		return nil
	}
	on, program := h.Menu()
	var box *ui.Checkbox
	box = ui.NewCheckbox("Show Drive Toolkit when I right-click files, folders and drives", on, func(on bool) {
		if err := h.SetMenu(on); err != nil {
			h.toast.Notice("Explorer's menu could not be changed: "+err.Error(), true)
			on, _ = h.Menu()
			box.Checked = on
			s.Relay()
		}
	})
	about := `Adds "What uses this?", "Show what fills this folder" and "Organize this folder". On Windows 11 they are under Show more options. Turn this off before you delete the program.`
	if program != "" {
		about += " The entries now open " + program + "."
	}
	return []ui.Widget{ui.Text("Explorer", 13, ui.WeightSemibold, ui.ToneText), box, mvText(about, 12.5, ui.WeightNormal, ui.ToneMuted)}
}
