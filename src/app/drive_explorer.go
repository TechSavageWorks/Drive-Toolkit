//go:build drivetoolkit

package main

// Drive Toolkit in the right-click menu of Explorer (rules 1012 and 1022). It
// is off until the person turns it on in Settings, and turning it off removes
// every entry again. An entry only opens a page of the window about the thing
// that was clicked; it changes nothing on a drive.

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

const (
	exSpaceArg    = "--space"
	exCleanArg    = "--clean"
	exOrganizeArg = "--organize"
	exSyncArg     = "--sync"
	exMoveArg     = "--move-folder"
	exRenameArg   = "--rename"
	exTwinsArg    = "--duplicates"
	exLinkArg     = "--link"
	exHealthArg   = "--health"
	exSpeedArg    = "--speed"
	exPartsArg    = "--partitions"
	exBackupArg   = "--backup"
	exImageArg    = "--open-image"
	exRestoreArg  = "--restore"
	exISOArg      = "--make-iso"

	exKeyBegin  = "DriveToolkit."
	exMenuKey   = exKeyBegin + "Menu"
	exMadeValue = "Made" // which entries a version wrote
	exInside    = "%V"   // the path of the open folder itself
	exHandFresh = 30 * time.Second
)

type exPage struct {
	Tab   int
	Admin bool // Windows is asked for the rights before the window opens
	Open  func(s *mvScreen, path string)
}

// exPages are the pages an entry can open.
var exPages map[string]exPage

func init() { // these functions look at the list themselves
	files := func(do int) func(*mvScreen, string) {
		return func(s *mvScreen, path string) { s.askedFiles(do, path) }
	}
	exPages = map[string]exPage{
		ulPathArg:     {mvTabUnlock, false, (*mvScreen).unlock},
		exSpaceArg:    {mvTabSpace, false, (*mvScreen).askedSpace},
		exCleanArg:    {mvTabSpace, true, (*mvScreen).askedClean},
		exOrganizeArg: {mvTabFiles, false, func(s *mvScreen, path string) { s.askedFiles(s.files.do, path) }},
		exSyncArg:     {mvTabFiles, false, files(flSyncTo)},
		exMoveArg:     {mvTabFiles, false, files(flMove)},
		exRenameArg:   {mvTabFiles, false, files(flRename)},
		exTwinsArg:    {mvTabFiles, false, files(flTwins)},
		exLinkArg:     {mvTabFiles, false, (*mvScreen).askedLink},
		exHealthArg:   {mvTabHealth, true, (*mvScreen).askedDrive},
		exSpeedArg:    {mvTabHealth, false, (*mvScreen).askedSpeed},
		exPartsArg:    {mvTabParts, true, (*mvScreen).askedDrive},
		exBackupArg:   {mvTabBackup, true, (*mvScreen).askedDrive},
		exImageArg:    {mvTabBackup, true, (*mvScreen).askedImage},
		exRestoreArg:  {mvTabBackup, true, (*mvScreen).askedRestore},
		exISOArg:      {mvTabBackup, true, (*mvScreen).isoFrom},
	}
}

type exEntry struct {
	Name, Arg string
	Line      bool // a line above it
}

var (
	exOfFile = []exEntry{{"What uses this?", ulPathArg, false}, {"Create a link to it…", exLinkArg, false}}
	// Inside the open folder there is no single thing to move or to link.
	exOfInside = []exEntry{{"Show what fills this folder", exSpaceArg, false}, {"Organize this folder", exOrganizeArg, false},
		{"Copy or sync this folder…", exSyncArg, true}, {"Rename files in it…", exRenameArg, false}, {"Find duplicates in it", exTwinsArg, false},
		{"Make an ISO file…", exISOArg, true}}
	exOfFolder = append(exOfInside[:len(exOfInside):len(exOfInside)], exEntry{"Move it to another place…", exMoveArg, false},
		exEntry{"What uses this?", ulPathArg, true}, exEntry{"Create a link to it…", exLinkArg, false})
	exOfDrive = []exEntry{{"Show what fills this drive", exSpaceArg, false}, {"Clean up this drive…", exCleanArg, false},
		{"Check its health", exHealthArg, true}, {"Test its speed…", exSpeedArg, false},
		{"Back up this drive…", exBackupArg, true}, {"Change its partitions…", exPartsArg, false}}
	exOfImage  = []exEntry{{"Open as a drive", exImageArg, false}, {"What uses this?", ulPathArg, true}, {"Create a link to it…", exLinkArg, false}}
	exOfBackup = append([]exEntry{exOfImage[0], {"Restore or check this backup…", exRestoreArg, false}}, exOfImage[1:]...)
)

// exMenus are the kinds of things with a menu, and what stands in it. A kind
// of file with a menu of its own shows that one instead of the one of "*".
var exMenus = []struct {
	Of      string // below Software\Classes
	Path    string // what Explorer puts the path in the place of
	Entries []exEntry
}{
	{"*", "%1", exOfFile},
	{"Directory", "%1", exOfFolder},
	{`Directory\Background`, exInside, exOfInside},
	{"Drive", "%1", exOfDrive},
	{`SystemFileAssociations\.iso`, "%1", exOfImage},
	{`SystemFileAssociations\.vhd`, "%1", exOfImage},
	{`SystemFileAssociations\.vhdx`, "%1", exOfBackup},
}

// exOld are the keys of versions up to 0.9.2, which had no menu of their own.
var exOld = []string{`*\shell\DriveToolkit.Unlock`, `Directory\shell\DriveToolkit.Unlock`, `Directory\shell\DriveToolkit.Space`,
	`Drive\shell\DriveToolkit.Space`, `Directory\shell\DriveToolkit.Organize`}

// exCommand is what Explorer runs.
func exCommand(program, arg, path string) string {
	return `"` + program + `" ` + arg + ` "` + path + `"`
}

// exValue is a value in the registry: a text, or a number for the flags.
type exValue struct {
	Key, Name, Text string
	Flags           uint32
}

// exValues is everything that is written, below Software\Classes. The text
// says which entries these are, so that a later version can tell.
func exValues(program string) (all []exValue, made string) {
	icon := `"` + program + `",0`
	for _, m := range exMenus {
		top := m.Of + `\shell\` + exMenuKey
		// In the empty space of a folder nothing is selected, and Explorer
		// leaves out what wants exactly one thing.
		single := func(key string) {
			if m.Path != exInside {
				all = append(all, exValue{Key: key, Name: "MultiSelectModel", Text: "Single"})
			}
		}
		all = append(all, exValue{Key: top, Name: "MUIVerb", Text: mvAppName}, exValue{Key: top, Name: "Icon", Text: icon},
			exValue{Key: top, Name: "SubCommands"}) // empty: they stand below this key
		single(top)
		for i, e := range m.Entries {
			at := fmt.Sprintf(`%s\shell\%02d%s`, top, i+1, strings.TrimLeft(e.Arg, "-")) // Explorer sorts by it
			all = append(all, exValue{Key: at, Name: "MUIVerb", Text: e.Name})
			single(at)
			if exPages[e.Arg].Admin {
				all = append(all, exValue{Key: at, Name: "HasLUAShield"})
			}
			if e.Line {
				all = append(all, exValue{Key: at, Name: "CommandFlags", Flags: 0x20})
			}
			all = append(all, exValue{Key: at + `\command`, Text: exCommand(program, e.Arg, m.Path)})
		}
	}
	return all, fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(fmt.Sprint(all))))
}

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
	if p, ok := exPages[a.Arg]; ok {
		return p.Tab
	}
	return -1
}

func (a exAsk) needsAdmin() bool { return exPages[a.Arg].Admin }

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
	s.shell.waits = exAsk{}
	if s.tab != a.tab() {
		s.tabs.Pick(a.tab())
	}
	if a.needsAdmin() && s.shell.Limited {
		s.shell.waits = a // the copy with the rights goes on with it
		switch a.Arg {
		case exCleanArg:
			s.space.view = spViewClean
		case exHealthArg:
			s.speed.view = sdViewHealth
		}
	} else {
		exPages[a.Arg].Open(s, a.Path)
	}
	s.render()
	s.toAim()
}

// mark notes the card of the drive that was asked for.
func (s *mvScreen) mark(d mvDisk, card *ui.Box) {
	if s.aimed == d.Number+1 {
		s.aimCard = card
	}
}

// toAim scrolls once to the drive that was asked for.
func (s *mvScreen) toAim() {
	if c := s.aimCard; s.aimNew && c != nil {
		s.aimNew = false
		top := c.Bounds.Y - s.content.Bounds.Y
		s.scroll.ScrollTo(s.Ctx(), top-14, top+c.Bounds.H+14)
		s.Relay()
	}
}

// letBusy says that something has to end first.
func (s *mvScreen) letBusy(busy bool, what string) bool {
	if busy {
		s.shell.toast.Notice("Wait until "+what+" is finished.", true)
	}
	return busy
}

func exLetter(path string) string {
	if len(path) >= 2 && path[1] == ':' {
		return strings.ToUpper(path[:1])
	}
	return ""
}

func (s *mvScreen) askedSpace(path string) {
	h := &s.space
	if s.letBusy(h.clean.Cleaning, "the clean-up") {
		return
	}
	if h.wantClean = false; h.loading {
		h.want = path // once the drives are listed
	} else {
		s.showFolder(path)
	}
}

func (s *mvScreen) askedClean(path string) {
	h := &s.space
	if s.letBusy(s.busy(), "the work that is running") {
		return
	}
	if h.loading {
		h.want, h.wantClean = path, true
		return
	}
	h.view = spViewClean
	if letter := exLetter(path); letter != "" {
		s.pickVolume(letter)
		s.measure()
	}
}

func (s *mvScreen) askedFiles(do int, path string) {
	h := &s.files
	if s.letBusy(h.st.changing(), "the work on "+h.root) {
		return
	}
	if !strings.EqualFold(h.root, path) {
		h.dest, h.sync.to = "", "" // they were about another folder
	}
	s.organize(do, path)
}

func (s *mvScreen) askedLink(path string) {
	if !s.letBusy(s.files.st.changing(), "the work on "+s.files.root) {
		s.linkTo(path)
	}
}

func (s *mvScreen) askedSpeed(path string) {
	h := &s.speed
	if s.letBusy(h.st.Running, "the test") {
		return
	}
	if letter := exLetter(path); letter != "" {
		h.letter = letter
	}
	s.pickView(sdViewSpeed)
}

// askedDrive shows a drive on a page that needs the list of all drives. The
// press on the entry is the press that rule 461 asks for.
func (s *mvScreen) askedDrive(path string) {
	if s.letBusy(s.busy(), "the work that is running") {
		return
	}
	switch s.tab {
	case mvTabBackup:
		s.backup.view, s.backup.ended = bkViewSave, false
	case mvTabHealth:
		s.speed.view = sdViewHealth
	case mvTabParts:
		s.lost.on, s.shift.guid, s.part.do = false, "", ptPick
	}
	s.aim = exLetter(path)
	if s.reading {
		return // it is taken up when the drives are read
	}
	if s.facts == nil || !s.takeAim() {
		s.aim = exLetter(path)
		s.read()
	}
}

// takeAim picks the drive that was asked for, once the drives are known.
func (s *mvScreen) takeAim() bool {
	letter := s.aim
	if s.aim = ""; letter == "" || s.facts == nil {
		return false
	}
	for _, d := range s.facts.Disks {
		for _, p := range d.Parts {
			if p.Letter != letter {
				continue
			}
			s.aimed, s.aimCard, s.aimNew = d.Number+1, nil, true
			switch s.tab {
			case mvTabBackup:
				s.backup.disk = -1
				if bkSourceBlock(*s.facts, d) == "" {
					s.pickSource(d)
				}
			case mvTabParts:
				s.part.disk, s.part.at, s.part.st = d.Number, p.Offset, ptStatus{}
			}
			return true
		}
	}
	return false
}

func (s *mvScreen) askedImage(path string) {
	if s.letBusy(s.busy(), "the work that is running") {
		return
	}
	h := &s.backup
	h.view, h.making, h.iso.open, h.ended = bkViewImages, false, false, false
	s.openImageFile(path, false)
}

func (s *mvScreen) askedRestore(path string) {
	if s.letBusy(s.busy(), "the work that is running") {
		return
	}
	s.backup.view, s.backup.ended = bkViewRestore, false
	s.loadBackup(path)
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
	about := `Adds a menu "Drive Toolkit" with the tools that fit: for files, folders, drives, and disk images such as ISO and VHDX. On Windows 11 it is under Show more options. Turn this off before you delete the program.`
	if program != "" {
		about += " The entries now open " + program + "."
	}
	return []ui.Widget{ui.Text("Explorer", 13, ui.WeightSemibold, ui.ToneText), box, mvText(about, 12.5, ui.WeightNormal, ui.ToneMuted)}
}
