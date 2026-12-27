//go:build drivetoolkit

package main

// The window's Unlock page (rule 1001): pick or drop a file or folder, see
// which programs use it, close them, then delete, rename or move it.

import (
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"time"

	ui "serverinventory/src/app/nativeui"
)

type ulScreen struct {
	path    string
	st      ulStatus
	sel     string
	on      atomic.Bool // the page is open
	watched bool
	kick    atomic.Bool // show the state even if it looks as before
	busy    bool        // Windows deletes something
	news    string
	tone    ui.Tone
	undo    bool // the news can be undone
	from    string
	to      string // where the running rename or move goes
	bar     *mvBar
	count   *ui.Label
}

func ulPathFrom(args []string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == ulPathArg {
			return args[i+1]
		}
	}
	return ""
}

// ulDrop is a box that takes a file or folder dropped from Explorer.
type ulDrop struct {
	*ui.Box
	open bool
	take func(string)
}

func (d *ulDrop) FileDropInterest() (claims, available bool) { return true, d.open }
func (d *ulDrop) Event(x *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.FileDrop && d.open && len(e.Files) > 0 {
		d.take(e.Files[0])
		return true
	}
	return d.Box.Event(x, e)
}

// unlock opens the page for a file or folder, from any other page.
func (s *mvScreen) unlock(path string) {
	h := &s.lock
	if s.tab != mvTabUnlock {
		s.tabs.Pick(mvTabUnlock)
	}
	if h.st.Acting || h.busy || h.to != "" {
		s.shell.toast.Notice("Wait until the work on "+h.path+" is finished.", true)
		return
	}
	if len(path) > 3 {
		path = strings.TrimRight(path, `\`)
	}
	h.path, h.sel, h.news, h.undo, h.st = path, "", "", false, ulStatus{}
	if len(path) <= 3 && strings.Contains(path, ":") {
		h.path = ""
		h.say("This is a whole drive. Choose a file or folder on it.", ui.ToneWarn)
		s.render()
		return
	}
	s.lookAgain()
}

func (h *ulScreen) say(text string, tone ui.Tone) { h.news, h.tone, h.undo = text, tone, false }

func (s *mvScreen) lookAgain() {
	h := &s.lock
	if err := s.eng.UnlockLook(h.path); err != nil {
		h.say(err.Error()+".", ui.ToneWarn)
	} else {
		h.st, h.sel = ulStatus{Path: h.path, Running: true}, ""
		s.watchLock()
	}
	s.render()
}

// watchLock follows the look, and afterwards whether a program was closed by
// hand, for as long as the page is open.
func (s *mvScreen) watchLock() {
	h := &s.lock
	h.kick.Store(true)
	if h.watched || h.path == "" {
		return
	}
	h.watched = true
	h.on.Store(s.tab == mvTabUnlock)
	was := h.st
	go func() {
		for {
			st := s.eng.UnlockStatus()
			going := st.Running || st.Acting || h.on.Load() && st.held() > 0
			if h.kick.Swap(false) || !reflect.DeepEqual(was, st) || !going {
				was = st
				s.Post(func() {
					h.watched = going
					s.lockProgress(st)
					if !going && h.kick.Load() { // asked for while this ended
						s.watchLock()
					}
				})
			}
			if !going {
				return
			}
			for n := 0; n < 5 && (n == 0 || !st.Running && !st.Acting && !h.kick.Load()); n++ {
				mvRest(250 * time.Millisecond)
			}
		}
	}()
}

func (s *mvScreen) lockProgress(st ulStatus) {
	h := &s.lock
	if st.Path != h.path {
		return
	}
	old := h.st
	h.st = st
	if h.sel == "" && len(st.Programs) > 0 {
		h.sel = st.Programs[0].key()
	}
	if s.tab != mvTabUnlock {
		return
	}
	old.Seen, st.Seen, old.Unseen, st.Unseen = 0, 0, 0, 0
	if st.Running && h.bar != nil && reflect.DeepEqual(old, st) {
		h.numbers()
		s.Relay()
		return
	}
	s.render()
}

func (h *ulScreen) numbers() {
	h.bar.Part, h.count.Text = 0, spCount(int64(h.st.Seen), "file")+" and folders found so far"
	if h.st.Of > 0 {
		h.bar.Part = float64(h.st.Seen) / float64(h.st.Of)
		h.count.Text = fmt.Sprintf("Checked %s of %s", hpNumber(int64(h.st.Seen)), hpNumber(int64(h.st.Of)))
	}
}

func (h *ulScreen) picked() *ulProgram {
	for i := range h.st.Programs {
		if h.st.Programs[i].key() == h.sel {
			return &h.st.Programs[i]
		}
	}
	return nil
}

func (s *mvScreen) pickLocked(ask func(title, at string) (string, error), title string) func() {
	h := &s.lock
	return func() {
		at := ""
		if h.path != "" {
			at = flParent(h.path)
		}
		go func() {
			p, err := ask(title, at)
			s.Post(func() {
				if err != nil {
					h.say(err.Error(), ui.ToneBad)
				} else if p != "" {
					s.unlock(p)
				}
				s.render()
			})
		}()
	}
}

func (s *mvScreen) unlockPage() (page, foot []ui.Widget) {
	h := &s.lock
	h.bar, h.count = nil, nil
	free := !h.st.Acting && !h.busy && h.to == ""
	hint := "Choose what Windows says is in use."
	if s.shell.Limited { // Windows lets nothing be dropped on a window with more rights
		hint = "Choose what Windows says is in use, or drop it here."
	}
	path := mvText(vmNonEmpty(h.path, hint), 13, ui.WeightNormal, ui.ToneText)
	if h.path == "" {
		path.Tone = ui.ToneMuted
	}
	path.Grow, path.Shrink = 1, true
	label := ui.Text("File or folder", 12.5, ui.WeightSemibold, ui.ToneText)
	label.FixedW = 104
	file := ui.SecondaryButton("Choose a file…", "", s.pickLocked(s.eng.PickBusy, "Choose the file that is in use"))
	folder := ui.SecondaryButton("Choose a folder…", "folder", s.pickLocked(s.eng.PickFolder, "Choose the folder that is in use"))
	file.Disabled, folder.Disabled = !free, !free
	choose := mvCard(ui.HBox(10, label, path, file, folder))
	page = append(page, choose)
	if h.news != "" {
		icon := map[bool]string{true: "check", false: "safetyWarn"}[h.tone == ui.ToneGood]
		page = append(page, ui.Notice(icon, h.news, h.tone))
		if h.undo {
			undo := ui.SecondaryButton("Undo", "", s.undoFiles)
			s.hold(undo)
			page = append(page, ui.HBox(8, undo, ui.Spacer()))
		}
	}
	if h.path == "" {
		if h.news == "" {
			page = append(page, mvCard(mvText("Free a file or folder that is in use", 14, ui.WeightBold, ui.ToneText),
				mvText("Drive Toolkit shows which programs use it and asks them to close, so that you can delete, rename or move it. Looking changes nothing.", 13, ui.WeightNormal, ui.ToneMuted)))
		}
	} else {
		more, below := s.lockedPage(free)
		page, foot = append(page, more...), below
		choose.Children = append(choose.Children, s.lockedTools(free))
	}
	drop := &ulDrop{Box: ui.VBox(14, page...), open: free, take: s.unlock}
	drop.Grow, drop.Shrink = 1, true
	return []ui.Widget{drop}, foot
}

// lockedPage shows who uses it.
func (s *mvScreen) lockedPage(free bool) (page, foot []ui.Widget) {
	h := &s.lock
	st := &h.st
	title, text := ulHeadline(st)
	words := ui.VBox(2, mvText(title, 15, ui.WeightBold, ui.ToneText), mvText(text, 13, ui.WeightNormal, ui.ToneMuted))
	words.Grow, words.Shrink = 1, true
	head := ui.HBox(8, words)
	var all []string
	for i := range st.Programs {
		if p := &st.Programs[i]; p.canAsk() && p.Kind == ulWindow {
			all = append(all, p.key())
		}
	}
	if len(all) > 1 && !st.Running {
		b := ui.SecondaryButton("Ask all to close", "", func() { s.closeLocked(all...) })
		b.Disabled = !free
		head.Children = append(head.Children, b)
	}
	if st.Running || st.Acting {
		stop := ui.SecondaryButton("Stop", "", nil)
		stop.OnClick = func() { s.eng.UnlockStop(); stop.Disabled, stop.Text = true, "Stopping…"; s.Relay() }
		head.Children = append(head.Children, stop)
	} else {
		again := ui.SecondaryButton("Check again", "refresh", func() { h.news, h.undo = "", false; s.lookAgain() })
		again.Disabled = !free
		head.Children = append(head.Children, again)
	}
	page = append(page, head)
	if st.Running {
		h.bar, h.count = &mvBar{}, mvText("", 12.5, ui.WeightNormal, ui.ToneMuted)
		h.numbers()
		page = append(page, h.bar, h.count)
	}
	if st.Error != "" {
		return append(page, ui.Notice("safetyWarn", st.Error, ui.ToneBad)), nil
	}
	if len(st.Programs) == 0 {
		return page, nil
	}
	for i := range st.Programs {
		if p := &st.Programs[i]; p.Trouble {
			page = append(page, ui.Notice("safetyWarn", p.Name+": "+p.Note, ui.ToneBad))
		}
	}
	s.scroll.MinH = 420
	at := map[string]*ulProgram{}
	var keys []string
	for i := range st.Programs {
		p := &st.Programs[i]
		at[p.key()] = p
		keys = append(keys, p.key())
	}
	l := ui.NewList([]*ui.ListColumn{
		{Key: "name", Title: "Program", Width: 220, Weight: ui.WeightSemibold, Text: func(k string) string { return at[k].Name }},
		{Key: "what", Title: "What it is", Width: 200, Text: func(k string) string { return at[k].what() }},
		{Key: "state", Title: "State", Width: 130, Text: func(k string) string { return ulState(at[k]) }},
		{Key: "files", Title: "What it uses", Width: 350, Text: func(k string) string { return h.uses(at[k]) }},
	}, func() []string { return keys })
	l.RowH, l.Squeeze, l.Selected = 28, 0.5, h.sel
	l.OnSelect = func(k string) { h.sel = k; s.render() }
	l.OnContext = func(k string, p ui.Point) {
		h.sel = k
		s.render()
		s.lockedMenu(*at[k], p)
	}
	l.Base().Grow, l.Base().Shrink, l.Base().FixedH = 1, true, 170
	return append(page, l), s.lockedFoot(free)
}

func ulState(p *ulProgram) string {
	switch p.State {
	case ulAsking:
		return "Closing…"
	case ulStays:
		return "Still open"
	case ulClosed:
		if p.Again {
			return "Stopped"
		}
		return "Closed"
	case ulFailed:
		return "Not closed"
	case ulStarting:
		return "Starting…"
	}
	return "Uses it"
}

func (h *ulScreen) uses(p *ulProgram) string {
	if len(p.Files) == 0 {
		return ""
	}
	first := flShort(p.Files[0], h.path)
	if strings.EqualFold(p.Files[0], h.path) {
		first = map[bool]string{true: "The folder itself", false: "This file"}[h.st.Dir]
	}
	if n := len(p.Files) - 1; n > 0 {
		return first + " and " + hpNumber(int64(n)) + " more"
	}
	return first
}

func ulHeadline(st *ulStatus) (title, text string) {
	n, one, starts := st.held(), "", ""
	for i := range st.Programs {
		switch p := &st.Programs[i]; p.State {
		case ulClosed:
		case ulStarting:
			starts = p.Name
		default:
			one = p.Name
		}
	}
	it := "this file"
	if st.Dir {
		it = "something in this folder"
	}
	switch {
	case st.Error != "":
		return "This could not be checked", ""
	case n == 0 && starts != "":
		return "Starting " + starts + "…", "Then Drive Toolkit looks whether it uses " + it + "."
	case n == 0 && st.Running:
		return "Looking for programs that use it…", "Nothing is changed."
	case n == 0 && st.Stopped:
		return "Stopped before the end", "No program was found so far."
	case n == 0 && st.Unseen > 0:
		return "No program was found", spCount(int64(st.Unseen), "item") + " could not be checked."
	case n == 0:
		return "Nothing uses it now", "You can delete, rename or move it."
	case n == 1:
		title = one + " uses " + it
	default:
		title = hpNumber(int64(n)) + " programs use " + it
	}
	text = "Save your work in them, then close them here or by hand."
	if n == 1 {
		text = "Save your work in it, then close it here or by hand."
	}
	if st.Stopped {
		text += " You stopped the check, so there may be more."
	}
	return title, text
}

func (s *mvScreen) lockedMenu(p ulProgram, at ui.Point) {
	h := &s.lock
	items := []ui.MenuItem{}
	if len(p.Files) > 0 {
		items = append(items, ui.MenuItem{Text: "Copy the list of files", Icon: "copy", Action: func() { ui.CopyNotice(s.Ctx(), strings.Join(p.Files, "\r\n"), "List") }})
	}
	if strings.Contains(p.Path, `\`) {
		items = append(items, ui.MenuItem{Text: "Show the program in Explorer", Icon: "external", Action: func() {
			if err := s.eng.Show(p.Path); err != nil {
				h.say(err.Error(), ui.ToneBad)
				s.render()
			}
		}})
	}
	ui.OpenRowMenu(s.Ctx(), at, items, nil)
}

// lockedFoot tells about the picked program and has its buttons.
func (s *mvScreen) lockedFoot(free bool) []ui.Widget {
	h := &s.lock
	p := h.picked()
	if p == nil {
		tip := mvText("Click a program to see what can be done.", 12.5, ui.WeightNormal, ui.ToneMuted)
		tip.Grow, tip.Shrink = 1, true
		return []ui.Widget{tip}
	}
	key := p.key()
	name := ui.Text(p.Name, 13, ui.WeightSemibold, ui.ToneText)
	name.Shrink, name.Tooltip = true, p.Path
	files := ui.Text(h.uses(p), 12.5, ui.WeightNormal, ui.ToneMuted)
	files.Shrink = true
	shown := p.Files
	if len(shown) > 12 {
		shown = append(shown[:12:12], "…")
	}
	files.Tooltip = strings.Join(shown, "\n")
	col := ui.VBox(1, name, mvText(p.about(), 12.5, ui.WeightNormal, ui.ToneText), files)
	col.Grow, col.Shrink = 1, true
	out := []ui.Widget{col}
	ready := free && !h.st.Running
	add := func(b *ui.Button) {
		b.Disabled = !ready
		out = append(out, b)
	}
	if p.Again && p.State == ulClosed {
		add(ui.SecondaryButton("Start it again", "", func() {
			if err := s.eng.UnlockAgain(key); err != nil {
				h.say(p.Name+" could not be started. "+ulWords(err), ui.ToneBad)
			} else {
				h.news, h.st = "", s.eng.UnlockStatus()
			}
			s.watchLock()
			s.render()
		}))
	}
	if p.canEnd() {
		add(ui.SecondaryButton("End it…", "", func() { s.endLocked(*p) }))
	}
	if p.canAsk() {
		words := map[int]string{ulWindow: "Ask to close", ulService: "Stop the service", ulExplorer: "Restart Explorer"}[p.Kind]
		add(ui.PrimaryButton(words, func() { s.closeLocked(key) }))
	}
	if p.Kind == ulHidden && s.shell.Limited {
		out = append(out, s.adminButton(true))
	}
	return out
}

func (s *mvScreen) closeLocked(keys ...string) {
	h := &s.lock
	h.news = ""
	if err := s.eng.UnlockClose(keys); err != nil {
		h.say(ulWords(err), ui.ToneWarn)
	} else {
		h.st = s.eng.UnlockStatus()
	}
	s.watchLock()
	s.render()
}

// confirm opens a window with a tick and one button that needs it.
func (s *mvScreen) confirm(title, text, tick, name string, do func()) {
	run := ui.PrimaryButton(name, nil)
	run.DangerFill, run.Disabled = true, true
	cancel := ui.SecondaryButton("Cancel", "", nil)
	agree := ui.NewConfirmTick(tick, func(on bool) { run.Disabled = !on; s.Relay() })
	room := ui.VBox(0, agree) // the box is taller than its words
	room.StyleFn = func(*ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Bottom: 4}} }
	d := ui.NewDialog(title, ui.VBox(12, mvText(text, 13, ui.WeightNormal, ui.ToneText), room), cancel, run)
	d.Width = 500
	cancel.OnClick = d.Close
	run.OnClick = func() { d.Close(); do() }
	d.Show(s.Ctx())
	s.Ctx().Focus(cancel)
	s.Relay()
}

func (s *mvScreen) endLocked(p ulProgram) {
	h := &s.lock
	s.confirm("End "+p.Name+"?", "It is ended at once and cannot ask you to save. What is not saved in it is lost. Other windows of the same program can close too.",
		"End "+p.Name, "End it", func() {
			h.news = ""
			if err := s.eng.UnlockEnd(p.key()); err != nil {
				h.say(ulWords(err), ui.ToneWarn)
			} else {
				h.st = s.eng.UnlockStatus()
			}
			s.watchLock()
			s.render()
		})
}

// lockedTools are the buttons for the file or folder itself.
func (s *mvScreen) lockedTools(free bool) ui.Widget {
	h := &s.lock
	st := &h.st
	why := ""
	switch held := st.held(); {
	case st.Error != "":
		why = "It could not be checked"
	case st.Running:
		why = "Wait until the check is finished"
	case held > 0:
		why = "Close the programs that use it first"
	}
	name := flBase(h.path)
	keep := ulKeep(s.eng.FilesGuard(), h.path, st.Dir)
	rename := ui.SecondaryButton("Rename…", "", s.renameLocked)
	move := ui.SecondaryButton("Move…", "", s.moveLocked)
	remove := ui.SecondaryButton("Delete…", "", func() {
		s.confirm("Delete "+name+"?", h.path+" goes to the recycle bin. On a drive without one, Windows asks you before it deletes it for good.", "Delete "+name, "Delete",
			func() { s.deleteLocked(s.eng.Recycle, name+" was deleted. You find it in the recycle bin.") })
	})
	row := ui.HBox(8, rename, move, remove)
	for _, b := range []*ui.Button{rename, move, remove} {
		b.Disabled = !free || why != "" || keep != ""
		b.Tooltip = vmNonEmpty(keep, why)
		if !b.Disabled {
			s.hold(b)
		}
	}
	if st.held() > 0 && !st.Running && keep == "" {
		later := ui.SecondaryButton("Delete at the next restart…", "", func() {
			s.confirm("Delete "+name+" at the next restart?", "Windows deletes "+h.path+mvIf(st.Dir, " with everything in it now")+" when it starts the next time, before a program can use it. It does not go to the recycle bin, and this cannot be taken back.",
				"Delete "+name+" for good", "Delete at the next restart",
				func() {
					s.deleteLocked(s.eng.RecycleLater, name+" is deleted when Windows starts the next time. Put nothing new in its place before that.")
				})
		})
		if later.Disabled = !free || s.shell.Limited; s.shell.Limited {
			later.Tooltip = "Needs administrator rights"
		}
		row.Children = append(row.Children, later)
	}
	row.Children = append(row.Children, ui.Spacer(), ui.NewLinkButton("Show in Explorer", func() {
		if err := s.eng.Show(h.path); err != nil {
			h.say(err.Error(), ui.ToneBad)
			s.render()
		}
	}))
	row.Wrap = true
	if keep == "" {
		return row
	}
	return ui.VBox(8, row, mvText(keep+". It is not deleted, renamed or moved here.", 12.5, ui.WeightNormal, ui.ToneMuted))
}

func (s *mvScreen) deleteLocked(how func(string) error, done string) {
	h := &s.lock
	path := h.path
	h.busy, h.news = true, ""
	s.render()
	go func() {
		err := how(path)
		s.Post(func() {
			if h.busy = false; err != nil {
				h.say(ulWords(err), ui.ToneBad)
				s.lookAgain()
				return
			}
			s.forget(strings.ToUpper(path[:1]))
			h.path, h.st, h.sel = "", ulStatus{}, ""
			h.say(done, ui.ToneGood)
			s.render()
		})
	}()
}

func (s *mvScreen) renameLocked() {
	h := &s.lock
	old := flBase(h.path)
	field := ui.NewTextField("New name", nil)
	field.SetValue(old)
	note := mvText("", 12.5, ui.WeightNormal, ui.ToneBad)
	run, cancel := ui.PrimaryButton("Rename", nil), ui.SecondaryButton("Cancel", "", nil)
	run.Disabled = true
	field.OnChange = func(v string) {
		bad := flBadName(v, h.st.Dir)
		field.Invalid, note.Text = bad != "", ""
		if bad != "" {
			note.Text = ulWords(fmt.Errorf("%s", bad))
		}
		run.Disabled = bad != "" || v == old
		s.Relay()
	}
	d := ui.NewDialog("Rename "+old, ui.VBox(8, field, note), cancel, run)
	d.Width = 480
	cancel.OnClick = d.Close
	run.OnClick = func() {
		if !run.Disabled {
			d.Close()
			s.changeLocked(flRename, flJoin(flParent(h.path), field.Value))
		}
	}
	field.OnEnter = run.OnClick
	d.Show(s.Ctx())
	s.Ctx().Focus(field)
	s.Relay()
}

// moveLocked moves a file here. A folder goes through Organize, which can
// also leave a link in its old place.
func (s *mvScreen) moveLocked() {
	h := &s.lock
	if h.st.Dir {
		s.organize(flMove, h.path)
		return
	}
	path := h.path
	go func() {
		dest, err := s.eng.PickFolder("Choose the new place", flParent(path))
		s.Post(func() {
			switch {
			case err != nil:
				h.say(err.Error(), ui.ToneBad)
			case dest == "" || h.path != path:
			case strings.EqualFold(strings.TrimSuffix(dest, `\`), strings.TrimSuffix(flParent(path), `\`)):
				h.say("It is in this folder already.", ui.ToneWarn)
			default:
				s.changeLocked(flMove, flJoin(dest, flBase(path)))
				return
			}
			s.render()
		})
	}()
}

// changeLocked renames or moves it with the tools of Organize, so that it is
// noted and can be undone.
func (s *mvScreen) changeLocked(do int, to string) {
	h := &s.lock
	if s.busy() || s.files.unfinished() {
		h.say("Something is still running or waits to be finished under Organize. Finish that first.", ui.ToneWarn)
		s.render()
		return
	}
	if s.files.fields == nil {
		s.openFiles()
	}
	p := ulPlan(do, h.path, to, h.st.Bytes, h.st.Dir)
	if err := s.eng.FilesRun(p); err != nil {
		h.say(ulWords(err), ui.ToneBad)
		s.render()
		return
	}
	f := &s.files
	f.touched, f.ended, f.trip, f.st = []string{p.Root, p.Dest}, false, false, s.eng.FilesStatus()
	h.from, h.to, h.news, h.undo = h.path, to, "", false
	s.watchFiles()
	s.render()
}

// unlockChanged takes in how a rename or move that began here has ended, or
// its undo. It says whether it was one.
func (s *mvScreen) unlockChanged(st flStatus) bool {
	h := &s.lock
	switch {
	case h.to != "":
		from, to := h.from, h.to
		h.to = ""
		if len(st.Failed) > 0 {
			h.say("It was not changed. "+dlSentence(st.Failed[0].Why), ui.ToneBad)
		} else if !st.Done {
			h.say("It was not changed. "+dlSentence(vmNonEmpty(st.Error, "You stopped it")), ui.ToneWarn)
		} else {
			h.path = to
			h.st = ulStatus{Path: to, Done: true, Dir: h.st.Dir, Bytes: h.st.Bytes}
			h.sel = ""
			text := flBase(from) + " is now called " + flBase(to) + "."
			if !strings.EqualFold(flParent(from), flParent(to)) {
				text = flBase(from) + " is now in " + flParent(to) + "."
			}
			h.say(text, ui.ToneGood)
			h.undo = true
		}
	case h.undo && st.Undoing:
		if h.undo = false; !st.Done || len(st.Failed) > 0 {
			h.say("It was not undone. See Organize for the reason.", ui.ToneBad)
			break
		}
		h.path = h.from
		h.st.Path = h.from
		h.say("Undone. It is as it was.", ui.ToneGood)
	default:
		return false
	}
	return true
}

// ulInUse is the place a change to files stopped at because a program uses
// it, or "".
func ulInUse(st flStatus, head flLine) string {
	for _, f := range st.Failed {
		if why := strings.ToLower(f.Why); !strings.Contains(why, "is using") && !strings.Contains(why, "uses it") {
			continue
		}
		if len(f.Path) > 2 && f.Path[1] == ':' {
			return f.Path
		}
		return flJoin(head.Root, f.Path)
	}
	return ""
}
