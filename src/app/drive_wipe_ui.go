//go:build drivetoolkit

package main

import (
	"fmt"
	"math"

	ui "serverinventory/src/app/nativeui"
)

// wipeRunning is the page while a drive is erased for good (rule 1017).
func (s *mvScreen) wipeRunning() (page, foot []ui.Widget) {
	h := &s.part
	own, st := h.c.How == wpOwn, h.st.Wipe
	h.bar, h.pct, h.note = &mvBar{}, ui.Text("", 14, ui.WeightBold, ui.ToneText), mvText("", 12.5, ui.WeightNormal, ui.ToneMuted)
	steps := ui.VBox(8)
	for i, name := range wpStepNames {
		if own && i > wpStepClear {
			name = []string{"", "The drive erases itself", "Compare samples from all over the drive"}[i]
		}
		icon, tone, ink, weight := "", ui.ToneMuted, ui.ToneMuted, ui.WeightNormal
		if i < st.Step {
			icon, tone = "check", ui.ToneGood
		} else if i == st.Step {
			icon, tone, ink, weight = "refresh", ui.ToneAccent, ui.ToneText, ui.WeightSemibold
		}
		steps.Children = append(steps.Children, ui.HBox(9, mvIcon(icon, tone), mvText(name, 13, weight, ink)))
	}
	card := mvCard(ui.HBox(12, mvText("Erasing "+mvDriveName(h.c.Disk), 14, ui.WeightBold, ui.ToneText), ui.Spacer(), h.pct))
	if !own {
		card.Children = append(card.Children, h.bar, h.note)
	}
	card.Children = append(card.Children, steps)
	s.wipeNumbers()
	page = []ui.Widget{card, mvText("You can keep using this computer. Leave the drive connected.", 12.5, ui.WeightNormal, ui.ToneMuted)}
	stop := ui.SecondaryButton("Stop", "", nil)
	if stop.Disabled = s.halting; own {
		stop.Disabled, stop.Tooltip = true, "The drive's own erase cannot be stopped"
	}
	stop.OnClick = func() {
		s.halting = true
		stop.Disabled = true
		s.eng.PartStop()
		s.Relay()
	}
	return page, []ui.Widget{stop}
}

func (s *mvScreen) wipeNumbers() {
	h := &s.part
	if h.bar == nil || h.c.How != wpAll {
		return
	}
	st := h.st.Wipe
	done := st.Copied + st.Checked
	h.bar.Part = 0
	if st.Total > 0 {
		h.bar.Part = math.Min(1, float64(done)/float64(st.Total))
	}
	h.pct.Text = fmt.Sprintf("%d%%", int(h.bar.Part*100))
	h.note.Text = "Overwritten " + vmFormatBytes(st.Copied) + " of " + vmFormatBytes(st.Total/2)
	if st.Step == wpStepCheck {
		h.note.Text = "Read back " + vmFormatBytes(st.Checked) + " of " + vmFormatBytes(st.Total/2)
	}
	if st.Rate > 0 && st.Total > done {
		h.note.Text += "  ·  " + spSize(int64(st.Rate)) + "/s  ·  about " + mvTimeLeft(float64(st.Total-done)/st.Rate) + " left"
	}
}
