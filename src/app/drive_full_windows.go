//go:build drivetoolkit

package main

// Reaches the drive for the full test (rule 1006): files without Windows'
// cache that Windows removes when they are closed, also after a crash.

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const fdRecordFile = "full-test-folders.txt"

// fdFolderOf is where the files of one run go.
type fdFolderOf struct {
	dir   string
	files []windows.Handle
	heard func()
}

type fdHandle struct {
	h     windows.Handle
	heard func()
}

// fdError tells a full drive and one that is gone from one that fails.
func fdError(err error) error {
	switch err {
	case nil:
		return nil
	case windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL, windows.ERROR_DISK_QUOTA_EXCEEDED:
		return errFdFull
	case windows.ERROR_NO_SUCH_DEVICE, windows.ERROR_DEV_NOT_EXIST, windows.ERROR_DEVICE_NOT_CONNECTED, windows.ERROR_NOT_READY,
		windows.ERROR_FILE_INVALID, windows.ERROR_WRONG_DISK, windows.ERROR_PATH_NOT_FOUND, windows.ERROR_DEVICE_REMOVED:
		return errFdGone
	}
	return err
}

func (f *fdFolderOf) Make(number int, size int64) (fdFile, error) {
	defer f.heard()
	h, err := sdOpen(fdJoin(f.dir, number), windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, sdNoBuffer|sdGoAway, windows.CREATE_NEW)
	if err != nil {
		return nil, fdError(err)
	}
	var n uint32
	none := [2]byte{}
	_ = windows.DeviceIoControl(h, 0x9C040 /* FSCTL_SET_COMPRESSION */, &none[0], 2, nil, 0, &n, nil)
	high := int32(size >> 32)
	if _, err = windows.SetFilePointer(h, int32(size), &high, 0); err == nil {
		err = windows.SetEndOfFile(h)
	}
	if err != nil {
		windows.CloseHandle(h) // and Windows removes it
		return nil, fdError(err)
	}
	f.files = append(f.files, h)
	return &fdHandle{h, f.heard}, nil
}

func (f *fdHandle) Write(at int64, b []byte) error {
	defer f.heard()
	var n uint32
	err := windows.WriteFile(f.h, b, &n, &windows.Overlapped{Offset: uint32(at), OffsetHigh: uint32(at >> 32)})
	if err == nil && int(n) != len(b) {
		err = errors.New("The drive took only a part of it")
	}
	return fdError(err)
}

func (f *fdHandle) Read(at int64, b []byte) error {
	defer f.heard()
	var n uint32
	err := windows.ReadFile(f.h, b, &n, &windows.Overlapped{Offset: uint32(at), OffsetHigh: uint32(at >> 32)})
	if err == nil && int(n) != len(b) {
		err = errors.New("The drive gave only a part of it")
	}
	return fdError(err)
}

func (f *fdHandle) Flush() error {
	defer f.heard()
	return fdError(windows.FlushFileBuffers(f.h))
}

func (m *mvWindows) fullTest(ask sdAsk, d sdDrive, heat func(), log mvLog) error {
	j := &m.speed
	of, err := fdPlan(d.Bytes, d.Free, ask.Part, strings.EqualFold(ask.Letter, mvSystemDrive()[:1]))
	if err != nil {
		return err
	}
	id, err := randomHex(4)
	if err != nil {
		return err
	}
	var seed [8]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return err
	}
	dir := ask.Letter + `:\` + fdFolder + strings.ToUpper(id)
	if err := m.fullRecord(dir, true); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		_ = m.fullRecord(dir, false)
		return fmt.Errorf("Windows does not let the test write to %s:. %w", ask.Letter, err)
	}

	clock, load := newSdClock(), &sdLoad{stop: &j.halt}
	place := &fdFolderOf{dir: dir, heard: func() { load.heard.Store(clock.now()) }}
	// A drive that does not answer must not hold up Stop.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	self, thread, over := windows.CurrentProcess(), &sdThread{}, make(chan struct{})
	_ = windows.DuplicateHandle(self, windows.CurrentThread(), self, &thread.handle, 0, false, windows.DUPLICATE_SAME_ACCESS)
	go load.watch([]*sdThread{thread}, over)
	defer func() {
		close(over)
		j.measure(nil, 1, 0, 0)
		for _, h := range place.files {
			windows.CloseHandle(h)
		}
		for try := 0; try < 20; try++ {
			if err := os.Remove(dir); err == nil || os.IsNotExist(err) {
				_ = m.fullRecord(dir, false)
				log("The test files are removed.")
				return
			}
			time.Sleep(100 * time.Millisecond) // a virus scanner may still look at one
		}
		log("The folder %s could not be removed yet. The next start of Drive Toolkit tries again.", dir)
	}()

	log("%s to test, %s in all on the drive.", vmFormatBytes(of), vmFormatBytes(d.Bytes))
	j.measure(load, 0, 0, 0)
	place.heard()
	j.set(func(s *sdStatus) {
		s.Doing = "Writing"
		s.Result.Full = &fdResult{Of: of, Size: d.Bytes, Used: d.Bytes - d.Free, Part: ask.Part > 0 && ask.Part == of, Map: make([]int, fdParts)}
	})
	pace, cooled := &fdPace{at: time.Now()}, time.Now()
	run := &fdRun{drive: place, seed: binary.LittleEndian.Uint64(seed[:]), stopped: j.halt.Load, log: log, now: time.Now,
		change: func(f func(*fdResult)) {
			j.set(func(s *sdStatus) {
				f(s.Result.Full)
				s.Result.Wrote = s.Result.Full.Wrote
				pace.show(s, time.Now())
			})
		},
		each: func() {
			if time.Since(cooled) > 20*time.Second {
				heat()
				cooled = time.Now()
			}
		}}
	err = run.do(of)
	if j.halt.Load() {
		return context.Canceled
	}
	return err
}

func (m *mvWindows) fullRecord(folder string, add bool) error {
	path := m.speedFile(fdRecordFile)
	old, _ := os.ReadFile(path)
	text := fdRecord(string(old), folder, add)
	if text == "" {
		_ = os.Remove(path)
		return nil
	}
	return os.WriteFile(path, []byte(text), 0600)
}

// fullSweep removes what a power cut left behind. The place of a drive that
// is not connected now stays written down.
func (m *mvWindows) fullSweep() {
	raw, err := os.ReadFile(m.speedFile(fdRecordFile))
	if err != nil {
		return
	}
	for _, dir := range strings.Split(string(raw), "\n") {
		if dir = strings.TrimSpace(dir); !fdOurs(dir) {
			continue
		}
		if _, err := os.Stat(dir[:3]); err != nil {
			continue
		}
		if vsCheckPlainPath(dir) == nil {
			all, _ := os.ReadDir(dir)
			for _, f := range all {
				if fdOurFile.MatchString(f.Name()) && f.Type().IsRegular() {
					_ = os.Remove(filepath.Join(dir, f.Name()))
				}
			}
			_ = os.Remove(dir)
		}
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			_ = m.fullRecord(dir, false)
		}
	}
	_ = m.fullRecord("", false) // drops lines that are not ours
}
