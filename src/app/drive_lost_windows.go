//go:build drivetoolkit

package main

// The Windows side of finding lost partitions (rules 1018 and 1019). The drive
// is opened for reading only.

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

type lpJob struct {
	mu     sync.Mutex
	st     lpStatus
	disk   mvDisk
	vol    *lpVolume
	drive  *lpDrive // what vol reads from
	began  time.Time
	cancel context.CancelFunc
	done   chan struct{}
}

// lpDrive is the drive below an open partition. Each piece of work opens the
// drive anew, so copying has to put its own in here.
type lpDrive struct{ io.ReaderAt }

func (j *lpJob) set(do func(*lpStatus)) {
	j.mu.Lock()
	do(&j.st)
	j.mu.Unlock()
}

func (j *lpJob) stop(wait bool) {
	j.mu.Lock()
	running, cancel, done := j.st.Running, j.cancel, j.done
	j.mu.Unlock()
	if !running {
		return
	}
	cancel()
	if wait {
		<-done
	}
}

func (m *mvWindows) LostStop() { m.lost.stop(false) }

func (m *mvWindows) LostStatus() lpStatus {
	j := &m.lost
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.st
	if took := time.Since(j.began).Seconds(); st.Running && st.Done > 0 && st.Of > st.Done && took > 3 {
		st.Left = took * float64(st.Of-st.Done) / float64(st.Done)
	}
	return st
}

// lostRun does one part of the work in the background.
func (m *mvWindows) lostRun(do int, title string, ready func(*lpJob) error, work func(ctx context.Context, d lpDisk, log mvLog) error) error {
	j := &m.lost
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.st.Running || m.Status().Running || m.ShiftStatus().Running || m.PartStatus().Running || m.BackupStatus().Running {
		return errors.New("Wait until the other work on the drives is finished")
	}
	if err := ready(j); err != nil {
		return err
	}
	if !m.app.beginCriticalOperation() {
		return errors.New("An update is being installed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.cancel, j.done, j.began = cancel, make(chan struct{}), time.Now()
	j.st.Running, j.st.Do, j.st.Canceled, j.st.Error, j.st.Result = true, do, false, "", nil
	j.st.Done, j.st.Of, j.st.Files = 0, 0, 0
	disk, done := j.disk, j.done
	go mvAwake(func() {
		defer m.app.endCriticalOperation()
		defer cancel()
		log, end := m.openLog(nil, "%s: %s", title, mvDriveName(disk))
		defer end()
		err := m.lostDo(ctx, disk, log, work)
		j.set(func(st *lpStatus) {
			st.Running = false
			if st.Canceled = errors.Is(err, context.Canceled); err != nil && !st.Canceled {
				st.Error = dlSentence(err.Error())
			}
		})
		if err != nil {
			log("Stopped. %v", err)
		} else {
			log("Finished.")
		}
		close(done)
	})
	return nil
}

func (m *mvWindows) lostDo(ctx context.Context, was mvDisk, log mvLog, work func(context.Context, lpDisk, mvLog) error) (err error) {
	defer func() {
		// What lies on a damaged drive can be anything.
		if r := recover(); r != nil {
			err = fmt.Errorf("The partition is damaged in a way that was not expected (%v)", r)
		}
	}()
	name, err := windows.UTF16PtrFromString(fmt.Sprintf(`\\.\PhysicalDrive%d`, was.Number))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return fmt.Errorf("opening the drive: %w", err)
	}
	v := mvVolume{os.NewFile(uintptr(h), "drive"), true}
	defer v.Close()
	f, err := m.fresh()
	if err != nil {
		return err
	}
	if d := f.disk(was.Number); d == nil || d.UniqueID != was.UniqueID || d.Serial != was.Serial || d.Bytes != was.Bytes {
		return errors.New("The drive is no longer there, or another one has its number. Press Refresh")
	}
	return work(ctx, lpDisk{v, was.Bytes}, log)
}

func (m *mvWindows) LostLook(d mvDisk, thorough bool) error {
	return m.lostRun(lpDoLook, "Find lost partitions", func(j *lpJob) error {
		if d.Offline {
			return errors.New("This drive is offline")
		}
		j.disk, j.vol, j.st = d, nil, lpStatus{Open: -1}
		return nil
	}, func(ctx context.Context, disk lpDisk, log mvLog) error {
		s := &lpSearch{d: disk, parts: d.Parts}
		s.found = func(all []lpFind) { m.lost.set(func(st *lpStatus) { st.Finds = all }) }
		s.step = func(done, of int64) {
			m.lost.set(func(st *lpStatus) {
				if done > st.Done {
					st.Done = done
				}
				st.Of, st.Unread = of, s.bad.Load()
			})
		}
		look := s.quick
		if thorough {
			look = s.thorough
		}
		log("Every sector: %t.", thorough)
		err := look(ctx)
		for _, f := range s.finds {
			log("Found %s %q at %d, %d bytes.", f.Kind, f.Label, f.Offset, f.Bytes)
		}
		log("%d bytes could not be read.", s.bad.Load())
		return err
	})
}

func (m *mvWindows) LostOpen(find int) error {
	var f lpFind
	return m.lostRun(lpDoOpen, "List the files of a lost partition", func(j *lpJob) error {
		if find < 0 || find >= len(j.st.Finds) {
			return errors.New("Search the drive again")
		}
		f = j.st.Finds[find]
		j.vol, j.st.Index, j.st.Open = nil, nil, -1
		return nil
	}, func(ctx context.Context, disk lpDisk, log mvLog) error {
		drive := &lpDrive{disk.r}
		v, err := lpOpen(ctx, lpDisk{drive, disk.size}, f, func(files int64) { m.lost.set(func(st *lpStatus) { st.Files = files }) })
		if err != nil {
			return err
		}
		log("%s at %d: %d entries.", f.Kind, f.Offset, len(v.x.nodes))
		m.lost.mu.Lock()
		m.lost.vol, m.lost.drive, m.lost.st.Index, m.lost.st.Open = v, drive, v.x, find
		m.lost.mu.Unlock()
		return nil
	})
}

// lpElsewhere makes sure that nothing is written to the drive with the lost
// files, and says how much room the other one has.
func lpElsewhere(folder string, disk int) (free int64, fs string, err error) {
	root, _ := flVolume(folder)
	p, err := windows.UTF16PtrFromString(root)
	if err != nil || root == "" {
		return 0, "", errors.New("Windows does not find the drive of this folder")
	}
	if windows.GetDriveType(p) != windows.DRIVE_REMOTE {
		on, err := vmVolumeDiskNumbers(root)
		if err != nil || len(on) == 0 {
			return 0, "", errors.New("Windows does not say which drive this folder is on. Choose another one")
		}
		for _, n := range on {
			if n == disk {
				return 0, "", errors.New("This folder is on the same drive as the lost files, and could overwrite them. Choose a folder on another drive")
			}
		}
	}
	name := make([]uint16, 64)
	if err := windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &name[0], uint32(len(name))); err != nil {
		return 0, "", err
	}
	var room uint64
	err = flFree(p, &room)
	return int64(room), windows.UTF16ToString(name), err
}

func (m *mvWindows) LostCopy(ids []int32, folder string) error {
	var v *lpVolume
	var drive *lpDrive
	number := 0
	return m.lostRun(lpDoCopy, "Copy files of a lost partition", func(j *lpJob) error {
		if v = j.vol; v == nil || len(ids) == 0 {
			return errors.New("Tick what should be copied first")
		}
		if !filepath.IsAbs(folder) {
			return errors.New("Choose a folder")
		}
		drive, number = j.drive, j.disk.Number
		_, _, err := lpElsewhere(folder, number)
		return err
	}, func(ctx context.Context, disk lpDisk, log mvLog) error {
		drive.ReaderAt = disk.r
		items, bytes := lpPlan(v.x, ids)
		free, fs, err := lpElsewhere(folder, number)
		if err != nil {
			return err
		}
		if free < bytes+int64(len(items))*4096 {
			return fmt.Errorf("%s are needed, but only %s are free there", spSize(bytes), spSize(free))
		}
		name := lpName(strings.TrimRight(v.x.name(v.x.root), `\`), true)
		base := filepath.Join(folder, "Recovered from "+name+time.Now().Format(" 2006-01-02 15.04.05"))
		to := lpFolder{base: base, small: strings.HasPrefix(strings.ToUpper(fs), "FAT")}
		if err := to.make(base); err != nil {
			return fmt.Errorf("The new folder could not be made: %w", err)
		}
		log("%d items, %d bytes, to %s.", len(items), bytes, base)
		m.lost.set(func(st *lpStatus) { st.Of = bytes })
		out, err := lpCopy(ctx, v, items, to, func(n int64) { m.lost.set(func(st *lpStatus) { st.Done += n }) })
		out.Folder = base
		for _, s := range out.Skips {
			log("Not copied: %s. %s", s.Path, s.Why)
		}
		log("%d of %d files copied, %d bytes.", out.Files, out.Of, out.Bytes)
		m.lost.set(func(st *lpStatus) { st.Result = &out })
		return err
	})
}

type lpFolder struct {
	base  string
	small bool // no file above 4 GB
}

func (f lpFolder) make(path string) error {
	p, err := flLong(path)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(p, nil)
}

func (f lpFolder) Folder(path string) error { return f.make(filepath.Join(f.base, path)) }

func (f lpFolder) Write(ctx context.Context, path string, bytes int64, when uint32, fill func(io.Writer) error) error {
	if f.small && bytes >= 4*growGiB {
		return errors.New("The drive it should go to takes no file of 4 GB or more")
	}
	full := filepath.Join(f.base, path)
	p, err := flLong(full)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.CREATE_NEW, 0, 0)
	if err != nil {
		return lpDest{err}
	}
	file := os.NewFile(uintptr(h), full)
	drop := func(err error) error {
		file.Close()
		_ = windows.DeleteFile(p)
		return err
	}
	seed := maphash.MakeSeed()
	var wrote, read maphash.Hash
	wrote.SetSeed(seed)
	read.SetSeed(seed)
	if err := fill(io.MultiWriter(file, &wrote)); err != nil {
		return drop(err)
	}
	if err := windows.FlushFileBuffers(h); err != nil {
		return drop(lpDest{err})
	}
	if when > 0 {
		at := windows.NsecToFiletime(int64(when) * 1e9)
		_ = windows.SetFileTime(h, nil, nil, &at)
	}
	file.Close()
	back, _, err := flOpen(full, windows.FILE_FLAG_NO_BUFFERING)
	if err != nil {
		return drop(lpDest{err})
	}
	defer func() { windows.CloseHandle(back) }()
	in, total := newFlReader(back), int64(0)
	for {
		if err := ctx.Err(); err != nil {
			windows.CloseHandle(back)
			back = windows.InvalidHandle
			return drop(err)
		}
		b, err := in.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return lpDest{fmt.Errorf("The copy of %s cannot be read back: %w", path, err)}
		}
		read.Write(b)
		total += int64(len(b))
	}
	if total != bytes || read.Sum64() != wrote.Sum64() {
		return lpDest{fmt.Errorf("The copy of %s is not what was written. The drive it went to may be failing", path)}
	}
	return nil
}
