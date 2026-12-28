//go:build drivetoolkit

package main

// The form for a new ISO file, on the Disk images page (rule 1021).

import (
	"path/filepath"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

type dscForm struct {
	open    bool
	disc    bool   // from a disc, not from a folder
	folder  string // what goes into the file
	letter  string // the drive with the disc
	discs   []dscDisc
	listed  bool
	looking bool
	title   *ui.TextField
	label   *ui.TextField
}

func (s *mvScreen) initISO() {
	f := &s.backup.iso
	f.title = ui.NewTextField("Name of the file", func(string) { s.render() })
	f.label = ui.NewTextField("Name of the disc", func(string) { s.render() })
}

// isoFrom opens the form for an ISO file made of this folder. It starts
// nothing.
func (s *mvScreen) isoFrom(folder string) {
	h := &s.backup
	if s.tab != mvTabBackup {
		s.tabs.Pick(mvTabBackup)
	}
	if h.st.Running {
		s.render()
		s.shell.toast.Notice("Wait until this is finished.", true)
		return
	}
	h.view, h.making, h.ended, h.news, s.say = bkViewImages, false, false, "", ""
	h.iso.open, h.iso.disc = true, false
	s.dscPick(folder)
	s.render()
}

// dscPick takes a folder and names the file after it.
func (s *mvScreen) dscPick(folder string) {
	f := &s.backup.iso
	f.folder = folder
	name := dscLabel(folder[strings.LastIndexAny(folder, `\/`)+1:])
	if len(folder) <= 3 {
		name = "Drive " + strings.ToUpper(strings.TrimRight(folder, `:\`))
	}
	f.title.SetValue(name)
	f.label.SetValue(name)
}

// lookDiscs asks the disc drives what is in them.
func (s *mvScreen) lookDiscs() {
	f := &s.backup.iso
	if f.looking {
		return
	}
	f.looking = true
	go func() {
		all, err := s.eng.Discs()
		s.Post(func() {
			f.looking, f.listed, f.discs = false, true, all
			if err != nil {
				s.tell(err.Error(), ui.ToneBad)
			}
			ready, still := []dscDisc{}, false
			for _, d := range all {
				if d.Why == "" {
					ready = append(ready, d)
					still = still || d.Letter == f.letter
				}
			}
			if !still {
				if f.letter = ""; f.disc {
					f.title.SetValue("")
				}
			}
			if len(ready) == 1 && f.disc {
				s.dscDisc(ready[0])
			}
			s.render()
		})
	}()
}

func (s *mvScreen) dscDisc(d dscDisc) {
	f := &s.backup.iso
	if f.letter != d.Letter || f.title.Value == "" {
		name := dscLabel(d.Label)
		if name == "" || bkNameBlock(name) != "" {
			name = "Disc"
		}
		f.title.SetValue(name)
	}
	f.letter = d.Letter
}

func (s *mvScreen) dscPage() (page, foot []ui.Widget) {
	h := &s.backup
	f := &h.iso
	about := "Puts a folder with everything in it into one ISO file. Every file is compared with the original afterwards. An ISO file made this way does not start a computer."
	if f.disc {
		about = "Copies a whole CD, DVD or Blu-ray disc into one ISO file, byte for byte. A disc that starts a computer still does so from the ISO file. Music CDs and copy-protected discs cannot be copied."
	}
	from := map[bool]int{true: 1}[f.disc]
	page = []ui.Widget{mvText("New ISO file", 16, ui.WeightBold, ui.ToneText),
		ui.HBox(0, flSeg([]string{"From a folder", "From a disc"}, from, func(i int) {
			if f.disc == (i == 1) {
				return
			}
			f.disc, s.say = i == 1, ""
			f.title.SetValue("")
			if f.disc {
				f.letter = ""
				s.lookDiscs()
			} else if f.folder != "" {
				s.dscPick(f.folder)
			}
			s.render()
		}), ui.Spacer()),
		mvText(about, 13, ui.WeightNormal, ui.ToneMuted)}
	if f.disc {
		page = append(page, s.dscDiscs()...)
	} else {
		page = append(page, mvCard(s.flPlace("Folder", f.folder, "Choose the folder to put into an ISO file", s.dscPick)))
	}

	f.title.MinW, f.title.MaxW, f.label.MinW, f.label.MaxW = 340, 340, 340, 340
	bad, labelBad := bkNameBlock(f.title.Value), ""
	f.title.Invalid = bad != "" && f.title.Value != ""
	to := mvCard(s.flPlace("Save in", h.folder, "Choose where to save the ISO file", func(p string) {
		h.folder = p
		s.keepPref(bkPrefFolder, p)
	}), s.flOption("File name", f.title, ui.Text(".iso", 13, ui.WeightNormal, ui.ToneMuted)))
	if !f.disc {
		labelBad = dscLabelBlock(strings.TrimSpace(f.label.Value))
		to.Children = append(to.Children, s.flOption("Disc name", f.label))
	}
	f.label.Invalid = labelBad != ""
	inside := !f.disc && f.folder != "" && h.folder != "" && dscInside(h.folder, f.folder)
	for _, why := range []string{mvIf(f.title.Invalid, bad), labelBad, mvIf(inside, "The ISO file cannot be saved in the folder it is made of. Choose another place.")} {
		if why != "" {
			to.Children = append(to.Children, mvText(why, 12.5, ui.WeightNormal, ui.ToneBad))
		}
	}
	page = append(page, to)

	back := ui.SecondaryButton("Back", "", func() { f.open, s.say = false, ""; s.render() })
	run := ui.PrimaryButton("Make the ISO file", func() {
		ask := bkAsk{Do: bkFolderISO, From: f.folder, Label: strings.TrimSpace(f.label.Value), File: filepath.Join(h.folder, f.title.Value+".iso")}
		if f.disc {
			ask.Do, ask.From, ask.Label = bkDiscISO, f.letter, ""
		}
		s.startBackup(ask)
	})
	source := f.folder
	if f.disc {
		source = f.letter
	}
	run.Disabled = source == "" || h.folder == "" || bad != "" || labelBad != "" || inside
	s.hold(run)
	return page, []ui.Widget{back, run}
}

// dscDiscs shows the disc drives to pick from.
func (s *mvScreen) dscDiscs() (out []ui.Widget) {
	f := &s.backup.iso
	if f.looking || !f.listed {
		return []ui.Widget{mvText("Looking for discs…", 13, ui.WeightNormal, ui.ToneMuted)}
	}
	for _, d := range f.discs {
		d := d
		name := mvText(d.name(), 14, ui.WeightBold, ui.ToneText)
		card := mvCard(name)
		if d.Why != "" {
			name.Tone = ui.ToneMuted
			card.Children = append(card.Children, mvText(d.Why+".", 12.5, ui.WeightNormal, ui.ToneWarn))
			out = append(out, card)
			continue
		}
		card.Children = append(card.Children, mvText(spSize(d.Bytes)+" to copy", 12.5, ui.WeightNormal, ui.ToneMuted))
		if d.Letter != f.letter {
			card.Cursor, card.OnClick = ui.CursorHand, func() { s.dscDisc(d); s.say = ""; s.render() }
		}
		card.StyleFn = func(x *ui.Ctx) ui.Style {
			st := ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineStrong, BorderW: 1, Radius: 8, Padding: ui.Uniform(14)}
			if d.Letter == f.letter {
				st.Border, st.BorderW, st.Background = x.Theme.Primary, 2, x.Theme.RowSelected
			}
			return st
		}
		out = append(out, card)
	}
	if len(f.discs) == 0 {
		out = append(out, mvText("This computer has no disc drive, or it is not connected.", 13, ui.WeightNormal, ui.ToneMuted))
	}
	again := ui.SecondaryButton("Look again", "refresh", func() { s.lookDiscs(); s.render() })
	return append(out, ui.HBox(0, again, ui.Spacer()))
}
