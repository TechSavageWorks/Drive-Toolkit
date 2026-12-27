//go:build drivetoolkit

package main

// The speed test (rule 1002): what is measured, what the numbers mean, and
// what makes one doubtful. drive_speed_windows.go does the measuring. The
// tests carry the names people know from other programs, so that the numbers
// can be compared with published ones: a megabyte is 1,000,000 bytes here.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// What a test does to the drive.
const (
	sdRead = iota
	sdWrite
	sdMix // 7 of 10 requests read
	sdWays
)

const (
	sdSeconds   = 5.0
	sdMixWrites = 30 // percent
	// A write test ends early once it wrote the size of the test file, so
	// that a fast SSD is not written to more than the number needs.
	sdLeast    = 0.5
	sdFastest  = int64(7e9) // bytes a second, to say how much is written at most
	sdMostPast = 200
	sdFolder   = "Drive Toolkit speed test "
	sdFile     = "test.tmp"
)

// sdTest is one kind of request.
type sdTest struct {
	Block   int64 `json:"block"`
	Random  bool  `json:"random"`
	Queue   int   `json:"queue"`   // requests a thread keeps waiting
	Threads int   `json:"threads"` // programs' threads that ask at the same time
}

func sdBlock(n int64) string {
	if n >= growMiB {
		return fmt.Sprintf("%dM", n/growMiB)
	}
	return fmt.Sprintf("%dK", n/1024)
}

// sdSize is the size of a test, without a fraction.
func sdSize(n int64) string {
	if n >= growGiB && n%growGiB == 0 {
		return fmt.Sprintf("%d GB", n/growGiB)
	}
	return fmt.Sprintf("%d MB", n/growMiB)
}

func sdPiece(n int64) string {
	s := sdBlock(n)
	return s[:len(s)-1] + " " + s[len(s)-1:] + "B"
}

// code is the short name other programs use too.
func (t sdTest) code() string {
	return fmt.Sprintf("%s%s Q%dT%d", mvIf(t.Random, "RND")+mvIf(!t.Random, "SEQ"), sdBlock(t.Block), t.Queue, t.Threads)
}

func (t sdTest) title() string {
	what := "Large files"
	if t.Random {
		what = "Small pieces"
	}
	if t.Queue*t.Threads > 1 {
		return what + ", many at once"
	}
	return what + ", one at a time"
}

func (t sdTest) about() string {
	order := "one after the other, as when a large file is copied"
	if t.Random {
		order = "in random places, as when Windows and programs start"
	}
	return fmt.Sprintf("Pieces of %s %s. %s.", sdPiece(t.Block), order,
		mvIf(t.Queue*t.Threads == 1, "Each waits for the one before")+mvIf(t.Queue*t.Threads > 1, fmt.Sprintf("%d are asked for at the same time", t.Queue*t.Threads)))
}

// The sets of tests to choose from.
const (
	sdSetUsual = iota
	sdSetFast
	sdSetDaily
	sdSetOwn
)

var sdSets = []struct {
	name  string
	tests []sdTest
}{
	{"Standard", []sdTest{{growMiB, false, 8, 1}, {growMiB, false, 1, 1}, {4096, true, 32, 1}, {4096, true, 1, 1}}},
	{"NVMe SSD", []sdTest{{growMiB, false, 8, 1}, {128 << 10, false, 32, 1}, {4096, true, 32, 16}, {4096, true, 1, 1}}},
	{"Everyday use", []sdTest{{growMiB, false, 1, 1}, {4096, true, 1, 1}}},
	{"One of your own", nil},
}

var (
	sdSizes   = []int64{256 * growMiB, growGiB, 4 * growGiB, 8 * growGiB, 16 * growGiB, 32 * growGiB}
	sdRuns    = []int{1, 3, 5, 9}
	sdBlocks  = []int64{4096, 8192, 16 << 10, 32 << 10, 64 << 10, 128 << 10, 256 << 10, 512 << 10, growMiB, 4 * growMiB}
	sdQueues  = []int{1, 2, 4, 8, 16, 32, 64, 128}
	sdThreads = []int{1, 2, 4, 8, 16, 32}
)

// The tests, as the window keeps what each of them found.
const (
	sdAtSpeed = iota
	sdAtThrough
	sdAtFull
	sdAtAll
)

func (a sdAsk) at() int {
	switch {
	case a.Full:
		return sdAtFull
	case a.Through:
		return sdAtThrough
	}
	return sdAtSpeed
}

type sdAsk struct {
	Letter  string   `json:"letter"`
	Size    int64    `json:"size"`
	Runs    int      `json:"runs"`
	Seconds float64  `json:"seconds"`
	Mix     bool     `json:"mix"`
	NoWrite bool     `json:"noWrite"` // read what is on the drive already
	Through bool     `json:"through"` // read everything on it once
	Tests   []sdTest `json:"tests"`
	Full    bool     `json:"full,omitempty"` // fill the free space and read it back (rule 1006)
	Part    int64    `json:"part,omitempty"` // only so much of it, 0 for all
}

func (a sdAsk) ways() []int {
	switch {
	case a.NoWrite:
		return []int{sdRead}
	case a.Mix:
		return []int{sdRead, sdWrite, sdMix}
	}
	return []int{sdRead, sdWrite}
}

func (a sdAsk) check() error {
	if len(a.Letter) != 1 || a.Letter[0] < 'A' || a.Letter[0] > 'Z' {
		return errors.New("Choose a drive first")
	}
	if a.Through {
		return nil
	}
	if a.Full {
		for _, n := range fdSizes {
			if a.Part == n {
				return nil
			}
		}
		return errors.New("These settings do not fit together")
	}
	if a.Size < 64*growMiB || a.Size > 64*growGiB || a.Size%growMiB != 0 || a.Runs < 1 || a.Runs > 9 || a.Seconds <= 0 || a.Seconds > 60 || len(a.Tests) == 0 || len(a.Tests) > 8 {
		return errors.New("These settings do not fit together")
	}
	for _, t := range a.Tests {
		if t.Block < 4096 || t.Block > 4*growMiB || t.Block&(t.Block-1) != 0 || t.Queue < 1 || t.Queue > 128 || t.Threads < 1 || t.Threads > 32 || t.Block*int64(t.Queue*t.Threads) > a.Size {
			return errors.New("The test file is too small for so many requests at once. Choose a larger one.")
		}
	}
	return nil
}

// writes says how much the test writes: on a drive that is not very fast,
// and at most.
func (a sdAsk) writes() (usual, most int64) {
	if a.NoWrite || a.Through || a.Full {
		return 0, 0
	}
	usual, most = a.Size, a.Size
	run := a.Size
	if m := int64(float64(sdFastest) * sdLeast); run < m {
		run = m
	}
	n := int64(len(a.Tests) * a.Runs)
	usual, most = usual+n*a.Size, most+n*run
	if a.Mix {
		usual, most = usual+n*a.Size, most+n*run
	}
	return usual, most
}

// takes is how long the test runs at most, once the test file is there.
func (a sdAsk) takes() time.Duration {
	return time.Duration(float64(len(a.ways())*len(a.Tests)*a.Runs) * (a.Seconds + sdPause.Seconds()) * float64(time.Second))
}

var sdPause = 500 * time.Millisecond // between two runs, so that a drive can finish what it has begun

// sdRun is one measured run.
type sdRun struct {
	Bytes  int64   `json:"bytes"`
	Count  int64   `json:"count"`
	Time   float64 `json:"time"`    // seconds
	Avg    float64 `json:"avg"`     // milliseconds until an answer
	P99    float64 `json:"p99"`     // 99 of 100 answers came within this
	Max    float64 `json:"max"`     // the longest wait
	Others int64   `json:"others"`  // bytes other programs read or wrote meanwhile
	Kept   float64 `json:"kept"`    // the part of it that a cache answered, not the drive
	CPU    float64 `json:"cpu"`     // how busy the busiest thread kept its processor
	Early  bool    `json:"early"`   // ended because enough was written
	Beside bool    `json:"besides"` // Windows' own count for the drive is known
}

func (r sdRun) speed() float64 {
	if r.Time <= 0 {
		return 0
	}
	return float64(r.Bytes) / r.Time / 1e6
}

func (r sdRun) iops() float64 {
	if r.Time <= 0 {
		return 0
	}
	return float64(r.Count) / r.Time
}

func (r sdRun) busy() bool {
	return r.Beside && r.Others > 4*growMiB && float64(r.Others) > 0.05*float64(r.Bytes)
}

type sdScore []sdRun

// best is the run that counts, the fastest, as in the programs people compare
// with: what slows a run down is something else than the drive.
func (s sdScore) best() (sdRun, bool) {
	if len(s) == 0 {
		return sdRun{}, false
	}
	b := s[0]
	for _, r := range s[1:] {
		if r.speed() > b.speed() {
			b = r
		}
	}
	return b, true
}

func (s sdScore) middle() float64 {
	if len(s) == 0 {
		return 0
	}
	v := make([]float64, len(s))
	for i, r := range s {
		v[i] = r.speed()
	}
	sort.Float64s(v)
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

// spread is how far the slowest run lies below the fastest, 0 to 1.
func (s sdScore) spread() float64 {
	b, ok := s.best()
	if !ok || b.speed() <= 0 {
		return 0
	}
	low := b.speed()
	for _, r := range s {
		low = math.Min(low, r.speed())
	}
	return 1 - low/b.speed()
}

// doubt is why this number may not be the drive's own, "" for no reason.
func (s sdScore) doubt() string {
	b, ok := s.best()
	switch {
	case !ok:
		return ""
	case b.Beside && b.Kept > 0.1:
		return acPercent(b.Kept) + " of this was answered by a cache in this computer, not by the drive, so the drive itself is slower."
	case b.busy():
		return "Other programs used the drive at the same time (" + spSize(b.Others) + "), so it can do more than this."
	case b.CPU > 0.95:
		return "One processor core was fully busy, so the processor set the limit here, not the drive."
	case s.spread() > 0.25:
		return fmt.Sprintf("The runs differ a lot: the slowest reached %s MB/s.", sdNumber(b.speed()*(1-s.spread())))
	}
	return ""
}

// The kinds of drive a speed can be judged for.
const (
	sdHDD     = "hdd"
	sdSSD     = "ssd"
	sdNVMe    = "nvme"
	sdUSB     = "usb"
	sdVirtual = "virtual"
)

type sdDrive struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	Bus    string `json:"bus"`
	Kind   string `json:"kind"`
	Same   string `json:"same,omitempty"` // tells two drives of one model apart
	Bytes  int64  `json:"bytes"`
	Free   int64  `json:"free"`
	Link   sdLink `json:"link"`
	Disks  int    `json:"disks"` // more than one for a volume over several drives
}

func (d sdDrive) kind() string {
	switch d.Kind {
	case sdHDD:
		return "hard disk"
	case sdSSD:
		return "SATA SSD"
	case sdNVMe:
		return "NVMe SSD"
	case sdUSB:
		return "USB drive"
	case sdVirtual:
		return "virtual drive"
	}
	return "drive"
}

// sdLink is how an NVMe drive is connected, 0 when nobody can say.
type sdLink struct {
	Gen, Lanes       int
	MostGen, MostLan int
}

func (l sdLink) known() bool { return l.Gen > 0 && l.Lanes > 0 }

func sdLinkSpeed(gen, lanes int) float64 {
	per := map[int]float64{1: 250, 2: 500, 3: 984.6, 4: 1969.2, 5: 3938.5, 6: 7563}[gen]
	return per * float64(lanes)
}

func (l sdLink) text() string {
	if !l.known() {
		return ""
	}
	return fmt.Sprintf("PCIe %d.0 x%d", l.Gen, l.Lanes)
}

// less says that the slot gives the drive less than it can use.
func (l sdLink) less() bool {
	return l.known() && l.MostGen > 0 && sdLinkSpeed(l.Gen, l.Lanes) < 0.95*sdLinkSpeed(l.MostGen, l.MostLan)
}

type sdResult struct {
	ID       string            `json:"id"`
	At       time.Time         `json:"at"`
	App      string            `json:"app"`
	Drive    sdDrive           `json:"drive"`
	Ask      sdAsk             `json:"ask"`
	Scores   [][sdWays]sdScore `json:"scores"` // one for each test
	Wrote    int64             `json:"wrote"`
	Hottest  int               `json:"hottest"` // °C, hpNone when the drive does not say
	Battery  bool              `json:"battery"`
	Canceled bool              `json:"canceled"`
	Way      *sdWay            `json:"way,omitempty"`
	Full     *fdResult         `json:"full,omitempty"`
}

func (r *sdResult) score(test, way int) sdScore {
	if r == nil || test < 0 || test >= len(r.Scores) {
		return nil
	}
	return r.Scores[test][way]
}

// speed finds the number of one kind of test, 0 when it was not made.
func (r *sdResult) speed(random bool, way int, one bool) float64 {
	best := 0.0
	for i, t := range r.Ask.Tests {
		if i < len(r.Scores) && t.Random == random && (t.Block >= 128<<10) != random && (!one || t.Queue*t.Threads == 1) {
			if b, ok := r.Scores[i][way].best(); ok {
				best = math.Max(best, b.speed())
			}
		}
	}
	return best
}

func sdNumber(v float64) string {
	switch {
	case v >= 100:
		return hpNumber(int64(v + 0.5))
	case v >= 10:
		return fmt.Sprintf("%.1f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

func sdWait(ms float64) string {
	switch {
	case ms <= 0:
		return "0 ms"
	case ms < 0.1:
		return fmt.Sprintf("%.3f ms", ms)
	case ms < 10:
		return fmt.Sprintf("%.2f ms", ms)
	case ms < 1000:
		return fmt.Sprintf("%.0f ms", ms)
	}
	return fmt.Sprintf("%.1f s", ms/1000)
}

// What the speed means.
const (
	sdGood = iota
	sdSlow
	sdCannotSay
)

// verdict says in plain words whether a drive of this kind should be like
// this. The limits are low on purpose: only what is clearly wrong is called
// slow. For drives that nobody can judge it says why.
func (r *sdResult) verdict() (level int, title, text string) {
	if r.Full != nil {
		return r.Full.verdict()
	}
	if r.Way != nil {
		return r.Way.verdict()
	}
	d := r.Drive
	read, small := r.speed(false, sdRead, false), r.speed(true, sdRead, true)
	if read == 0 && small == 0 {
		return sdCannotSay, "", ""
	}
	switch {
	case d.Disks > 1:
		return sdCannotSay, "This is the speed of several drives together", d.Name + " is made of more than one drive, so there is no usual speed to compare it with."
	case d.Kind == sdVirtual:
		return sdCannotSay, "This is a virtual drive", "The numbers are those of the storage behind it, and the host's cache can make them better than any drive is."
	case d.Kind == sdUSB && read > 0:
		text = "Through USB the cable, the port and the adapter set the limit as much as the drive."
		if read < 45 {
			return sdSlow, "That is the speed of an old USB 2 connection", text + " Try a blue or red port, or one marked SS, and another cable."
		}
		return sdCannotSay, "Tested through USB", text
	}
	needRead, needSmall := 0.0, 0.0
	switch d.Kind {
	case sdHDD:
		needRead, needSmall = 60, 0.2
	case sdSSD:
		needRead, needSmall = 300, 12
	case sdNVMe:
		needRead, needSmall = 1200, 18
		if d.Link.known() {
			needRead = math.Min(needRead, 0.6*sdLinkSpeed(d.Link.Gen, d.Link.Lanes))
		}
	default:
		return sdCannotSay, "", ""
	}
	kind := d.kind()
	an := mvIf(kind != "NVMe SSD", "a ") + mvIf(kind == "NVMe SSD", "an ")
	var slow []string
	if read > 0 && read < needRead {
		slow = append(slow, fmt.Sprintf("It reads large files at %s MB/s; even simple drives of this kind reach more than %s.", sdNumber(read), sdNumber(needRead)))
	}
	if small > 0 && small < needSmall {
		slow = append(slow, fmt.Sprintf("It reads small pieces at %s MB/s; more than %s is usual.", sdNumber(small), sdNumber(needSmall)))
	}
	if len(slow) > 0 {
		if d.Kind == sdSSD && read > 0 && read < 300 && read > 200 {
			slow = append(slow, "It may be connected to an older SATA port of 3 Gb/s.")
		}
		return sdSlow, "Slower than " + an + kind + " should be", strings.Join(slow, " ")
	}
	text = map[string]string{
		sdHDD:  "Large files are quick enough. Small pieces are slow on every hard disk, because it has to move its heads for each.",
		sdSSD:  "Large files come close to what a SATA connection can carry, about 550 MB/s, and small pieces are quick.",
		sdNVMe: "Large files and small pieces are both quick.",
	}[d.Kind]
	if d.Kind == sdSSD && read < 450 {
		text = "Large files are quick, though less than the 550 MB/s a SATA connection can carry."
	}
	if d.Kind == sdNVMe && d.Link.known() {
		if part := read / sdLinkSpeed(d.Link.Gen, d.Link.Lanes); part > 0.8 {
			text = "It uses nearly all its connection (" + d.Link.text() + ") can carry."
		}
	}
	return sdGood, "Normal for " + an + kind, text
}

// notes is what a person has to know about the whole result.
func (r *sdResult) notes() []string {
	var out []string
	if d := r.Drive; d.Link.less() {
		out = append(out, fmt.Sprintf("The drive is connected with %s, but it can use PCIe %d.0 x%d. Another slot may be faster.", d.Link.text(), d.Link.MostGen, d.Link.MostLan))
	}
	others, runs := 0, 0
	for i := range r.Scores {
		for _, s := range r.Scores[i] {
			if b, ok := s.best(); ok {
				if runs++; b.busy() {
					others++
				}
			}
		}
	}
	if others > 0 {
		out = append(out, fmt.Sprintf("Other programs used the drive during %d of %d tests, so it can do more than this. Close them and test again. Activity shows which they are.", others, runs))
	}
	if r.Hottest >= 75 {
		out = append(out, fmt.Sprintf("The drive got %d °C hot. Many slow themselves down to cool off. Give it more air, or a heat sink.", r.Hottest))
	}
	if r.Battery {
		out = append(out, "The computer ran on its battery, which can make drives slower.")
	}
	if d := r.Drive; r.Full == nil && d.Bytes > 0 && (d.Kind == sdSSD || d.Kind == sdNVMe) && d.Free*10 < d.Bytes {
		out = append(out, "Less than a tenth of it is free. Many SSDs write more slowly then.")
	}
	return out
}

// earlier is the newest result of the same drive that asked the same.
func (r *sdResult) earlier(past []sdResult) *sdResult {
	same := func(a, b sdAsk) bool {
		x, _ := json.Marshal(a.Tests)
		y, _ := json.Marshal(b.Tests)
		return string(x) == string(y) && a.Size == b.Size && a.NoWrite == b.NoWrite && a.Through == b.Through && a.Full == b.Full && a.Part == b.Part
	}
	var found *sdResult
	for i := range past {
		p := &past[i]
		if p.ID != r.ID && !p.Canceled && p.At.Before(r.At) && p.Drive.Name == r.Drive.Name && p.Drive.Same == r.Drive.Same && same(p.Ask, r.Ask) && (found == nil || p.At.After(found.At)) {
			found = p
		}
	}
	return found
}

// since compares with an earlier result in one line.
func (r *sdResult) since(p *sdResult) string {
	if p == nil {
		return ""
	}
	var out []string
	for _, x := range []struct {
		name   string
		random bool
		way    int
	}{{"large files", false, sdRead}, {"writing them", false, sdWrite}, {"small pieces", true, sdRead}, {"writing them", true, sdWrite}} {
		now, then := r.speed(x.random, x.way, false), p.speed(x.random, x.way, false)
		if now > 0 && then > 0 {
			change := int(math.Round((now/then - 1) * 100))
			out = append(out, fmt.Sprintf("%s %+d%%", x.name, change))
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "Compared with " + uiWhen(p.At) + ": " + strings.Join(out, ", ") + "."
}

var sdWayNames = [sdWays]string{"Read", "Write", "Read and write"}

// write puts the result into a text that can be sent to somebody. It names no
// serial number.
func (r *sdResult) write(w io.Writer) error {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\r\n", args...) }
	d := r.Drive
	line("Drive Toolkit %s: %s of a drive", r.App, mvIf(r.Full != nil, "full test")+mvIf(r.Full == nil, "speed"))
	line("%s", uiWhen(r.At))
	line("")
	line("Drive       %s", d.Name)
	about := []string{d.kind()}
	if t := d.Link.text(); t != "" {
		about = append(about, t)
	}
	if d.Bytes > 0 {
		about = append(about, fmt.Sprintf("%s: %s, %s free", r.Ask.Letter, vmFormatBytes(d.Bytes), vmFormatBytes(d.Free)))
	}
	line("            %s", strings.Join(about, ", "))
	if r.Hottest != hpNone {
		line("            %d °C at most", r.Hottest)
	}
	line("")
	if r.Way != nil {
		for _, t := range r.Way.lines() {
			line("%s", t)
		}
	} else if r.Full != nil {
		for _, t := range r.Full.lines() {
			line("%s", t)
		}
	} else {
		for _, way := range r.Ask.ways() {
			line("%s", sdWayNames[way])
			for i, t := range r.Ask.Tests {
				best, ok := r.score(i, way).best()
				if !ok {
					line("  %-15s not tested", t.code())
					continue
				}
				line("  %-15s %9s MB/s  %10s IOPS  %9s", t.code(), sdNumber(best.speed()), hpNumber(int64(best.iops()+0.5)), sdWait(best.Avg))
				if why := r.score(i, way).doubt(); why != "" {
					line("                  %s", why)
				}
			}
			line("")
		}
		from := fmt.Sprintf("a test file of %s with random data", sdSize(r.Ask.Size))
		if r.Ask.NoWrite {
			from = fmt.Sprintf("%s of what is on the drive; nothing was written", sdSize(r.Ask.Size))
		}
		line("Measured on %s.", from)
		line("Best of %d runs of up to %g seconds, without Windows' cache.", r.Ask.Runs, r.Ask.Seconds)
		line("1 MB = 1,000,000 bytes. Q: requests at once, T: threads.")
	}
	if _, title, text := r.verdict(); title != "" && r.Way == nil && r.Full == nil {
		line("")
		line("%s. %s", title, text)
	}
	for _, n := range r.notes() {
		line("%s", n)
	}
	if r.Canceled {
		line("It was stopped before the end.")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// sdStatus is what the page shows while it runs.
type sdStatus struct {
	Running  bool
	Doing    string  // what is done now, in words
	Test     int     // -1 before the first
	Way      int     //
	Part     float64 // of the whole
	Speed    float64 // now, MB/s
	Silent   int     // seconds without an answer from the drive
	Left     time.Duration
	Error    string
	Canceled bool
	Result   *sdResult // grows while it runs
}

// sdWaits counts waits in steps of about 3%, from nanoseconds to minutes.
type sdWaits struct {
	n    [64 * 32]uint32
	sum  float64
	max  int64
	seen int64
}

func (w *sdWaits) add(ns int64) {
	if ns < 1 {
		ns = 1
	}
	w.sum += float64(ns)
	w.seen++
	if ns > w.max {
		w.max = ns
	}
	w.n[sdStep(ns)]++
}

func sdStep(ns int64) int {
	if ns < 32 {
		return int(ns)
	}
	top := bits.Len64(uint64(ns)) - 1 // at least 5
	return (top-4)*32 + int(ns>>(uint(top)-5))&31
}

func sdStepTop(i int) int64 {
	if i < 32 {
		return int64(i)
	}
	top := i/32 + 4
	return (int64(32+i%32)+1)<<(uint(top)-5) - 1
}

func (w *sdWaits) join(o *sdWaits) {
	for i, n := range o.n {
		w.n[i] += n
	}
	w.sum, w.seen = w.sum+o.sum, w.seen+o.seen
	if o.max > w.max {
		w.max = o.max
	}
}

// within is the time in which this part of all answers came.
func (w *sdWaits) within(part float64) int64 {
	want, have := int64(math.Ceil(part*float64(w.seen))), int64(0)
	for i, n := range w.n {
		if have += int64(n); n > 0 && have >= want {
			if t := sdStepTop(i); t < w.max {
				return t
			}
			return w.max
		}
	}
	return w.max
}

// sdDice picks places on the drive; quick, so that it costs nothing beside a
// request.
type sdDice uint64

func (d *sdDice) next() uint64 {
	x := uint64(*d)
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	*d = sdDice(x)
	return x * 2685821657736338717
}

func (d *sdDice) below(n int64) int64 {
	hi, _ := bits.Mul64(d.next(), uint64(n))
	return int64(hi)
}

// The read test (rule 1003): everything stored on a volume is read once, to
// find places where the drive stops answering, reads slowly, or fails.

const (
	sdWayParts = 240
	sdPieceLen = growMiB
	sdLong     = 1000.0 // milliseconds; a drive that is well answers far sooner
	sdMostList = 200
)

type sdStop struct {
	At   int64   `json:"at"`   // where on the volume
	Took float64 `json:"took"` // milliseconds
}

type sdWay struct {
	Of     int64     `json:"of"`   // bytes that hold data
	Read   int64     `json:"read"` //
	Took   float64   `json:"took"` // seconds
	Speeds []float64 `json:"speeds"`
	Places []int64   `json:"places"` // where each of these parts begins on the volume
	Stops  []sdStop  `json:"stops"`
	Bad    []sdStop  `json:"bad"`
	Stopped,
	Failed int // counts, also of those not kept in the lists
}

func (w *sdWay) speed() float64 {
	if w.Took <= 0 {
		return 0
	}
	return float64(w.Read) / w.Took / 1e6
}

// slow counts the parts that were read at less than a quarter of the usual
// speed. The inner tracks of a hard disk still reach about half.
func (w *sdWay) slow() (parts int, usual float64) {
	v := append([]float64(nil), w.Speeds...)
	if len(v) < 8 {
		return 0, w.speed()
	}
	sort.Float64s(v)
	usual = v[len(v)/2]
	for _, s := range v {
		if s < usual/4 {
			parts++
		}
	}
	return parts, usual
}

func (w *sdWay) verdict() (level int, title, text string) {
	slow, usual := w.slow()
	least := w.speed()
	for _, s := range w.Speeds {
		least = math.Min(least, s)
	}
	longest := 0.0
	for _, s := range w.Stops {
		longest = math.Max(longest, s.Took)
	}
	switch {
	case w.Failed > 0:
		text = "Save the files you cannot lose somewhere else first, then check the drive for errors under Partitions."
		if w.Stopped > 0 {
			text += fmt.Sprintf(" It also stopped answering %s, for up to %s.", sdTimes(w.Stopped), sdWait(longest))
		}
		return sdSlow, hpPlaces(int64(w.Failed)) + " could not be read", text
	case w.Stopped > 0:
		return sdSlow, "The drive stopped answering " + sdTimes(w.Stopped),
			fmt.Sprintf("The longest pause took %s. Everything could be read in the end. A drive that is well does not pause. Update its firmware with its maker's program, and check how it is connected. If it goes on, replace it.", sdWait(longest))
	case slow > 0:
		return sdSlow, "Parts of the drive are read very slowly",
			fmt.Sprintf("%s of what is on it came at less than a quarter of the usual %s MB/s, the slowest at %s. SSDs can get slow at reading data that was written long ago. Writing that data anew makes it quick again.", acPercent(float64(slow)/float64(len(w.Speeds))), sdNumber(usual), sdNumber(least))
	}
	title = "No pauses and no errors"
	if w.Read < w.Of {
		title += " so far"
	}
	return sdGood, title, fmt.Sprintf("%s were read at %s MB/s on average.", spSize(w.Read), sdNumber(w.speed()))
}

func sdTimes(n int) string {
	if n == 1 {
		return "once"
	}
	return hpNumber(int64(n)) + " times"
}

func (w *sdWay) lines() []string {
	_, title, text := w.verdict()
	what := "Everything on the drive was read once."
	if w.Read < w.Of {
		what = "This is how far reading everything on the drive came."
	}
	out := []string{what, title + ". " + text, "",
		fmt.Sprintf("Read        %s of %s in %s", vmFormatBytes(w.Read), vmFormatBytes(w.Of), dlTook(time.Duration(w.Took*float64(time.Second))))}
	list := func(name string, all []sdStop, count int) {
		if count == 0 {
			return
		}
		out = append(out, "", name)
		for _, s := range all {
			out = append(out, fmt.Sprintf("  at %s: %s", sdPlace(s.At), sdWait(s.Took)))
		}
		if count > len(all) {
			out = append(out, fmt.Sprintf("  and %s more", hpNumber(int64(count-len(all)))))
		}
	}
	list("Pauses", w.Stops, w.Stopped)
	list("Could not be read", w.Bad, w.Failed)
	return out
}

func sdPlace(at int64) string { return fmt.Sprintf("%.1f GB", float64(at)/float64(growGiB)) }

// sdCourse follows the read test: the speed of each part of the way, the
// pauses and the failures.
type sdCourse struct {
	way    *sdWay
	part   int64 // bytes of one part
	begun  float64
	bytes  int64
	stopTo float64 // the last pause lasted until then
}

func newSdCourse(of int64) *sdCourse {
	part := (of + sdWayParts - 1) / sdWayParts
	if part < 32*sdPieceLen {
		part = 32 * sdPieceLen
	}
	return &sdCourse{way: &sdWay{Of: of}, part: part, stopTo: -1}
}

// took counts one answer. at is the place on the volume, now and waited are
// seconds and milliseconds.
func (c *sdCourse) took(at, bytes int64, now, waited float64, failed bool) {
	w := c.way
	if failed {
		if w.Failed++; len(w.Bad) < sdMostList {
			w.Bad = append(w.Bad, sdStop{at, waited})
		}
	} else {
		w.Read += bytes
	}
	if waited >= sdLong {
		// Several requests can wait for the same pause.
		if begin := now - waited/1000; begin >= c.stopTo-0.05 {
			if w.Stopped++; len(w.Stops) < sdMostList {
				w.Stops = append(w.Stops, sdStop{at, waited})
			}
		} else if n := len(w.Stops); n > 0 && w.Stopped == n {
			w.Stops[n-1].Took = math.Max(w.Stops[n-1].Took, waited)
		}
		c.stopTo = math.Max(c.stopTo, now)
	}
	if len(w.Places) == len(w.Speeds) {
		w.Places = append(w.Places, at)
	}
	if c.bytes += bytes; c.bytes >= c.part {
		c.close(now)
	}
	w.Took = now
}

func (c *sdCourse) close(now float64) {
	if took := now - c.begun; c.bytes > 0 && took > 0 {
		c.way.Speeds = append(c.way.Speeds, float64(c.bytes)/took/1e6)
	} else {
		c.way.Places = c.way.Places[:len(c.way.Speeds)]
	}
	c.begun, c.bytes = now, 0
}

// end closes the last part when it is long enough to mean something.
func (c *sdCourse) end(now float64) {
	if c.bytes >= c.part/4 || len(c.way.Speeds) == 0 {
		c.close(now)
	}
	c.way.Places = c.way.Places[:len(c.way.Speeds)]
}

// sdPieces lists places of a volume, 1 MB each. Without any they lie
// completely in used room, because an SSD answers for room without data at
// once, without looking. With any every piece that holds some data counts.
func sdPieces(bitmap []byte, clusters, cluster, most int64, any bool) []int64 {
	var out []int64
	next := int64(0)
	for _, run := range replAllocatedRuns(bitmap, clusters) {
		from, to := run.Start*cluster, (run.Start+run.Count)*cluster
		at := (from + sdPieceLen - 1) / sdPieceLen * sdPieceLen
		if any {
			at = from / sdPieceLen * sdPieceLen
			to = (to + sdPieceLen - 1) / sdPieceLen * sdPieceLen
			if end := clusters * cluster; to > end {
				to = end
			}
		}
		if at < next {
			at = next
		}
		for ; at+sdPieceLen <= to; at += sdPieceLen {
			next = at + sdPieceLen
			if out = append(out, at); most > 0 && int64(len(out)) == most {
				return out
			}
		}
	}
	return out
}

// sdPast keeps earlier results in Settings\speed-tests.json, the newest first.
func sdPast(path string) []sdResult {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var all []sdResult
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	return all
}

func sdKeep(path string, all []sdResult) error {
	if len(all) > sdMostPast {
		all = all[:sdMostPast]
	}
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", raw, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// sdOurs says whether a path from the record is a test file of this program;
// nothing else is ever removed.
func sdOurs(path string) bool {
	dir, file := filepath.Split(strings.ReplaceAll(path, `\`, string(filepath.Separator)))
	name := filepath.Base(dir)
	return file == sdFile && strings.HasPrefix(name, sdFolder) && len(name) == len(sdFolder)+8 && len(path) == len(`C:\`)+len(name)+1+len(sdFile) && path[1:3] == `:\`
}

func (r *sdResult) copy() *sdResult {
	if r == nil {
		return nil
	}
	c := *r
	c.Scores = append([][sdWays]sdScore(nil), r.Scores...)
	if r.Way != nil {
		w := *r.Way
		w.Speeds, w.Places = append([]float64(nil), w.Speeds...), append([]int64(nil), w.Places...)
		w.Stops, w.Bad = append([]sdStop(nil), w.Stops...), append([]sdStop(nil), w.Bad...)
		c.Way = &w
	}
	if r.Full != nil {
		c.Full = r.Full.copy()
	}
	return &c
}

// gist says whether there is anything to keep.
func (r *sdResult) gist() (float64, bool) {
	if f := r.Full; f != nil {
		_, read := f.speeds()
		return read, f.Read > 0 || f.Kinds[fdUnwritten] > 0
	}
	if r.Way != nil {
		return r.Way.speed(), r.Way.Read > 0
	}
	for i := range r.Scores {
		for _, s := range r.Scores[i] {
			if b, ok := s.best(); ok {
				return b.speed(), true
			}
		}
	}
	return 0, false
}

// beside takes in what Windows counted on the drive during the run.
func (r *sdRun) beside(all int64) {
	if r.Bytes <= 0 {
		return
	}
	r.Beside = true
	if all > r.Bytes {
		r.Others = all - r.Bytes
	} else {
		r.Kept = 1 - float64(all)/float64(r.Bytes)
	}
}

func sdKind(bus, name string, turns bool) string {
	name = strings.ToLower(name)
	for _, v := range []string{"virtual", "vmware", "qemu", "vbox", "msft", "microsoft", "virtio", "xen"} {
		if strings.Contains(name, v) {
			return sdVirtual
		}
	}
	switch bus {
	case "File Backed Virtual", "MAX", "Spaces", "iSCSI", "Fibre Channel":
		return sdVirtual
	case "NVMe":
		return sdNVMe
	case "USB":
		return sdUSB
	case "SATA", "ATA":
		if turns {
			return sdHDD
		}
		return sdSSD
	}
	return ""
}
