//go:build drivetoolkit

package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func bkExampleInfo(path string) bkInfo {
	f := mvExample()
	d := f.Disks[0]
	return bkInfo{Path: path, Need: 40 * growGiB, Size: 212 * growGiB, Bytes: 211 * growGiB,
		Record: bkRecord{Version: 1, ID: "1", At: time.Date(2026, 12, 20, 15, 4, 0, 0, time.Local), Computer: "EXAMPLE-PC", Disk: bkDisk{Name: d.Name, Serial: d.Serial, Bus: d.Bus, Bytes: d.Bytes, Style: d.Style}, Parts: d.Parts}}
}

func (e *mvFakeEngine) Backup(a bkAsk) error {
	e.with(func() {
		e.saves = append(e.saves, a)
		e.save = bkStatus{mvStatus: mvStatus{Running: true}, Do: a.Do, File: a.File, Disk: a.Disk.Name}
	})
	return nil
}
func (e *mvFakeEngine) BackupStop() {
	e.with(func() {
		if e.save.Running {
			e.save.Running, e.save.Canceled, e.save.Error = false, true, "context canceled"
		}
	})
}
func (e *mvFakeEngine) BackupStatus() (st bkStatus) {
	e.with(func() { st = e.save })
	return st
}
func (e *mvFakeEngine) BackupInfo(path string) (bkInfo, error) {
	if strings.Contains(path, "foreign") {
		return bkInfo{}, errBkForeign
	}
	return bkExampleInfo(path), nil
}
func (e *mvFakeEngine) PickImage(_, _ string, all bool) (string, error) {
	if e.image != "" {
		return e.image, nil
	}
	if all {
		return `D:\Images\Setup.iso`, nil
	}
	return `D:\Backups\Example.vhdx`, nil
}
func (e *mvFakeEngine) Images() (all []imImage, err error) {
	e.with(func() { all = append(all, e.images...) })
	return all, nil
}
func (e *mvFakeEngine) ImageOpen(file string, change bool) (imImage, error) {
	i := imImage{File: file, ReadOnly: !change, Letters: []string{"H"}}
	e.with(func() { e.images = append(e.images, i) })
	return i, nil
}
func (e *mvFakeEngine) ImageClose(i imImage) error {
	e.with(func() {
		for n := range e.images {
			if e.images[n].File == i.File {
				e.images = append(append([]imImage{}, e.images[:n]...), e.images[n+1:]...)
				return
			}
		}
	})
	return nil
}
func (e *mvFakeEngine) ImageShow(letter string) error { e.shown = letter; return nil }
func (e *mvFakeEngine) ImageCreate(n imNew) (imImage, error) {
	if err := n.check(); err != nil {
		return imImage{}, err
	}
	i := imImage{File: n.File, Letters: []string{n.Letter}}
	e.with(func() { e.created, e.images = &n, append(e.images, i) })
	return i, nil
}
func (e *mvFakeEngine) Discs() ([]dscDisc, error) { return e.discs, nil }
func (e *evEngine) Discs() ([]dscDisc, error) {
	e.did("look for discs")
	return []dscDisc{{Letter: "E", Label: "SETUP", Bytes: 5 * growGiB}, {Letter: "F", Why: "There is no disc in this drive, or it cannot be read"}}, nil
}

func (e *evEngine) Backup(a bkAsk) error {
	e.did("backup")
	if e.runs {
		return e.mvFakeEngine.Backup(a)
	}
	e.with(func() {
		e.save = bkStatus{mvStatus: mvStatus{Done: !e.fail, Error: e.wrong(), Erased: a.Do == bkRestore}, Do: a.Do, File: a.File, Disk: a.Disk.Name, Size: 7 * growGiB}
	})
	return nil
}
func (e *evEngine) BackupStop() { e.did("backup stop"); e.mvFakeEngine.BackupStop() }
func (e *evEngine) PickImage(title, at string, all bool) (string, error) {
	e.did("pick an image")
	return e.mvFakeEngine.PickImage(title, at, all)
}
func (e *evEngine) Images() ([]imImage, error) {
	e.did("list images")
	return e.mvFakeEngine.Images()
}
func (e *evEngine) ImageOpen(file string, change bool) (imImage, error) {
	e.did("open " + file)
	if e.fail {
		return imImage{}, errors.New("This file is damaged or is no disk image")
	}
	return e.mvFakeEngine.ImageOpen(file, change)
}
func (e *evEngine) ImageClose(i imImage) error {
	e.did("close " + i.File)
	return e.mvFakeEngine.ImageClose(i)
}
func (e *evEngine) ImageShow(letter string) error { return e.did("show " + letter) }

func TestMoveWindowBackup(t *testing.T) {
	rest := mvRest
	mvRest = func(time.Duration) { time.Sleep(time.Millisecond) }
	t.Cleanup(func() { mvRest = rest })
	e := &mvFakeEngine{facts: mvTestFacts()}
	m := mvOpen(t, e)
	m.s.tabs.Pick(mvTabBackup)
	if e.reads > 0 {
		t.Fatal("a drive was read before a button was pressed")
	}
	m.press("Read the drives")
	m.until("the drives", func() bool { return m.s.facts != nil && !m.s.reading })
	source, _ := m.s.facts.source()
	h := &m.s.backup
	h.disk = source.Number
	h.name.SetValue(bkFileName(*source, time.Date(2026, 12, 27, 0, 0, 0, 0, time.Local)))
	h.folder = `C:\Backups`
	m.s.render()
	m.shows("This folder is on the drive you are backing up")
	if !m.button("Back up").Disabled {
		t.Fatal("a backup onto its own drive could start")
	}
	h.folder = `E:\Backups`
	h.name.SetValue("a/b")
	m.s.render()
	if !m.button("Back up").Disabled {
		t.Fatal("a name that Windows refuses was accepted")
	}
	h.name.SetValue(bkFileName(*source, time.Date(2026, 12, 27, 0, 0, 0, 0, time.Local)))
	m.s.render()
	m.shot("13-backup")
	m.press("Back up")
	if len(e.saves) != 1 || e.saves[0].Do != bkBackup || e.saves[0].Disk.Number != source.Number || !strings.HasSuffix(e.saves[0].File, "2026-12-27.vhdx") {
		t.Fatalf("%+v", e.saves)
	}
	if !m.s.busy() {
		t.Fatal("other work could start meanwhile")
	}
	e.with(func() {
		e.save.Step, e.save.Total, e.save.Copied, e.save.Rate = bkStepWrite, 200*growGiB, 90*growGiB, 4e8
	})
	m.until("the progress", func() bool { return h.st.Copied > 0 })
	m.shows("Written 90 GB of 200 GB", "22%", "[Cancel]")
	m.shot("13-backup-runs")
	m.s.tabs.Pick(mvTabSpace)
	m.shows("Backing up " + mvDriveName(*source))
	m.press("Show")
	e.with(func() {
		e.save.Running, e.save.Done, e.save.Size = false, true, 180*growGiB
	})
	m.until("the end", func() bool { return h.ended })
	m.shows("read back without a difference", "180 GB")
	m.press("Done")

	m.view("Restore a backup")
	e.image = `E:\foreign.vhdx`
	m.press("Choose a backup…")
	m.until("the refusal", func() bool { return h.infoErr != "" })
	m.shows("not a backup made by Drive Toolkit")
	e.image = ""
	m.press("Choose a backup…")
	m.until("the backup", func() bool { return h.info != nil })
	m.shows("EXAMPLE-PC", "Restore it to", "Windows runs from this drive")
	target := m.s.facts.Disks[1]
	h.target = target.Number
	m.s.render()
	if !m.button("Erase and restore").Disabled {
		t.Fatal("restored without the tick")
	}
	m.shows("Everything on " + mvDriveName(target) + " is erased")
	h.agreed = true
	m.s.render()
	m.shot("13-restore")
	m.press("Erase and restore")
	if a := e.saves[1]; a.Do != bkRestore || !a.Check || a.Disk.Number != target.Number {
		t.Fatalf("%+v", a)
	}
	e.with(func() {
		e.save.Running, e.save.Erased, e.save.Error = false, true, "The drive stopped answering"
	})
	m.until("the end", func() bool { return h.ended && !m.s.reading })
	m.shows("The drive stopped answering", "what is already written is kept")
	m.press("Back")
	if h.agreed {
		t.Fatal("the tick stayed")
	}
}

func TestMoveWindowDiskImages(t *testing.T) {
	e := &mvFakeEngine{facts: mvTestFacts()}
	m := mvOpen(t, e)
	m.s.tabs.Pick(mvTabBackup)
	m.view("Disk images")
	h := &m.s.backup
	m.until("the list", func() bool { return h.listed })
	m.shows("No disk image is open")
	m.press("Open a disk image…")
	m.until("the image", func() bool { return len(h.images) == 1 && h.doing == "" })
	if !e.images[0].ReadOnly {
		t.Fatal("opened for changes without being asked")
	}
	m.shows("Setup.iso is open as H:", "for reading only")
	m.press("New disk image…")
	m.until("a letter", func() bool { return h.letter != "" })
	if !m.button("Create").Disabled {
		t.Fatal("created without a name")
	}
	h.folder = `D:\Images`
	h.title.SetValue("Archive")
	h.size.SetValue("40")
	h.label.SetValue("Archive")
	m.s.render()
	m.shot("13-image-new")
	m.press("Create")
	m.until("the new one", func() bool { return len(h.images) == 2 && h.doing == "" })
	if n := e.created; n == nil || n.Bytes != 40*growGiB || n.Whole || imKind(n.File) != imVHDX {
		t.Fatalf("%+v", n)
	}
	m.shot("13-images")
	m.press("Close")
	m.until("it closed", func() bool { return len(h.images) == 1 && h.doing == "" })
	m.shows("is closed")
	if e.reads > 0 {
		t.Fatal("a drive was read before a button was pressed")
	}
}

func (e *mvFakeEngine) FindBackups() ([]rsFound, error) {
	return []rsFound{{File: `E:\Backups\Example.vhdx`, Drive: "Example USB drive", Info: bkExampleInfo(`E:\Backups\Example.vhdx`)}}, nil
}
func (e *mvFakeEngine) Leave(restart bool) error { e.gone = append(e.gone, restart); return nil }
func (e *evEngine) FindBackups() ([]rsFound, error) {
	e.did("find backups")
	return e.mvFakeEngine.FindBackups()
}
func (e *evEngine) Leave(restart bool) error {
	return e.did(map[bool]string{true: "restart", false: "turn off"}[restart])
}
