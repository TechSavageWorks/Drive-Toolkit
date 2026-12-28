//go:build drivetoolkit

package main

// What the Drive Toolkit window remembers between runs, and the parts of the
// window every page has: the theme, Settings, updates and the close question.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/screens"
)

func init() {
	screens.UpdApp = mvAppName
	screens.UpdKept = "settings and logs"
	screens.UpdAsk = "Nothing on your drives changes."
	screens.UpdBusy = "A drive is being changed or copied. Install the update when that is finished."
}

// mvPrefs is Settings\window.json. Keys this version does not know stay as
// they are, so an older version never wipes what a newer one saved.
type mvPrefs struct {
	path string
	all  map[string]json.RawMessage
}

func mvLoadPrefs(folder string) *mvPrefs {
	p := &mvPrefs{path: filepath.Join(folder, "window.json"), all: map[string]json.RawMessage{}}
	if data, err := os.ReadFile(p.path); err == nil && len(data) < 64<<10 {
		if json.Unmarshal(data, &p.all) != nil || p.all == nil {
			p.all = map[string]json.RawMessage{}
		}
	}
	return p
}

func (p *mvPrefs) get(key string, out any) bool {
	raw, ok := p.all[key]
	return ok && json.Unmarshal(raw, out) == nil
}

func (p *mvPrefs) set(key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	p.all[key] = raw
	data, err := json.MarshalIndent(p.all, "", "  ")
	if err != nil {
		return err
	}
	temp := p.path + ".tmp"
	if err := os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	return os.Rename(temp, p.path)
}

// theme is "light", "dark", or "" to follow Windows.
func (p *mvPrefs) theme() string {
	t := ""
	if p.get("theme", &t); t != "light" && t != "dark" {
		return ""
	}
	return t
}

// mvShell is what the window around the pages does.
type mvShell struct {
	Prefs *mvPrefs
	Upd   *screens.Updater
	// WindowsDark is what Windows apps use now; Show applies a theme to the
	// window and its title bar.
	WindowsDark func() bool
	Show        func(dark bool)
	OpenLogs    func() error
	// Quit closes the window without asking again.
	Quit func()
	// Limited says that this copy has no administrator rights. Elevate opens
	// another one that has them; it answers when Windows started that copy.
	Limited bool
	Elevate func(args ...string) error
	// First is the page to open with, Pending one where something waits to be
	// finished; both count from 1, and 0 is none.
	First, Pending int
	// Rescue says that a rescue drive started this computer: the window only
	// restores and checks backups.
	Rescue bool
	// Ask is what Explorer's menu, or the copy before this one, was about.
	Ask exAsk
	// Menu says whether Explorer's menu has the entries, and the program they
	// open when it is another copy. SetMenu adds or removes them.
	Menu    func() (on bool, program string)
	SetMenu func(on bool) error
	// waits is what Explorer's menu asked for and needs administrator rights.
	waits exAsk

	asked  bool // Windows is asking the person now
	toast  *screens.Toaster
	asking *ui.Dialog
}

func (h *mvShell) dark() bool {
	switch h.Prefs.theme() {
	case "light":
		return false
	case "dark":
		return true
	}
	return h.WindowsDark()
}

// showTheme shows the chosen theme, also after Windows changed its own.
func (s *mvScreen) showTheme() {
	dark := s.shell.dark()
	s.look.Icon, s.look.Tooltip = "moon", "Switch to the dark look"
	if dark {
		s.look.Icon, s.look.Tooltip = "sun", "Switch to the light look"
	}
	s.look.Label = s.look.Tooltip
	s.shell.Show(dark)
	s.Relay()
}

func (s *mvScreen) setTheme(theme string) {
	if err := s.shell.Prefs.set("theme", theme); err != nil {
		s.shell.toast.Notice("The look could not be saved: "+err.Error(), true)
	}
	s.showTheme()
}

func (s *mvScreen) openSettings() {
	h := s.shell
	start := screens.DriveStart{Always: h.Prefs.alwaysAdmin(), OnAlways: s.setAlwaysAdmin}
	if h.Limited {
		start.Restart = func() { s.elevate() }
	}
	d := screens.OpenDriveSettings(s.Ctx(), h.Upd, h.Prefs.theme(), s.setTheme, start, func() {
		if err := h.OpenLogs(); err != nil {
			h.toast.Notice(err.Error(), true)
		}
	})
	if body, ok := d.Body.(*ui.Box); ok {
		// In front of the updates, which are the long part.
		at := len(body.Children)
		if at > 5 {
			at = 5
		}
		body.Children = append(body.Children[:at:at], append(s.explorerSettings(), body.Children[at:]...)...)
		s.Relay()
	}
}

// attach puts the theme button, Settings and the update bar in the window.
func (s *mvScreen) attach(h *mvShell) {
	s.shell = h
	s.space.opt.load(h.Prefs)
	s.speed.load(h.Prefs)
	h.Prefs.get(mvPrefActivity, &s.live.cols)
	h.toast = screens.NewToaster(func() *ui.Ctx { return s.Ctx() })
	h.Upd.Post = func(f func()) { s.Post(f) }
	h.Upd.Relayout = func() { s.Relay() }
	h.Upd.Ctx = func() *ui.Ctx { return s.Ctx() }
	h.Upd.Notice = h.toast.Notice
	s.look = ui.NewIconButton("moon", "", func() {
		theme := "dark"
		if h.dark() {
			theme = "light"
		}
		s.setTheme(theme)
	})
	gear := ui.NewIconButton("settings", "Settings", s.openSettings)
	for _, b := range []*ui.IconButton{s.look, gear} {
		b.Size, b.Radius = 32, 6
	}
	s.head.Children = append(s.head.Children, s.look, gear)
	if h.Rescue {
		s.rescueHead(gear)
	}
	room := &mvBannerRoom{ui.VBox(0, h.Upd.Banner)}
	room.Style.Padding = ui.Sym(0, 20)
	s.Children = append([]ui.Widget{s.head, room}, s.Children[1:]...)
}

// mvBannerRoom takes no room while there is no update to show.
type mvBannerRoom struct{ *ui.Box }

func (b *mvBannerRoom) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if b.Children[0].Base().Hidden {
		return ui.Size{W: avail.W}
	}
	return b.Box.Measure(x, avail)
}

// mayClose answers a request to close the window. When something runs it
// shows the question in the window instead, and closes on the answer.
func (s *mvScreen) mayClose(refusal string) bool {
	h := s.shell
	title, text, yes := "", "", ""
	switch {
	case refusal != "":
		title, text = "Not yet", refusal
	case s.eng.ShiftStatus().Running:
		title, yes = "Pause the move and close?", "Pause and close"
		text = "A partition is still being moved. It cannot be used until the move is finished. Open Drive Toolkit again to continue where it stopped."
	case s.eng.Status().Running && s.eng.Status().Catching:
		title, yes = "Stop the catch-up and close?", "Stop and close"
		text = "The new drive is still being brought up to date. Your Windows drive is not changed."
		if s.eng.Status().Erased {
			text += " The new drive cannot start until you open Drive Toolkit again and press Continue."
		}
	case s.eng.Status().Running:
		title, yes = "Stop the copy and close?", "Stop and close"
		text = "Windows is still being copied. Your Windows drive is not changed. The new drive cannot start yet. To finish it, open Drive Toolkit again and press Continue."
	case s.eng.PartStatus().Running && s.part.c.How == wpOwn:
		title, text = "Not yet", "The drive is erasing itself, which cannot be stopped. Wait until it is finished."
	case s.eng.PartStatus().Running && s.part.c.How == wpAll:
		title, yes = "Stop erasing and close?", "Stop and close"
		text = "A drive is still being overwritten. Files can still be recovered from the rest of it until you erase it again."
	case s.eng.LostStatus().Running:
		title, yes = "Stop and close?", "Stop and close"
		text = "Drive Toolkit is still looking for lost partitions or copying their files. What is already copied stays. The drive itself is only read."
	case s.eng.CleanStatus().Cleaning:
		title, yes = "Stop the clean-up and close?", "Stop and close"
		text = "Windows is still removing files. What is already removed stays removed."
	case s.eng.SpeedStatus().Running:
		title, yes = "Stop the test and close?", "Stop and close"
		text = "A drive is still being tested. Your files are not touched, and the test file is removed."
	case s.eng.BackupStatus().Running:
		title, yes = "Stop the backup and close?", "Stop and close"
		text = "A drive is still being backed up. The drive is not changed, and the unfinished file is removed."
		if st := s.eng.BackupStatus(); st.Do == bkVerify {
			title, text = "Stop the check and close?", "A backup is still being checked. Nothing is changed."
		} else if st.Do == bkRestore {
			title = "Stop the restore and close?"
			text = "A backup is still being restored. " + mvIf(st.Erased, "The drive cannot be used yet. To finish it, restore the same backup to it again: what is already written is kept.") + mvIf(!st.Erased, "The drive has not been changed yet.")
		} else if st.iso() {
			title, text = "Stop making the ISO file and close?", "The unfinished ISO file is removed. Nothing else is changed."
		} else if st.Do == bkStick {
			title = "Stop making the rescue drive and close?"
			text = mvIf(st.Erased, "The USB drive is already erased and cannot be used until you make the rescue drive again.") + mvIf(!st.Erased, "The USB drive has not been changed yet.")
		}
	case s.backup.doing != "":
		title, text = "Not yet", s.backup.doing+" takes a moment. Close Drive Toolkit after that."
	case h.Rescue:
		title, yes = "Restart the computer?", "Restart"
		text = "Take the rescue drive out, so that the computer starts from its own drive."
	default:
		return true
	}
	if h.asking != nil {
		return false
	}
	stay := ui.SecondaryButton(mvIf(yes != "", "Keep working")+mvIf(yes == "", "OK"), "", nil)
	foot := []ui.Widget{stay}
	if yes != "" {
		foot = append(foot, ui.PrimaryButton(yes, func() { h.asking.Close(); h.Quit() }))
	}
	d := ui.NewDialog(title, mvText(text, 13, ui.WeightNormal, ui.ToneText), foot...)
	d.Width = 460
	stay.OnClick = d.Close
	d.OnClose = func() { h.asking = nil }
	h.asking = d
	d.Show(s.Ctx())
	s.Ctx().Focus(stay)
	s.Relay()
	return false
}

// mvInstallBlock says why an update cannot be installed now.
func mvInstallBlock(eng mvEngine, refusal string) error {
	if refusal != "" || eng.Status().Running || eng.ShiftStatus().Running || eng.PartStatus().Running || eng.LostStatus().Running || eng.CleanStatus().Cleaning || eng.FilesStatus().changing() || eng.UnlockStatus().Acting || eng.SpeedStatus().Running || eng.BackupStatus().Running {
		return errors.New(screens.UpdBusy)
	}
	return nil
}
