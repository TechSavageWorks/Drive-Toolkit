//go:build drivetoolkit

package main

// The views of the Drive health page (rules 1002, 1003, 1006 and 1007), and
// the speed test, the read test and earlier results among them.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The views of the Drive health page.
const (
	sdViewHealth = iota
	sdViewHistory
	sdViewSpeed
	sdViewThrough
	sdViewFull
	sdViewPast
)

// sdViewOf is the view of each test.
var sdViewOf = [sdAtAll]int{sdViewSpeed, sdViewThrough, sdViewFull}

type sdScreen struct {
	view    int
	letters []string
	letter  string
	set     int
	own     sdTest
	size    int64
	runs    int
	mix     bool
	noWrite bool
	st      sdStatus
	shown   [sdAtAll]*sdResult // what each of the tests shows
	old     bool               // shown came from the list of earlier results
	past    []sdResult
	loaded  bool
	test    int // the picked number
	way     int
	watched bool
	halting bool
	err     [sdAtAll]string
	part    int64 // how much the full test tests
	agreed  bool  // to it
	full    *fdMap
	hh      hhScreen
	sel     string // in the list of earlier results
	list    *ui.List
	grid    *sdGrid
	graph   *sdGraph
	now     *ui.Label
	doing   *ui.Label
	bar     *mvBar
}

func (h *sdScreen) load(p *mvPrefs) {
	h.size, h.runs, h.own = growGiB, 5, sdTest{growMiB, false, 1, 1}
	var was struct {
		Set  int
		Size int64
		Runs int
		Mix  bool
		Own  sdTest
	}
	if p.get("speedTest", &was) && was.Set >= 0 && was.Set < len(sdSets) {
		ask := sdAsk{Letter: "C", Size: was.Size, Runs: was.Runs, Seconds: sdSeconds, Tests: []sdTest{was.Own}}
		if ask.check() == nil {
			h.set, h.size, h.runs, h.mix, h.own = was.Set, was.Size, was.Runs, was.Mix, was.Own
		}
	}
}

func (s *mvScreen) keepSpeedChoice() {
	h := &s.speed
	h.err[sdAtSpeed] = ""
	_ = s.shell.Prefs.set("speedTest", map[string]any{"Set": h.set, "Size": h.size, "Runs": h.runs, "Mix": h.mix, "Own": h.own})
	s.render()
}

func (h *sdScreen) ask() sdAsk {
	a := sdAsk{Letter: h.letter, Size: h.size, Runs: h.runs, Seconds: sdSeconds, Mix: h.mix && !h.noWrite, NoWrite: h.noWrite, Tests: sdSets[h.set].tests}
	if h.set == sdSetOwn {
		a.Tests = []sdTest{h.own}
	}
	return a
}

// pickView opens one of the views. Nothing asks a drive for anything here:
// Windows knows the letters by itself (rule 461).
func (s *mvScreen) pickView(view int) {
	h := &s.speed
	h.view, s.say = view, ""
	if view == sdViewHistory {
		s.loadHistory()
	}
	if !h.loaded {
		h.loaded = true
		go func() {
			all, err := s.eng.Letters()
			past := s.eng.SpeedPast()
			s.Post(func() {
				h.past = past
				for _, v := range all {
					h.letters = append(h.letters, v.Letter)
				}
				if len(h.letters) > 0 && h.letter == "" {
					h.letter = h.letters[0]
					for _, l := range h.letters {
						if l == "C" {
							h.letter = l
						}
					}
				}
				if err != nil {
					h.err = [sdAtAll]string{err.Error(), err.Error(), err.Error()}
				}
				s.render()
			})
		}()
	}
	s.render()
}

func (s *mvScreen) startSpeed(ask sdAsk) {
	h := &s.speed
	if s.busy() || s.reading {
		return
	}
	s.eng.StopScan() // it would use the drive too
	at := ask.at()
	h.agreed = false
	h.err[at], h.old, h.halting = "", false, false
	if err := s.eng.SpeedStart(ask); err != nil {
		h.err[at] = err.Error()
		s.render()
		return
	}
	h.shown[at] = nil
	h.test, h.way = 0, sdRead
	h.st = sdStatus{Running: true, Test: -1, Doing: "Looking at the drive", Result: &sdResult{Ask: ask, Hottest: hpNone, Scores: make([][sdWays]sdScore, len(ask.Tests))}}
	s.followSpeed()
	s.render()
}

func (s *mvScreen) followSpeed() {
	h := &s.speed
	if h.watched {
		return
	}
	h.watched = true
	go func() {
		for {
			mvRest(250 * time.Millisecond)
			st := s.eng.SpeedStatus()
			var past []sdResult
			if !st.Running {
				past = s.eng.SpeedPast()
			}
			s.Post(func() { s.speedNow(st, past) })
			if !st.Running {
				return
			}
		}
	}()
}

func (s *mvScreen) speedNow(st sdStatus, past []sdResult) {
	h := &s.speed
	was := h.st
	h.st = st
	at, name := 0, "The speed test"
	if st.Result != nil {
		at = st.Result.Ask.at()
		name = [sdAtAll]string{name, "The read test", "The full test"}[at]
	}
	if !st.Running {
		h.watched, h.halting, h.past, h.list = false, false, past, nil
		if st.Result != nil {
			if _, some := st.Result.gist(); some {
				h.shown[at] = st.Result
			}
		}
		if h.err[at] = st.Error; st.Canceled {
			h.err[at] = ""
		}
		s.ends(mvTabHealth, name, st.Error, st.Canceled)
		s.render()
		return
	}
	if s.tab != mvTabHealth {
		s.stripNumbers()
		return
	}
	if h.now == nil || st.Test != was.Test || st.Way != was.Way || st.Doing != was.Doing || (st.Silent > 0) != (was.Silent > 0) {
		s.render()
		return
	}
	s.speedNumbers()
	s.Relay()
}

func (s *mvScreen) speedNumbers() {
	h := &s.speed
	if h.now == nil {
		return
	}
	st := h.st
	h.doing.Text, h.now.Text = h.headline(), h.live()
	h.bar.Part = st.Part
	if h.grid != nil {
		h.grid.result, h.grid.live = st.Result, st.Speed
	}
	if h.graph != nil && st.Result != nil && st.Result.Way != nil {
		h.graph.way = st.Result.Way
	}
	if h.full != nil && st.Result != nil && st.Result.Full != nil {
		h.full.result = st.Result.Full
	}
}

// headline says what is measured now.
func (h *sdScreen) headline() string {
	st := h.st
	if h.halting {
		return "Stopping…"
	}
	if st.Result == nil || st.Test < 0 || st.Test >= len(st.Result.Ask.Tests) {
		return st.Doing + "…"
	}
	t := st.Result.Ask.Tests[st.Test]
	return fmt.Sprintf("%s: %s  ·  %s", sdWayNames[st.Way], strings.ToLower(t.title()[:1])+t.title()[1:], strings.ToLower(st.Doing[:1])+st.Doing[1:])
}

func (h *sdScreen) live() string {
	st := h.st
	if st.Silent > 0 {
		return fmt.Sprintf("The drive has not answered for %d seconds", st.Silent)
	}
	var out []string
	if st.Speed > 0 {
		out = append(out, sdNumber(st.Speed)+" MB/s")
	}
	if w := st.Result; w != nil && w.Way != nil {
		out = append(out, spSize(w.Way.Read)+" of "+spSize(w.Way.Of))
	}
	if st.Result != nil && st.Result.Full != nil {
		if f := st.Result.Full; f.Read > 0 {
			out = append(out, fdSay(f.Read)+" of "+fdSay(f.Of)+" read back", mvIf(f.bad() == 0, "no errors so far")+mvIf(f.bad() > 0, fdSay(f.bad())+" not as written"))
		} else {
			out = append(out, fdSay(f.Wrote)+" of "+fdSay(f.Of)+" written")
		}
	}
	if st.Left > 0 {
		left := fmt.Sprintf("%d seconds", int(st.Left.Seconds())+1)
		if st.Left > 90*time.Second {
			left = mvTimeLeft(st.Left.Seconds())
		}
		out = append(out, "about "+left+" left")
	}
	return strings.Join(out, "  ·  ")
}

func (s *mvScreen) stopSpeed() {
	s.speed.halting = true
	s.eng.SpeedStop()
	s.render()
}

// healthViews is the Drive health page with its views.
func (s *mvScreen) healthViews() (page, foot []ui.Widget) {
	h := &s.speed
	h.now, h.grid, h.graph, h.full = nil, nil, nil, nil
	views := ui.NewSegSwitch([]string{"Condition", "Health history", "Speed test", "Read test", "Full test", "Earlier results"}, s.pickView)
	views.Active = h.view
	page = []ui.Widget{ui.HBox(0, views, ui.Spacer())}
	var kids []ui.Widget
	switch h.view {
	case sdViewSpeed:
		kids, foot = s.speedPage()
	case sdViewThrough:
		if s.shell.Limited {
			kids = s.adminPage()
		} else {
			kids, foot = s.throughPage()
		}
	case sdViewHistory:
		kids, foot = s.historyPage()
	case sdViewFull:
		kids, foot = s.fullPage()
	case sdViewPast:
		kids, foot = s.pastPage()
	default:
		if s.shell.Limited {
			kids = s.adminPage()
		} else {
			kids = s.healthPage()
		}
	}
	return append(page, kids...), foot
}

// sdField is a choice with its name above it.
func sdField(name string, w ui.Widget) *ui.Box {
	return ui.VBox(4, mvText(name, 11.5, ui.WeightNormal, ui.ToneMuted), w)
}

func sdSelect(width float64, options []ui.Option, value string, pick func(string)) *ui.Select {
	x := ui.NewSelect(options, value, pick)
	x.Height, x.FixedW = 32, width
	return x
}

func sdNumbers(all []int, one, more string) []ui.Option {
	var out []ui.Option
	for _, n := range all {
		text := fmt.Sprintf("%d %s", n, more)
		if n == 1 {
			text = "1 " + one
		}
		out = append(out, ui.Option{Value: fmt.Sprint(n), Text: text})
	}
	return out
}

func (s *mvScreen) letterChoice() *ui.Box {
	h := &s.speed
	var options []ui.Option
	for _, l := range h.letters {
		text := l + ":"
		if s.facts != nil { // only what is known already
			for _, d := range s.facts.Disks {
				for _, p := range d.Parts {
					if p.Letter == l {
						text += "  " + mvDriveName(d)
					}
				}
			}
		}
		options = append(options, ui.Option{Value: l, Text: text})
	}
	return sdField("Drive", sdSelect(230, options, h.letter, func(l string) {
		h.letter, h.agreed, h.err, h.shown = l, false, [sdAtAll]string{}, [sdAtAll]*sdResult{}
		s.render()
	}))
}

func (s *mvScreen) speedChoices() ui.Widget {
	h := &s.speed
	var sets, sizes, blocks []ui.Option
	for i, x := range sdSets {
		sets = append(sets, ui.Option{Value: fmt.Sprint(i), Text: x.name})
	}
	for _, n := range sdSizes {
		sizes = append(sizes, ui.Option{Value: fmt.Sprint(n), Text: sdSize(n)})
	}
	for _, n := range sdBlocks {
		blocks = append(blocks, ui.Option{Value: fmt.Sprint(n), Text: sdPiece(n)})
	}
	number := func(to *int) func(string) {
		return func(v string) { *to, _ = strconv.Atoi(v); s.keepSpeedChoice() }
	}
	row := ui.HBox(12, s.letterChoice(),
		sdField("Tests", sdSelect(150, sets, fmt.Sprint(h.set), number(&h.set))),
		sdField("Size of the test", sdSelect(110, sizes, fmt.Sprint(h.size), func(v string) { h.size, _ = strconv.ParseInt(v, 10, 64); s.keepSpeedChoice() })),
		sdField("Repeat", sdSelect(100, sdNumbers(sdRuns, "run", "runs"), fmt.Sprint(h.runs), number(&h.runs))), ui.Spacer())
	card := mvCard(row)
	if h.set == sdSetOwn {
		order := "0"
		if h.own.Random {
			order = "1"
		}
		card.Children = append(card.Children, ui.HBox(12,
			sdField("Order", sdSelect(230, []ui.Option{{Value: "0", Text: "One after the other"}, {Value: "1", Text: "All over the drive"}}, order, func(v string) { h.own.Random = v == "1"; s.keepSpeedChoice() })),
			sdField("Piece", sdSelect(150, blocks, fmt.Sprint(h.own.Block), func(v string) { h.own.Block, _ = strconv.ParseInt(v, 10, 64); s.keepSpeedChoice() })),
			sdField("Requests at once", sdSelect(110, sdNumbers(sdQueues, "request", "requests"), fmt.Sprint(h.own.Queue), number(&h.own.Queue))),
			sdField("Threads", sdSelect(100, sdNumbers(sdThreads, "thread", "threads"), fmt.Sprint(h.own.Threads), number(&h.own.Threads))), ui.Spacer()))
	}
	mix := ui.NewCheckbox("Also read and write together (70% / 30%)", h.mix, func(on bool) { h.mix = on; s.keepSpeedChoice() })
	only := ui.NewCheckbox("Write nothing, read what is on the drive", h.noWrite, func(on bool) { h.noWrite, h.err[sdAtSpeed] = on, ""; s.render() })
	if h.noWrite {
		mix.Disabled = true
	}
	if s.shell.Limited {
		only.Disabled, only.Tooltip = true, "This needs administrator rights"
	}
	ask := h.ask()
	usual, most := ask.writes()
	text := fmt.Sprintf("Writes a test file and removes it afterwards: about %s in all, up to %s on a very fast drive. Your files are not touched.", vmFormatBytes(usual), vmFormatBytes(most))
	if usual == most {
		text = fmt.Sprintf("Writes a test file and removes it afterwards: about %s in all. Your files are not touched.", vmFormatBytes(usual))
	}
	if h.noWrite {
		text = "Only reads. Nothing on the drive is changed."
	}
	text += " Takes up to " + sdMinutes(ask.takes()) + ". Close programs that use the drive."
	card.Children = append(card.Children, ui.HBox(18, mix, only, ui.Spacer()), mvText(text, 12.5, ui.WeightNormal, ui.ToneMuted))
	return card
}

func sdMinutes(d time.Duration) string {
	if d < 100*time.Second {
		return fmt.Sprintf("%d seconds", int(math.Ceil(d.Seconds())))
	}
	return mvTimeLeft(d.Seconds())
}

// speedProgress stands where the choices were while a test runs.
func (s *mvScreen) speedProgress() ui.Widget {
	h := &s.speed
	h.doing = mvText("", 14, ui.WeightBold, ui.ToneText)
	h.now = mvText("", 13, ui.WeightNormal, ui.ToneMuted)
	if h.st.Silent > 0 {
		h.now.Tone = ui.ToneWarn
	}
	h.bar = &mvBar{}
	name := ""
	if r := h.st.Result; r != nil && r.Drive.Name != "" {
		name = r.Ask.Letter + ":  " + r.Drive.Name + mvIf(r.Drive.Link.known(), "  ·  "+r.Drive.Link.text())
	}
	card := mvCard(h.doing, h.bar, h.now)
	if name != "" {
		card.Children = append([]ui.Widget{mvText(name, 12.5, ui.WeightNormal, ui.ToneMuted)}, card.Children...)
	}
	return card
}

// running says whether this test runs.
func (h *sdScreen) running(at int) bool {
	return h.st.Running && (h.st.Result == nil && at == sdAtSpeed || h.st.Result != nil && h.st.Result.Ask.at() == at)
}

func (s *mvScreen) speedStop() *ui.Button {
	b := ui.SecondaryButton("Stop", "", s.stopSpeed)
	b.Disabled = s.speed.halting
	return b
}

func (s *mvScreen) speedStart(name string, ask sdAsk) *ui.Button {
	b := ui.PrimaryButton(name, func() { s.startSpeed(ask) })
	s.hold(b)
	if s.reading {
		b.Disabled, b.Tooltip = true, "The drives are still being read"
	}
	if ask.Letter == "" {
		b.Disabled = true
	}
	return b
}

func (s *mvScreen) speedPage() (page, foot []ui.Widget) {
	h := &s.speed
	runs := h.running(sdAtSpeed)
	r := h.shown[sdAtSpeed]
	if runs {
		page, foot, r = append(page, s.speedProgress()), []ui.Widget{s.speedStop()}, h.st.Result
	} else {
		if h.old && r != nil {
			line := mvText(fmt.Sprintf("Result from %s: %s: %s", uiWhen(r.At), r.Ask.Letter, r.Drive.Name), 13, ui.WeightSemibold, ui.ToneText)
			line.Grow, line.Shrink = 1, true
			page = append(page, mvCard(ui.HBox(12, line, ui.SecondaryButton("New test", "", func() { h.shown[sdAtSpeed], h.old = nil, false; s.render() }))))
		} else {
			page = append(page, s.speedChoices())
			foot = append(foot, s.speedStart(mvIf(r == nil, "Start the test")+mvIf(r != nil, "Test again"), h.ask()))
		}
	}
	if h.err[sdAtSpeed] != "" {
		page = append(page, ui.Notice("safetyWarn", h.err[sdAtSpeed], ui.ToneBad))
	}
	if r == nil {
		if h.err[sdAtSpeed] == "" {
			page = append(page, s.speedAbout())
		}
		return page, foot
	}
	if !runs {
		page = append(page, s.speedVerdict(r)...)
		foot = append(s.resultButtons(r), foot...)
	}
	h.grid = &sdGrid{result: r, test: h.test, way: h.way, hover: [2]int{-1, 0}, live: h.st.Speed, now: [2]int{-1, 0}}
	h.grid.Focusable, h.grid.Label = true, "Results"
	h.grid.pick = func(test, way int) { h.test, h.way = test, way; s.render() }
	if runs {
		h.grid.now = [2]int{h.st.Test, h.st.Way}
		s.speedNumbers()
	}
	page = append(page, h.grid)
	return append(page, s.speedDetail(r, runs)), foot
}

// speedAbout says what the numbers will mean, before there are any.
func (s *mvScreen) speedAbout() ui.Widget {
	h := &s.speed
	box := mvCard(mvText("What is tested", 13, ui.WeightSemibold, ui.ToneText))
	for _, t := range h.ask().Tests {
		code := ui.Text(t.code(), 12.5, ui.WeightSemibold, ui.ToneText)
		code.MinW = 118
		what := mvText(t.title()+". "+t.about(), 12.5, ui.WeightNormal, ui.ToneMuted)
		what.Grow, what.Shrink = 1, true
		box.Children = append(box.Children, ui.HBox(10, code, what))
	}
	return box
}

func (s *mvScreen) speedVerdict(r *sdResult) []ui.Widget {
	level, title, text := r.verdict()
	var page []ui.Widget
	if title != "" {
		icon, tone := "about", ui.ToneMuted
		if level == sdGood {
			icon, tone = "check", ui.ToneGood
		} else if level == sdSlow {
			icon, tone = "safetyWarn", ui.ToneWarn
		}
		words := ui.VBox(2, mvText(title, 14, ui.WeightBold, ui.ToneText), mvText(text, 12.5, ui.WeightNormal, ui.ToneMuted))
		words.Grow, words.Shrink = 1, true
		if since := r.since(r.earlier(s.speed.past)); since != "" {
			words.Children = append(words.Children, mvText(since, 12.5, ui.WeightNormal, ui.ToneMuted))
		}
		if r.Canceled {
			words.Children = append(words.Children, mvText("You stopped it before the end.", 12.5, ui.WeightNormal, ui.ToneMuted))
		}
		row := ui.HBox(12, mvIcon(icon, tone), words)
		page = append(page, mvCard(row))
	}
	if notes := r.notes(); len(notes) > 0 {
		page = append(page, ui.Notice("safetyWarn", strings.Join(notes, " "), ui.ToneWarn))
	}
	return page
}

// speedDetail tells about the picked number.
func (s *mvScreen) speedDetail(r *sdResult, runs bool) ui.Widget {
	h := &s.speed
	if h.test >= len(r.Ask.Tests) {
		h.test = 0
	}
	t := r.Ask.Tests[h.test]
	lines := ui.VBox(2, mvText(sdWayNames[h.way]+", "+t.code()+": "+t.about(), 12.5, ui.WeightNormal, ui.ToneText))
	lines.Grow, lines.Shrink = 1, true
	score := r.score(h.test, h.way)
	if b, ok := score.best(); ok {
		var all []string
		for _, x := range score {
			all = append(all, sdNumber(x.speed()))
		}
		text := fmt.Sprintf("Each run: %s MB/s. The best one counts.", strings.Join(all, ", "))
		if len(score) == 1 {
			text = "One run."
		}
		text += fmt.Sprintf(" An answer took %s on average, 99 of 100 came within %s, the longest took %s.", sdWait(b.Avg), sdWait(b.P99), sdWait(b.Max))
		lines.Children = append(lines.Children, mvText(text, 12.5, ui.WeightNormal, ui.ToneMuted))
		if why := score.doubt(); why != "" {
			lines.Children = append(lines.Children, mvText(why, 12.5, ui.WeightSemibold, ui.ToneWarn))
		}
	} else {
		lines.Children = append(lines.Children, mvText("Not tested.", 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	row := ui.HBox(12, lines)
	if !runs && !h.old && len(r.Ask.Tests) > 1 {
		ask := r.Ask
		ask.Tests = []sdTest{t}
		one := ui.SecondaryButton("Run only this test", "", func() { s.startSpeed(ask) })
		s.hold(one)
		row.Children = append(row.Children, one)
	}
	return mvCard(row)
}

func (s *mvScreen) resultButtons(r *sdResult) []ui.Widget {
	name := mvIf(r.Full == nil, "Speed of ") + mvIf(r.Full != nil, "Full test of ") + r.Ask.Letter + " " + r.At.Local().Format("2006-01-02 1504") + ".txt"
	return []ui.Widget{
		ui.SecondaryButton("Copy the result", "copy", func() {
			var b strings.Builder
			_ = r.write(&b)
			ui.CopyNotice(s.Ctx(), b.String(), "Result")
		}),
		ui.SecondaryButton("Save…", "", func() {
			if path, err := s.eng.SaveTable(name, r.write); err != nil {
				s.shell.toast.Notice("The result could not be saved: "+err.Error(), true)
			} else if path != "" {
				s.shell.toast.Notice("Saved as "+path, false)
			}
		})}
}

func (s *mvScreen) throughPage() (page, foot []ui.Widget) {
	h := &s.speed
	runs := h.running(sdAtThrough)
	r := h.shown[sdAtThrough]
	if runs {
		page, foot, r = append(page, s.speedProgress()), []ui.Widget{s.speedStop()}, h.st.Result
	} else {
		ask := sdAsk{Letter: h.letter, Through: true}
		if h.old && r != nil {
			line := mvText(fmt.Sprintf("Result from %s: %s: %s", uiWhen(r.At), r.Ask.Letter, r.Drive.Name), 13, ui.WeightSemibold, ui.ToneText)
			line.Grow, line.Shrink = 1, true
			page = append(page, mvCard(ui.HBox(12, line, ui.SecondaryButton("New test", "", func() { h.shown[sdAtThrough], h.old = nil, false; s.render() }))))
		} else {
			words := mvText("Reads everything stored on the drive once and shows where it stops answering, reads slowly or fails. Nothing is written. A fast SSD needs a few minutes, a large hard disk many hours. You can stop it at any time.", 13, ui.WeightNormal, ui.ToneMuted)
			words.Grow, words.Shrink = 1, true
			page = append(page, mvCard(ui.HBox(18, s.letterChoice(), words)))
			foot = append(foot, s.speedStart(mvIf(r == nil, "Start reading")+mvIf(r != nil, "Read again"), ask))
		}
	}
	if h.err[sdAtThrough] != "" {
		page = append(page, ui.Notice("safetyWarn", h.err[sdAtThrough], ui.ToneBad))
	}
	if r == nil || r.Way == nil {
		s.speedNumbers()
		return page, foot
	}
	if !runs {
		page = append(page, s.speedVerdict(r)...)
		foot = append(s.resultButtons(r), foot...)
	}
	h.graph = &sdGraph{way: r.Way}
	page = append(page, h.graph)
	s.speedNumbers()
	if runs {
		return page, foot
	}
	rows := [][]string{}
	for _, x := range r.Way.Bad {
		rows = append(rows, []string{"Could not be read", sdPlace(x.At), sdWait(x.Took)})
	}
	for _, x := range r.Way.Stops {
		rows = append(rows, []string{"Pause", sdPlace(x.At), sdWait(x.Took)})
	}
	if len(rows) > 0 {
		page = append(page, ui.NewMiniTable([]string{"What", "Place on " + r.Ask.Letter + ":", "Took"}, rows, nil))
	}
	return page, foot
}

func (s *mvScreen) pastPage() (page, foot []ui.Widget) {
	h := &s.speed
	if len(h.past) == 0 {
		return []ui.Widget{mvCard(mvText("No results yet", 14, ui.WeightBold, ui.ToneText),
			mvText("Every test is kept here, so that you can compare drives, and one drive over time.", 13, ui.WeightNormal, ui.ToneMuted))}, nil
	}
	row := func(k string) *sdResult {
		for i := range h.past {
			if h.past[i].ID == k {
				return &h.past[i]
			}
		}
		return &sdResult{}
	}
	if h.list == nil {
		speed := func(title, key string, random bool, way int) *ui.ListColumn {
			of := func(k string) float64 {
				if r := row(k); r.Way != nil && key == "read" {
					return r.Way.speed()
				} else if r.Full != nil {
					write, read := r.Full.speeds()
					return map[string]float64{"read": read, "write": write}[key]
				}
				return row(k).speed(random, way, false)
			}
			return &ui.ListColumn{Key: key, Title: title, Width: 92, Right: true, Text: func(k string) string {
				if v := of(k); v > 0 {
					return sdNumber(v)
				}
				return ""
			}, Less: func(a, b string) bool { return of(a) < of(b) }}
		}
		l := ui.NewList([]*ui.ListColumn{
			{Key: "at", Title: "When", Width: 150, Text: func(k string) string { return uiWhen(row(k).At) }, Less: func(a, b string) bool { return row(a).At.Before(row(b).At) }},
			{Key: "drive", Title: "Drive", Width: 220, Weight: ui.WeightSemibold, Text: func(k string) string { return row(k).Ask.Letter + ":  " + row(k).Drive.Name }},
			speed("Large, read", "read", false, sdRead), speed("Large, write", "write", false, sdWrite),
			speed("Small, read", "smallread", true, sdRead), speed("Small, write", "smallwrite", true, sdWrite),
			{Key: "what", Title: "Test", Width: 160, Text: func(k string) string { return row(k).what() }},
		}, nil)
		l.Rows = func() []string {
			var out []string
			for i := range h.past {
				out = append(out, h.past[i].ID)
			}
			return out
		}
		l.RowH, l.Squeeze = 28, 0.6
		l.SortKey, l.SortDesc, l.SortFixed = "at", true, true
		l.OnSelect = func(k string) { h.sel = k; s.render() }
		l.OnOpen = func(k string) { s.showPast(*row(k)) }
		h.list = l
	}
	h.list.Selected = h.sel
	h.list.Grow, h.list.Shrink = 1, true
	s.scroll.MinH = 360
	page = []ui.Widget{mvText("Speeds in MB/s, the best of each kind.", 12.5, ui.WeightNormal, ui.ToneMuted), h.list}
	r := row(h.sel)
	if r.ID == "" {
		tip := mvText("Click a result to open or remove it.", 12.5, ui.WeightNormal, ui.ToneMuted)
		tip.Grow, tip.Shrink = 1, true
		return page, []ui.Widget{tip}
	}
	line := mvText(row(h.sel).Ask.Letter+":  "+r.Drive.Name+"  ·  "+uiWhen(r.At), 12.5, ui.WeightSemibold, ui.ToneText)
	line.Grow, line.Shrink = 1, true
	id, open := r.ID, *r
	return page, []ui.Widget{line, ui.SecondaryButton("Remove", "", func() {
		if err := s.eng.SpeedForget(id); err != nil {
			s.shell.toast.Notice("The result could not be removed: "+err.Error(), true)
			return
		}
		h.past, h.list, h.sel = s.eng.SpeedPast(), nil, ""
		s.render()
	}), ui.PrimaryButton("Open", func() { s.showPast(open) })}
}

func (r *sdResult) what() string {
	switch {
	case r.Way != nil || r.Full != nil:
		_, title, _ := r.verdict()
		return title
	case len(r.Ask.Tests) == 1:
		return r.Ask.Tests[0].code()
	}
	name := "Speed"
	for _, x := range sdSets[:sdSetOwn] {
		if len(x.tests) == len(r.Ask.Tests) && x.tests[len(x.tests)-2] == r.Ask.Tests[len(x.tests)-2] {
			name = x.name
			break
		}
	}
	return name + ", " + sdSize(r.Ask.Size) + mvIf(r.Ask.NoWrite, ", read only")
}

func (s *mvScreen) showPast(r sdResult) {
	h := &s.speed
	if s.eng.SpeedStatus().Running {
		s.shell.toast.Notice("Wait until the test that is running is finished.", true)
		return
	}
	h.old, h.test, h.way = true, 0, sdRead
	at := r.Ask.at()
	h.view, h.shown[at] = sdViewOf[at], &r
	s.render()
}

// sdGrid draws the results: a row for each test, a column for each way.
type sdGrid struct {
	ui.Node
	result    *sdResult
	test, way int
	now       [2]int // what is measured
	live      float64
	hover     [2]int
	pick      func(test, way int)
}

const (
	sdHeadH = 26.0
	sdRowH  = 62.0
	sdNameW = 250.0
)

func (g *sdGrid) Measure(_ *ui.Ctx, a ui.Size) ui.Size {
	return ui.Size{W: a.W, H: sdHeadH + sdRowH*float64(len(g.result.Ask.Tests))}
}
func (g *sdGrid) Layout(_ *ui.Ctx, r ui.Rect) { g.Bounds = r }

func (g *sdGrid) nameW() float64 { return math.Min(sdNameW, g.Bounds.W*0.34) }

func (g *sdGrid) cell(test, col int) ui.Rect {
	left := g.nameW()
	w := (g.Bounds.W - left) / float64(len(g.result.Ask.ways()))
	return ui.Rect{X: g.Bounds.X + left + float64(col)*w, Y: g.Bounds.Y + sdHeadH + float64(test)*sdRowH, W: w, H: sdRowH}
}

func (g *sdGrid) at(p ui.Point) (int, int) {
	for i := range g.result.Ask.Tests {
		for c := range g.result.Ask.ways() {
			if g.cell(i, c).Contains(p) {
				return i, c
			}
		}
	}
	return -1, 0
}

func (g *sdGrid) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove, ui.MouseLeave:
		at := [2]int{-1, 0}
		if e.Kind == ui.MouseMove {
			at[0], at[1] = g.at(e.Pos)
		}
		if at != g.hover {
			g.hover, g.Cursor, g.Tooltip = at, ui.CursorArrow, ""
			if at[0] >= 0 {
				g.Cursor = ui.CursorHand
				g.Tooltip = g.result.score(at[0], g.result.Ask.ways()[at[1]]).doubt()
			}
			x.Invalidate()
		}
	case ui.MouseDown:
		if t, c := g.at(e.Pos); t >= 0 && e.Button == ui.ButtonLeft {
			g.pick(t, g.result.Ask.ways()[c])
			return true
		}
	case ui.KeyDown:
		t, w := g.test, g.way
		switch e.Key {
		case ui.KeyArrowUp:
			t--
		case ui.KeyArrowDown:
			t++
		case ui.KeyArrowLeft:
			w--
		case ui.KeyArrowRight:
			w++
		default:
			return false
		}
		if t >= 0 && t < len(g.result.Ask.Tests) && w >= 0 && w < len(g.result.Ask.ways()) {
			g.pick(t, w)
		}
		return true
	}
	return false
}

func (g *sdGrid) Paint(x *ui.Ctx, c ui.Canvas) {
	t, b := x.Theme, g.Bounds
	c.FillRoundRect(b, 8, t.Surface)
	head, small := t.SansFont(12, ui.WeightSemibold), t.SansFont(12, ui.WeightNormal)
	name, big := t.SansFont(13, ui.WeightSemibold), t.SansFont(19, ui.WeightBold)
	ways := g.result.Ask.ways()
	most := make([]float64, len(ways))
	for i := range g.result.Ask.Tests {
		for col, way := range ways {
			if r, ok := g.result.score(i, way).best(); ok {
				most[col] = math.Max(most[col], r.speed())
			}
		}
	}
	for col, way := range ways {
		c.Text(head, t.Muted, g.cell(0, col).X+12, b.Y+6, sdWayNames[way])
	}
	for i, test := range g.result.Ask.Tests {
		y := b.Y + sdHeadH + float64(i)*sdRowH
		c.FillRect(ui.Rect{X: b.X, Y: y, W: b.W, H: 1}, t.LineToken)
		c.Text(name, t.Ink, b.X+12, y+12, ui.TextFits(c, name, test.title(), g.nameW()-20))
		c.Text(small, t.Muted, b.X+12, y+33, test.code())
		for col, way := range ways {
			r := g.cell(i, col)
			if g.test == i && g.way == way {
				c.FillRoundRect(ui.Rect{X: r.X + 2, Y: r.Y + 3, W: r.W - 4, H: r.H - 5}, 6, t.RowSelected)
			} else if g.hover == [2]int{i, col} {
				c.FillRoundRect(ui.Rect{X: r.X + 2, Y: r.Y + 3, W: r.W - 4, H: r.H - 5}, 6, t.Surface2)
			}
			left := r.X + 12
			score := g.result.score(i, way)
			best, ok := score.best()
			if g.now == [2]int{i, way} && g.live > 0 && !ok {
				w := c.MeasureText(big, sdNumber(g.live)).W
				c.Text(big, t.Primary, left, r.Y+8, sdNumber(g.live))
				c.Text(small, t.Muted, left+w+5, r.Y+16, "MB/s now")
				continue
			}
			if !ok {
				c.Text(small, t.Muted, left, r.Y+16, "–")
				continue
			}
			w := c.MeasureText(big, sdNumber(best.speed())).W
			c.Text(big, t.Ink, left, r.Y+8, sdNumber(best.speed()))
			c.Text(small, t.Muted, left+w+5, r.Y+16, "MB/s")
			if score.doubt() != "" {
				mark := t.SansFont(14, ui.WeightBold)
				c.Text(mark, ui.ToneWarn.Color(t), r.Right()-22, r.Y+11, "!")
			}
			note := hpNumber(int64(best.iops()+0.5)) + " IOPS  ·  " + sdWait(best.Avg)
			c.Text(small, t.Muted, left, r.Y+34, ui.TextFits(c, small, note, r.W-24))
			if most[col] > 0 {
				line := ui.Rect{X: left, Y: r.Bottom() - 8, W: r.W - 24, H: 3}
				c.FillRoundRect(line, 1.5, t.Surface3)
				line.W = math.Max(3, line.W*best.speed()/most[col])
				c.FillRoundRect(line, 1.5, t.Primary)
			}
		}
	}
	c.StrokeRoundRect(b, 8, 1, t.LineToken)
	if x.FocusVisible(g) {
		c.StrokeRoundRect(ui.Rect{X: b.X - 3, Y: b.Y - 3, W: b.W + 6, H: b.H + 6}, 10, 1, t.Primary)
	}
}

// sdGraph draws the speed over the whole drive, with the pauses and the
// places that could not be read.
type sdGraph struct {
	ui.Node
	way   *sdWay
	hover int // 1 for the first part
}

const sdGraphH = 190.0

func (g *sdGraph) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: sdGraphH} }
func (g *sdGraph) Layout(_ *ui.Ctx, r ui.Rect)          { g.Bounds = r }

func (g *sdGraph) plot() ui.Rect {
	b := g.Bounds
	return ui.Rect{X: b.X + 12, Y: b.Y + 34, W: b.W - 24, H: b.H - 62}
}

// parts is how many the whole way will have.
func (g *sdGraph) parts() int {
	n := len(g.way.Speeds)
	if part := newSdCourse(g.way.Of).part; g.way.Of > 0 {
		if all := int((g.way.Of + part - 1) / part); all > n {
			n = all
		}
	}
	if n < 1 {
		n = 1
	}
	return n
}

func (g *sdGraph) Event(x *ui.Ctx, e *ui.Event) bool {
	if e.Kind != ui.MouseMove && e.Kind != ui.MouseLeave {
		return false
	}
	at, p := 0, g.plot()
	if e.Kind == ui.MouseMove && p.Contains(e.Pos) {
		at = 1 + int((e.Pos.X-p.X)/p.W*float64(g.parts()))
	}
	if at != g.hover {
		g.hover, g.Tooltip = at, ""
		if at > 0 && at <= len(g.way.Speeds) {
			g.Tooltip = fmt.Sprintf("From %s on: %s MB/s", sdPlace(g.way.Places[at-1]), sdNumber(g.way.Speeds[at-1]))
		}
		x.Invalidate()
	}
	return false
}

func (g *sdGraph) Paint(x *ui.Ctx, c ui.Canvas) {
	t, b, p := x.Theme, g.Bounds, g.plot()
	c.FillRoundRect(b, 8, t.Surface)
	small := t.SansFont(12, ui.WeightNormal)
	top := 0.0
	for _, v := range g.way.Speeds {
		top = math.Max(top, v)
	}
	_, usual := g.way.slow()
	c.Text(t.SansFont(13, ui.WeightSemibold), t.Ink, b.X+12, b.Y+9, "Reading speed from the beginning to the end of the drive")
	if top > 0 {
		text := "up to " + sdNumber(top) + " MB/s"
		c.Text(small, t.Muted, b.Right()-12-c.MeasureText(small, text).W, b.Y+10, text)
	}
	c.FillRect(ui.Rect{X: p.X, Y: p.Bottom(), W: p.W, H: 1}, t.LineToken)
	step := p.W / float64(g.parts())
	mark := func(all []sdStop, color ui.Color) {
		for _, s := range all {
			at := -1
			for i, from := range g.way.Places {
				if s.At >= from {
					at = i
				}
			}
			if at >= 0 {
				mid := p.X + (float64(at)+0.5)*step
				c.FillRect(ui.Rect{X: mid - 1.5, Y: p.Y, W: 3, H: p.H}, color)
			}
		}
	}
	for i, v := range g.way.Speeds {
		h := math.Max(1, v/top*(p.H-4))
		color := t.Primary
		if len(g.way.Speeds) >= 8 && v < usual/4 {
			color = ui.ToneWarn.Color(t)
		}
		c.FillRect(ui.Rect{X: p.X + float64(i)*step, Y: p.Bottom() - h, W: math.Max(1, step-math.Min(1, step/4)), H: h}, color)
	}
	mark(g.way.Stops, ui.ToneWarn.Color(t))
	mark(g.way.Bad, ui.ToneBad.Color(t))
	words := fmt.Sprintf("Pauses: %s  ·  Could not be read: %s", hpNumber(int64(g.way.Stopped)), hpNumber(int64(g.way.Failed)))
	c.Text(small, t.Muted, p.X, p.Bottom()+8, words)
	c.StrokeRoundRect(b, 8, 1, t.LineToken)
}
