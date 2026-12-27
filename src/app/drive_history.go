//go:build drivetoolkit

package main

// Health history (rule 1007): what each drive said about itself every time it
// was asked, what changed since, and what of that a person has to know. Also
// the settings of the check in the background (rule 1008).

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	hhFile      = "health-history.json"
	hhWatchFile = "health-watch.json"
	hhMost      = 2000 // points of one drive before older ones are thinned out
	hhMonth     = 30 * 24 * time.Hour
	hhCableMost = 10 // new transfer errors that are worth a message
)

// hhPoint is one report. A number the drive does not give is hpNone.
type hhPoint struct {
	At       time.Time `json:"at"`
	Auto     bool      `json:"auto,omitempty"` // read in the background
	Level    int       `json:"level"`
	Celsius  int       `json:"celsius"`
	Used     int       `json:"used"`
	Hours    int64     `json:"hours"`
	Starts   int64     `json:"starts"`
	Read     int64     `json:"read"`
	Written  int64     `json:"written"`
	Errors   int64     `json:"errors"`
	Replaced int64     `json:"replaced"` // bad places replaced from the reserve
	Waiting  int64     `json:"waiting"`  // places that wait to be replaced
	Cable    int64     `json:"cable"`    // transfer errors
	Spare    int64     `json:"spare"`    // reserve left, percent
	Cuts     int64     `json:"cuts"`     // power lost without warning
}

type hhDrive struct {
	Key    string    `json:"key"`
	Name   string    `json:"name"`
	Tail   string    `json:"tail"` // the end of its serial number
	Bytes  int64     `json:"bytes"`
	Points []hhPoint `json:"points"` // the oldest first
}

func (d *hhDrive) last() hhPoint { return d.Points[len(d.Points)-1] }

func (d *hhDrive) title() string {
	return d.Name + mvIf(d.Tail != "", " (…"+d.Tail+")")
}

// hhWho tells drives apart. The whole serial number is not kept.
func hhWho(name, serial string) (key, tail string) {
	name, serial = strings.Join(strings.Fields(name), " "), strings.Trim(strings.Join(strings.Fields(serial), " "), ".")
	if serial == "" {
		return "", ""
	}
	f := fnv.New64a()
	_, _ = f.Write([]byte(name + "\x00" + serial))
	if tail = serial; len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	return fmt.Sprintf("%016x", f.Sum64()), tail
}

// hhPointOf takes the numbers from a drive's report.
func hhPointOf(h hpCheck, at time.Time) (hhPoint, bool) {
	p := hhPoint{At: at, Level: h.Level, Celsius: h.Celsius, Used: h.Used, Hours: h.Hours, Starts: h.Starts, Read: h.Read, Written: h.Written, Errors: h.Errors,
		Replaced: hpNone, Waiting: hpNone, Cable: hpNone, Spare: hpNone, Cuts: hpNone}
	if len(h.Log) < 512 && len(h.SMART) == 0 {
		return p, false
	}
	if len(h.Log) >= 512 {
		p.Spare, p.Cuts = int64(h.Log[3]), hpCount(h.Log[144:])
	}
	for _, a := range hpAttributes(h.SMART) {
		n := int64(uint32(a.raw)) // some makers pack other numbers above
		switch a.id {
		case 5:
			p.Replaced = n
		case 197:
			p.Waiting = n
		case 199:
			p.Cable = n
		case 174, 192:
			if p.Cuts == hpNone {
				p.Cuts = n
			}
		}
	}
	return p, true
}

// hhChange is one thing that got worse.
type hhChange struct {
	Text  string
	Alert bool // worth a message from the background
}

// hhPlaces is hpPlaces for those that came since.
func hhPlaces(n int64) string {
	if n == 1 {
		return "1 more place"
	}
	return hpNumber(n) + " more places"
}

func hhMore(from, to int64) int64 {
	if from == hpNone || to == hpNone || to <= from {
		return 0
	}
	return to - from
}

// hhWorse compares two reports of one drive.
func hhWorse(a, b hhPoint) (out []hhChange) {
	add := func(alert bool, format string, args ...any) {
		out = append(out, hhChange{fmt.Sprintf(format, args...), alert})
	}
	if b.Level == hpBad && a.Level != hpBad {
		add(true, "The drive now says that it is failing.")
	}
	if n := hhMore(a.Waiting, b.Waiting); n > 0 {
		add(true, "%s cannot be read reliably.", hhPlaces(n))
	}
	if n := hhMore(a.Errors, b.Errors); n > 0 {
		add(true, "%s more it could not read or write data.", hpTimes(n))
	}
	if n := hhMore(a.Replaced, b.Replaced); n > 0 {
		add(true, "%s went bad and had to be replaced from the reserve.", hhPlaces(n))
	}
	if n := hhMore(a.Cable, b.Cable); n > 0 {
		add(n >= hhCableMost, "%s more data came through the cable damaged and was sent again. Check the cable.", hpTimes(n))
	}
	if n := hhMore(b.Spare, a.Spare); n > 0 {
		add(false, "The reserve went from %d%% to %d%%.", a.Spare, b.Spare)
	}
	for _, limit := range []int{100, 90} {
		if a.Used != hpNone && a.Used < limit && b.Used >= limit {
			add(true, "%d%% of its rated life is used up.", b.Used)
			break
		}
	}
	if a.Celsius != hpNone && a.Celsius < 70 && b.Celsius >= 80 {
		add(true, "It is %d °C hot.", b.Celsius)
	}
	return out
}

// hhAdd puts a report into the history and says what got worse since the one
// before. Reports that say nothing new are kept once an hour.
func hhAdd(all []hhDrive, d hhDrive, p hhPoint) ([]hhDrive, []hhChange) {
	at := -1
	for i := range all {
		if all[i].Key == d.Key {
			at = i
		}
	}
	if at < 0 {
		d.Points = []hhPoint{p}
		return append(all, d), nil
	}
	h := &all[at]
	h.Name, h.Tail, h.Bytes = d.Name, d.Tail, d.Bytes
	if len(h.Points) == 0 {
		h.Points = []hhPoint{p}
		return all, nil
	}
	was := h.last()
	worse := hhWorse(was, p)
	if since := p.At.Sub(was.At); since >= 0 && since < time.Hour-time.Minute && len(worse) == 0 && p.Level == was.Level {
		return all, nil
	}
	h.Points = append(h.Points, p)
	sort.SliceStable(h.Points, func(i, k int) bool { return h.Points[i].At.Before(h.Points[k].At) }) // the clock may have been wrong
	h.Points = hhThin(h.Points, p.At)
	return all, worse
}

// hhThin keeps all of the last month and, once there are many, one report a
// day before that. A report that says something got worse always stays.
func hhThin(p []hhPoint, now time.Time) []hhPoint {
	if len(p) <= hhMost {
		return p
	}
	var out []hhPoint
	for i, x := range p {
		if i > 0 && i+1 < len(p) && now.Sub(x.At) > hhMonth && len(hhWorse(p[i-1], x)) == 0 {
			if next := p[i+1]; next.At.Local().YearDay() == x.At.Local().YearDay() && next.At.Sub(x.At) < 48*time.Hour {
				continue
			}
		}
		out = append(out, x)
	}
	if len(out) > 2*hhMost {
		out = out[len(out)-2*hhMost:]
	}
	return out
}

// base is the report to compare the newest with: a month old, or the first.
func (d *hhDrive) base() (hhPoint, bool) {
	if len(d.Points) < 2 {
		return hhPoint{}, false
	}
	last, base := d.last(), d.Points[0]
	for _, p := range d.Points {
		if last.At.Sub(p.At) >= hhMonth {
			base = p
		}
	}
	return base, last.At.Sub(base.At) >= 20*time.Hour
}

// since says in one line what changed in the last month.
func (d *hhDrive) since() (text string, worse bool) {
	a, ok := d.base()
	if !ok {
		return "", false
	}
	b := d.last()
	var out []string
	for _, c := range hhWorse(a, b) {
		out, worse = append(out, c.Text), worse || c.Alert
	}
	if len(out) == 0 {
		out = append(out, "Nothing got worse.")
	}
	if n := hhMore(a.Written, b.Written); n > growGiB {
		out = append(out, vmFormatBytes(n)+" written.")
	}
	if n := hhMore(int64(a.Used), int64(b.Used)); n > 0 {
		out = append(out, fmt.Sprintf("Life used went from %d%% to %d%%.", a.Used, b.Used))
	}
	return "Since " + uiDay(a.At) + ": " + strings.Join(out, " "), worse
}

func uiDay(t time.Time) string { return t.Local().Format("Jan 2, 2006") }

// events lists what got worse and when, the newest first.
func (d *hhDrive) events() [][]string {
	var out [][]string
	for i := len(d.Points) - 1; i > 0 && len(out) < 200; i-- {
		for _, c := range hhWorse(d.Points[i-1], d.Points[i]) {
			out = append(out, []string{uiWhen(d.Points[i].At), c.Text})
		}
	}
	return out
}

// hhMetric is a number that can be drawn over time.
type hhMetric struct {
	name string
	of   func(hhPoint) float64
	say  func(float64) string
}

func hhSay(unit string) func(float64) string {
	return func(v float64) string { return hpNumber(int64(v)) + unit }
}

func hhBytes(v float64) string { return vmFormatBytes(int64(v)) }

var hhMetrics = []hhMetric{
	{"Temperature", func(p hhPoint) float64 { return float64(p.Celsius) }, hhSay(" °C")},
	{"Life used", func(p hhPoint) float64 { return float64(p.Used) }, hhSay("%")},
	{"Written in all", func(p hhPoint) float64 { return float64(p.Written) }, hhBytes},
	{"Read in all", func(p hhPoint) float64 { return float64(p.Read) }, hhBytes},
	{"Errors", func(p hhPoint) float64 { return float64(p.Errors) }, hhSay("")},
	{"Bad places replaced", func(p hhPoint) float64 { return float64(p.Replaced) }, hhSay("")},
	{"Places waiting to be replaced", func(p hhPoint) float64 { return float64(p.Waiting) }, hhSay("")},
	{"Reserve left", func(p hhPoint) float64 { return float64(p.Spare) }, hhSay("%")},
	{"Transfer errors (cable)", func(p hhPoint) float64 { return float64(p.Cable) }, hhSay("")},
	{"Hours on", func(p hhPoint) float64 { return float64(p.Hours) }, hhSay(" hours")},
	{"Times switched on", func(p hhPoint) float64 { return float64(p.Starts) }, hhSay("")},
	{"Power lost without warning", func(p hhPoint) float64 { return float64(p.Cuts) }, hhSay("")},
}

// has says whether the drive ever gave this number.
func (d *hhDrive) has(m hhMetric) bool {
	for _, p := range d.Points {
		if m.of(p) != hpNone {
			return true
		}
	}
	return false
}

// write puts everything of one drive into a table.
func (d *hhDrive) write(w io.Writer) error {
	if _, err := io.WriteString(w, "\ufeff"); err != nil { // so Excel reads the letters right
		return err
	}
	c := csv.NewWriter(w)
	_ = c.Write([]string{"When", "Condition", "Temperature (°C)", "Life used (%)", "Written (bytes)", "Read (bytes)", "Errors", "Bad places replaced", "Places waiting to be replaced", "Reserve left (%)", "Transfer errors", "Hours on", "Times switched on", "Power lost without warning", "Read by"})
	for _, p := range d.Points {
		row := []string{p.At.Local().Format("2006-01-02 15:04"), hpWords[p.Level].text}
		for _, n := range []int64{int64(p.Celsius), int64(p.Used), p.Written, p.Read, p.Errors, p.Replaced, p.Waiting, p.Spare, p.Cable, p.Hours, p.Starts, p.Cuts} {
			if n == hpNone {
				row = append(row, "")
			} else {
				row = append(row, strconv.FormatInt(n, 10))
			}
		}
		_ = c.Write(append(row, mvIf(p.Auto, "background check")+mvIf(!p.Auto, "you")))
	}
	c.Flush()
	return c.Error()
}

// hhLoad reads the history. A file that cannot be understood is put aside and
// not overwritten.
func hhLoad(path string) []hhDrive {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var all []hhDrive
	if json.Unmarshal(raw, &all) != nil {
		_ = os.Rename(path, path+".broken")
		return nil
	}
	var out []hhDrive
	for _, d := range all {
		if d.Key != "" && len(d.Points) > 0 {
			out = append(out, d)
		}
	}
	return out
}

func hhSave(path string, what any) error {
	raw, err := json.Marshal(what)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid()) // the window and the background may write at once
	if err := os.WriteFile(temp, raw, 0600); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}

// hhWatch is the check in the background: what was chosen and how the last
// check went.
type hhWatch struct {
	Hours    int       `json:"hours"` // between two checks, 0 for off
	Program  string    `json:"program"`
	At       time.Time `json:"at"` // the last check
	Drives   int       `json:"drives"`
	Answered int       `json:"answered"`
	Asleep   int       `json:"asleep"`
	Error    string    `json:"error,omitempty"`
	Alert    string    `json:"alert,omitempty"` // not seen yet
	AlertAt  time.Time `json:"alertAt"`
}

var hhEvery = []int{1, 6, 24}

func hhEveryName(hours int) string {
	switch hours {
	case 1:
		return "Every hour"
	case 24:
		return "Once a day"
	}
	return fmt.Sprintf("Every %d hours", hours)
}

func hhLoadWatch(path string) (w hhWatch) {
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &w)
	}
	return w
}

// text says how the background check does.
func (w hhWatch) text(now time.Time) (string, bool) {
	switch {
	case w.Hours == 0:
		return "Off. Drives are read only when you open Condition.", false
	case w.Error != "":
		return "The last check, " + uiWhen(w.At) + ", did not work: " + w.Error, true
	case w.At.IsZero():
		return "Waiting for the first check.", false
	}
	out := fmt.Sprintf("Last check: %s. %d of %d drives gave a report.", uiWhen(w.At), w.Answered, w.Drives)
	if w.Asleep > 0 {
		out += fmt.Sprintf(" %s asleep and was left so.", dlCount(w.Asleep, "drive"))
		if w.Asleep > 1 {
			out = strings.Replace(out, "asleep and was", "asleep and were", 1)
		}
	}
	if w.Answered < w.Drives-w.Asleep {
		out += " Virtual drives give none, and most USB drives can only be read as administrator."
	}
	if now.Sub(w.At) > 48*time.Hour+2*time.Duration(w.Hours)*time.Hour {
		return out + " No check ran since. Turn it off and on again.", true
	}
	return out, false
}

// hhTask is the task for Windows' Task Scheduler. It runs with the rights of
// the person, never as administrator: the program can lie in a folder that
// every program may change.
func hhTask(sid, program string, hours int, from time.Time) string {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace
	every := fmt.Sprintf("PT%dH", hours)
	if hours == 24 {
		every = "P1D"
	}
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Drive Toolkit reads what the drives say about their own health and tells you when one gets worse. Turn it off in Drive Toolkit: Health and speed, Health history.</Description></RegistrationInfo>
  <Triggers><TimeTrigger><Repetition><Interval>` + every + `</Interval></Repetition><StartBoundary>` + from.Local().Format("2006-01-02T15:04:05") + `</StartBoundary><Enabled>true</Enabled></TimeTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>` + esc(sid) + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT30M</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author"><Exec><Command>` + esc(`"`+program+`"`) + `</Command><Arguments>` + hhWatchArg + `</Arguments></Exec></Actions>
</Task>
`
}

const hhWatchArg = "--check-health"

// hhAlert is the message about drives that got worse, "" for none.
func hhAlert(name string, worse []hhChange) string {
	var out []string
	for _, c := range worse {
		if c.Alert {
			out = append(out, c.Text)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return name + ": " + strings.Join(out, " ")
}
