//go:build drivetoolkit

package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

type ptJob struct {
	mu sync.Mutex
	st ptStatus
}

func (m *mvWindows) PartStatus() ptStatus {
	m.part.mu.Lock()
	defer m.part.mu.Unlock()
	st := m.part.st
	if st.Running {
		st.Wipe = m.wipe.status()
	}
	return st
}

func (m *mvWindows) Limits(c ptChange) (ptLimits, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := m.script(ctx, "Limits", c)
	if err != nil {
		return ptLimits{}, err
	}
	if out.Limits == nil {
		return ptLimits{}, errors.New("Windows did not say how small this partition can get")
	}
	return *out.Limits, nil
}

// Part makes the change in the background. Only erasing for good can be
// stopped part way: every other change is one step of Windows' own.
func (m *mvWindows) Part(c ptChange) error {
	j := &m.part
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.st.Running || m.Status().Running || m.ShiftStatus().Running || m.LostStatus().Running || m.BackupStatus().Running {
		return errors.New("Wait until the other work on the drives is finished")
	}
	if !m.app.beginCriticalOperation() {
		return errors.New("An update is being installed")
	}
	ctx := context.Background()
	if c.How != wpQuick {
		wipe, err := m.wipe.begin(mvPlan{})
		if err != nil {
			m.app.endCriticalOperation()
			return err
		}
		ctx = wipe
		m.wipe.set(func(s *mvStatus) { s.Total = 2 * c.Disk.Bytes })
	}
	j.st = ptStatus{Running: true, Do: c.Do}
	go mvAwake(func() {
		defer m.app.endCriticalOperation()
		st := m.change(ctx, c)
		if c.How != wpQuick {
			m.wipe.finish(nil)
		}
		j.mu.Lock()
		j.st = st
		j.mu.Unlock()
	})
	return nil
}

func (m *mvWindows) change(ctx context.Context, c ptChange) ptStatus {
	st := ptStatus{Do: c.Do}
	m.StopScan()
	what := mvDriveName(c.Disk)
	if c.Do != ptSetUp && c.Do != ptErase && c.Do != ptCreate {
		what = ptWhat(c.Disk, c.Part)
	}
	log, end := m.openLog(nil, "%s: %s", ptNames[c.Do], what)
	defer end()
	log("Size %d, letter %q, name %q, %s %s.", c.Bytes, c.Letter, c.Label, c.FS, c.Table)
	fail := func(err error) ptStatus {
		log("Stopped. %v", err)
		st.Error = strings.TrimSpace(err.Error())
		return st
	}
	now, err := m.fresh()
	if err != nil {
		return fail(err)
	}
	if err := ptChecked(now, c); err != nil {
		return fail(err)
	}
	if c.Letter != "" && c.Letter != c.Part.Letter && (c.Do == ptCreate || c.Do == ptLetter) {
		// Network drives and disc drives have letters too.
		if mask, err := windows.GetLogicalDrives(); err == nil && mask&(1<<(c.Letter[0]-'A')) != 0 {
			return fail(errors.New(c.Letter + ": is already in use"))
		}
	}
	if c.How != wpQuick {
		bad, err := m.wipeDrive(ctx, c, log)
		if err != nil {
			log("Stopped. %v", err)
			st.Wipe = m.wipe.status()
			st.Wipe.Canceled = errors.Is(err, context.Canceled)
			st.Error = wpEnded(st.Wipe, err)
			return st
		}
		st.Done, st.Found = wpDone(c, bad)
		log("Finished. %s", st.Done)
		return st
	}
	c.Key = ptKeys[c.Do]
	out, err := m.script(context.Background(), "Change", c)
	if err != nil {
		return fail(err)
	}
	if c.FS == ptFAT32 && (c.Do == ptCreate || c.Do == ptFormat) {
		if err := m.asFAT32(c, log); err != nil {
			return fail(err)
		}
	}
	log("Finished. %s", out.Text)
	st.Done = ptDone(c)
	if c.Do == ptCheck || c.Do == ptRepair {
		st.Done, st.Found = ptVerdict(c, out.Text)
	}
	return st
}
