//go:build drivetoolkit

package main

// The file unlocker (rule 1001): which programs keep a file or a folder busy,
// and how each can let go of it. A program is asked to close first; ending it
// is a second choice. Nothing here reaches into another program.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ulWindow     = iota // has a window that can be closed
	ulBackground        // no window to ask: it can only be ended
	ulService           // Windows can stop it and start it again
	ulExplorer          // the desktop, the taskbar and the folder windows
	ulOwn               // belongs to Windows
	ulGuarded           // Windows lets nobody close it, such as virus protection
	ulHidden            // of another person or with more rights
)

const (
	ulHolds  = iota
	ulAsking // waits for it to close
	ulStays  // was asked and is still open
	ulClosed
	ulFailed
	ulStarting // starts again and is not back yet
)

// ulProc is one running process. The number alone may belong to another one
// a moment later.
type ulProc struct {
	PID     uint32
	Started uint64
}

type ulProgram struct {
	Name, Path string
	Kind       int
	Service    string // the name Windows uses for it
	Procs      []ulProc
	Files      []string // what it keeps busy
	State      int
	Note       string
	Again      bool // it was stopped here and can be started again
	Trouble    bool // it should run and does not: Note says so, also on the page itself
}

func (p *ulProgram) key() string {
	if p.Path == "" || p.Kind == ulOwn {
		return fmt.Sprint(p.Name, "|", p.Procs)
	}
	return strings.ToLower(p.Path) + "|" + p.Service
}

func (p *ulProgram) canAsk() bool {
	return (p.Kind == ulWindow || p.Kind == ulService || p.Kind == ulExplorer) && p.State != ulAsking && p.State != ulClosed && p.State != ulStarting
}

// canEnd says whether to offer the second choice: at once for what cannot be
// asked, otherwise only after it was asked.
func (p *ulProgram) canEnd() bool {
	return p.Kind == ulBackground && p.State != ulClosed && p.State != ulAsking || p.Kind == ulWindow && (p.State == ulStays || p.State == ulFailed)
}

func (p *ulProgram) what() string {
	return [...]string{"Program", "Program without a window", "Service", "Desktop and folders", "Part of Windows", "Protected program", "Needs administrator rights"}[p.Kind]
}

// about says in a sentence what the person can do about it.
func (p *ulProgram) about() string {
	if p.Note != "" {
		return p.Note
	}
	switch p.State {
	case ulAsking:
		return "Waiting for it to close. It may ask whether to save something: look at its window."
	case ulStays:
		return "It is still open. It may ask whether to save something: look at its window."
	case ulClosed:
		if p.Again {
			return "Stopped. Start it again when you are done."
		}
		return "Closed."
	}
	switch p.Kind {
	case ulWindow:
		return "Asking it to close is like clicking the X of its window. It can still ask you to save."
	case ulBackground:
		return "It has no window that can be closed. Ending it loses what it has not saved."
	case ulService:
		return "It works in the background. Windows can stop it, and start it again afterwards."
	case ulExplorer:
		return "It shows the desktop, the taskbar and folders. They disappear for a moment and folder windows close."
	case ulGuarded:
		return "Windows lets no other program close it. Virus protection is like that."
	case ulHidden:
		return "It belongs to Windows or to another person. Restart as administrator to see what can be done."
	}
	if len(p.Procs) > 0 && p.Procs[0].PID == acSystem {
		return "Windows itself uses it, or another computer has it open over the network."
	}
	return "Windows needs it, so it cannot be closed here."
}

type ulStatus struct {
	Path     string
	Dir      bool
	Bytes    int64 // of a file
	Running  bool  // looking
	Acting   bool  // closing or ending something
	Done     bool
	Stopped  bool // the person stopped the look
	Seen, Of int
	Unseen   int // could not be asked about
	Error    string
	Programs []ulProgram
}

func (st *ulStatus) held() (n int) {
	for i := range st.Programs {
		if st.Programs[i].State != ulClosed && st.Programs[i].State != ulStarting {
			n++
		}
	}
	return n
}

// ulSystem is what the unlocker needs from Windows.
type ulSystem interface {
	// Places lists a file, or a folder with all in it. It does not go into
	// links.
	Places(ctx context.Context, path string, count func(int)) (places []string, bytes int64, dir bool, err error)
	// Using gives the processes that have one place open. Nothing is read
	// from the place, and nobody is kept from opening it.
	Using(place string) ([]uint32, error)
	// Who describes a process, or gives false when it has ended or is this
	// program.
	Who(pid uint32) (ulProgram, bool)
	Alive(ulProc) bool
	// Ask asks a program to close and does not wait for it.
	Ask(p ulProgram) error
	// Stop stops a service or restarts Explorer, and waits for it. It gives
	// ulNoDesktop when Explorer closed and did not come back.
	Stop(ctx context.Context, p ulProgram) error
	Start(p ulProgram) error
	End(p ulProgram) error
}

// ulNoDesktop says that Explorer is closed and nothing brought it back.
type ulNoDesktop struct{}

func (ulNoDesktop) Error() string {
	return "The desktop and the taskbar did not come back. Press Start it again. If that does not help, press Ctrl+Shift+Esc, choose Run new task and type explorer"
}

const ulLanes = 4

var (
	ulPatient = 15 * time.Second // for a program that was asked to close
	ulPause   = 100 * time.Millisecond
	ulWarm    = 2 * time.Second // for a service that was started to open its files
)

type ulJob struct {
	mu   sync.Mutex
	st   ulStatus
	stop context.CancelFunc
	turn int // a look that was replaced writes nothing anymore
}

func (j *ulJob) status() ulStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.st
	st.Programs = append([]ulProgram(nil), st.Programs...)
	return st
}

func (j *ulJob) halt() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stop != nil {
		j.stop()
	}
}

// look finds out who uses path. It replaces a look that still runs.
func (j *ulJob) look(sys ulSystem, path string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.st.Acting {
		return errors.New("Wait until the program has closed")
	}
	if j.stop != nil {
		j.stop()
	}
	ctx, stop := context.WithCancel(context.Background())
	j.stop = stop
	j.turn++
	j.st = ulStatus{Path: path, Running: true}
	go j.find(ctx, sys, path, j.turn)
	return nil
}

func (j *ulJob) mine(turn int, change func(*ulStatus)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.turn == turn {
		change(&j.st)
	}
}

func (j *ulJob) find(ctx context.Context, sys ulSystem, path string, turn int) {
	places, bytes, dir, err := sys.Places(ctx, path, func(n int) { j.mine(turn, func(st *ulStatus) { st.Seen = n }) })
	if err != nil {
		j.mine(turn, func(st *ulStatus) {
			if st.Running = false; ctx.Err() != nil {
				st.Stopped = true
			} else {
				st.Error = err.Error()
			}
		})
		return
	}
	ulOrder(places)
	j.mine(turn, func(st *ulStatus) { st.Dir, st.Bytes, st.Seen, st.Of = dir, bytes, 0, len(places) })
	j.ask(ctx, sys, places, turn)
	j.mine(turn, func(st *ulStatus) {
		st.Running, st.Stopped, st.Done = false, ctx.Err() != nil, ctx.Err() == nil
		if len(places) > 0 && st.Unseen == len(places) && st.Done {
			st.Done, st.Error = false, "Windows could not say who uses it. On a drive of another computer, look there."
		}
	})
}

// ulOrder puts first what most often keeps a folder busy: the folders
// themselves, then programs and their parts.
func ulOrder(places []string) {
	rank := func(p string) int {
		if strings.HasSuffix(p, `\`) {
			return 0
		}
		switch strings.ToLower(p[strings.LastIndexByte(p, '.')+1:]) {
		case "exe", "dll", "log", "db", "docx", "xlsx", "pst", "vhdx", "vhd":
			return 1
		}
		return 2
	}
	sort.SliceStable(places, func(a, b int) bool { return rank(places[a]) < rank(places[b]) })
}

// ask goes through the places, some at the same time, and shows each program
// as soon as it is found.
func (j *ulJob) ask(ctx context.Context, sys ulSystem, places []string, turn int) {
	var next atomic.Int64
	var lanes sync.WaitGroup
	var mu sync.Mutex
	who := map[uint32]*ulProgram{}
	for n := 0; n < ulLanes; n++ {
		lanes.Add(1)
		go func() {
			defer lanes.Done()
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(places) {
					return
				}
				pids, err := sys.Using(places[i])
				for _, pid := range pids {
					mu.Lock()
					p, asked := who[pid]
					if !asked {
						if q, ok := sys.Who(pid); ok {
							p = &q
						}
						who[pid] = p
					}
					mu.Unlock()
					if p != nil {
						j.mine(turn, func(st *ulStatus) { st.found(*p, places[i]) })
					}
				}
				j.mine(turn, func(st *ulStatus) {
					if st.Seen++; err != nil {
						st.Unseen++
					}
				})
			}
		}()
	}
	lanes.Wait()
}

// found adds a program, or one more place to one that is known.
func (st *ulStatus) found(p ulProgram, place string) {
	place = strings.TrimSuffix(place, `\`)
	key := p.key()
	for i := range st.Programs {
		q := &st.Programs[i]
		if q.key() != key || q.State == ulClosed {
			continue
		}
		new := true
		for _, have := range q.Procs {
			new = new && have != p.Procs[0]
		}
		if new {
			q.Procs = append(q.Procs[:len(q.Procs):len(q.Procs)], p.Procs...)
			if p.Kind == ulWindow && q.Kind == ulBackground {
				q.Kind = ulWindow
			}
		}
		for _, f := range q.Files {
			if f == place {
				return
			}
		}
		q.Files = append(q.Files[:len(q.Files):len(q.Files)], place)
		return
	}
	p.Files = []string{place}
	st.Programs = append(st.Programs, p)
}

// begin starts to close or end programs. Only one such thing runs at a time.
func (j *ulJob) begin(keys []string, fit func(*ulProgram) bool) (context.Context, []ulProgram, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.st.Running || j.st.Acting {
		return nil, nil, errors.New("Wait until Drive Toolkit has finished looking")
	}
	var out []ulProgram
	for i := range j.st.Programs {
		for _, k := range keys {
			if p := &j.st.Programs[i]; p.key() == k && fit(p) {
				p.State, p.Note, p.Trouble = ulAsking, "", false
				out = append(out, *p)
			}
		}
	}
	if len(out) == 0 {
		return nil, nil, errors.New("It is no longer open")
	}
	ctx, stop := context.WithCancel(context.Background())
	j.stop, j.st.Acting = stop, true
	return ctx, out, nil
}

func (j *ulJob) mark(key string, change func(*ulProgram)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for i := range j.st.Programs {
		if p := &j.st.Programs[i]; p.key() == key && p.State != ulClosed {
			change(p)
			return
		}
	}
}

func ulGone(sys ulSystem, p ulProgram) bool {
	for _, q := range p.Procs {
		if sys.Alive(q) {
			return false
		}
	}
	return true
}

// close asks programs to close, all at once, and waits a little for each.
func (j *ulJob) close(sys ulSystem, keys []string, log func(string, ...any)) error {
	ctx, list, err := j.begin(keys, (*ulProgram).canAsk)
	if err != nil {
		return err
	}
	go func() {
		var all sync.WaitGroup
		for _, p := range list {
			p := p
			all.Add(1)
			go func() {
				defer all.Done()
				state, note, again, trouble := ulClosed, "", false, false
				switch p.Kind {
				case ulService, ulExplorer:
					if err := sys.Stop(ctx, p); err != nil {
						state, note = ulFailed, ulWords(err)
						trouble = errors.As(err, &ulNoDesktop{})
					} else if p.Kind == ulExplorer {
						note = "It was started anew and does not use it."
					}
					again = trouble || state == ulClosed && p.Kind == ulService
				default:
					if err := sys.Ask(p); err != nil {
						state, note = ulFailed, ulWords(err)
						break
					}
					for end := time.Now().Add(ulPatient); !ulGone(sys, p); time.Sleep(ulPause) {
						if ctx.Err() != nil || time.Now().After(end) {
							state = ulStays
							break
						}
					}
				}
				j.mark(p.key(), func(q *ulProgram) { q.State, q.Note, q.Again, q.Trouble = state, note, again, trouble })
				log("%s", ulLog(p, state, note))
			}()
		}
		all.Wait()
		j.settle(sys)
	}()
	return nil
}

func ulLog(p ulProgram, state int, note string) string {
	how := map[int]string{ulClosed: "closed", ulStays: "asked to close, still open", ulFailed: "not closed. " + note}[state]
	if p.Kind == ulService && state == ulClosed {
		how = "service stopped"
	}
	return p.Name + ": " + how
}

// end ends one program without asking it.
func (j *ulJob) end(sys ulSystem, key string, log func(string, ...any)) error {
	_, list, err := j.begin([]string{key}, (*ulProgram).canEnd)
	if err != nil {
		return err
	}
	go func() {
		p := list[0]
		state, note := ulClosed, ""
		if err := sys.End(p); err != nil {
			state, note = ulFailed, ulWords(err)
		}
		j.mark(key, func(q *ulProgram) { q.State, q.Note = state, note })
		if state == ulClosed {
			log("%s: ended", p.Name)
		} else {
			log("%s: not ended. %s", p.Name, note)
		}
		j.settle(sys)
	}()
	return nil
}

// again starts what was stopped here, and then looks whether it uses the
// place again.
func (j *ulJob) again(sys ulSystem, key string, log func(string, ...any)) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.st.Running || j.st.Acting {
		return errors.New("Wait until Drive Toolkit has finished looking")
	}
	for i := range j.st.Programs {
		q := &j.st.Programs[i]
		if q.key() != key || !q.Again {
			continue
		}
		j.st.Acting = true
		q.State, q.Note, q.Again, q.Trouble = ulStarting, "It is being started.", false, false
		go j.start(sys, *q, log)
		return nil
	}
	return errors.New("It runs already")
}

func (j *ulJob) start(sys ulSystem, p ulProgram, log func(string, ...any)) {
	err := sys.Start(p)
	if err == nil {
		for end := time.Now().Add(ulWarm); !ulUses(sys, p) && time.Now().Before(end); time.Sleep(ulPause) {
		}
	}
	j.mark(p.key(), func(q *ulProgram) {
		q.State, q.Note = ulClosed, "It runs again and does not use it."
		if err != nil {
			q.Note, q.Again, q.Trouble = "It could not be started. "+ulWords(err), true, true
			if errors.As(err, &ulNoDesktop{}) {
				q.Note = ulWords(err)
			}
		}
	})
	if err != nil {
		log("%s: not started again. %s", p.Name, ulWords(err))
	} else {
		log("%s: started again", p.Name)
	}
	j.settle(sys)
}

// ulUses says whether the program has one of its places open again. It has
// another number since it was started.
func ulUses(sys ulSystem, p ulProgram) bool {
	for _, f := range p.Files {
		pids, _ := sys.Using(f)
		for _, pid := range pids {
			if q, ok := sys.Who(pid); ok && q.key() == p.key() {
				return true
			}
		}
	}
	return false
}

// settle asks once more about every place that was busy: a program can have
// started again, or let go of the file without closing.
func (j *ulJob) settle(sys ulSystem) {
	st := j.status()
	seen, places := map[string]bool{}, []string{}
	for _, p := range st.Programs {
		for _, f := range p.Files {
			if !seen[f] {
				seen[f] = true
				places = append(places, f)
			}
		}
	}
	now := ulStatus{}
	unsure := map[string]bool{}
	who := map[uint32]*ulProgram{}
	for _, f := range places {
		pids, err := sys.Using(f)
		if err != nil && !ulNotThere(err) {
			unsure[f] = true
		}
		for _, pid := range pids {
			p, asked := who[pid]
			if !asked {
				if q, ok := sys.Who(pid); ok {
					p = &q
				}
				who[pid] = p
			}
			if p != nil {
				now.found(*p, f)
			}
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	old := j.st.Programs
	j.st.Programs = now.Programs
	for i := range j.st.Programs {
		p := &j.st.Programs[i]
		for _, q := range old {
			if q.key() != p.key() {
				continue
			}
			if q.State == ulClosed {
				p.Note = "It has started again and uses it."
				if q.Kind == ulExplorer {
					p.Note = "It was started anew and uses it again."
				}
			} else {
				p.State, p.Note = q.State, q.Note
			}
		}
	}
	for _, q := range old {
		still := false
		for i := range now.Programs {
			still = still || now.Programs[i].key() == q.key()
		}
		doubt := false
		for _, f := range q.Files {
			doubt = doubt || unsure[f]
		}
		switch {
		case still:
		case q.Trouble: // it lets go of the file, and still something is wrong
			q.State = ulClosed
			j.st.Programs = append(j.st.Programs, q)
		case q.State == ulClosed || doubt:
			j.st.Programs = append(j.st.Programs, q)
		default:
			q.State, q.Note = ulClosed, "It no longer uses it."
			j.st.Programs = append(j.st.Programs, q)
		}
	}
	j.st.Acting = false
}

// tick notices programs that were closed by hand meanwhile.
func (j *ulJob) tick(sys ulSystem) {
	st := j.status()
	if st.Running || st.Acting {
		return
	}
	for _, p := range st.Programs {
		if p.State != ulClosed && ulGone(sys, p) {
			j.mu.Lock()
			if j.st.Running || j.st.Acting {
				j.mu.Unlock()
				return
			}
			j.st.Acting = true
			j.mu.Unlock()
			j.settle(sys)
			return
		}
	}
}

func ulNotThere(err error) bool { return errors.Is(err, os.ErrNotExist) }

func ulWords(err error) string { return dlSentence(flWords(err)) }

// ulKeep says why a file or folder must not be deleted, renamed or moved, or
// "". Leftovers of programs may go, so this allows more than Organize does.
func ulKeep(g flGuard, place string, dir bool) string {
	low := strings.ToLower(strings.TrimSuffix(place, `\`))
	if len(low) < 3 || low[1] != ':' {
		return "Drive Toolkit changes only files on drives of this computer"
	}
	if strings.Contains(low[2:], ":") {
		return "This is not the name of a file"
	}
	if len(g.Folders) > 0 && flInside(low, g.Folders[0]) {
		return "It belongs to Windows"
	}
	parts := strings.Split(low, `\`)
	for _, part := range parts[1:] {
		switch part {
		case "$recycle.bin", "system volume information", "windowsapps", "recovery", "$winreagent", "config.msi", "$windows.~bt", "$windows.~ws":
			return "It belongs to Windows"
		}
	}
	if g.Drive != "" && strings.EqualFold(low[:1], g.Drive) && len(parts) == 2 {
		switch {
		case !dir, parts[1] == "boot", parts[1] == "efi", parts[1] == "perflogs":
			return "Windows starts from this drive and may need it"
		}
	}
	for i, f := range g.Folders {
		if i == 0 || !flInside(low, f) {
			continue
		}
		rest := strings.Split(strings.Trim(low[len(strings.TrimSuffix(f, `\`)):], `\`), `\`)
		if first := rest[0]; first == "common files" || strings.HasPrefix(first, "windows ") || first == "windowspowershell" || first == "microsoft" && strings.HasSuffix(strings.ToLower(f), "programdata") {
			return "It belongs to Windows or is shared by programs"
		}
	}
	for _, f := range append(append([]string{g.Profile}, g.Folders...), g.Shell...) {
		if flInside(f, low) {
			return "Windows needs this folder where it is"
		}
	}
	if flInside(low, g.Profile) {
		if rest := strings.Split(strings.Trim(low[len(strings.TrimSuffix(g.Profile, `\`)):], `\`), `\`); len(rest) == 1 && dir || len(rest) == 2 && (rest[1] == "appdata" || flShell[rest[1]] || strings.HasPrefix(rest[1], "ntuser.")) || len(rest) == 3 && rest[1] == "appdata" {
			return "Windows needs it where it is"
		}
	}
	return ""
}

// ulPlan is a single rename or move for the tools of Organize, so that it is
// noted, compared where it goes to another drive, and can be undone.
func ulPlan(do int, from, to string, bytes int64, dir bool) flPlan {
	return flPlan{Do: do, Root: flParent(from), Dest: flParent(to), Bytes: bytes, Steps: []flStep{{From: from, To: to, Bytes: bytes, Dir: dir}}}
}
