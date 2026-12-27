//go:build drivetoolkit

package main

// The columns of the Activity page's lists, and each person's choice of them.
// Programs and files have their own, and both are kept in window.json.

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

const mvPrefActivity = "activity"

const (
	acForPrograms = 1 << iota
	acForFiles
	acForBoth = acForPrograms | acForFiles
)

// acColumns are the ones a person can choose, in their order. Usual are the
// lists that show a column before anything was chosen.
var acColumns = []struct {
	Key, Name string
	For       int
	Usual     int
}{
	{"share", "Share of the work", acForBoth, acForBoth},
	{"read", "Read", acForBoth, acForBoth},
	{"write", "Written", acForBoth, acForBoth},
	{"total", "Read and written together", acForBoth, 0},
	{"readrate", "Read speed, on average", acForBoth, 0},
	{"writerate", "Write speed, on average", acForBoth, 0},
	{"count", "Number of requests", acForBoth, 0},
	{"wait", "Time for each request", acForBoth, 0},
	{"last", "Last active", acForBoth, 0},
	{"drive", "Drive", acForBoth, acForBoth},
	{"folder", "Folder it is in", acForBoth, acForBoth},
	{"file", "File it uses most", acForPrograms, 0},
	{"exe", "Program file", acForPrograms, 0},
	{"maker", "Made by", acForPrograms, 0},
	{"by", "Used by", acForFiles, 0},
	{"pid", "Process ID", acForBoth, 0},
	{"why", "Why", acForBoth, acForBoth},
}

// acChoice is what one list shows. Without Columns it is the usual ones.
type acChoice struct {
	Columns []string           `json:"columns,omitempty"`
	Widths  map[string]float64 `json:"widths,omitempty"`
}

type acChoices struct {
	Programs acChoice `json:"programs"`
	Files    acChoice `json:"files"`
}

func (c *acChoices) of(files bool) *acChoice {
	if files {
		return &c.Files
	}
	return &c.Programs
}

func acList(files bool) int {
	if files {
		return acForFiles
	}
	return acForPrograms
}

func (c *acChoice) shows(files bool, key string) bool {
	if len(c.Columns) == 0 {
		for _, k := range acColumns {
			if k.Key == key {
				return k.Usual&acList(files) != 0
			}
		}
		return false
	}
	for _, k := range c.Columns {
		if k == key {
			return true
		}
	}
	return false
}

func (c *acChoice) set(files bool, key string, on bool) {
	var list []string
	for _, k := range acColumns {
		if k.For&acList(files) != 0 && (k.Key == key && on || k.Key != key && c.shows(files, k.Key)) {
			list = append(list, k.Key)
		}
	}
	if len(list) == 0 {
		list = []string{"none"} // only the names
	}
	// Widths were made to fit the columns that stood there before.
	c.Columns, c.Widths = list, nil
}

// acWidths keeps the widths a person gave the columns of one list.
type acWidths struct {
	s     *mvScreen
	files bool
}

func (m acWidths) ListWidths() map[string]float64 { return m.s.live.cols.of(m.files).Widths }
func (m acWidths) SetListWidths(w map[string]float64) {
	m.s.live.cols.of(m.files).Widths = w
	m.s.keepColumns()
}
func (m acWidths) ListSort() (string, bool) { return "", false }
func (m acWidths) SetListSort(string, bool) {}

func (s *mvScreen) keepColumns() {
	if err := s.shell.Prefs.set(mvPrefActivity, &s.live.cols); err != nil {
		s.shell.toast.Notice("The columns could not be saved: "+err.Error(), true)
	}
}

// showColumns brings the list in line with the choice.
func (s *mvScreen) showColumns() {
	h := &s.live
	if h.list == nil {
		return
	}
	c := h.cols.of(h.ofFiles)
	for _, col := range h.list.Columns {
		col.Hidden = col.Key != "name" && !c.shows(h.ofFiles, col.Key)
		if col.Hidden && h.list.SortKey == col.Key {
			h.list.SortKey, h.list.SortDesc = "share", true
		}
	}
}

// chooseColumns lets a person choose what the list shows; every choice shows
// at once.
func (s *mvScreen) chooseColumns() {
	h := &s.live
	files := h.files
	c := h.cols.of(files)
	title, always := "Columns for programs", "The name of the program always shows."
	if files {
		title, always = "Columns for files", "The name of the file always shows."
	}
	ticks := map[string]*ui.Checkbox{}
	changed := func() {
		s.keepColumns()
		s.showColumns()
		for key, t := range ticks {
			t.Checked = c.shows(files, key)
		}
		s.render()
	}
	var all []ui.Widget
	for _, k := range acColumns {
		if k.For&acList(files) == 0 {
			continue
		}
		key := k.Key
		ticks[key] = ui.NewCheckbox(k.Name, c.shows(files, key), func(on bool) { c.set(files, key, on); changed() })
		all = append(all, ticks[key])
	}
	half := (len(all) + 1) / 2
	left, right := ui.VBox(8, all[:half]...), ui.VBox(8, all[half:]...)
	left.Grow, right.Grow = 1, 1
	usual := ui.SecondaryButton("Usual columns", "", func() { *c = acChoice{}; changed() })
	done := ui.PrimaryButton("Done", nil)
	d := ui.NewDialog(title, ui.VBox(12, mvText(always, 13, ui.WeightNormal, ui.ToneMuted), ui.HBox(12, left, right)), usual, done)
	done.OnClick = d.Close
	d.Width = 520
	d.Show(s.Ctx())
	s.Ctx().Focus(done)
	s.Relay()
}

// acFolder is the folder a path is in, "" for what is no file.
func acFolder(path string) string {
	at := strings.LastIndexByte(path, '\\')
	if at < 0 {
		return ""
	}
	if at == 2 && path[1] == ':' {
		at++ // C:\ keeps its backslash
	}
	return path[:at]
}

// acPathFits shortens a path in its middle, so that the drive and the end,
// which tell most, stay.
func acPathFits(path string, fits func(string) bool) string {
	if fits(path) {
		return path
	}
	parts := strings.Split(path, `\`)
	for cut := 1; cut <= len(parts)-2; cut++ {
		// What is left out starts behind the middle's first half.
		keep := len(parts) - cut
		head := (keep + 1) / 2
		if keep == 2 {
			head = 1
		}
		s := strings.Join(parts[:head], `\`) + `\…\` + strings.Join(parts[head+cut:], `\`)
		if fits(s) {
			return s
		}
	}
	return `…\` + parts[len(parts)-1]
}

func acPathColumn(key, title string, width float64, of func(key string) string) *ui.ListColumn {
	return &ui.ListColumn{Key: key, Title: title, Width: width, Text: of,
		Paint: func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
			f := x.Theme.SansFont(12.5, ui.WeightNormal)
			s := of(k)
			if strings.Contains(s, `\`) {
				s = acPathFits(s, func(t string) bool { return c.MeasureText(f, t).W <= r.W })
			}
			ui.TextCentered(c, f, x.Theme.Ink, r.X, r, ui.TextFits(c, f, s, r.W))
		},
		FitW: func(x *ui.Ctx, k string) float64 {
			return x.Measure(x.Theme.SansFont(12.5, ui.WeightNormal), of(k)).W + 1
		},
		Less: func(a, b string) bool { return strings.ToLower(of(a)) < strings.ToLower(of(b)) }}
}

func acAmount(n int64) string {
	if n == 0 {
		return ""
	}
	return spSize(n)
}

// rate is how much of n there was in each second the list covers.
func (h *acScreen) rate(n int64) string {
	if n == 0 || h.view.Covers <= 0 {
		return ""
	}
	if r := acRate(float64(n) / float64(h.view.Covers)); r != "0" {
		return r
	}
	return "< 1 KB/s"
}

func (r *acRow) wait() float64 { // milliseconds
	if r.Count == 0 {
		return 0
	}
	return float64(r.Time) / 1e6 / float64(r.Count)
}

func acMillis(ms float64) string {
	switch {
	case ms <= 0:
		return ""
	case ms < 0.1:
		return "< 0.1 ms"
	case ms < 10:
		return fmt.Sprintf("%.1f ms", ms)
	}
	return hpNumber(int64(math.Round(ms))) + " ms"
}

func acMoment(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).Format("3:04:05 PM")
}

// acPids names the first few processes; a browser can have dozens.
func acPids(list []uint32) string {
	const most = 3
	var out []string
	for i, p := range list {
		if i == most {
			return strings.Join(out, ", ") + fmt.Sprintf(" and %d more", len(list)-most)
		}
		out = append(out, strconv.Itoa(int(p)))
	}
	return strings.Join(out, ", ")
}

func (r *acRow) most() string {
	if len(r.With) == 0 {
		return ""
	}
	return r.With[0]
}

// activityColumns makes every column a list can have; showColumns hides those
// that were not chosen.
func (s *mvScreen) activityColumns(files bool) []*ui.ListColumn {
	h := &s.live
	text := func(of func(r *acRow) string) func(string) string {
		return func(k string) string { return of(h.row(k)) }
	}
	number := func(of func(r *acRow) float64) func(a, b string) bool {
		return func(a, b string) bool { return of(h.row(a)) < of(h.row(b)) }
	}
	like := func(texts ...string) func(*ui.Ctx) float64 {
		return spRoom(ui.WeightNormal, func() []string { return texts })
	}
	size, rate := spSizeRoom(ui.WeightNormal, 0), like("888 MB/s", "88.8 GB/s", "< 1 KB/s")
	name, first := "Program", 190.0
	if files {
		name, first = "File", 220
	}
	made := map[string]*ui.ListColumn{
		"share": {Title: "Share of the work", Width: 130, Paint: func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
			const room = 38
			spShare(x, c, ui.Rect{X: r.X, Y: r.Y, W: r.W - room, H: r.H}, h.row(k).Share, x.Theme.Primary)
			f, t := x.Theme.SansFont(12, ui.WeightNormal), acPercent(h.row(k).Share)
			ui.TextCentered(c, f, x.Theme.Ink, r.Right()-c.MeasureText(f, t).W, r, t)
		}, Less: func(a, b string) bool { return h.order[a] > h.order[b] }},
		"read": {Title: "Read", Width: 78, Right: true, Least: size, Text: text(func(r *acRow) string { return acAmount(r.Read) }),
			Less: number(func(r *acRow) float64 { return float64(r.Read) })},
		"write": {Title: "Written", Width: 78, Right: true, Least: size, Text: text(func(r *acRow) string { return acAmount(r.Write) }),
			Less: number(func(r *acRow) float64 { return float64(r.Write) })},
		"total": {Title: "Total", Width: 78, Right: true, Least: size, Text: text(func(r *acRow) string { return acAmount(r.Read + r.Write) }),
			Less: number(func(r *acRow) float64 { return float64(r.Read + r.Write) })},
		"readrate": {Title: "Read speed", Width: 92, Right: true, Least: rate, Text: text(func(r *acRow) string { return h.rate(r.Read) }),
			Less: number(func(r *acRow) float64 { return float64(r.Read) })},
		"writerate": {Title: "Write speed", Width: 92, Right: true, Least: rate, Text: text(func(r *acRow) string { return h.rate(r.Write) }),
			Less: number(func(r *acRow) float64 { return float64(r.Write) })},
		"count": {Title: "Requests", Width: 84, Right: true, Least: like("8,888,888"), Text: text(func(r *acRow) string { return hpNumber(r.Count) }),
			Less: number(func(r *acRow) float64 { return float64(r.Count) })},
		"wait": {Title: "Each request", Width: 96, Right: true, Least: like("< 0.1 ms", "8,888 ms"), Text: text(func(r *acRow) string { return acMillis(r.wait()) }),
			Less: number((*acRow).wait)},
		"last": {Title: "Last active", Width: 96, Right: true, Least: like("12:58:58 PM"), Text: text(func(r *acRow) string { return acMoment(r.Last) }),
			Less: number(func(r *acRow) float64 { return float64(r.Last) })},
		"drive":  {Title: "Drive", Width: 70, Text: text(h.onDrives)},
		"folder": acPathColumn("", "Folder", 210, text(func(r *acRow) string { return acFolder(r.Path) })),
		"file":   acPathColumn("", "Most used file", 210, text((*acRow).most)),
		"exe":    {Title: "Program file", Width: 140, Text: text(func(r *acRow) string { return r.Exe })},
		"maker":  {Title: "Made by", Width: 150, Text: text(func(r *acRow) string { return r.Maker })},
		"by":     {Title: "Used by", Width: 190, Text: text(func(r *acRow) string { return strings.Join(r.With, ", ") })},
		"pid": {Title: "Process ID", Width: 110, Text: text(func(r *acRow) string { return acPids(r.Pids) }), Less: number(func(r *acRow) float64 {
			if len(r.Pids) == 0 {
				return -1
			}
			return float64(r.Pids[0])
		})},
		"why": {Title: "Why", Width: 250, Text: text(func(r *acRow) string { return r.Why })},
	}
	out := []*ui.ListColumn{{Key: "name", Title: name, Width: first, Weight: ui.WeightSemibold, Text: text(func(r *acRow) string { return r.Name }),
		Less: func(a, b string) bool { return strings.ToLower(h.row(a).Name) < strings.ToLower(h.row(b).Name) }}}
	for _, k := range acColumns {
		if k.For&acList(files) != 0 {
			c := made[k.Key]
			c.Key = k.Key
			out = append(out, c)
		}
	}
	return out
}

// acParts marks the drives that hold one volume together, such as a mirror or
// a striped volume. They have the same letter, so their cards have to say so.
func acParts(drives []acDrive) {
	same := map[string][]int{}
	for i := range drives {
		drives[i].Part, drives[i].Parts = 0, 0
		if k := strings.Join(drives[i].Letters, ""); k != "" && !drives[i].Gone {
			same[k] = append(same[k], i)
		}
	}
	for _, list := range same {
		if len(list) < 2 {
			continue
		}
		sort.Slice(list, func(a, b int) bool { return drives[list[a]].Number < drives[list[b]].Number })
		for n, i := range list {
			drives[i].Part, drives[i].Parts = n+1, len(list)
		}
	}
}
