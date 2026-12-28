//go:build drivetoolkit

package main

// The Windows side of image backup and restore (rule 1013). A backup only
// reads its drive. A restore erases one drive that was named, checked again
// and ticked, and never the one Windows runs from.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// bkNow is the one backup or restore that can run.
var bkNow bkJob

type bkJob struct {
	mvJob
	ask  bkAsk
	size int64
	held string
}

func (m *mvWindows) BackupStatus() bkStatus {
	j := &bkNow
	st := j.status()
	j.mu.Lock()
	defer j.mu.Unlock()
	return bkStatus{mvStatus: st, Do: j.ask.Do, File: j.ask.File, Disk: j.ask.Disk.Name, Size: j.size, Held: j.held}
}

func (m *mvWindows) BackupStop() { bkNow.stop(false) }

// Backup starts what was asked for.
func (m *mvWindows) Backup(ask bkAsk) error {
	if m.Status().Running || m.ShiftStatus().Running || m.PartStatus().Running || m.LostStatus().Running {
		return errors.New("Wait until the other work on the drives is finished")
	}
	j := &bkNow
	ctx, err := j.begin(mvPlan{})
	if err != nil {
		return errors.New("A backup is already being worked on")
	}
	j.mu.Lock()
	j.ask, j.size, j.held = ask, 0, ""
	j.mu.Unlock()
	if !m.app.beginCriticalOperation() {
		err := errors.New("An update is being installed")
		j.finish(err)
		return err
	}
	go mvAwake(func() {
		defer m.app.endCriticalOperation()
		title, do := "Back up %s to %s", m.backUp
		if ask.Do == bkRestore {
			title, do = "Restore to %s from %s", m.restore
		} else if ask.Do == bkVerify {
			title, do = "Check a backup%.0s: %s", m.verify
		} else if ask.Do == bkStick {
			title, do = "Make a rescue drive on %s%.0s", m.makeRescue
		} else if ask.Do == bkFolderISO {
			title, do = "Make an ISO file from a folder%.0s: %s", m.makeFolderISO
		} else if ask.Do == bkDiscISO {
			title, do = "Make an ISO file from a disc%.0s: %s", m.makeDiscISO
		}
		log, end := m.openLog(&j.mvJob, title, mvDriveName(ask.Disk), ask.File)
		defer rsKeepLog(j) // once the log is complete
		defer end()
		err := do(ctx, ask, log)
		if err != nil && ctx.Err() != nil {
			err = context.Canceled
		}
		if err != nil {
			log("Stopped. %v", err)
		} else {
			log("Finished.")
		}
		j.finish(err)
	})
	return nil
}

func (m *mvWindows) bkStep(n int, log mvLog) {
	bkNow.set(func(s *mvStatus) { s.Step = n })
	log("%s.", bkStatus{Do: bkNow.ask.Do}.names()[n])
}

func (m *mvWindows) bkNote(text string) {
	bkNow.set(func(s *mvStatus) { s.Notes = append(s.Notes, text) })
}

// reviewed looks at the drives again and returns the one that was chosen, if
// it is still the same.
func (m *mvWindows) reviewed(want mvDisk) (mvFacts, mvDisk, error) {
	f, err := m.looked()
	if err != nil {
		return f, want, err
	}
	d := f.disk(want.Number)
	if d == nil || d.identity() != want.identity() {
		return f, want, errors.New("The drive changed since you chose it. Nothing was done. Press Refresh and choose again")
	}
	return f, *d, nil
}

// bkFree is the free room of the drive a folder is on.
func bkFree(folder string) (int64, error) {
	p, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return 0, err
	}
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, nil, nil); err != nil {
		return 0, fmt.Errorf("Windows did not say how much room is free there: %w", err)
	}
	return int64(free), nil
}

// bkPlace says whether a backup of a drive can be saved as this file.
func bkPlace(file string, disk int) error {
	folder := filepath.Dir(file)
	info, err := os.Stat(folder)
	if err != nil || !info.IsDir() {
		return errors.New("The folder for the backup was not found")
	}
	if _, err := os.Lstat(file); err == nil {
		return errors.New("There is already a file with this name. Choose another name")
	}
	if !strings.HasPrefix(folder, `\\`) {
		on, err := vmVolumeDiskNumbers(folder)
		if err != nil {
			return fmt.Errorf("Windows did not say which drive this folder is on: %w", err)
		}
		for _, n := range on {
			if n == disk {
				return errors.New("This folder is on the drive that is backed up. Choose one on another drive")
			}
		}
	}
	return imPlace(folder, true)
}

// imPlace says why a folder cannot hold a disk image.
func imPlace(folder string, large bool) error {
	p, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return err
	}
	if a, err := windows.GetFileAttributes(p); err == nil && a&(windows.FILE_ATTRIBUTE_COMPRESSED|windows.FILE_ATTRIBUTE_ENCRYPTED) != 0 {
		return errors.New("Windows compresses or encrypts what is in this folder, and cannot open a disk image there. Choose another folder")
	}
	root, name := make([]uint16, windows.MAX_PATH+1), make([]uint16, 64)
	if windows.GetVolumePathName(p, &root[0], uint32(len(root))) == nil &&
		windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, nil, &name[0], uint32(len(name))) == nil {
		if fs := strings.ToUpper(windows.UTF16ToString(name)); large && (fs == "FAT32" || fs == "FAT") {
			return errors.New("The drive of this folder uses FAT32, which holds no file over 4 GB. Choose another drive")
		}
	}
	return nil
}

func (m *mvWindows) backUp(ctx context.Context, ask bkAsk, log mvLog) (err error) {
	m.bkStep(bkStepLook, log)
	f, d, err := m.reviewed(ask.Disk)
	if err != nil {
		return err
	}
	if why := bkSourceBlock(f, d); why != "" {
		return errors.New(why)
	}
	if err := bkPlace(ask.File, d.Number); err != nil {
		return err
	}
	handle, err := vmOpenDiskHandle(d.Number, false)
	if err != nil {
		return fmt.Errorf("opening the drive: %w", err)
	}
	raw := os.NewFile(uintptr(handle), "the drive")
	defer raw.Close()
	t, err := bkReadTable(raw, d.Bytes)
	if err != nil {
		return err
	}

	m.bkStep(bkStepSnapshot, log)
	all, free, err := m.bkSources(ctx, f, d, t, raw, log)
	defer free()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, count, blocks := bkSize(all)
	id := vhdxRandomGUID()
	record := bkRecord{Version: bkVersion, ID: fmt.Sprintf("%x", id), At: time.Now(), Computer: f.Computer, Program: appVersion,
		Disk:  bkDisk{d.Name, d.Serial, d.Bus, d.Bytes, d.Style},
		Parts: d.Parts, Used: data}
	record.keep(t)
	for _, p := range d.Parts {
		if p.Letter != "" && p.Letter == f.Letter {
			record.Windows = p.Offset
		}
	}
	text, err := json.Marshal(record)
	if err != nil {
		return err
	}
	shape := bkShapeOf(d.Bytes, int64(len(text)), count)
	// The file grows by whole blocks; the record and Windows' own needs follow.
	need := (blocks+4)*bkBlock + shape.size - shape.record + 16*growMiB
	if room, err := bkFree(filepath.Dir(ask.File)); err != nil {
		return err
	} else if room < need+growGiB/2 {
		return fmt.Errorf("Too little room for the backup: it can take %s, and %s is free there", vmFormatBytes(need), vmFormatBytes(room))
	}

	m.bkStep(bkStepWrite, log)
	bkNow.set(func(s *mvStatus) { s.Total = data })
	log("%s in %d parts.", vmFormatBytes(data), count)
	partial := ask.File + ".partial"
	image, err := createVHDXWithBlockSize(partial, shape.size, bkBlock, false)
	if err != nil {
		return fmt.Errorf("creating the backup: %w", err)
	}
	open := true
	defer func() {
		if open {
			image.file.Close()
		}
		if err != nil {
			if gone := bkClean(partial); gone != nil {
				log("The unfinished file %s could not be removed: %v", partial, gone)
			}
		}
	}()
	copying, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	for _, p := range d.Parts {
		if p.Letter != "" && mvCopied(p) && p.Bytes-p.Used > 2*mvSnapshotLeft {
			go mvWatchRoom(copying, stop, p.Letter+`:\`)
		}
	}
	sums, err := bkWrite(copying, all, image, bkNow.count)
	if err != nil {
		if cause := context.Cause(copying); cause != nil && !errors.Is(cause, context.Canceled) {
			return cause
		}
		return err
	}
	if err := bkSeal(image, shape, record, text, sums); err != nil {
		return err
	}
	open = false
	if err := image.Close(); err != nil {
		return fmt.Errorf("saving the backup: %w", err)
	}
	free()

	m.bkStep(bkStepCheck, log)
	if err := bkReadBack(ctx, partial, record.ID, bkNow.count); err != nil {
		return err
	}
	if err := os.Rename(partial, ask.File); err != nil {
		return fmt.Errorf("giving the finished backup its name: %w", err)
	}
	// Windows then opens it for reading only, also from Explorer.
	if err := os.Chmod(ask.File, 0400); err != nil {
		log("The backup could not be marked as read-only: %v", err)
	}
	if info, err := os.Stat(ask.File); err == nil {
		bkNow.mu.Lock()
		bkNow.size = info.Size()
		bkNow.mu.Unlock()
		log("The backup takes %s.", vmFormatBytes(info.Size()))
	}
	return nil
}

// bkReadBack reads a finished image from its drive, not from memory.
func bkReadBack(ctx context.Context, path, id string, step func(string, int64)) error {
	v, err := openVHDX(path, true)
	if err != nil {
		return fmt.Errorf("opening the backup again: %w", err)
	}
	defer v.Close()
	h, _, err := flOpen(path, windows.FILE_FLAG_NO_BUFFERING)
	if err != nil {
		return fmt.Errorf("opening the backup again: %w", err)
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	from := bkPlain{v, f}
	record, sums, err := bkOpen(from, v.size)
	if err != nil {
		return err
	}
	if record.ID != id {
		return errors.New("The backup did not read back as it was written")
	}
	err = bkCheck(ctx, from, sums, "reading the backup", step)
	var differs errBkDiffers
	if errors.As(err, &differs) {
		return fmt.Errorf("The drive with the backup returned %w than was written. Don't use this drive or its cable", err)
	}
	return err
}

// bkSources opens everything on a drive that a backup reads. free lets go of
// it and can be called more than once.
func (m *mvWindows) bkSources(ctx context.Context, f mvFacts, d mvDisk, t bkTable, raw io.ReaderAt, log mvLog) (all []bkSource, free func(), err error) {
	var opened []func()
	free = func() {
		for i := len(opened) - 1; i >= 0; i-- {
			opened[i]()
		}
		opened = nil
	}
	at := map[int64]mvPart{}
	var volumes []string
	system := ""
	for _, p := range d.Parts {
		at[p.Offset] = p
		if p.FS == "NTFS" && p.Volume != "" {
			volumes = append(volumes, p.Volume)
			if p.Letter != "" && p.Letter == f.Letter {
				system = p.Volume
			}
		}
	}
	var set *vssSnapshotSet
	if len(volumes) > 0 {
		if system != "" {
			mvFlushRegistry()
		}
		if set, err = vssCreateSnapshotSet(volumes); err != nil {
			log("Windows took no snapshot: %v", err)
			if system != "" {
				return nil, free, fmt.Errorf("Windows could not take a snapshot. %w", err)
			}
		} else {
			opened = append(opened, func() { _ = set.Close() })
		}
	}
	// What lies before the first partition can matter for the start.
	head, first := int64(len(t.Head)), d.Bytes
	if len(t.Parts) > 0 {
		first = t.Parts[0].Offset
	}
	for _, l := range t.Links {
		if l.Start < first {
			first = l.Start
		}
	}
	if first > head+bkStartGap {
		first = head + bkStartGap
	}
	if first > head {
		all = append(all, bkSource{"the start of the drive", 0, raw, []vmCopyRange{{Start: head, Length: first - head}}})
	}
	for _, l := range t.Links {
		all = append(all, bkSource{"the partition table", l.Start, raw, []vmCopyRange{{Start: 0, Length: l.Length}}})
		all[len(all)-1].R = bkFrom{raw, l.Start}
	}
	for _, slot := range t.Parts {
		if slot.Reserved {
			continue
		}
		p, known := at[slot.Offset]
		name := mvPartName(p)
		if !known || p.Volume == "" || p.FS == "" {
			log("%s at %s is read completely: Windows cannot read what is on it.", mvPartName(p), vmFormatBytes(slot.Offset))
			all = append(all, bkSource{name, slot.Offset, bkFrom{raw, slot.Offset}, []vmCopyRange{{Start: 0, Length: slot.Bytes}}})
			continue
		}
		if set != nil && p.FS == "NTFS" && set.Failed[p.Volume] == nil && set.Devices[p.Volume] != "" {
			c, err := mvOpenCopy(ctx, set.Devices[p.Volume])
			if err != nil {
				return nil, free, fmt.Errorf("%s could not be read: %w", name, err)
			}
			opened = append(opened, c.close)
			end, err := bkEnd(ctx, c.reader, slot)
			if err != nil {
				return nil, free, fmt.Errorf("%s: %w", name, err)
			}
			all = append(all, bkSource{name, slot.Offset, c.reader, c.ranges})
			all = append(all, end...)
			log("%s: a snapshot, %s in use.", name, vmFormatBytes(c.bytes))
			continue
		}
		if p.Volume == system {
			return nil, free, fmt.Errorf("Windows could not take a snapshot of %s. %v", name, set.Failed[p.Volume])
		}
		more, close, err := bkLocked(ctx, d, p, slot, log)
		if err != nil {
			return nil, free, err
		}
		opened = append(opened, close)
		all = append(all, more...)
	}
	bkInOrder(all)
	return all, free, nil
}

// bkEnd is the second boot sector, which NTFS keeps behind its last cluster.
func bkEnd(ctx context.Context, r io.ReaderAt, slot bkSlot) ([]bkSource, error) {
	boot := mvBuffer(mvAlign)
	if err := mvReadFull(ctx, r, boot, 0, "reading the drive"); err != nil {
		return nil, err
	}
	at := int64(binary.LittleEndian.Uint64(boot[40:])) * bkSector
	if string(boot[3:11]) != "NTFS    " || binary.LittleEndian.Uint16(boot[11:]) != bkSector || at <= 0 || at+bkSector > slot.Bytes {
		return nil, errors.New("it does not start with an NTFS boot sector that fits")
	}
	return []bkSource{{"the boot sector", slot.Offset + at, bytes.NewReader(append([]byte{}, boot[:bkSector]...)), []vmCopyRange{{Start: 0, Length: bkSector}}}}, nil
}

// bkLocked reads a partition that has no snapshot. Nobody can write to it
// meanwhile.
func bkLocked(ctx context.Context, d mvDisk, p mvPart, slot bkSlot, log mvLog) ([]bkSource, func(), error) {
	name := mvPartName(p)
	var v mvVolume
	if h, err := replOpenVolume(strings.TrimSuffix(p.Volume, `\`)); d.ReadOnly && err == nil {
		v = mvVolume{os.NewFile(uintptr(h), name), false}
	} else {
		if err == nil {
			windows.CloseHandle(h)
		}
		if v, err = mvOpenVolume(p.Volume, windows.FILE_FLAG_NO_BUFFERING); err != nil {
			return nil, nil, fmt.Errorf("%s could not be opened: %w", name, err)
		}
		for try := 0; ; try++ {
			if err = mvControl(v, fsctlLockVolume, nil); err == nil {
				break
			}
			if try == 10 || ctx.Err() != nil {
				if p.Kind == "data" {
					v.Close()
					return nil, nil, fmt.Errorf("Programs still use %s, and Windows takes no snapshot of a drive with %s. Close them and start again. The Unlock page shows which ones", name, p.FS)
				}
				log("%s is read while Windows has it open: %v", name, err)
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	_ = mvControl(v, fsctlAllowExtendedDASD, nil)
	handle := windows.Handle(v.Fd())
	whole := bkSource{name, slot.Offset, v, []vmCopyRange{{Start: 0, Length: slot.Bytes}}}
	close := func() { v.Close() }
	used := func(from, size int64, bitmap []byte, clusters int64) []vmCopyRange {
		var out []vmCopyRange
		if from > 0 {
			out = append(out, vmCopyRange{Start: 0, Length: from})
		}
		for _, r := range replAllocatedRuns(bitmap, clusters) {
			out = append(out, vmCopyRange{Start: from + r.Start*size, Length: r.Count * size})
		}
		return out
	}
	if p.FS == "NTFS" {
		size, clusters, err := replNTFSGeometry(handle)
		if err != nil {
			return []bkSource{whole}, close, nil
		}
		bitmap, err := replVolumeBitmap(handle, clusters)
		if err != nil {
			return []bkSource{whole}, close, nil
		}
		end, err := bkEnd(ctx, v, slot)
		if err != nil {
			return []bkSource{whole}, close, nil
		}
		whole.Ranges = used(0, size, bitmap, clusters)
		return append([]bkSource{whole}, end...), close, nil
	}
	boot := mvBuffer(mvAlign)
	if err := mvReadFull(ctx, v, boot, 0, "reading "+name); err != nil {
		v.Close()
		return nil, nil, err
	}
	if heap, size, clusters, ok := bkFAT(boot); ok && heap+size*clusters <= slot.Bytes {
		if bitmap, err := replVolumeBitmap(handle, clusters); err == nil {
			whole.Ranges = used(heap, size, bitmap, clusters)
			log("%s: %s in use.", name, vmFormatBytes(replRangeBytes(whole.Ranges)))
			return []bkSource{whole}, close, nil
		} else {
			log("%s is read completely: %v", name, err)
		}
	}
	return []bkSource{whole}, close, nil
}

func bkLoad(path string) (*vhdxFile, bkRecord, []bkSum, bkTable, error) {
	v, err := openVHDX(path, true)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, bkRecord{}, nil, bkTable{}, errors.New("This file is open as a drive. Close it under Disk images first")
	}
	if err != nil {
		return nil, bkRecord{}, nil, bkTable{}, fmt.Errorf("This file could not be opened as a backup: %w", err)
	}
	record, sums, err := bkOpen(v, v.size)
	if err != nil {
		v.Close()
		return nil, record, nil, bkTable{}, err
	}
	t, err := record.table()
	if err != nil {
		v.Close()
		return nil, record, nil, t, err
	}
	return v, record, sums, t, nil
}

func (m *mvWindows) BackupInfo(path string) (bkInfo, error) {
	v, record, sums, t, err := bkLoad(path)
	if err != nil {
		return bkInfo{}, err
	}
	defer v.Close()
	out := bkInfo{Path: path, Record: record, Need: t.need(), Bytes: bkBytes(sums)}
	if info, err := v.file.Stat(); err == nil {
		out.Size = info.Size()
	}
	if !strings.HasPrefix(path, `\\`) {
		out.On, _ = vmVolumeDiskNumbers(filepath.Dir(path))
	}
	return out, nil
}

func (m *mvWindows) verify(ctx context.Context, ask bkAsk, log mvLog) error {
	m.bkStep(0, log)
	v, _, sums, _, err := bkLoad(ask.File)
	if err != nil {
		return err
	}
	defer v.Close()
	bkNow.set(func(s *mvStatus) { s.Total = bkBytes(sums) })
	return bkSound(bkCheck(ctx, v, sums, "reading the backup", bkNow.count))
}

func bkSound(err error) error {
	var differs errBkDiffers
	if errors.As(err, &differs) {
		return fmt.Errorf("This backup is damaged or was changed after it was made: %w", err)
	}
	return err
}

// bkOnline lets Windows open a drive, or takes it away from it.
func bkOnline(number int) error {
	h, err := vmOpenDiskHandle(number, true)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	set := make([]byte, 40)
	binary.LittleEndian.PutUint32(set, 40)
	binary.LittleEndian.PutUint64(set[16:], diskAttributeOffline|diskAttributeReadOnly)
	if _, err := vmDeviceIoControl(h, ioctlDiskSetDiskAttributes, set, nil); err != nil {
		return err
	}
	_, _ = vmDeviceIoControl(h, ioctlDiskUpdateProperties, nil, nil)
	return nil
}

func (m *mvWindows) restore(ctx context.Context, ask bkAsk, log mvLog) error {
	m.bkStep(bkInLook, log)
	v, record, sums, t, err := bkLoad(ask.File)
	if err != nil {
		return err
	}
	defer v.Close()
	total := bkBytes(sums)
	if ask.Check {
		bkNow.set(func(s *mvStatus) { s.Total = total })
		if err := bkSound(bkCheck(ctx, v, sums, "reading the backup", bkNow.count)); err != nil {
			return fmt.Errorf("%w. Nothing was erased", err)
		}
		log("The backup is sound.")
	}
	f, d, err := m.reviewed(ask.Disk)
	if err != nil {
		return err
	}
	if why := bkTargetBlock(f, d, t.need()); why != "" {
		return errors.New(why)
	}
	if !strings.HasPrefix(ask.File, `\\`) {
		on, err := vmVolumeDiskNumbers(filepath.Dir(ask.File))
		if err != nil {
			return fmt.Errorf("Windows did not say which drive the backup is on: %w", err)
		}
		for _, n := range on {
			if n == d.Number {
				return errors.New("The backup is on this drive")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	from := bkBegun(d.Number, record.ID)

	m.bkStep(bkInErase, log)
	bkNow.set(func(s *mvStatus) { s.Erased = true })
	if from < 0 {
		from = 0
		if d.Offline {
			if err := bkOnline(d.Number); err != nil {
				return fmt.Errorf("Windows could not open the drive: %w", err)
			}
		}
		// The script checks the drive once more on its own. It is never
		// stopped part way.
		if rsHere {
			if err := rsErase(d); err != nil {
				return err
			}
		} else if _, err := m.script(context.Background(), "Change", ptChange{Key: "erase", Disk: d}); err != nil {
			return err
		}
	} else {
		log("%d of %d parts are there from an earlier try.", from, len(sums))
	}
	disk, err := vmReviewedDiskAccess(d.Number, ask.File, "", false)
	if err != nil {
		return err
	}
	defer func() { disk.Close() }()
	if disk.info.Size != d.Bytes || disk.info.SectorSize != bkSector {
		return errors.New("A different drive has this number now. Nothing was written")
	}

	m.bkStep(bkInWrite, log)
	bkNow.set(func(s *mvStatus) { s.Total, s.Copied, s.Checked, s.Rate = total, 0, 0, 0 })
	if err := bkPour(ctx, v, record, sums, disk, d.Bytes, from, bkNow.count); err != nil {
		return err
	}

	m.bkStep(bkInTable, log)
	beside := bkBeside(d.Number, t.id())
	if record.Windows != 0 {
		// Under other identifiers first, so that Windows can open it here
		// whatever else is connected.
		if err := bkFinish(disk, t, d.Bytes, true); err != nil {
			return err
		}
		if err := disk.Close(); err != nil {
			return err
		}
		if err := bkReady(d.Number, record.Windows, log); err != nil {
			log("The storage drivers were not changed: %v", err)
			m.bkNote("Windows on this drive could not be prepared for another kind of connection. It starts in a computer where it is connected like the drive it came from.")
		}
		if disk, err = vmReviewedDiskAccess(d.Number, ask.File, "", false); err != nil {
			return err
		}
	}
	if err := bkFinish(disk, t, d.Bytes, record.Windows == 0 && beside); err != nil {
		return err
	}
	if err := disk.Close(); err != nil {
		return err
	}
	if record.Windows != 0 && beside {
		bkNow.mu.Lock()
		bkNow.held = "The drive this backup came from is also connected. Windows cannot use both at the same time, so the restored drive was left offline. Turn the computer off, take the old drive out and start from the restored one."
		bkNow.mu.Unlock()
		log("The original drive is connected too, so this one stays offline.")
		return nil
	}
	if err := bkOnline(d.Number); err != nil {
		m.bkNote("The drive is restored, but Windows did not open it right away. Unplug it and plug it in again, or restart the computer.")
		log("Windows did not open the drive: %v", err)
	}
	return nil
}

// bkBegun is how many parts of a backup an unfinished restore left, or -1.
func bkBegun(number int, id string) int {
	h, err := vmOpenDiskHandle(number, false)
	if err != nil {
		return -1
	}
	f := os.NewFile(uintptr(h), "the drive")
	defer f.Close()
	b := mvBuffer(bkSector)
	if n, _ := f.ReadAt(b, 0); n < len(b) {
		return -1
	}
	return bkMarked(b, id)
}

// bkBeside says whether another connected drive has these identifiers.
func bkBeside(number int, id string) bool {
	for n := 0; n < vmMaxPhysicalDisks; n++ {
		if n == number {
			continue
		}
		h, err := vmOpenDiskHandle(n, false)
		if err != nil {
			continue
		}
		f := os.NewFile(uintptr(h), "a drive")
		info, err := vmQueryDiskInfo(h, n)
		if err == nil && info.SectorSize == bkSector {
			if t, err := bkReadTable(f, info.Size); err == nil && t.id() == id {
				f.Close()
				return true
			}
		}
		f.Close()
	}
	return false
}

// bkReady makes the restored Windows start from either kind of internal
// drive, whichever kind it was on before.
func bkReady(number int, at int64, log mvLog) error {
	if err := bkOnline(number); err != nil {
		return err
	}
	var volume string
	for until := time.Now().Add(40 * time.Second); volume == ""; {
		list, _ := vmDiskVolumes(number)
		for _, v := range list {
			if v.Start == at {
				volume = v.Name
			}
		}
		if volume == "" {
			if time.Now().After(until) {
				return errors.New("Windows did not show the restored partition")
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	err := mvWithLetter(volume, func(root string) error {
		return mvWithHive(filepath.Join(root, `Windows\System32\config\SYSTEM`), bkDrivers)
	})
	// Everything is written out before the drive goes offline again.
	list, _ := vmDiskVolumes(number)
	for _, v := range list {
		h, openErr := mvOpenVolume(v.Name, 0)
		if openErr != nil {
			continue
		}
		if flushErr := h.Flush(); flushErr != nil {
			log("%s was not written out: %v", v.Name, flushErr)
		}
		for try := 0; try < 10; try++ {
			if mvControl(h, fsctlLockVolume, nil) == nil {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		_ = mvControl(h, fsctlDismountVolume, nil)
		h.Close()
	}
	return err
}

func bkDrivers(name string) error {
	current, err := mvControlSet(name)
	if err != nil {
		return err
	}
	for _, driver := range []string{"stornvme", "storahci"} {
		path := name + `\` + current + `\Services\` + driver
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.SET_VALUE)
		if err != nil {
			continue
		}
		err = key.SetDWordValue("Start", 0)
		key.Close()
		if err != nil {
			return err
		}
		if err := registry.DeleteKey(registry.LOCAL_MACHINE, path+`\StartOverride`); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
	}
	return nil
}
