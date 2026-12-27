//go:build drivetoolkit

package main

// The Full test view of the Health and speed page (rule 1006).

import (
	"fmt"
	"math"
	"strconv"

	ui "serverinventory/src/app/nativeui"
)

func fdSizeName(n int64) string {
	if n == 0 {
		return "All the free space"
	}
	return "Only " + sdSize(n)
}

func (s *mvScreen) fullPage() (page, foot []ui.Widget) {
	h := &s.speed
	runs := h.running(sdAtFull)
	r := h.shown[sdAtFull]
	switch {
	case runs:
		page, foot, r = append(page, s.speedProgress()), []ui.Widget{s.speedStop()}, h.st.Result
	case h.old && r != nil:
		line := mvText(fmt.Sprintf("Result from %s: %s: %s", uiWhen(r.At), r.Ask.Letter, r.Drive.Name), 13, ui.WeightSemibold, ui.ToneText)
		line.Grow, line.Shrink = 1, true
		page = append(page, mvCard(ui.HBox(12, line, ui.SecondaryButton("New test", "", func() { h.shown[sdAtFull], h.old = nil, false; s.render() }))))
	default:
		page = append(page, s.fullChoices())
		start := s.speedStart(mvIf(r == nil, "Start the test")+mvIf(r != nil, "Test again"), sdAsk{Letter: h.letter, Full: true, Part: h.part})
		if !h.agreed {
			start.Disabled = true
		}
		foot = append(foot, start)
	}
	if e := h.err[sdAtFull]; e != "" {
		page = append(page, ui.Notice("safetyWarn", e, ui.ToneBad))
	}
	if r == nil || r.Full == nil {
		s.speedNumbers()
		return page, foot
	}
	if !runs {
		page = append(page, s.speedVerdict(r)...)
		foot = append(s.resultButtons(r), foot...)
	}
	h.full = &fdMap{result: r.Full}
	page = append(page, h.full)
	s.speedNumbers()
	if runs {
		return page, foot
	}
	write, read := r.Full.speeds()
	row := ui.HBox(14, hpFigure("Written", fdSay(r.Full.Wrote), ""), hpFigure("Writing", sdNumber(write)+" MB/s", "On average"),
		hpFigure("Read back", fdSay(r.Full.Read), ""), hpFigure("Reading", sdNumber(read)+" MB/s", "On average"),
		hpFigure("Not as written", mvIf(r.Full.bad() == 0, "Nothing")+mvIf(r.Full.bad() > 0, fdSay(r.Full.bad())), ""))
	page = append(page, mvCard(row))
	if r.Full.GaveUp != "" {
		page = append(page, ui.Notice("safetyWarn", r.Full.GaveUp, ui.ToneWarn))
	}
	if len(r.Full.Bad) > 0 {
		var rows [][]string
		for _, x := range r.Full.Bad {
			rows = append(rows, x.row())
		}
		page = append(page, ui.NewMiniTable([]string{"What", "Place in the test", "How much"}, rows, nil))
		if more := r.Full.Spans - len(r.Full.Bad); more > 0 {
			page = append(page, mvText("and "+hpNumber(int64(more))+" more", 12.5, ui.WeightNormal, ui.ToneMuted))
		}
	}
	return page, foot
}

func (s *mvScreen) fullChoices() ui.Widget {
	h := &s.speed
	var sizes []ui.Option
	for _, n := range fdSizes {
		sizes = append(sizes, ui.Option{Value: fmt.Sprint(n), Text: fdSizeName(n)})
	}
	much := sdField("How much", sdSelect(180, sizes, fmt.Sprint(h.part), func(v string) { h.part, _ = strconv.ParseInt(v, 10, 64); h.agreed = false; s.render() }))
	what := "fills all the free space of the drive"
	if h.part > 0 {
		what = "writes " + sdSize(h.part) + " to the free space of the drive"
	}
	agree := "Fill the free space of " + h.letter + ": for the test"
	if h.part > 0 {
		agree = "Write " + sdSize(h.part) + " to " + h.letter + ": for the test"
	}
	tick := ui.NewConfirmTick(agree, func(on bool) { h.agreed = on; s.render() })
	tick.Checked = h.agreed
	return mvCard(ui.HBox(12, s.letterChoice(), much, ui.Spacer()),
		mvText("Finds drives that claim more room than they have, and places that do not keep data. The test "+what+
			", reads everything back, compares it, and removes it again. Your files are not touched.", 13, ui.WeightNormal, ui.ToneText),
		mvText("Best on a new or empty drive, because only free space can be tested. Programs cannot save to the drive meanwhile when it is filled. A USB stick can take hours, a large hard disk a day or two. You can stop at any time.", 12.5, ui.WeightNormal, ui.ToneMuted),
		tick)
}

// fdMap draws the test as one field for each part of it, colored by the
// worst that was found there.
type fdMap struct {
	ui.Node
	result *fdResult
	hover  int // 1 for the first part
}

const (
	fdMapRows = 6
	fdMapH    = 200.0
)

func (g *fdMap) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: fdMapH} }
func (g *fdMap) Layout(_ *ui.Ctx, r ui.Rect)          { g.Bounds = r }

func (g *fdMap) field(i int) ui.Rect {
	b, cols := g.Bounds, fdParts/fdMapRows
	w, h := (b.W-24)/float64(cols), (fdMapH-34-38)/fdMapRows
	return ui.Rect{X: b.X + 12 + float64(i%cols)*w, Y: b.Y + 34 + float64(i/cols)*h, W: w - 2, H: h - 2}
}

func (g *fdMap) Event(x *ui.Ctx, e *ui.Event) bool {
	if e.Kind != ui.MouseMove && e.Kind != ui.MouseLeave {
		return false
	}
	at := 0
	for i := 0; e.Kind == ui.MouseMove && i < len(g.result.Map); i++ {
		if g.field(i).Contains(e.Pos) {
			at = i + 1
		}
	}
	if at != g.hover {
		if g.hover, g.Tooltip = at, ""; at > 0 {
			r := g.result
			g.Tooltip = fmt.Sprintf("From %s to %s: %s", fdPlace(r.Of/fdParts*int64(at-1)), fdPlace(r.Of/fdParts*int64(at)), fdNames[r.Map[at-1]])
		}
		x.Invalidate()
	}
	return false
}

func fdColor(t ui.Theme, kind int) ui.Color {
	switch kind {
	case fdNothing:
		return t.Surface3
	case fdWritten:
		return t.Primary
	case fdGood:
		return ui.ToneGood.Color(t)
	case fdBits:
		return ui.ToneWarn.Color(t)
	}
	return ui.ToneBad.Color(t)
}

func (g *fdMap) Paint(x *ui.Ctx, c ui.Canvas) {
	t, b := x.Theme, g.Bounds
	c.FillRoundRect(b, 8, t.Surface)
	c.Text(t.SansFont(13, ui.WeightSemibold), t.Ink, b.X+12, b.Y+9, "The test from its beginning to its end")
	for i, kind := range g.result.Map {
		f := g.field(i)
		c.FillRoundRect(f, 2, fdColor(t, kind))
		if kind >= fdBits { // not by color alone
			m := math.Min(f.W, f.H) * 0.3
			mx, my := f.X+f.W/2, f.Y+f.H/2
			c.Line(ui.Point{X: mx - m, Y: my - m}, ui.Point{X: mx + m, Y: my + m}, 1.5, t.Surface)
			c.Line(ui.Point{X: mx + m, Y: my - m}, ui.Point{X: mx - m, Y: my + m}, 1.5, t.Surface)
		}
	}
	small, left := t.SansFont(12, ui.WeightNormal), b.X+12
	y := b.Bottom() - 26
	key := func(kind int, name string) {
		c.FillRoundRect(ui.Rect{X: left, Y: y + 3, W: 10, H: 10}, 2, fdColor(t, kind))
		c.Text(small, t.Muted, left+15, y, name)
		left += 15 + c.MeasureText(small, name).W + 18
	}
	key(fdNothing, "Not tested")
	key(fdWritten, "Written")
	key(fdGood, "Good")
	worst := map[int]bool{}
	for _, k := range g.result.Map {
		worst[k] = true
	}
	for k := fdBits; k < fdKinds; k++ {
		if worst[k] {
			key(k, fdNames[k])
		}
	}
	c.StrokeRoundRect(b, 8, 1, t.LineToken)
}
