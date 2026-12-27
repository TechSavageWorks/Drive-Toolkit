//go:build drivetoolkit

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func ulExample() []ulProgram {
	const root = `D:\Media\`
	return []ulProgram{
		{Name: "Example Player", Path: `C:\Program Files\Example\player.exe`, Kind: ulWindow, Procs: []ulProc{{4100, 1}}, Files: []string{root + "Beach.mp4", root + `2019\Wedding.mp4`}},
		{Name: "Example Backup", Path: `C:\Program Files\Backup\backup.exe`, Kind: ulService, Service: "ExampleBackup", Procs: []ulProc{{2200, 1}}, Files: []string{root + "Beach.mp4"}},
		{Name: "Example Sync", Path: `C:\Program Files\Sync\sync.exe`, Kind: ulBackground, Procs: []ulProc{{5100, 1}}, Files: []string{root + "Beach.mp4"}},
		{Name: "Windows Explorer", Path: `C:\Windows\explorer.exe`, Kind: ulExplorer, Procs: []ulProc{{3000, 1}}, Files: []string{root + "Beach.mp4"}},
		{Name: "Windows", Kind: ulOwn, Procs: []ulProc{{4, 0}}, Files: []string{root + "Beach.mp4"}},
	}
}

func (e *mvFakeEngine) UnlockLook(path string) error {
	e.with(func() {
		e.reads++
		dir := !strings.Contains(flBase(path), ".")
		e.lock = ulStatus{Path: path, Dir: dir, Bytes: 7, Done: true, Seen: 3, Of: 3, Programs: append([]ulProgram(nil), e.holds...)}
	})
	return nil
}
func (e *mvFakeEngine) UnlockStop() {
	e.with(func() { e.lock.Running, e.lock.Acting, e.lock.Stopped = false, false, true })
}
func (e *mvFakeEngine) UnlockStatus() ulStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.lock
	st.Programs = append([]ulProgram(nil), st.Programs...)
	return st
}
func (e *mvFakeEngine) held(keys []string, change func(*ulProgram)) error {
	e.with(func() {
		for i := range e.lock.Programs {
			for _, k := range keys {
				if e.lock.Programs[i].key() == k {
					change(&e.lock.Programs[i])
				}
			}
		}
	})
	return nil
}
func (e *mvFakeEngine) UnlockClose(keys []string) error {
	return e.held(keys, func(p *ulProgram) { p.State, p.Again = ulClosed, p.Kind == ulService })
}
func (e *mvFakeEngine) UnlockEnd(key string) error {
	return e.held([]string{key}, func(p *ulProgram) { p.State = ulClosed })
}
func (e *mvFakeEngine) UnlockAgain(key string) error {
	return e.held([]string{key}, func(p *ulProgram) { p.Again, p.Trouble, p.Note = false, false, "It runs again and does not use it." })
}
func (e *mvFakeEngine) PickBusy(title, at string) (string, error) { return e.PickFolder(title, at) }
func (e *mvFakeEngine) Recycle(path string) error                 { e.binned = path; return nil }
func (e *mvFakeEngine) RecycleLater(path string) error            { e.binned = "later " + path; return nil }

// inDialog gives the button or the tick of the window on top.
func (m *mvUITest) inDialog(name string) (b *ui.Button, tick *ui.ConfirmTick) {
	m.t.Helper()
	m.u.Layout()
	for _, o := range m.u.Overlays() {
		mvWalk(o.Widget, func(x ui.Widget) {
			switch v := x.(type) {
			case *ui.Button:
				if v.Text == name {
					b = v
				}
			case *ui.ConfirmTick:
				if v.Text == name {
					tick = v
				}
			}
		})
	}
	if b == nil && tick == nil {
		m.t.Fatalf("the dialog has no %q", name)
	}
	return b, tick
}

func TestMoveWindowUnlock(t *testing.T) {
	e := &mvFakeEngine{facts: hpExampleFacts(), holds: ulExample(), picks: []string{`D:\Media\Beach.mp4`}}
	m := mvOpen(t, e)
	h := &m.s.lock
	m.s.tabs.Pick(mvTabUnlock)
	m.shows("Free a file or folder that is in use", "[Choose a file…]", "[Choose a folder…]")
	m.shot("12-unlock-start")
	m.press("Choose a file…")
	m.until("the programs", func() bool { return len(h.st.Programs) == 5 })
	m.shows("5 programs use this file", "[Ask to close]", "[Delete at the next restart…]", "like clicking the X")
	if b := m.button("Delete…"); !b.Disabled || b.Tooltip == "" {
		t.Fatal("a file in use can be deleted")
	}
	m.shot("12-unlock")
	pick := func(i int) {
		h.sel = h.st.Programs[i].key()
		m.s.render()
	}
	pick(4)
	m.shows("Windows itself uses it")
	agree := func(tick, name string) {
		t.Helper()
		b, _ := m.inDialog(name)
		if !b.Disabled {
			t.Fatal(name, "needs no tick")
		}
		_, box := m.inDialog(tick)
		box.OnChange(true)
		b.OnClick()
	}
	pick(1)
	m.press("Stop the service")
	m.until("the service", func() bool { return h.st.Programs[1].State == ulClosed })
	m.shows("[Start it again]")
	pick(2)
	m.press("End it…")
	m.shot("12-unlock-end")
	agree("End Example Sync", "End it")
	m.until("the end", func() bool { return h.st.Programs[2].State == ulClosed })
	pick(3)
	m.press("Restart Explorer")
	m.until("Explorer", func() bool { return h.st.Programs[3].State == ulClosed })
	e.with(func() { p := &e.lock.Programs[3]; p.Again, p.Trouble, p.Note = true, true, ulWords(ulNoDesktop{}) })
	m.until("the warning", func() bool { return h.st.Programs[3].Trouble })
	m.shows("Windows Explorer: The desktop and the taskbar did not come back.", "[Start it again]")
	m.shot("12-unlock-desktop")
	m.press("Start it again")
	m.until("the desktop", func() bool { return !h.st.Programs[3].Trouble })
	pick(0)
	m.press("Ask to close")
	m.until("one left", func() bool { return h.st.held() == 1 })
	e.with(func() { e.lock.Programs[4].State = ulClosed })
	m.until("none left", func() bool { return h.st.held() == 0 })
	m.shows("Nothing uses it now", "You can delete, rename or move it.")
	m.shot("12-unlock-free")

	// A rename goes through the tools of Organize and can be undone.
	m.press("Rename…")
	var field *ui.TextField
	for _, o := range m.u.Overlays() {
		mvWalk(o.Widget, func(x ui.Widget) {
			if f, ok := x.(*ui.TextField); ok {
				field = f
			}
		})
	}
	field.OnChange("a:b")
	rename, _ := m.inDialog("Rename")
	if !rename.Disabled {
		t.Fatal("a wrong name is taken")
	}
	field.Value = "Sea.mp4"
	field.OnChange("Sea.mp4")
	rename.OnClick()
	if e.ran == nil || e.ran.Do != flRename || e.ran.Steps[0].To != `D:\Media\Sea.mp4` {
		t.Fatal(e.ran)
	}
	e.with(func() { e.files = flStatus{Done: true, Do: flRename, Of: 1, Steps: 1, Journal: "8"}; e.lastPath = "8" })
	m.until("the new name", func() bool { return h.path == `D:\Media\Sea.mp4` })
	m.shows("Beach.mp4 is now called Sea.mp4.", "[Undo]")
	m.shot("12-unlock-renamed")

	m.press("Delete…")
	agree("Delete Sea.mp4", "Delete")
	m.until("it is gone", func() bool { return h.path == "" })
	if e.binned != `D:\Media\Sea.mp4` {
		t.Fatal(e.binned)
	}
	m.shows("You find it in the recycle bin")

	m.s.unlock(`D:\`)
	m.shows("This is a whole drive")
	e.holds = nil
	m.s.unlock(`C:\Windows\System32`)
	m.until("nobody", func() bool { return h.st.Done })
	if m.shows("It belongs to Windows"); !m.button("Delete…").Disabled {
		t.Fatal("Windows' own folder can be deleted")
	}
	for _, size := range []ui.Size{{W: 760, H: 520}, {W: 1500, H: 900}} {
		e.holds = ulExample()
		m.u.Resize(size)
		m.s.unlock(`D:\Media`)
		m.until("the folder", func() bool { return len(h.st.Programs) == 5 })
		nativeuitest.Render(t, m.u, size, fmt.Sprintf("12-unlock-%.0f", size.W))
	}
}

func TestMoveUnlockDropAndArguments(t *testing.T) {
	e := &mvFakeEngine{facts: hpExampleFacts()}
	m := mvOpen(t, e)
	m.s.shell.Limited = true
	m.s.tabs.Pick(mvTabUnlock)
	m.shows("or drop it here")
	var drop *ulDrop
	mvWalk(m.s, func(x ui.Widget) {
		if d, ok := x.(*ulDrop); ok {
			drop = d
		}
	})
	drop.Event(&m.u.Ctx, &ui.Event{Kind: ui.FileDrop, Files: []string{`D:\Media\`}})
	if m.s.lock.path != `D:\Media` {
		t.Fatal(m.s.lock.path)
	}
	if got := ulPathFrom([]string{mvTabArg, "6", ulPathArg, `D:\A b`}); got != `D:\A b` || ulPathFrom([]string{ulPathArg}) != "" {
		t.Fatal(got)
	}
	st := flStatus{Failed: []flSkip{{`2019\a.mp4`, "A program is using it"}}}
	if got := ulInUse(st, flLine{Root: `D:\Media`}); got != `D:\Media\2019\a.mp4` {
		t.Fatal(got)
	}
}

// ulFakeSystem is a small Windows: who has what open, and what they do when
// asked.
type ulFakeSystem struct {
	mu     sync.Mutex
	open   map[string][]uint32
	who    map[uint32]ulProgram
	stays  map[uint32]bool
	comes  map[uint32]uint32 // starts again under another number
	places []string
	log    []string
	fails  map[string]error // by the name of the program
	starts map[string]uint32
}

func (f *ulFakeSystem) Places(_ context.Context, path string, _ func(int)) ([]string, int64, bool, error) {
	if f.places == nil {
		return nil, 0, false, errors.New("It is no longer there")
	}
	return append([]string(nil), f.places...), 5, len(f.places) > 1, nil
}
func (f *ulFakeSystem) Using(place string) ([]uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []uint32
	for _, p := range f.open[strings.TrimSuffix(place, `\`)] {
		if _, ok := f.who[p]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}
func (f *ulFakeSystem) Who(pid uint32) (ulProgram, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.who[pid]
	p.Procs = []ulProc{{pid, 1}}
	return p, ok
}
func (f *ulFakeSystem) Alive(p ulProc) bool { _, ok := f.Who(p.PID); return ok }
func (f *ulFakeSystem) gone(p ulProgram, how string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, how+" "+p.Name)
	for _, q := range p.Procs {
		if f.stays[q.PID] && how == "ask" {
			continue
		}
		if next := f.comes[q.PID]; next != 0 {
			f.who[next] = f.who[q.PID]
		}
		delete(f.who, q.PID)
	}
	return nil
}
func (f *ulFakeSystem) Ask(p ulProgram) error { return f.gone(p, "ask") }
func (f *ulFakeSystem) Stop(_ context.Context, p ulProgram) error {
	f.gone(p, "stop")
	return f.fails[p.Name]
}
func (f *ulFakeSystem) Start(p ulProgram) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, "start "+p.Name)
	if pid := f.starts[p.Name]; pid != 0 && f.fails[p.Name] == nil {
		f.who[pid] = ulProgram{Name: p.Name, Path: p.Path, Kind: p.Kind, Service: p.Service}
	}
	return f.fails[p.Name]
}
func (f *ulFakeSystem) End(p ulProgram) error { return f.gone(p, "end") }

func ulWait(t *testing.T, j *ulJob) ulStatus {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if st := j.status(); !st.Running && !st.Acting {
			return st
		}
	}
	t.Fatal("it does not end")
	return ulStatus{}
}

func TestMoveUnlockFindsAndCloses(t *testing.T) {
	ulQuick(t)
	f := &ulFakeSystem{
		places: []string{`D:\A\`, `D:\A\1.txt`, `D:\A\2.txt`},
		open:   map[string][]uint32{`D:\A`: {10}, `D:\A\1.txt`: {10, 11, 20, 30, 40}, `D:\A\2.txt`: {11, 31}},
		who: map[uint32]ulProgram{
			10: {Name: "Editor", Path: `C:\e.exe`, Kind: ulWindow}, 11: {Name: "Editor", Path: `C:\e.exe`, Kind: ulBackground},
			20: {Name: "Asks to save", Path: `C:\s.exe`, Kind: ulWindow},
			30: {Name: "Service", Path: `C:\v.exe`, Kind: ulService, Service: "V"},
			40: {Name: "Windows", Kind: ulOwn},
		},
		stays: map[uint32]bool{20: true}, comes: map[uint32]uint32{30: 31},
	}
	j := &ulJob{}
	log := func(string, ...any) {}
	if err := j.look(f, `D:\A`); err != nil {
		t.Fatal(err)
	}
	st := ulWait(t, j)
	by := func(st ulStatus, name string) *ulProgram {
		for i := range st.Programs {
			if st.Programs[i].Name == name {
				return &st.Programs[i]
			}
		}
		t.Fatal(name, "is missing in", st.Programs)
		return nil
	}
	if e := by(st, "Editor"); !st.Done || !st.Dir || len(st.Programs) != 4 || len(e.Procs) != 2 || len(e.Files) != 3 || e.Kind != ulWindow {
		t.Fatalf("%+v", st)
	}
	var keys []string
	for i := range st.Programs {
		keys = append(keys, st.Programs[i].key())
	}
	if err := j.close(f, keys, log); err != nil {
		t.Fatal(err)
	}
	st = ulWait(t, j)
	if by(st, "Editor").State != ulClosed || by(st, "Asks to save").State != ulStays || !by(st, "Asks to save").canEnd() {
		t.Fatalf("%+v", st.Programs)
	}
	if v := by(st, "Service"); v.State == ulClosed || !strings.Contains(v.Note, "started again") {
		t.Fatalf("%+v", v)
	}
	if by(st, "Windows").State != ulHolds {
		t.Fatal("a part of Windows was touched")
	}
	if err := j.end(f, by(st, "Windows").key(), log); err == nil {
		t.Fatal("a part of Windows can be ended")
	}
	if err := j.end(f, by(st, "Asks to save").key(), log); err != nil {
		t.Fatal(err)
	}
	if st = ulWait(t, j); by(st, "Asks to save").State != ulClosed {
		t.Fatalf("%+v", st.Programs)
	}
	f.mu.Lock()
	delete(f.who, 31) // stopped by hand
	f.mu.Unlock()
	j.tick(f)
	if st = j.status(); by(st, "Service").State != ulClosed || st.held() != 1 {
		t.Fatalf("%+v", st.Programs)
	}
	f.comes, f.who[31] = nil, ulProgram{Name: "Service", Path: `C:\v.exe`, Kind: ulService, Service: "V"}
	j.look(f, `D:\A`)
	st = ulWait(t, j)
	key := by(st, "Service").key()
	j.close(f, []string{key}, log)
	if st = ulWait(t, j); !by(st, "Service").Again {
		t.Fatalf("%+v", st.Programs)
	}
	if err := j.again(f, key, log); err != nil || by(j.status(), "Service").Again {
		t.Fatal(err)
	}
	ulWait(t, j)
	f.places = nil
	j.look(f, `D:\B`)
	if st = ulWait(t, j); st.Error == "" {
		t.Fatal("a missing file gives no error")
	}
}

func ulQuick(t *testing.T) {
	patient, pause, warm := ulPatient, ulPause, ulWarm
	ulPatient, ulPause, ulWarm = 40*time.Millisecond, time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { ulPatient, ulPause, ulWarm = patient, pause, warm })
}

// TestMoveUnlockTellsWhatIsWrong: a desktop that stays away is said, and a
// service that was started again counts as using the file.
func TestMoveUnlockTellsWhatIsWrong(t *testing.T) {
	ulQuick(t)
	const place = `D:\A\1.txt`
	f := &ulFakeSystem{
		places: []string{place}, open: map[string][]uint32{place: {10, 11, 20, 21, 30, 31}},
		who: map[uint32]ulProgram{
			10: {Name: "Explorer", Path: `C:\Windows\explorer.exe`, Kind: ulExplorer},
			20: {Name: "Spooler", Path: `C:\s.exe`, Kind: ulService, Service: "S"},
			30: {Name: "Quiet", Path: `C:\q.exe`, Kind: ulService, Service: "Q"},
		},
		fails: map[string]error{"Explorer": ulNoDesktop{}}, starts: map[string]uint32{"Spooler": 21, "Quiet": 99, "Explorer": 98},
	}
	j, log := &ulJob{}, func(string, ...any) {}
	do := func(err error) ulStatus {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return ulWait(t, j)
	}
	st := do(j.look(f, place))
	key := map[string]string{}
	for i := range st.Programs {
		key[st.Programs[i].Name] = st.Programs[i].key()
	}
	is := func(name string) ulProgram {
		for _, p := range j.status().Programs {
			if p.key() == key[name] {
				return p
			}
		}
		t.Fatal(name, "is missing")
		return ulProgram{}
	}
	do(j.close(f, []string{key["Explorer"]}, log))
	if p := is("Explorer"); !p.Trouble || !p.Again || p.State != ulClosed || !strings.Contains(p.Note, "did not come back") {
		t.Fatalf("%+v", p)
	}
	do(j.again(f, key["Explorer"], log)) // still nothing
	if p := is("Explorer"); !p.Trouble || !p.Again || !strings.Contains(p.Note, "did not come back") {
		t.Fatalf("%+v", p)
	}
	delete(f.fails, "Explorer")
	do(j.again(f, key["Explorer"], log))
	if p := is("Explorer"); p.Trouble || p.Again || p.State != ulClosed || !strings.Contains(p.Note, "runs again") {
		t.Fatalf("%+v", p)
	}
	if st = do(j.close(f, []string{key["Spooler"], key["Quiet"]}, log)); st.held() != 0 {
		t.Fatalf("%+v", st.Programs)
	}
	do(j.again(f, key["Quiet"], log))
	if p := is("Quiet"); p.State != ulClosed || p.Again || j.held() != 0 {
		t.Fatalf("%+v", p)
	}
	st = do(j.again(f, key["Spooler"], log))
	if title, _ := ulHeadline(&st); st.held() != 1 || title != "Spooler uses this file" || !strings.Contains(is("Spooler").Note, "started again") {
		t.Fatalf("%s %+v", title, st.Programs)
	}
}

func (j *ulJob) held() int { st := j.status(); return st.held() }

func TestMoveUnlockKeepsWhatWindowsNeeds(t *testing.T) {
	g := flTestGuard()
	for place, free := range map[string]bool{
		`D:\Media`: true, `D:\Media\a.mp4`: true, `C:\Old folder`: true, `\\server\share\a`: false, `D:\a.txt:b`: false,
		`C:\Windows\System32\a.dll`: false, `C:\Windows`: false, `C:\pagefile.sys`: false, `C:\Users`: false,
		`C:\Program Files\Old program`: true, `C:\Program Files\Common Files\a`: false, `C:\Program Files`: false,
		`D:\System Volume Information`: false, `D:\$Recycle.Bin\a`: false, g.Profile: false, `C:\Users\Jim`: false, `C:\Users\Jim\AppData`: false,
		`C:\Users\Jim\AppData\Local\Example`: true, `C:\Users\Jim\ntuser.dat`: false, `C:\Users\Jim\Projects\a.txt`: true,
	} {
		why := ulKeep(g, place, !strings.Contains(flBase(place), "."))
		if (why == "") != free {
			t.Errorf("%s: %q", place, why)
		}
	}
}
