//go:build drivetoolkit

package main

// Finding lost partitions, on the window's Partitions page (rules 1018 and
// 1019).

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

type lpScreen struct {
	on       bool // the page is open
	disk     mvDisk
	thorough bool
	st       lpStatus
	folder   int32 // the folder shown
	ticks    map[int32]bool
	why      bool // what was not copied is shown
	watched  bool
	halting  bool
	bar      *mvBar
	note     *ui.Label
	shown    int // finds on the page
	list     *ui.List
}

func (s *mvScreen) openLost(d mvDisk) {
	h := &s.lost
	if s.busy() || s.reading {
		return
	}
	if h.disk.identity() != d.identity() {
		*h = lpScreen{}
	}
	h.on, h.disk, s.say = true, d, ""
	s.render()
}

func (s *mvScreen) lostStart(do func() error) {
	h := &s.lost
	if s.busy() || s.reading {
		return
	}
	s.say = ""
	if err := do(); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
		return
	}
	h.st, h.halting, h.why = s.eng.LostStatus(), false, false
	h.st.Running = true
	s.render()
	if h.watched {
		return
	}
	h.watched = true
	go func() {
		for rest := false; !rest; {
			mvRest(300 * time.Millisecond)
			answer := make(chan bool, 1)
			s.Post(func() { answer <- s.lostProgress(s.eng.LostStatus()) })
			rest = <-answer
		}
	}()
}

func (s *mvScreen) lostProgress(st lpStatus) (rest bool) {
	h := &s.lost
	h.st = st
	if st.Running {
		if len(st.Finds) != h.shown && s.tab == mvTabParts {
			s.render()
			return false
		}
		s.lostNumbers()
		s.stripNumbers()
		return false
	}
	h.watched, h.halting = false, false
	if st.Do == lpDoOpen && st.Index != nil {
		h.folder, h.ticks = st.Index.root, map[int32]bool{}
	}
	s.ends(mvTabParts, []string{"Finding lost partitions", "Reading a lost partition", "Copying lost files"}[st.Do], st.Error, st.Canceled)
	s.render()
	return true
}

func (h *lpScreen) part() float64 {
	if h.st.Of <= 0 {
		return -1
	}
	return math.Min(1, float64(h.st.Done)/float64(h.st.Of))
}

// line says how far the work is.
func (h *lpScreen) line() string {
	st := h.st
	if st.Do == lpDoOpen {
		return spCount(st.Files, "file") + " so far"
	}
	if st.Of <= 0 {
		return "Starting…"
	}
	text := fmt.Sprintf("%d%%", int(h.part()*100))
	if st.Do == lpDoCopy {
		text += "  ·  " + spSize(st.Done) + " of " + spSize(st.Of)
	}
	if st.Left > 0 {
		text += "  ·  about " + mvTimeLeft(st.Left) + " left"
	}
	return text
}

func (s *mvScreen) lostNumbers() {
	if h := &s.lost; h.bar != nil {
		h.bar.Part = math.Max(0, h.part())
		h.note.Text = h.line()
	}
}

func (s *mvScreen) lostPage() (page, foot []ui.Widget) {
	h := &s.lost
	h.bar, h.note, h.list, h.shown = nil, nil, nil, len(h.st.Finds)
	st := h.st
	if st.Running && st.Do != lpDoLook {
		title := "Reading the list of files"
		if st.Do == lpDoCopy {
			title = "Copying files and reading them back"
		}
		return []ui.Widget{s.lostRunning(title)}, []ui.Widget{s.lostStop()}
	}
	if st.Index != nil && !st.Running {
		return s.lostFiles()
	}
	page = append(page, mvText("Find lost partitions on "+mvDriveName(h.disk), 16, ui.WeightBold, ui.ToneText))
	if st.Running {
		page = append(page, s.lostRunning(mvIf(h.thorough, "Looking at every sector")+mvIf(!h.thorough, "Looking where partitions start")))
		foot = []ui.Widget{s.lostStop()}
	} else {
		pick := ui.NewSegSwitch([]string{"Quick", "Thorough"}, func(i int) { h.thorough = i == 1; s.render() })
		hint := "Looks where partitions usually start, outside the partitions of today. Try this first."
		if h.thorough {
			pick.Active = 1
			hint = "Reads every sector of the drive. For each TB that takes about 1.5 hours on a hard disk."
		}
		page = append(page, mvCard(ptField("Search", pick, hint, ui.ToneMuted)),
			ui.Notice("about", "This finds partitions that were deleted, or that a new partition table no longer lists. The drive is only read. Do not write anything to it until you have your files.", ui.ToneMuted))
		run := ui.PrimaryButton("Search", func() {
			h.st = lpStatus{}
			s.lostStart(func() error { return s.eng.LostLook(h.disk, h.thorough) })
		})
		run.Disabled = s.reading
		s.hold(run)
		foot = []ui.Widget{ui.SecondaryButton("Back", "", func() { h.on, s.say = false, ""; s.render() }), run}
	}
	page = append(page, s.lostNews()...)
	if !st.Running && st.Of > 0 && st.Do == lpDoLook && len(st.Finds) == 0 && st.Error == "" {
		text := "No lost partition was found."
		if !h.thorough {
			text += " Search again with Thorough to look at every sector."
		}
		page = append(page, ui.Notice("about", text, ui.ToneMuted))
	}
	for i, f := range st.Finds {
		page = append(page, s.lostFind(i, f))
	}
	return page, foot
}

// lostNews says how the last work ended when it did not go well.
func (s *mvScreen) lostNews() (out []ui.Widget) {
	st := s.lost.st
	switch {
	case st.Running:
		return nil
	case st.Error != "":
		out = append(out, ui.Notice("safetyWarn", st.Error, ui.ToneBad))
	case st.Canceled:
		out = append(out, ui.Notice("about", mvIf(st.Do == lpDoLook, "You stopped the search. What it found until then is listed here.")+mvIf(st.Do != lpDoLook, "You stopped it. What is already copied stays."), ui.ToneMuted))
	}
	if st.Unread > 0 {
		out = append(out, ui.Notice("safetyWarn", spSize(st.Unread)+" of the drive could not be read. The drive may be failing: copy your files first of all.", ui.ToneWarn))
	}
	return out
}

func (s *mvScreen) lostRunning(title string) ui.Widget {
	h := &s.lost
	h.bar, h.note = &mvBar{}, mvText("", 12.5, ui.WeightNormal, ui.ToneMuted)
	h.bar.Hidden = h.st.Do == lpDoOpen
	s.lostNumbers()
	return mvCard(ui.HBox(9, mvIcon("refresh", ui.ToneAccent), mvText(title, 14, ui.WeightBold, ui.ToneText)), h.bar, h.note,
		mvText(mvIf(h.st.Do == lpDoLook, "Partitions appear below as soon as they are found. Stop when yours is there.")+mvIf(h.st.Do != lpDoLook, "The drive with the lost files is only read."), 12.5, ui.WeightNormal, ui.ToneMuted))
}

func (s *mvScreen) lostStop() ui.Widget {
	stop := ui.SecondaryButton("Stop", "", nil)
	stop.Disabled = s.lost.halting
	stop.OnClick = func() {
		s.lost.halting, stop.Disabled = true, true
		s.eng.LostStop()
		s.Relay()
	}
	return stop
}

func (s *mvScreen) lostFind(i int, f lpFind) ui.Widget {
	size := "size unknown"
	if f.Bytes > 0 {
		size = vmFormatBytes(f.Bytes)
	}
	line := []string{f.Kind, size, "starts at " + spSize(f.Offset)}
	for _, p := range s.lost.disk.Parts {
		if f.Offset < p.Offset+p.Bytes && p.Offset < f.Offset+f.Bytes {
			line = append(line, "partly under a partition of today, so some files may be damaged")
			break
		}
	}
	text := ui.VBox(4, mvText(vmNonEmpty(f.Label, "Partition without a name"), 14, ui.WeightBold, ui.ToneText), mvText(strings.Join(line, "  ·  "), 12.5, ui.WeightNormal, ui.ToneMuted))
	text.Grow, text.Shrink = 1, true
	show := ui.SecondaryButton("Show files", "", func() { s.lostStart(func() error { return s.eng.LostOpen(i) }) })
	show.Disabled = s.reading
	s.hold(show)
	if !f.readable() {
		show.Disabled, show.Tooltip = true, "BitLocker protects it. Its files cannot be read here"
	}
	return mvCard(ui.HBox(12, text, show))
}

// lostFiles is the page with the files of an opened partition.
func (s *mvScreen) lostFiles() (page, foot []ui.Widget) {
	h := &s.lost
	x := h.st.Index
	back := ui.SecondaryButton("Back", "", func() {
		if s.say = ""; h.why {
			h.why = false
		} else {
			h.st.Index, h.st.Result, h.st.Error, h.st.Canceled = nil, nil, "", false
		}
		s.render()
	})
	if h.why && h.st.Result != nil {
		page = append(page, mvText("Not copied", 16, ui.WeightBold, ui.ToneText), s.lostSkips(h.st.Result))
		return page, []ui.Widget{back}
	}
	page = append(page, s.lostNews()...)
	if r := h.st.Result; r != nil && (h.st.Error == "" || r.Files > 0) {
		text, warn := r.say()
		note := ui.Notice("check", text, ui.ToneGood)
		if warn {
			note = ui.Notice("safetyWarn", text, ui.ToneWarn)
		}
		row := ui.HBox(8, ui.SecondaryButton("Show in Explorer", "", func() { s.showPlace(r.Folder) }))
		if warn {
			row.Children = append(row.Children, ui.SecondaryButton("What was not copied", "", func() { h.why = true; s.render() }))
		}
		page = append(page, note, row)
	}
	up := ui.SecondaryButton("Up", "", func() { h.folder, s.say = x.nodes[h.folder].Up, ""; s.render() })
	up.Disabled = h.folder == x.root
	where := mvText(strings.TrimSuffix(x.path(h.folder), `\`), 14, ui.WeightBold, ui.ToneText)
	where.Grow, where.Shrink = 1, true
	page = append(page, ui.HBox(10, up, where), s.lostList(x))

	var ids []int32
	files, bytes := int64(0), int64(0)
	for id := range h.ticks {
		ids = append(ids, id)
		if bytes += x.sizes[id]; x.has(id, spDir) {
			files += lpFiles(x, id)
		} else {
			files++
		}
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	what := mvText("Tick the files and folders you want back. A folder comes with everything in it.", 12.5, ui.WeightNormal, ui.ToneMuted)
	if len(ids) > 0 {
		what.Text = spCount(files, "file") + ", " + spSize(bytes)
	}
	what.Grow, what.Shrink = 1, true
	run := ui.PrimaryButton("Copy to…", func() { s.lostCopy(ids) })
	run.Disabled = len(ids) == 0 || s.reading
	s.hold(run)
	return page, []ui.Widget{what, back, run}
}

// lpFiles counts the files below a folder. The table counts them itself only
// for the Space page.
func lpFiles(x *spIndex, id int32) (n int64) {
	for _, i := range x.under(id) {
		if !x.has(i, spDir) {
			n++
		}
	}
	return n
}

// lostUnder says whether a folder above, or the folder itself, is ticked.
func (h *lpScreen) lostUnder(x *spIndex) bool {
	for id := h.folder; ; id = x.nodes[id].Up {
		if h.ticks[id] {
			return true
		}
		if id == x.root {
			return false
		}
	}
}

func (s *mvScreen) lostList(x *spIndex) ui.Widget {
	h := &s.lost
	var ids []int32
	for _, id := range x.items(h.folder) {
		if !x.has(id, spGroup) {
			ids = append(ids, id)
		}
	}
	sort.SliceStable(ids, func(a, b int) bool {
		if p, q := x.has(ids[a], spDir), x.has(ids[b], spDir); p != q {
			return p
		}
		return flNatural(x.name(ids[a]), x.name(ids[b]))
	})
	total := len(ids)
	if total > flMostRows {
		ids = ids[:flMostRows]
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = strconv.Itoa(int(id))
	}
	at := func(key string) int32 { i, _ := strconv.Atoi(key); return int32(i) }
	l := ui.NewList([]*ui.ListColumn{
		{Key: "name", Title: "Name", Width: 420, Text: func(k string) string { return x.name(at(k)) + mvIf(x.has(at(k), spDir), `\`) },
			Less: func(a, b string) bool { return flNatural(x.name(at(a)), x.name(at(b))) }},
		{Key: "size", Title: "Size", Width: 90, Right: true, Text: func(k string) string { return spSize(x.sizes[at(k)]) }, Least: spSizeRoom(ui.WeightNormal, 0),
			Less: func(a, b string) bool { return x.sizes[at(a)] < x.sizes[at(b)] }},
		{Key: "when", Title: "Changed", Width: 160, Text: func(k string) string { return spWhen(x.nodes[at(k)].When) },
			Less: func(a, b string) bool { return x.nodes[at(a)].When < x.nodes[at(b)].When }},
	}, func() []string { return keys })
	l.RowH, l.Squeeze, l.Empty = 28, 0.5, "This folder is empty."
	if x.has(h.folder, spShut) {
		l.Empty = "What was in this folder cannot be found anymore."
	}
	l.OnOpen = func(k string) {
		switch s.say = ""; {
		case x.has(at(k), spDir):
			h.folder = at(k)
		case l.Checks:
			l.Checked[k] = !l.Checked[k]
			l.OnChecked()
			return
		default:
			s.say, s.sayTone = x.name(at(k))+" comes with its folder, which is ticked.", ui.ToneMuted
		}
		s.render()
	}
	box := ui.VBox(8, l)
	if h.lostUnder(x) {
		box.Children = append(box.Children, mvText("This whole folder is ticked. Go up to change that.", 12.5, ui.WeightNormal, ui.ToneMuted))
	} else {
		l.Checks, l.Checked = true, map[string]bool{}
		for _, k := range keys {
			l.Checked[k] = h.ticks[at(k)]
		}
		l.OnChecked = func() {
			for _, k := range keys {
				id := at(k)
				if delete(h.ticks, id); l.Checked[k] {
					for _, below := range x.under(id) {
						delete(h.ticks, below) // it comes with its folder
					}
					h.ticks[id] = true
				}
			}
			s.render()
		}
	}
	if total > len(ids) {
		box.Children = append(box.Children, mvText(fmt.Sprintf("The first %s of %s are shown. To get the others too, tick the folder itself.", hpNumber(int64(len(ids))), hpNumber(int64(total))), 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	h.list = l
	l.Base().Grow, l.Base().Shrink = 1, true
	l.Base().FixedH = 190
	box.Grow = 1
	return box
}

func (s *mvScreen) lostSkips(r *lpResult) ui.Widget {
	keys := make([]string, int(mvLeast(int64(len(r.Skips)), flMostRows)))
	for i := range keys {
		keys[i] = strconv.Itoa(i)
	}
	at := func(key string) lpSkip { i, _ := strconv.Atoi(key); return r.Skips[i] }
	l := ui.NewList([]*ui.ListColumn{
		{Key: "path", Title: "File", Width: 360, Text: func(k string) string { return at(k).Path }},
		{Key: "why", Title: "Why", Width: 420, Text: func(k string) string { return at(k).Why }},
	}, func() []string { return keys })
	l.RowH, l.Squeeze = 28, 0.5
	l.Base().Grow, l.Base().Shrink = 1, true
	l.Base().FixedH = 190
	box := ui.VBox(8, l, mvText("All of them are in the record of what Drive Toolkit did, under Settings.", 12.5, ui.WeightNormal, ui.ToneMuted))
	box.Grow = 1
	return box
}

func (s *mvScreen) lostCopy(ids []int32) {
	if s.busy() || s.reading {
		return
	}
	go func() {
		folder, err := s.eng.PickFolder("Choose a folder on another drive", "")
		s.Post(func() {
			if err != nil {
				s.tell(err.Error(), ui.ToneBad)
				s.render()
			} else if folder != "" {
				s.lostStart(func() error { return s.eng.LostCopy(ids, folder) })
			}
		})
	}()
}
