//go:build drivetoolkit

package main

// The Health history view of the Health and speed page (rule 1007), and the
// check in the background (rule 1008).

import (
	"fmt"
	"math"
	"strconv"
	"time"

	ui "serverinventory/src/app/nativeui"
)

type hhScreen struct {
	drives   []hhDrive
	loaded   bool
	key      string // the drive shown
	metric   int
	watch    hhWatch
	every    int
	changing bool
	err      string
}

// loadHistory reads what is kept. No drive is asked (rule 461).
func (s *mvScreen) loadHistory() {
	go func() {
		all, watch := s.eng.HealthPast(), s.eng.HealthWatch()
		s.Post(func() { s.historyNow(all, watch); s.render() })
	}()
}

func (s *mvScreen) historyNow(all []hhDrive, watch hhWatch) {
	h := &s.speed.hh
	h.drives, h.watch, h.loaded = all, watch, true
	if h.every == 0 {
		if h.every = watch.Hours; h.every == 0 {
			h.every = 6
		}
	}
	if h.drive() == nil && len(all) > 0 {
		h.key = all[0].Key
	}
}

// hhStart tells about a drive that got worse while the window was closed.
func (s *mvScreen) hhStart() {
	w := s.eng.HealthWatch()
	if s.speed.hh.watch = w; w.Alert != "" {
		s.ended = mvEnded{"A drive got worse", w.Alert, mvTabHealth, ui.ToneBad}
	}
}

// hhMessage is what the background found, until a person says OK.
func (s *mvScreen) hhMessage() []ui.Widget {
	h := &s.speed.hh
	if h.watch.Alert == "" {
		return nil
	}
	text := mvText(h.watch.Alert, 13, ui.WeightNormal, ui.ToneText)
	words := ui.VBox(2, mvText("Found by the background check, "+uiWhen(h.watch.AlertAt), 14, ui.WeightBold, ui.ToneText), text,
		mvText("Save the files you cannot lose somewhere else first.", 12.5, ui.WeightNormal, ui.ToneMuted))
	words.Grow, words.Shrink = 1, true
	return []ui.Widget{mvCard(ui.HBox(12, mvIcon("safetyWarn", ui.ToneBad), words, ui.SecondaryButton("I have seen this", "", func() {
		if err := s.eng.HealthSeen(); err != nil {
			s.shell.toast.Notice("This could not be saved: "+err.Error(), true)
		}
		h.watch.Alert = ""
		s.render()
	})))}
}

func (h *hhScreen) drive() *hhDrive {
	for i := range h.drives {
		if h.drives[i].Key == h.key {
			return &h.drives[i]
		}
	}
	return nil
}

func (s *mvScreen) historyPage() (page, foot []ui.Widget) {
	h := &s.speed.hh
	page = s.hhMessage()
	if !h.loaded {
		return append(page, mvCard(mvText("Reading what is kept…", 13, ui.WeightNormal, ui.ToneMuted))), nil
	}
	d := h.drive()
	if d == nil {
		text := "Every time Condition reads the drives, what they say is kept here, so that you can see what changes."
		if s.shell.Limited {
			text += " Condition needs administrator rights. The background check below does not."
		}
		return append(page, mvCard(mvText("No history yet", 14, ui.WeightBold, ui.ToneText), mvText(text, 13, ui.WeightNormal, ui.ToneMuted)), s.watchCard()), nil
	}
	if !d.has(hhMetrics[h.metric]) {
		for i, m := range hhMetrics {
			if d.has(m) {
				h.metric = i
				break
			}
		}
	}
	var drives, metrics []ui.Option
	for i := range h.drives {
		drives = append(drives, ui.Option{Value: h.drives[i].Key, Text: h.drives[i].title()})
	}
	for i, m := range hhMetrics {
		if d.has(m) {
			metrics = append(metrics, ui.Option{Value: fmt.Sprint(i), Text: m.name})
		}
	}
	last := d.last()
	word := hpWords[last.Level]
	when := mvText(fmt.Sprintf("%s, last read %s", dlCount(len(d.Points), "report"), uiWhen(last.At)), 12.5, ui.WeightNormal, ui.ToneMuted)
	card := mvCard(ui.HBox(12, sdField("Drive", sdSelect(320, drives, h.key, func(k string) { h.key = k; s.render() })),
		sdField("What", sdSelect(230, metrics, fmt.Sprint(h.metric), func(v string) { h.metric, _ = strconv.Atoi(v); s.render() })), ui.Spacer()),
		ui.HBox(8, mvIcon(word.icon, word.tone), ui.Text(word.text, 13, ui.WeightSemibold, word.tone), when))
	if text, worse := d.since(); text != "" {
		line := mvText(text, 13, ui.WeightNormal, ui.ToneText)
		if worse {
			line.Tone = ui.ToneWarn
		}
		card.Children = append(card.Children, line)
	}
	graph := newHhGraph(d, hhMetrics[h.metric])
	page = append(page, card, graph)
	if rows := d.events(); len(rows) > 0 {
		page = append(page, ui.NewMiniTable([]string{"When", "What got worse"}, rows, nil))
	}
	page = append(page, s.watchCard())
	open := *d
	forget := ui.SecondaryButton("Remove this history", "", func() {
		if err := s.eng.HealthForget(open.Key); err != nil {
			s.shell.toast.Notice("The history could not be removed: "+err.Error(), true)
			return
		}
		s.historyNow(s.eng.HealthPast(), s.eng.HealthWatch())
		s.render()
	})
	forget.Tooltip = "Removes what is kept about this drive. Nothing on the drive changes."
	return page, []ui.Widget{forget, ui.SecondaryButton("Save as a table…", "", func() {
		name := "Health of " + hhPlain(open.Name) + " " + time.Now().Format("2006-01-02") + ".csv"
		if path, err := s.eng.SaveTable(name, open.write); err != nil {
			s.shell.toast.Notice("The table could not be saved: "+err.Error(), true)
		} else if path != "" {
			s.shell.toast.Notice("Saved as "+path, false)
		}
	})}
}

// hhPlain is a name that can be part of a file's name.
func hhPlain(name string) string {
	out := []rune(name)
	for i, r := range out {
		if r < 32 || r == '<' || r == '>' || r == ':' || r == '"' || r == '/' || r == '\\' || r == '|' || r == '?' || r == '*' {
			out[i] = ' '
		}
	}
	return string(out)
}

// watchCard turns the check in the background on and off.
func (s *mvScreen) watchCard() ui.Widget {
	h := &s.speed.hh
	on := ui.NewCheckbox("Check the drives in the background and tell me when one gets worse", h.watch.Hours > 0, func(on bool) {
		hours := 0
		if on {
			hours = h.every
		}
		s.setWatch(hours)
	})
	on.Disabled = h.changing
	var options []ui.Option
	for _, n := range hhEvery {
		options = append(options, ui.Option{Value: fmt.Sprint(n), Text: hhEveryName(n)})
	}
	every := sdSelect(150, options, fmt.Sprint(h.every), func(v string) {
		if h.every, _ = strconv.Atoi(v); h.watch.Hours > 0 {
			s.setWatch(h.every)
			return
		}
		s.render()
	})
	every.Disabled = h.changing
	text, bad := h.watch.text(time.Now())
	if h.changing {
		text, bad = "Asking Windows…", false
	}
	state := mvText(text, 12.5, ui.WeightNormal, ui.ToneMuted)
	if bad {
		state.Tone = ui.ToneWarn
	}
	card := mvCard(ui.HBox(12, on, ui.Spacer(), every), state,
		mvText("Windows' Task Scheduler starts Drive Toolkit for a few seconds without a window. It only reads what the drives say about themselves, lets sleeping drives sleep, and runs without administrator rights.", 12.5, ui.WeightNormal, ui.ToneMuted))
	if h.err != "" {
		card.Children = append(card.Children, ui.Notice("safetyWarn", h.err, ui.ToneBad))
	}
	return card
}

func (s *mvScreen) setWatch(hours int) {
	h := &s.speed.hh
	if h.changing {
		return
	}
	h.changing, h.err = true, ""
	before := h.watch.At
	s.render()
	go func() {
		err := s.eng.SetHealthWatch(hours)
		// The first check runs at once; it says whether the drives answer.
		for i := 0; err == nil && hours > 0 && i < 40 && !s.eng.HealthWatch().At.After(before); i++ {
			mvRest(500 * time.Millisecond)
		}
		all, watch := s.eng.HealthPast(), s.eng.HealthWatch()
		s.Post(func() {
			if h.changing = false; err != nil {
				h.err = err.Error()
			}
			s.historyNow(all, watch)
			s.render()
		})
	}()
}

// hhGraph draws one number of a drive over time.
type hhGraph struct {
	ui.Node
	metric hhMetric
	at     []time.Time
	v      []float64
	hover  int // 1 for the first
}

const hhGraphH = 220.0

func newHhGraph(d *hhDrive, m hhMetric) *hhGraph {
	g := &hhGraph{metric: m}
	for _, p := range d.Points {
		if v := m.of(p); v != hpNone {
			g.at, g.v = append(g.at, p.At), append(g.v, v)
		}
	}
	return g
}

func (g *hhGraph) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: hhGraphH} }
func (g *hhGraph) Layout(_ *ui.Ctx, r ui.Rect)          { g.Bounds = r }

func (g *hhGraph) plot() ui.Rect {
	b := g.Bounds
	return ui.Rect{X: b.X + 92, Y: b.Y + 42, W: b.W - 92 - 24, H: b.H - 42 - 34}
}

// span is the lowest and the highest line. It never makes a small change of
// a steady number look large without saying the numbers beside it.
func (g *hhGraph) span() (low, high float64) {
	if len(g.v) == 0 {
		return 0, 1
	}
	low, high = g.v[0], g.v[0]
	for _, v := range g.v {
		low, high = math.Min(low, v), math.Max(high, v)
	}
	if low == high {
		if high++; low >= 1 {
			low--
		}
	}
	return low, high
}

func (g *hhGraph) point(i int) ui.Point {
	p := g.plot()
	low, high := g.span()
	x := p.X + p.W/2
	if all := g.at[len(g.at)-1].Sub(g.at[0]); all > 0 {
		x = p.X + p.W*float64(g.at[i].Sub(g.at[0]))/float64(all)
	}
	return ui.Point{X: x, Y: p.Bottom() - p.H*(g.v[i]-low)/(high-low)}
}

func (g *hhGraph) Event(x *ui.Ctx, e *ui.Event) bool {
	if e.Kind != ui.MouseMove && e.Kind != ui.MouseLeave {
		return false
	}
	at := 0
	if e.Kind == ui.MouseMove && g.Bounds.Contains(e.Pos) {
		best := math.Inf(1)
		for i := range g.v {
			if far := math.Abs(g.point(i).X - e.Pos.X); far < best {
				best, at = far, i+1
			}
		}
	}
	if at != g.hover {
		if g.hover, g.Tooltip = at, ""; at > 0 {
			g.Tooltip = uiWhen(g.at[at-1]) + ": " + g.metric.say(g.v[at-1])
		}
		x.Invalidate()
	}
	return false
}

func (g *hhGraph) Paint(x *ui.Ctx, c ui.Canvas) {
	t, b, p := x.Theme, g.Bounds, g.plot()
	c.FillRoundRect(b, 8, t.Surface)
	small := t.SansFont(12, ui.WeightNormal)
	c.Text(t.SansFont(13, ui.WeightSemibold), t.Ink, b.X+12, b.Y+9, g.metric.name)
	if n := len(g.v); n > 0 {
		now := "now " + g.metric.say(g.v[n-1])
		c.Text(small, t.Muted, b.Right()-12-c.MeasureText(small, now).W, b.Y+10, now)
		low, high := g.span()
		said := ""
		for i := 0; i <= 2; i++ {
			y := p.Bottom() - p.H*float64(i)/2
			c.FillRect(ui.Rect{X: p.X, Y: y, W: p.W, H: 1}, t.LineToken)
			if text := g.metric.say(low + (high-low)*float64(i)/2); text != said && (i != 1 || high-low >= 2) {
				said = text
				c.Text(small, t.Muted, p.X-10-c.MeasureText(small, text).W, y-8, text)
			}
		}
		from, to := uiDay(g.at[0]), uiDay(g.at[n-1])
		if from == to {
			from, to = uiWhen(g.at[0]), uiWhen(g.at[n-1])
		}
		if n == 1 {
			c.Text(small, t.Muted, p.X, p.Bottom()+10, from+". The line begins with the next report.")
		} else {
			c.Text(small, t.Muted, p.X, p.Bottom()+10, from)
			c.Text(small, t.Muted, p.Right()-c.MeasureText(small, to).W, p.Bottom()+10, to)
		}
		if g.hover > 0 && g.hover <= n {
			c.FillRect(ui.Rect{X: g.point(g.hover-1).X - .5, Y: p.Y, W: 1, H: p.H}, t.Muted)
		}
		for i := 1; i < n; i++ {
			c.Line(g.point(i-1), g.point(i), 2, t.Primary)
		}
		for i := range g.v {
			r := 0.0
			if n <= 40 {
				r = 3
			}
			if i == n-1 || i == g.hover-1 {
				r = 4.5
			}
			if r > 0 {
				at := g.point(i)
				c.FillRoundRect(ui.Rect{X: at.X - r - 1.5, Y: at.Y - r - 1.5, W: 2*r + 3, H: 2*r + 3}, r+1.5, t.Surface)
				c.FillRoundRect(ui.Rect{X: at.X - r, Y: at.Y - r, W: 2 * r, H: 2 * r}, r, t.Primary)
			}
		}
	}
	c.StrokeRoundRect(b, 8, 1, t.LineToken)
}
