//go:build drivetoolkit

package main

// The page that makes a rescue USB drive, and the window on a computer that
// was started from one (rule 1020).

import (
	"fmt"

	ui "serverinventory/src/app/nativeui"
)

const rsHowTo = "To use it, connect it to the computer together with the drive that has your backup. Turn the computer on, open its start menu (often F12, F11, F8 or Esc right after switching on) and choose the USB drive."

func (s *mvScreen) stickPage() (page, foot []ui.Widget) {
	h := &s.backup
	page = []ui.Widget{mvText("Starts a computer when Windows no longer does, and puts a backup back on its drive. It is made from this computer's own Windows Recovery and has this program on it.", 13, ui.WeightNormal, ui.ToneMuted)}
	if s.facts == nil || s.readErr != "" {
		return append(page, s.waiting()), nil
	}
	if !s.facts.UEFI {
		return append(page, ui.Notice("safetyWarn", rsOldStart+".", ui.ToneWarn)), nil
	}
	page = append(page, mvText("Which USB drive? 2 GB is enough.", 13, ui.WeightSemibold, ui.ToneText))
	var picked *mvDisk
	under, any := 0, false // what comes next stands right under the picked drive
	for _, d := range s.facts.Disks {
		d := d
		if !rsBuses[d.Bus] {
			continue
		}
		any = true
		why := rsBlock(*s.facts, d)
		if why == "" && d.Number == h.stick {
			picked = &d
		}
		card := s.bkCard(d, why, d.Number == h.stick, func() {
			if h.stick != d.Number {
				h.stick, h.agreed = d.Number, false
			}
			s.say = ""
			s.render()
		})
		if why == "" {
			card.Children = append(card.Children, mvText("On it now: "+mvHolds(d), 12.5, ui.WeightNormal, ui.ToneText))
		}
		page = append(page, card)
		if picked != nil && under == 0 {
			under = len(page)
		}
	}
	if !any {
		return append(page, mvText("No USB drive is connected. Plug one in and press Refresh.", 13, ui.WeightNormal, ui.ToneMuted)), nil
	}
	if picked == nil {
		return page, nil
	}
	page, rest := page[:under:under], page[under:]
	page = append(page, mvText("Keep your backup on another drive, one without BitLocker. The rescue drive cannot open a locked drive or a network folder.", 12.5, ui.WeightNormal, ui.ToneMuted))
	if picked.Bytes > rsMost+growGiB {
		page = append(page, mvText("Only 32 GB of this drive can be used while it is a rescue drive.", 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	page = append(page, ui.Notice("safetyWarn", fmt.Sprintf("Everything on %s is erased: %s.", mvDriveName(*picked), mvHolds(*picked)), ui.ToneBad))
	tick := s.eraseTick(*picked)
	run := ui.PrimaryButton("Erase and make it", func() {
		if h.agreed {
			s.startBackup(bkAsk{Do: bkStick, Disk: *picked})
		}
	})
	run.DangerFill = true
	set := func() { run.Disabled = !h.agreed || s.reading; s.hold(run) }
	set()
	tick.OnChange = func(on bool) { h.agreed = on; set(); s.Relay() }
	return append(append(page, tick), rest...), []ui.Widget{run}
}

// eraseTick names the drive that is erased; it is ticked before anything is.
func (s *mvScreen) eraseTick(d mvDisk) *ui.ConfirmTick {
	tick := ui.NewConfirmTick(fmt.Sprintf("Erase %s (%s%s), disk %d", mvDriveName(d), vmFormatBytes(d.Bytes), mvIf(d.Serial != "", ", serial "+d.Serial), d.Number), nil)
	tick.Checked = s.backup.agreed
	return tick
}

// rescueHead takes away what only an installed Windows has.
func (s *mvScreen) rescueHead(gear *ui.IconButton) {
	s.tabs.Hidden, gear.Hidden = true, true
	s.head.Children = append([]ui.Widget{mvText("Drive Toolkit rescue drive", 16, ui.WeightBold, ui.ToneText)}, s.head.Children...)
}

func (s *mvScreen) leaveButtons() []ui.Widget {
	leave := func(restart bool) func() {
		return func() {
			if err := s.eng.Leave(restart); err != nil {
				s.tell(err.Error(), ui.ToneBad)
				s.render()
			}
		}
	}
	off, again := ui.SecondaryButton("Turn off", "", leave(false)), ui.SecondaryButton("Restart", "", leave(true))
	off.Disabled, again.Disabled = s.busy(), s.busy()
	return []ui.Widget{off, again}
}

// findBackups reads the drives and looks for backups on them.
func (s *mvScreen) findBackups() {
	h := &s.backup
	if h.searching || s.reading || s.busy() {
		return
	}
	h.searching, h.searched, h.found, s.say = true, false, nil, ""
	s.read()
	go func() {
		all, err := s.eng.FindBackups()
		s.Post(func() {
			h.searching, h.searched, h.found = false, err == nil, all
			if err != nil {
				s.tell(err.Error(), ui.ToneBad)
			}
			s.render()
		})
	}()
}

// foundPage lists the backups that are on the connected drives.
func (s *mvScreen) foundPage() (page, foot []ui.Widget) {
	h := &s.backup
	look := ui.PrimaryButton("Find my backups", s.findBackups)
	look.Disabled = h.searching
	page = []ui.Widget{mvCard(mvText("Put a backup back on a drive", 14, ui.WeightBold, ui.ToneText),
		mvText("Connect the drive with your backup, then press the button. The drives are only read until you choose where to restore to and agree.", 13, ui.WeightNormal, ui.ToneMuted),
		ui.HBox(0, look, ui.Spacer()))}
	if h.searching {
		return append(page, mvText("Looking on all connected drives…", 13, ui.WeightNormal, ui.ToneMuted)), nil
	}
	if s.readErr != "" {
		page = append(page, s.waiting())
	}
	if h.searched && len(h.found) == 0 {
		page = append(page, ui.Notice("about", "No backup was found. Check that its drive is connected and not locked by BitLocker, wait a moment and look again.", ui.ToneWarn))
	}
	for _, f := range h.found {
		f := f
		d := f.Info.Record.disk()
		card := mvCard(mvText(mvDriveName(d)+", saved "+uiWhen(f.Info.Record.At), 14, ui.WeightBold, ui.ToneText),
			mvText(fmt.Sprintf("From %s  ·  %s drive  ·  %s saved", vmNonEmpty(f.Info.Record.Computer, "an unnamed computer"), vmFormatBytes(d.Bytes), vmFormatBytes(f.Info.Bytes)), 12.5, ui.WeightNormal, ui.ToneMuted),
			mvText(f.File+" on "+f.Drive, 12.5, ui.WeightNormal, ui.ToneMuted),
			ui.HBox(0, ui.SecondaryButton("Use this backup", "", func() { s.loadBackup(f.File) }), ui.Spacer()))
		page = append(page, card)
	}
	return page, nil
}
