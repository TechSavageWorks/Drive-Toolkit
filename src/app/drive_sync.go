//go:build drivetoolkit

package main

// Copy and sync folders (rule 1009), one way: what is new or changed in one
// folder goes into another. Whatever is replaced or removed there is set
// aside, never deleted, so that every sync can be undone.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// What a sync does.
const (
	flAddUpdate = iota // copies what is new, and what is newer here
	flIdentical        // also sets aside what is only in the other folder
)

var flSyncNames = []string{"Add and update", "Make identical"}

// flSyncAside is the folder in the target for what a sync replaced or removed.
const flSyncAside = "Set aside by sync"

// flNote is what a copy looked like when it was made. Undoing removes only a
// copy that still looks like it.
type flNote struct {
	Write int64  `json:"write"`           // Windows' own count, 100 ns each
	Aside string `json:"aside,omitempty"` // where the file it replaces goes
}

// flSync is a pair of folders and what is done with them.
type flSync struct {
	From string `json:"from"`
	To   string `json:"to"`
	How  int    `json:"how,omitempty"`
}

func (p flSync) name() string {
	base := func(f string) string {
		if len(f) <= 3 {
			return f
		}
		return flBase(f)
	}
	return base(p.From) + " to " + base(p.To)
}

// flSyncClosed names the folders a sync does not look into. All others are
// only read, or are the person's own choice.
func flSyncClosed(place string) string {
	switch name := strings.ToLower(flBase(place)); name {
	case "$recycle.bin", "system volume information", strings.ToLower(flSyncAside):
		return flOwn[name]
	}
	return ""
}

// flSameTime allows for drives that count time in steps of two seconds.
func flSameTime(a, b int64) bool {
	const step = 2 * 1e7
	return a-b <= step && b-a <= step
}

// flSyncPlaces says why two folders cannot be synced, or nil.
func flSyncPlaces(g flGuard, p flSync) error {
	if why := g.loose(p.From); why != "" && g.closed(p.From) == "" {
		return fmt.Errorf("%s", why)
	}
	if why := g.loose(p.To); why != "" {
		return fmt.Errorf("The folder to copy into cannot be used: %s", why)
	}
	for _, f := range append([]string{g.Profile}, g.Folders...) {
		if flInside(f, p.To) {
			return fmt.Errorf("The folder to copy into cannot be used: It holds folders that belong to Windows")
		}
	}
	if flInside(p.To, p.From) || flInside(p.From, p.To) {
		return fmt.Errorf("One of the two folders lies in the other. Choose two separate ones")
	}
	return nil
}

// flPlanSync compares two listings. differ names files that look alike but
// hold something else, when their contents were compared.
func flPlanSync(from, to flLook, g flGuard, how int, differ map[string]bool, now time.Time) (flPlan, error) {
	p := flPlan{Do: flSyncTo, How: how, Root: from.Root, Dest: to.Root}
	if err := flSyncPlaces(g, flSync{From: from.Root, To: to.Root}); err != nil {
		return p, err
	}
	aside := flJoin(to.Root, flSyncAside+`\`+now.Format("2006-01-02 15.04.05"))
	own := func(i flItem) bool {
		for _, part := range strings.Split(i.Path, `\`) {
			if flSyncClosed(part) != "" {
				return true
			}
		}
		return false
	}
	there := make(map[string]flItem, len(to.Items))
	for _, i := range to.Items {
		there[strings.ToLower(i.Path)] = i
	}
	// Where one side cannot be known, the other is left as it is.
	shut := map[string]bool{}
	inShut := func(path string) bool {
		for f := strings.ToLower(path); f != ""; f = (flItem{Path: f}).folder() {
			if shut[f] {
				return true
			}
		}
		return false
	}
	skip := func(path, why string) {
		p.Skips = append(p.Skips, flSkip{path, why})
		shut[strings.ToLower(path)] = true
	}
	items := append([]flItem{}, from.Items...)
	sort.SliceStable(items, func(a, b int) bool { return flNatural(items[a].Path, items[b].Path) })
	// A folder comes before what is in it.
	sort.SliceStable(items, func(a, b int) bool {
		return strings.Count(items[a].Path, `\`) < strings.Count(items[b].Path, `\`)
	})
	here, files := make(map[string]bool, len(items)), 0
	for _, i := range items {
		key := strings.ToLower(i.Path)
		here[key] = true
		if own(i) || inShut(i.Path) {
			shut[key] = true
			continue
		}
		t, has := there[key]
		switch {
		case i.Why != "":
			skip(i.Path, i.Why)
		case has && t.Why != "":
			skip(i.Path, "In the other folder: "+t.Why)
		case has && i.Dir != t.Dir:
			skip(i.Path, "One is a file and the other a folder with the same name")
		case i.Dir:
			if !has {
				p.Folders = append(p.Folders, flJoin(to.Root, i.Path))
			}
		default:
			files++
			s := flStep{From: flJoin(from.Root, i.Path), To: flJoin(to.Root, i.Path), Bytes: i.Bytes, Copy: &flNote{Write: i.Write}}
			if has {
				if i.Bytes == t.Bytes && flSameTime(i.Write, t.Write) && !differ[key] {
					continue
				}
				if how == flAddUpdate && t.Write > i.Write && !flSameTime(i.Write, t.Write) {
					p.Skips = append(p.Skips, flSkip{i.Path, "The one in the other folder is newer"})
					continue
				}
				s.To = flJoin(to.Root, t.Path) // with its letters as they are there
				s.Copy.Aside = flJoin(aside, t.Path)
			}
			p.add(s)
		}
	}
	if how != flIdentical {
		return p, nil
	}
	if files == 0 {
		return p, fmt.Errorf("There is no file in %s that can be read. Making the other folder identical would empty it", from.Root)
	}
	for _, i := range to.Items {
		if here[strings.ToLower(i.Path)] || own(i) || inShut(i.Path) {
			continue
		}
		switch {
		case i.Why != "":
			skip(i.Path, "Only in the other folder. "+i.Why)
		case i.Dir:
			p.Old = append(p.Old, flJoin(to.Root, i.Path))
		default:
			at := flJoin(to.Root, i.Path)
			p.add(flStep{From: at, To: flJoin(aside, i.Path), Bytes: i.Bytes})
		}
	}
	flDeepest(p.Old)
	return p, nil
}

// syncs says how many steps of a plan do what.
func (p flPlan) syncs() (fresh, changed, gone int) {
	for _, s := range p.Steps {
		switch {
		case s.Copy == nil:
			gone++
		case s.Copy.Aside != "":
			changed++
		default:
			fresh++
		}
	}
	return
}

func (p flPlan) hasSync() bool { return len(p.Steps)+len(p.Folders)+len(p.Old) > 0 }

func flSyncWhat(s flStep) string {
	switch {
	case s.Copy == nil:
		return "Only there: set aside"
	case s.Copy.Aside != "":
		return "Changed: replaced"
	}
	return "New: copied"
}

// lookBoth lists both folders of a sync, and with exact also compares what
// looks alike.
func (j *flJob) lookBoth(ctx context.Context, d flDisk, from, to string, exact bool) (a, b flLook, differ map[string]bool, err error) {
	seen := 0
	count := func(n int) { j.set(func(st *flStatus) { st.Seen = seen + n }) }
	if a, err = d.Look(ctx, from, flSyncClosed, count); err != nil {
		return a, b, nil, fmt.Errorf("%s: %w", from, err)
	}
	seen = j.status().Seen
	if b, err = d.Look(ctx, to, flSyncClosed, count); err != nil {
		return a, b, nil, fmt.Errorf("%s: %w", to, err)
	}
	if !exact {
		return a, b, nil, nil
	}
	there := make(map[string]flItem, len(b.Items))
	for _, i := range b.Items {
		there[strings.ToLower(i.Path)] = i
	}
	var alike [][2]flItem
	all := int64(0)
	for _, i := range a.Items {
		t, has := there[strings.ToLower(i.Path)]
		if has && !i.Dir && !t.Dir && i.Why == "" && t.Why == "" && i.Bytes == t.Bytes && flSameTime(i.Write, t.Write) {
			alike = append(alike, [2]flItem{i, t})
			all += i.Bytes
		}
	}
	j.set(func(st *flStatus) { st.Bytes, st.OfBytes = 0, all })
	differ = map[string]bool{}
	for _, pair := range alike {
		one, two := flJoin(from, pair[0].Path), flJoin(to, pair[1].Path)
		same, err := d.Twin(ctx, one, two, func(n int64) { j.set(func(st *flStatus) { st.Bytes += n }) })
		if ctx.Err() != nil {
			return a, b, nil, ctx.Err()
		}
		if err != nil {
			j.set(func(st *flStatus) {
				st.Failed = append(st.Failed, flSkip{pair[0].Path, "Not compared: " + flWords(err)})
			})
		} else if !same {
			differ[strings.ToLower(pair[0].Path)] = true
		}
	}
	return a, b, differ, nil
}

// syncStep copies one file, after the one it replaces was set aside. When the
// copy fails, that one goes back at once.
func (j *flJob) syncStep(ctx context.Context, d flDisk, note *flJournal, s flStep, folderFor func(string) error, count func(int64)) error {
	old := flLine{flStep: flStep{From: s.To, To: s.Copy.Aside}}
	refuse := func(l flLine, err error) error {
		l.Not = true
		if bad := note.write(l); bad != nil {
			return &flNoRecord{bad}
		}
		return err
	}
	if s.Copy.Aside != "" {
		if err := folderFor(flParent(s.Copy.Aside)); err != nil {
			return err
		}
		if err := note.write(old); err != nil {
			return &flNoRecord{err}
		}
		if err := d.Rename(s.To, s.Copy.Aside); err != nil {
			return refuse(old, err)
		}
	}
	err := note.write(flLine{flStep: s})
	if err != nil {
		err = &flNoRecord{err}
	} else if err = d.Put(ctx, s.From, s.To, s.Bytes, s.Copy.Write, count); err != nil {
		err = refuse(flLine{flStep: s}, err)
	}
	if err != nil && s.Copy.Aside != "" {
		if back := d.Rename(s.Copy.Aside, s.To); back != nil {
			return fmt.Errorf("%s. The file it was to replace is now in %s", flWords(err), flParent(s.Copy.Aside))
		}
		var lost *flNoRecord
		if !errors.As(err, &lost) {
			err = refuse(old, err)
		}
	}
	return err
}

// flNoRecord ends the work: without a record nothing could be undone.
type flNoRecord struct{ err error }

func (e *flNoRecord) Error() string {
	return "The record for undoing could not be written, so it stopped here: " + e.err.Error()
}
func (e *flNoRecord) Unwrap() error { return e.err }

// flUnput undoes one copy. It stays when its original is gone or either was
// changed since: it may be the only one then.
func flUnput(ctx context.Context, d flDisk, l flLine) error {
	return d.Unput(ctx, l.From, l.To, l.Bytes, l.Copy.Write)
}

var (
	errFlChanged = errors.New("It has changed since the folders were compared. Compare again")
	errFlNewer   = errors.New("The copy was changed since, so it stays")
	errFlOnly    = errors.New("The original is gone or was changed since, so the copy stays")
)

// checkSync compares both folders once more after a sync and notes how many
// differences are left.
func (j *flJob) checkSync(ctx context.Context, d flDisk, p flPlan) {
	if ctx.Err() != nil {
		return
	}
	a, b, _, err := j.lookBoth(ctx, d, p.Root, p.Dest, false)
	left := -1
	if err == nil {
		if again, err := flPlanSync(a, b, d.Guard(), p.How, nil, time.Now()); err == nil {
			left = 0
			for _, s := range again.Steps {
				if !p.Off[s.From] {
					left++
				}
			}
		}
	}
	j.set(func(st *flStatus) { st.Checked, st.Left = left >= 0, left })
}

// flEnough says that a place has room for what goes there.
func flEnough(d flDisk, dest string, bytes int64, files int, not string) error {
	free, err := d.Free(dest)
	if err != nil {
		return err
	}
	if need := bytes + int64(files)*4096 + 64*growMiB; free < need {
		return fmt.Errorf("There is not enough room: %s are needed and %s are free. %s", spSize(need), spSize(free), not)
	}
	return nil
}
