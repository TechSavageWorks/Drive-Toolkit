//go:build drivetoolkit

package main

// The Backup page (rules 1013 to 1015): save a drive in one file, restore it,
// and open disk images as drives.

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

const (
	bkViewSave = iota
	bkViewRestore
	bkViewImages
	bkViewRescue
)

const bkPrefFolder = "backupFolder"

type bkScreen struct {
	view    int
	st      bkStatus
	watched bool
	halting bool
	ended   bool // the result is shown until it is put away
	bar     *mvBar
	pct     *ui.Label
	amount  *ui.Label

	disk   int // the drive to back up, -1 for none
	folder string
	name   *ui.TextField
	loaded bool

	file    string
	info    *bkInfo
	infoErr string
	opening bool
	target  int // the drive to restore to, -1 for none
	agreed  bool
	noCheck bool // do not read the whole backup first

	stick     int       // the drive that becomes a rescue drive, -1 for none
	found     []rsFound // on a computer started from one
	searched  bool
	searching bool

	images  []imImage
	listed  bool
	imgErr  string
	news    string
	doing   string // what is being done with an image
	change  bool   // open images so that files on them can be changed
	making  bool
	kind    int // 0 VHDX, 1 VHD
	whole   bool
	letters []string
	letter  string
	title   *ui.TextField
	size    *ui.TextField
	label   *ui.TextField

	iso dscForm
}

func (s *mvScreen) initBackup() {
	h := &s.backup
	h.disk, h.target, h.stick = -1, -1, -1
	h.name = ui.NewTextField("Name of the file", func(string) { s.render() })
	h.title = ui.NewTextField("Name of the file", func(string) { s.render() })
	h.size = ui.NewTextField("Size in GB", func(string) { s.render() })
	h.label = ui.NewTextField("Name of the drive", func(string) { s.render() })
	s.initISO()
}

// openBackup is what the page needs when it is opened. No drive is read.
func (s *mvScreen) openBackup() {
	h := &s.backup
	if !h.loaded {
		h.loaded = true
		s.shell.Prefs.get(bkPrefFolder, &h.folder)
	}
	if h.view == bkViewImages && !s.shell.Limited {
		s.listImages()
	}
}

func (s *mvScreen) backupPage() (page, foot []ui.Widget) {
	h := &s.backup
	views := flSeg([]string{"Back up a drive", "Restore a backup", "Disk images", "Rescue USB drive"}, h.view, func(i int) {
		h.view, h.making, h.iso.open, h.agreed, s.say = i, false, false, false, ""
		s.openBackup()
		s.render()
	})
	page = []ui.Widget{ui.HBox(0, views, ui.Spacer())}
	if s.shell.Rescue {
		page = nil
	}
	var kids []ui.Widget
	switch {
	case h.st.iso() && (h.st.Running || h.ended):
		kids, foot = s.backupProgress()
	case h.view == bkViewImages && h.iso.open:
		kids, foot = s.dscPage()
	case h.view == bkViewImages && h.making:
		kids, foot = s.newImage()
	case h.view == bkViewImages:
		kids, foot = s.imagesPage()
	case h.st.Running || h.ended:
		kids, foot = s.backupProgress()
	case s.shell.Rescue && h.file == "":
		kids, foot = s.foundPage()
	case h.view == bkViewRestore:
		kids, foot = s.restorePage()
	case h.view == bkViewRescue:
		kids, foot = s.stickPage()
	default:
		kids, foot = s.savePage()
	}
	if s.shell.Rescue && !h.st.Running {
		foot = append(s.leaveButtons(), foot...)
	}
	return append(page, kids...), foot
}

// bkCard is a drive that can be picked, or says why not.
func (s *mvScreen) bkCard(d mvDisk, why string, picked bool, pick func()) *ui.Box {
	name := mvText(mvDriveName(d), 14, ui.WeightBold, ui.ToneText)
	card := mvCard(name, mvText(mvDriveLine(d), 12.5, ui.WeightNormal, ui.ToneMuted), mvLayoutOf(d, s.facts.Letter))
	if why != "" {
		name.Tone = ui.ToneMuted
		card.Children = append(card.Children, mvText(why+".", 12.5, ui.WeightNormal, ui.ToneWarn))
		return card
	}
	card.Cursor, card.OnClick = ui.CursorHand, pick
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		st := ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineStrong, BorderW: 1, Radius: 8, Padding: ui.Uniform(14)}
		if picked {
			st.Border, st.BorderW, st.Background = x.Theme.Primary, 2, x.Theme.RowSelected
		}
		return st
	}
	return card
}

// bkHolds is about how much a backup of a drive has to save.
func bkHolds(d mvDisk) int64 {
	n := int64(0)
	for _, p := range d.Parts {
		if p.Kind == "reserved" {
			continue
		}
		if p.FS != "" && p.Used > 0 {
			n += p.Used
		} else {
			n += p.Bytes
		}
	}
	return n
}

// pickSource picks the drive to back up.
func (s *mvScreen) pickSource(d mvDisk) {
	h := &s.backup
	if h.disk != d.Number {
		h.name.SetValue(bkFileName(d, time.Now()))
	}
	h.disk, s.say = d.Number, ""
}

func (s *mvScreen) savePage() (page, foot []ui.Widget) {
	h := &s.backup
	page = []ui.Widget{mvText("Saves a whole drive in one file: Windows, programs, settings and files. You can restore all of it later, or open the file to get single files out. The drive is only read, and you can keep working.", 13, ui.WeightNormal, ui.ToneMuted)}
	if s.facts == nil || s.readErr != "" {
		return append(page, s.waiting()), nil
	}
	page = append(page, mvText("Which drive?", 13, ui.WeightSemibold, ui.ToneText))
	var picked *mvDisk
	under := 0 // what comes next stands right under the picked drive
	for _, d := range s.facts.Disks {
		d := d
		why := bkSourceBlock(*s.facts, d)
		if why == "" && d.Number == h.disk {
			picked = &d
		}
		card := s.bkCard(d, why, d.Number == h.disk, func() { s.pickSource(d); s.render() })
		s.mark(d, card)
		if why == "" {
			card.Children = append(card.Children, mvText("About "+vmFormatBytes(bkHolds(d))+" to save.", 12.5, ui.WeightNormal, ui.ToneText))
			card.Children = append(card.Children, hpNotice(d, true)...)
		}
		page = append(page, card)
		if picked != nil && under == 0 {
			under = len(page)
		}
	}
	if picked == nil {
		return page, nil
	}
	page, rest := page[:under:under], page[under:]
	where := mvCard(mvText("Where should the backup go?", 13, ui.WeightSemibold, ui.ToneText),
		s.flPlace("Folder", h.folder, "Choose a folder on another drive", func(p string) {
			h.folder = p
			s.keepPref(bkPrefFolder, p)
		}))
	h.name.MinW, h.name.MaxW = 340, 340
	bad := bkNameBlock(h.name.Value)
	h.name.Invalid = bad != ""
	where.Children = append(where.Children, s.flOption("File name", h.name, ui.Text(".vhdx", 13, ui.WeightNormal, ui.ToneMuted)))
	if bad != "" {
		where.Children = append(where.Children, mvText(bad, 12.5, ui.WeightNormal, ui.ToneBad))
	}
	onto := false
	for _, p := range picked.Parts {
		onto = onto || p.Letter != "" && strings.HasPrefix(strings.ToUpper(h.folder), p.Letter+":")
	}
	if onto {
		where.Children = append(where.Children, mvText("This folder is on the drive you are backing up. Choose one on another drive.", 12.5, ui.WeightNormal, ui.ToneBad))
	}
	page = append(page, where)
	for _, p := range picked.Parts {
		if p.BitLocker && p.FS != "" {
			page = append(page, ui.Notice("safetyWarn", "BitLocker protects this drive, but not the backup. Anyone who has the file can read what is in it, so keep it in a safe place.", ui.ToneWarn))
			break
		}
	}
	run := ui.PrimaryButton("Back up", func() {
		s.startBackup(bkAsk{Do: bkBackup, File: filepath.Join(h.folder, h.name.Value+".vhdx"), Disk: *picked})
	})
	run.Disabled = h.folder == "" || bad != "" || onto || s.reading
	s.hold(run)
	return append(page, rest...), []ui.Widget{run}
}

func (s *mvScreen) pickBackup() {
	h := &s.backup
	at := h.folder
	if h.file != "" {
		at = filepath.Dir(h.file)
	}
	go func() {
		p, err := s.eng.PickImage("Choose a backup", at, false)
		s.Post(func() {
			if err != nil {
				s.tell(err.Error(), ui.ToneBad)
			} else if p != "" {
				s.loadBackup(p)
				return
			}
			s.render()
		})
	}()
}

func (s *mvScreen) loadBackup(p string) {
	h := &s.backup
	h.file, h.info, h.infoErr, h.opening, h.target, h.agreed, s.say = p, nil, "", true, -1, false, ""
	s.render()
	go func() {
		info, err := s.eng.BackupInfo(p)
		s.Post(func() {
			if h.file != p {
				return
			}
			if h.opening = false; err != nil {
				h.infoErr = err.Error()
			} else {
				h.info = &info
			}
			s.render()
		})
	}()
}

func (s *mvScreen) restorePage() (page, foot []ui.Widget) {
	h := &s.backup
	choose := ui.SecondaryButton("Choose a backup…", "folder", s.pickBackup)
	if s.shell.Rescue {
		choose = ui.SecondaryButton("Choose another backup", "", func() { h.file, s.say = "", ""; s.render() })
	}
	choose.Disabled = h.opening
	if h.file == "" {
		return []ui.Widget{mvCard(mvText("Put a backup back on a drive", 14, ui.WeightBold, ui.ToneText),
			mvText("The drive you choose gets everything that was on the drive when it was saved. What is on it now is erased. For single files, open the backup under Disk images instead.", 13, ui.WeightNormal, ui.ToneMuted),
			ui.HBox(0, ui.PrimaryButton("Choose a backup…", s.pickBackup), ui.Spacer()))}, nil
	}
	path := mvText(h.file, 12.5, ui.WeightNormal, ui.ToneMuted)
	path.Grow, path.Shrink = 1, true
	card := mvCard(ui.HBox(10, path, choose))
	page = []ui.Widget{card}
	if h.opening {
		card.Children = append(card.Children, mvText("Opening the backup…", 13, ui.WeightNormal, ui.ToneMuted))
		return page, nil
	}
	if h.infoErr != "" {
		return append(page, ui.Notice("safetyWarn", h.infoErr+".", ui.ToneBad)), nil
	}
	r := h.info.Record
	d := r.disk()
	card.Children = append([]ui.Widget{mvText(mvDriveName(d)+", saved "+uiWhen(r.At), 14, ui.WeightBold, ui.ToneText),
		mvText(fmt.Sprintf("From %s  ·  %s drive  ·  %s saved  ·  the file takes %s", vmNonEmpty(r.Computer, "an unnamed computer"), vmFormatBytes(d.Bytes), vmFormatBytes(h.info.Bytes), vmFormatBytes(h.info.Size)), 12.5, ui.WeightNormal, ui.ToneMuted),
		mvLayoutOf(d, r.letter())}, card.Children...)
	check := ui.SecondaryButton("Check this backup", "", func() { s.startBackup(bkAsk{Do: bkVerify, File: h.file}) })
	check.Tooltip = "Reads the whole file and compares it with what was saved"
	s.hold(check)
	if s.facts == nil || s.readErr != "" {
		return append(page, s.waiting()), []ui.Widget{check}
	}
	page = append(page, mvText("Restore it to", 13, ui.WeightSemibold, ui.ToneText))
	var picked *mvDisk
	under := 0 // what comes next stands right under the picked drive
	for _, d := range s.facts.Disks {
		d := d
		why := bkTargetBlock(*s.facts, d, h.info.Need)
		for _, n := range h.info.On {
			if n == d.Number {
				why = "The backup is on this drive"
			}
		}
		if why == "" && d.Number == h.target {
			picked = &d
		}
		card := s.bkCard(d, why, d.Number == h.target, func() {
			if h.target != d.Number {
				h.target, h.agreed = d.Number, false
			}
			s.say = ""
			s.render()
		})
		if why == "" {
			card.Children = append(card.Children, mvText("On it now: "+mvHolds(d), 12.5, ui.WeightNormal, ui.ToneText))
			card.Children = append(card.Children, hpNotice(d, false)...)
		} else if from, _ := s.facts.source(); from != nil && from.Number == d.Number {
			card.Children = append(card.Children, ui.HBox(0, ui.SecondaryButton("Make a rescue USB drive", "", func() { h.view = bkViewRescue; s.render() }), ui.Spacer()))
		}
		page = append(page, card)
		if picked != nil && under == 0 {
			under = len(page)
		}
	}
	if picked == nil {
		return page, []ui.Widget{check}
	}
	page, rest := page[:under:under], page[under:]
	first := ui.NewCheckbox("Read the whole backup before anything is erased. This takes longer, but finds a damaged backup in time.", !h.noCheck, func(on bool) { h.noCheck = !on })
	page = append(page, first)
	if picked.Bytes > d.Bytes+growGiB {
		page = append(page, mvText(fmt.Sprintf("The new drive is larger. %s stays free at its end. You can use it later with Extend under Partitions.", vmFormatBytes(picked.Bytes-d.Bytes)), 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	page = append(page, ui.Notice("safetyWarn", fmt.Sprintf("Everything on %s is erased: %s.", mvDriveName(*picked), mvHolds(*picked)), ui.ToneBad))
	tick := s.eraseTick(*picked)
	run := ui.PrimaryButton("Erase and restore", func() {
		if h.agreed {
			s.startBackup(bkAsk{Do: bkRestore, File: h.file, Disk: *picked, Check: !h.noCheck})
		}
	})
	run.DangerFill = true
	set := func() { run.Disabled = !h.agreed || s.reading; s.hold(run) }
	set()
	tick.OnChange = func(on bool) { h.agreed = on; set(); s.Relay() }
	return append(append(page, tick), rest...), []ui.Widget{check, run}
}

func (s *mvScreen) startBackup(ask bkAsk) {
	h := &s.backup
	if s.busy() || s.reading {
		return
	}
	s.eng.StopScan() // it would only slow this down
	if err := s.eng.Backup(ask); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
		return
	}
	h.st = bkStatus{mvStatus: mvStatus{Running: true}, Do: ask.Do, File: ask.File, Disk: ask.Disk.Name}
	h.agreed, h.ended, h.halting, s.say = false, false, false, ""
	s.render()
	if h.watched {
		return
	}
	h.watched = true
	go func() {
		for {
			mvRest(400 * time.Millisecond)
			st := s.eng.BackupStatus()
			s.Post(func() { s.backupNow(st) })
			if !st.Running {
				return
			}
		}
	}()
}

func (st bkStatus) title() string {
	name := vmNonEmpty(st.Disk, "the drive")
	return [...]string{"Backing up " + name, "Restoring to " + name, "Checking " + filepath.Base(st.File), "Making a rescue drive on " + name, "Making " + filepath.Base(st.File), "Making " + filepath.Base(st.File)}[st.Do]
}

func (s *mvScreen) backupNow(st bkStatus) {
	h := &s.backup
	was := h.st
	h.st = st
	if !st.Running {
		h.watched, h.halting, h.ended = false, false, true
		if s.say == "Stopping…" {
			s.say = ""
		}
		s.ends(mvTabBackup, [...]string{"The backup", "The restore", "The check of a backup", "The rescue drive", "The ISO file", "The ISO file"}[st.Do], st.Error, st.Canceled)
		if (st.Do == bkRestore || st.Do == bkStick) && st.Erased {
			h.stick, h.agreed = -1, false
			s.space.volumes, s.space.kept = nil, nil
			s.read() // the drive is a different one now
		}
		s.render()
		return
	}
	if s.tab != mvTabBackup {
		s.stripNumbers()
		return
	}
	if h.view == bkViewImages && !st.iso() {
		return
	}
	if was.Step != st.Step || was.Total != st.Total || len(was.Notes) != len(st.Notes) || h.bar == nil {
		s.render()
		return
	}
	h.numbers()
	s.Relay()
}

// far is how much of the reading and writing is done.
func (st bkStatus) far() (done, all int64) {
	if st.Do == bkVerify || st.Do == bkRestore && st.Step == bkInLook {
		return st.Checked, st.Total
	}
	return st.Copied + st.Checked, 2 * st.Total
}

func (st bkStatus) words() string {
	done, all := st.far()
	if all == 0 {
		return ""
	}
	what, size := "", vmFormatBytes
	if st.iso() {
		size = spSize // it can be small
	}
	switch {
	case st.Do == bkVerify || st.Do == bkRestore && st.Step == bkInLook:
		what = "Read " + size(st.Checked) + " of " + size(st.Total)
	case st.Checked > 0:
		what = "Reading it back: " + size(st.Checked) + " of " + size(st.Total)
	default:
		what = "Written " + size(st.Copied) + " of " + size(st.Total)
	}
	if st.Rate > 0 && all > done {
		what += "  ·  " + spSize(int64(st.Rate)) + "/s  ·  about " + mvTimeLeft(float64(all-done)/st.Rate) + " left"
	}
	return what
}

func (st bkStatus) part() float64 {
	done, all := st.far()
	if all == 0 {
		return 0
	}
	return math.Min(1, float64(done)/float64(all))
}

func (h *bkScreen) numbers() {
	h.bar.Part = h.st.part()
	h.pct.Text, h.amount.Text = "", h.st.words()
	if _, all := h.st.far(); all > 0 {
		h.pct.Text = fmt.Sprintf("%d%%", int(h.bar.Part*100))
	}
}

func (s *mvScreen) backupProgress() (page, foot []ui.Widget) {
	h := &s.backup
	st := h.st
	if !st.Running {
		return s.backupEnd()
	}
	h.bar, h.pct, h.amount = &mvBar{}, ui.Text("", 14, ui.WeightBold, ui.ToneText), mvText("", 12.5, ui.WeightNormal, ui.ToneMuted)
	h.numbers()
	steps := ui.VBox(8)
	for i, name := range st.names() {
		icon, ink, tone, weight := "", ui.ToneMuted, ui.ToneMuted, ui.WeightNormal
		if i < st.Step {
			icon, tone = "check", ui.ToneGood
		} else if i == st.Step {
			icon, tone, ink, weight = "refresh", ui.ToneAccent, ui.ToneText, ui.WeightSemibold
		}
		steps.Children = append(steps.Children, ui.HBox(9, mvIcon(icon, tone), mvText(name, 13, weight, ink)))
	}
	page = []ui.Widget{mvCard(ui.HBox(12, mvText(st.title(), 14, ui.WeightBold, ui.ToneText), ui.Spacer(), h.pct), h.bar, h.amount, steps)}
	hint := "You can keep using this computer. The backup holds everything as it was when the snapshot was taken."
	if st.Do == bkRestore {
		hint = "You can keep using this computer. Leave the drive and the backup connected."
	} else if st.Do == bkVerify {
		hint = "You can keep using this computer."
	} else if st.Do == bkFolderISO {
		hint = "You can keep using this computer. The files in the folder cannot be changed until this is finished."
	} else if st.Do == bkDiscISO {
		hint = "You can keep using this computer. Leave the disc in the drive."
	} else if st.Do == bkStick {
		hint = "You can keep using this computer. Preparing Windows Recovery takes some minutes. Cancel waits until that step is finished."
	}
	if s.shell.Rescue {
		hint = "Leave the drives connected and the computer on."
	}
	page = append(page, mvText(hint, 12.5, ui.WeightNormal, ui.ToneMuted))
	stop := ui.SecondaryButton("Cancel", "", func() {
		h.halting = true
		s.tell("Stopping…", ui.ToneMuted)
		s.eng.BackupStop()
		s.render()
	})
	stop.Disabled = h.halting
	return page, []ui.Widget{stop}
}

// backupEnd says how it went and what can be done now.
func (s *mvScreen) backupEnd() (page, foot []ui.Widget) {
	h := &s.backup
	st := h.st
	away := func() { h.ended, s.say = false, ""; s.render() }
	if st.Done {
		title, text := "", ""
		switch st.Do {
		case bkBackup:
			title = "The backup is finished and was read back without a difference."
			text = fmt.Sprintf("%s takes %s. It opens like a drive when you double-click it, for reading only.", st.File, vmFormatBytes(st.Size))
			foot = append(foot, s.showMade(st.File))
		case bkFolderISO, bkDiscISO:
			title = "The ISO file is finished. Every file in it is the same as in the folder."
			if st.Do == bkDiscISO {
				title = "The ISO file is finished. It was read back and is the same as the disc."
			}
			text = fmt.Sprintf("%s takes %s. It opens like a disc when you double-click it.", st.File, spSize(st.Size))
			foot = append(foot, s.showMade(st.File))
		case bkRestore:
			title, text = "The backup is on "+vmNonEmpty(st.Disk, "the drive")+". All of it was read back and compared.", st.Held
			if s.shell.Rescue && text == "" {
				text = "Press Restart and take the rescue drive out."
			}
		case bkStick:
			title, text = "The rescue drive is ready. All of it was read back and compared.", rsHowTo
		default:
			title, text = "This backup is sound.", "Every part of "+st.File+" is as it was saved."
		}
		card := mvCard(ui.HBox(9, mvIcon("check", ui.ToneGood), mvText(title, 14, ui.WeightBold, ui.ToneText)))
		if text != "" {
			card.Children = append(card.Children, mvText(text, 13, ui.WeightNormal, ui.ToneMuted))
		}
		page = []ui.Widget{card}
	} else {
		after := ""
		switch {
		case st.Do == bkBackup:
			after = "The drive was not changed. The unfinished file was removed."
		case st.Do == bkRestore && st.Erased:
			after = "The drive is not usable yet. Restore the same backup to it again to finish: what is already written is kept."
		case st.Do == bkRestore:
			after = "The drive was not changed."
		case st.Do == bkStick && st.Erased:
			after = "The USB drive was erased, but is not finished. Make the rescue drive again."
		case st.iso():
			after = "Nothing was changed, and no unfinished file is left."
		case st.Do == bkStick:
			after = "The USB drive was not changed."
		}
		if st.Canceled {
			page = []ui.Widget{ui.Notice("about", strings.TrimSpace("You stopped it. "+after), ui.ToneMuted)}
		} else {
			page = []ui.Widget{ui.Notice("safetyWarn", strings.TrimSpace(strings.TrimSuffix(st.Error, ".")+".\n"+after), ui.ToneBad)}
		}
	}
	for _, n := range st.Notes {
		page = append(page, ui.Notice("about", n, ui.ToneWarn))
	}
	if st.Log != "" {
		page = append(page, mvText("Log: "+st.Log, 12, ui.WeightNormal, ui.ToneMuted))
	}
	return page, append(foot, ui.PrimaryButton(mvIf(st.Done, "Done")+mvIf(!st.Done, "Back"), away))
}

// showMade shows a finished file in Explorer.
func (s *mvScreen) showMade(file string) ui.Widget {
	return ui.SecondaryButton("Show the file", "", func() {
		if err := s.eng.Show(file); err != nil {
			s.tell(err.Error(), ui.ToneBad)
			s.render()
		}
	})
}

func (s *mvScreen) listImages() {
	h := &s.backup
	go func() {
		all, err := s.eng.Images()
		s.Post(func() {
			h.images, h.listed = all, true
			if h.imgErr = ""; err != nil {
				h.imgErr = err.Error()
			}
			s.render()
		})
	}()
}

// withImage does one thing with a disk image and lists them again.
func (s *mvScreen) withImage(what string, do func() (string, error)) {
	h := &s.backup
	if h.doing != "" || s.busy() {
		return
	}
	h.doing, h.news, s.say = what, "", ""
	s.render()
	go func() {
		news, err := do()
		s.Post(func() {
			h.doing, h.news = "", news
			if err != nil {
				s.tell(strings.TrimSuffix(err.Error(), ".")+".", ui.ToneBad)
			}
			s.listImages()
			s.render()
		})
	}()
}

func imWhere(i imImage) string {
	if len(i.Letters) == 0 {
		return "without a drive letter"
	}
	return "as " + strings.Join(i.Letters, ": and ") + ":"
}

func (s *mvScreen) openImage() {
	h := &s.backup
	change := h.change
	go func() {
		p, err := s.eng.PickImage("Choose a disk image", h.folder, true)
		s.Post(func() {
			if err != nil {
				s.tell(err.Error(), ui.ToneBad)
				s.render()
			} else if p != "" {
				s.openImageFile(p, change)
			}
		})
	}()
}

func (s *mvScreen) openImageFile(p string, change bool) {
	name := flBase(p)
	s.withImage("Opening "+name, func() (string, error) {
		i, err := s.eng.ImageOpen(p, change)
		if err != nil {
			return "", err
		}
		if len(i.Letters) == 0 {
			return name + " is open, but Windows gave it no drive letter. Partitions can give it one.", nil
		}
		return name + " is open " + imWhere(i) + ".", nil
	})
}

func (s *mvScreen) imagesPage() (page, foot []ui.Widget) {
	h := &s.backup
	page = []ui.Widget{mvText("Opens an ISO, VHD or VHDX file, or one of your backups, as if it were a drive. It stays open until you close it or restart the computer.", 13, ui.WeightNormal, ui.ToneMuted)}
	if h.doing != "" {
		page = append(page, mvCard(ui.HBox(9, mvIcon("refresh", ui.ToneAccent), mvText(h.doing+"…", 13, ui.WeightSemibold, ui.ToneText))))
	} else if h.news != "" {
		page = append(page, ui.Notice("check", h.news, ui.ToneGood))
	}
	if h.imgErr != "" {
		page = append(page, ui.Notice("safetyWarn", h.imgErr, ui.ToneBad))
	}
	for _, i := range h.images {
		i := i
		name := mvText(filepath.Base(i.File), 14, ui.WeightBold, ui.ToneText)
		how := "files on it can be changed"
		if i.ReadOnly {
			how = "for reading only"
		}
		about := ui.VBox(4, name, mvText("Open "+imWhere(i)+", "+how, 12.5, ui.WeightNormal, ui.ToneText), mvText(filepath.Dir(i.File), 12.5, ui.WeightNormal, ui.ToneMuted))
		about.Grow, about.Shrink = 1, true
		row := ui.HBox(8, about)
		if len(i.Letters) > 0 {
			row.Children = append(row.Children, ui.SecondaryButton("Show files", "", func() {
				if err := s.eng.ImageShow(i.Letters[0]); err != nil {
					s.tell(err.Error(), ui.ToneBad)
					s.render()
				}
			}))
		}
		shut := ui.SecondaryButton("Close", "", func() {
			s.withImage("Closing "+filepath.Base(i.File), func() (string, error) {
				return filepath.Base(i.File) + " is closed.", s.eng.ImageClose(i)
			})
		})
		shut.Tooltip = "Closes " + filepath.Base(i.File) + " and keeps the file"
		s.hold(shut)
		row.Children = append(row.Children, shut)
		page = append(page, mvCard(row))
	}
	if h.listed && len(h.images) == 0 && h.imgErr == "" {
		page = append(page, mvText("No disk image is open.", 13, ui.WeightNormal, ui.ToneMuted))
	}
	change := ui.NewCheckbox("Allow changes", h.change, func(on bool) { h.change = on })
	change.Tooltip = "Lets you save and delete files on the disk image. An ISO file or a backup always opens for reading only."
	fresh := ui.SecondaryButton("New disk image…", "", func() {
		h.making, h.news, s.say = true, "", ""
		s.freeLetters()
		s.render()
	})
	iso := ui.SecondaryButton("New ISO file…", "", func() {
		h.iso.open, h.news, s.say = true, "", ""
		if h.iso.disc {
			s.lookDiscs()
		}
		s.render()
	})
	iso.Tooltip = "Makes an ISO file from a folder, a CD, a DVD or a Blu-ray disc"
	open := ui.PrimaryButton("Open a disk image…", s.openImage)
	s.hold(iso)
	s.hold(fresh)
	s.hold(open)
	return page, []ui.Widget{change, iso, fresh, open}
}

// freeLetters finds a letter for a new image; Windows knows them by itself.
func (s *mvScreen) freeLetters() {
	h := &s.backup
	go func() {
		all, err := s.eng.Letters()
		s.Post(func() {
			if err != nil {
				s.tell(err.Error(), ui.ToneBad)
			}
			used := map[string]bool{}
			for _, v := range all {
				used[v.Letter] = true
			}
			free := ptLetters(mvFacts{}, used)
			h.letters = free
			if (h.letter == "" || used[h.letter]) && len(free) > 0 {
				h.letter = free[len(free)-1]
			}
			s.render()
		})
	}()
}

func (s *mvScreen) newImage() (page, foot []ui.Widget) {
	h := &s.backup
	ext := [...]string{".vhdx", ".vhd"}[h.kind]
	form := mvCard(s.flPlace("Folder", h.folder, "Choose a folder for the disk image", func(p string) {
		h.folder = p
		s.keepPref(bkPrefFolder, p)
	}))
	h.title.MinW, h.title.MaxW, h.size.MinW, h.size.MaxW, h.label.MinW, h.label.MaxW = 340, 340, 120, 120, 230, 230
	bad := bkNameBlock(h.title.Value)
	h.title.Invalid = bad != "" && h.title.Value != ""
	gb, err := strconv.ParseInt(strings.TrimSpace(h.size.Value), 10, 64)
	n := imNew{File: filepath.Join(h.folder, h.title.Value+ext), Whole: h.whole, Letter: h.letter, Label: strings.TrimSpace(h.label.Value)}
	most := int64(imMost / growGiB)
	if h.kind == 1 {
		most = imMostVHD / growGiB
	}
	sizeBad := err != nil || gb < 1 || gb > most
	if !sizeBad {
		n.Bytes = gb * growGiB
	}
	h.size.Invalid = sizeBad && h.size.Value != ""
	labelBad := ptLabel(ptNTFS, n.Label)
	h.label.Invalid = labelBad != ""
	options := []ui.Option{}
	for _, l := range h.letters {
		options = append(options, ui.Option{Value: l, Text: l + ":"})
	}
	form.Children = append(form.Children,
		s.flOption("File name", h.title, ui.Text(ext, 13, ui.WeightNormal, ui.ToneMuted)),
		s.flOption("Size", h.size, mvText(fmt.Sprintf("GB, from 1 to %s", hpNumber(most)), 12.5, ui.WeightNormal, mvTone(h.size.Invalid))),
		s.flOption("Kind", flSeg([]string{"VHDX", "VHD, for old programs"}, h.kind, func(i int) { h.kind = i; s.render() })),
		s.flOption("Room", flSeg([]string{"Grows as you fill it", "Full size at once"}, map[bool]int{true: 1}[h.whole], func(i int) { h.whole = i == 1; s.render() })),
		s.flOption("Letter", sdSelect(90, options, h.letter, func(v string) { h.letter = v; s.render() })),
		s.flOption("Drive name", h.label))
	for _, why := range []string{mvIf(h.title.Invalid, bad), labelBad} {
		if why != "" {
			form.Children = append(form.Children, mvText(why, 12.5, ui.WeightNormal, ui.ToneBad))
		}
	}
	page = []ui.Widget{mvText("New disk image", 16, ui.WeightBold, ui.ToneText),
		mvText("Makes an empty file that works like a drive of its own. It is formatted with NTFS and opened right away.", 13, ui.WeightNormal, ui.ToneMuted), form}
	back := ui.SecondaryButton("Back", "", func() { h.making, s.say = false, ""; s.render() })
	run := ui.PrimaryButton("Create", func() {
		h.making = false
		s.withImage("Creating "+filepath.Base(n.File), func() (string, error) {
			i, err := s.eng.ImageCreate(n)
			if err != nil {
				return "", err
			}
			return filepath.Base(n.File) + " is ready and open " + imWhere(i) + ".", nil
		})
	})
	run.Disabled = h.folder == "" || bad != "" || sizeBad || labelBad != "" || h.letter == ""
	s.hold(run)
	return page, []ui.Widget{back, run}
}

func mvTone(bad bool) ui.Tone {
	if bad {
		return ui.ToneBad
	}
	return ui.ToneMuted
}
