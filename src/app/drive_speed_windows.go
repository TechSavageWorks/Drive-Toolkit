//go:build drivetoolkit

package main

// Runs the speed test and the read test (rules 1002 and 1003): looks at the
// drive, makes the test file, measures, watches what else happens on the
// drive meanwhile, and leaves nothing behind.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type sdJob struct {
	mu    sync.Mutex
	st    sdStatus
	halt  atomic.Bool
	sweep sync.Mutex
	past  sync.Mutex
	load  *sdLoad // of the run that is measured now
	begun time.Time
	base  float64 // the part of the whole before this run
	share float64 // and the part this run is
	limit float64 // seconds this run takes at most
}

func (j *sdJob) set(f func(*sdStatus)) {
	j.mu.Lock()
	f(&j.st)
	j.mu.Unlock()
}

func (m *mvWindows) SpeedStatus() sdStatus {
	j := &m.speed
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.st
	st.Result = st.Result.copy()
	if l := j.load; st.Running && l != nil {
		took := time.Since(j.begun).Seconds()
		if took > 0.2 && l.live.Load() > 0 {
			st.Speed = float64(l.live.Load()) / took / 1e6
		}
		if j.limit > 0 {
			st.Part = j.base + j.share*math.Min(1, took/j.limit)
			if left := time.Duration((j.limit - took) * float64(time.Second)); left > 0 {
				st.Left += left
			}
		}
		if heard := l.heard.Load(); heard > 0 {
			if quiet := int((newSdClock().now() - heard) / 1e9); quiet >= 2 {
				st.Silent = quiet
			}
		}
	}
	return st
}

func (m *mvWindows) SpeedStop() { m.speed.halt.Store(true) }

// speedEnd stops a test before the program ends, so that its file is removed.
// It does not wait long for a drive that no longer answers.
func (m *mvWindows) speedEnd() {
	m.SpeedStop()
	for i := 0; i < 50 && m.SpeedStatus().Running; i++ {
		time.Sleep(100 * time.Millisecond)
	}
}

func (m *mvWindows) speedFile(name string) string {
	if m.app == nil {
		return filepath.Join(os.TempDir(), name)
	}
	return filepath.Join(m.app.update.settingsDir, name)
}

func (m *mvWindows) SpeedPast() []sdResult {
	m.speed.past.Lock()
	defer m.speed.past.Unlock()
	return sdPast(m.speedFile("speed-tests.json"))
}

func (m *mvWindows) SpeedForget(id string) error {
	m.speed.past.Lock()
	defer m.speed.past.Unlock()
	path := m.speedFile("speed-tests.json")
	var left []sdResult
	for _, r := range sdPast(path) {
		if r.ID != id {
			left = append(left, r)
		}
	}
	return sdKeep(path, left)
}

func (m *mvWindows) SpeedStart(ask sdAsk) error {
	if err := ask.check(); err != nil {
		return err
	}
	if m.Status().Running || m.ShiftStatus().Running || m.PartStatus().Running || m.LostStatus().Running || m.CleanStatus().Cleaning || m.FilesStatus().changing() {
		return errors.New("Wait until the other work on the drives is finished")
	}
	if (ask.NoWrite || ask.Through) && !isAdministrator() {
		return errors.New("Reading a drive directly needs administrator rights")
	}
	if m.app != nil && !m.app.beginCriticalOperation() {
		return errors.New("An update is being installed")
	}
	j := &m.speed
	j.mu.Lock()
	if j.st.Running {
		j.mu.Unlock()
		if m.app != nil {
			m.app.endCriticalOperation()
		}
		return errors.New("A test is running already")
	}
	j.halt.Store(false)
	j.load = nil
	j.st = sdStatus{Running: true, Test: -1, Doing: "Looking at the drive", Result: &sdResult{
		ID: fmt.Sprintf("%x", time.Now().UnixNano()), At: time.Now(), App: appVersion, Ask: ask, Hottest: hpNone, Scores: make([][sdWays]sdScore, len(ask.Tests))}}
	j.mu.Unlock()
	go mvAwake(func() {
		if m.app != nil {
			defer m.app.endCriticalOperation()
		}
		title := "Test the speed of "
		if ask.Through {
			title = "Read everything on "
		} else if ask.Full {
			title = "Write to and read back "
		}
		log, end := m.openLog(nil, "%s", title+ask.Letter+":")
		defer end()
		err := m.speedTest(ask, log)
		if j.halt.Load() {
			err = context.Canceled
		}
		var r *sdResult
		j.set(func(s *sdStatus) {
			if s.Result.Canceled = err != nil; err != nil {
				s.Error, s.Canceled = err.Error(), errors.Is(err, context.Canceled)
			}
			r = s.Result.copy()
		})
		var text strings.Builder
		_ = r.write(&text)
		for _, line := range strings.Split(text.String(), "\r\n") {
			if strings.TrimSpace(line) != "" {
				log("%s", line)
			}
		}
		if _, some := r.gist(); some {
			m.speed.past.Lock()
			path := m.speedFile("speed-tests.json")
			if e := sdKeep(path, append([]sdResult{*r}, sdPast(path)...)); e != nil {
				log("The result could not be kept: %v", e)
			}
			m.speed.past.Unlock()
		}
		switch {
		case errors.Is(err, context.Canceled):
			log("You stopped it.")
		case err != nil:
			log("Stopped. %v", err)
		default:
			log("Finished.")
		}
		j.set(func(s *sdStatus) { s.Running, s.Part = false, 1 })
	})
	return nil
}

// speedTest does all of it; what it finds goes into the status at once.
func (m *mvWindows) speedTest(ask sdAsk, log mvLog) error {
	j := &m.speed
	m.speedSweep()
	d, counters, err := sdLook(ask.Letter)
	if err != nil {
		return err
	}
	if counters != 0 {
		defer windows.CloseHandle(counters)
	}
	j.set(func(s *sdStatus) { s.Result.Drive, s.Result.Battery = d, sdOnBattery() })
	heat := func() {
		if d.Disks != 1 || d.Kind == sdUSB || !isAdministrator() {
			return
		}
		if c := hpReadDrive(d.Number, d.Bus, "").Celsius; c != hpNone {
			j.set(func(s *sdStatus) {
				if c > s.Result.Hottest {
					s.Result.Hottest = c
				}
			})
		}
	}
	heat()
	if ask.Full {
		return m.fullTest(ask, d, heat, log)
	}
	load := &sdLoad{size: ask.Size, stop: &j.halt}
	if ask.NoWrite || ask.Through {
		err = sdFromVolume(ask, load)
	} else {
		var gone func()
		if gone, err = m.speedTarget(ask, d, load, log); gone != nil {
			defer gone()
		}
	}
	defer load.free()
	if err != nil {
		return err
	}
	if ask.Through {
		return m.readThrough(load)
	}
	ways := ask.ways()
	total, n := len(ways)*len(ask.Tests)*ask.Runs, 0
	took := [sdWays]float64{ask.Seconds, ask.Seconds, ask.Seconds}
	for _, way := range ways {
		for i, t := range ask.Tests {
			for run := 0; run < ask.Runs; run++ {
				left := 0.0
				for k := n + 1; k < total; k++ {
					left += took[ways[k/(len(ask.Tests)*ask.Runs)]] + sdPause.Seconds()
				}
				j.set(func(s *sdStatus) {
					s.Test, s.Way, s.Doing = i, way, fmt.Sprintf("Run %d of %d", run+1, ask.Runs)
					s.Left = time.Duration(left * float64(time.Second))
				})
				if way != sdRead && load.pool == 0 {
					if err := load.fillPool(); err != nil {
						return err
					}
				}
				before, e1 := acCount(counters)
				j.measure(load, float64(n)/float64(total), 1/float64(total), took[way])
				r, _, err := load.run(sdJobOf{test: t, way: way, seconds: ask.Seconds, least: sdLeast, most: ask.Size})
				j.measure(nil, float64(n+1)/float64(total), 0, 0)
				if err != nil {
					return err
				}
				if j.halt.Load() {
					return context.Canceled
				}
				if after, e2 := acCount(counters); e1 == nil && e2 == nil && d.Disks == 1 && counters != 0 {
					r.beside(after.Read + after.Written - before.Read - before.Written)
				}
				if took[way] = math.Max(r.Time, 0.2); way == sdRead {
					took[way] = ask.Seconds
				}
				j.set(func(s *sdStatus) {
					s.Result.Scores[i][way] = append(s.Result.Scores[i][way], r)
					if way == sdWrite {
						s.Result.Wrote += r.Bytes
					} else if way == sdMix {
						s.Result.Wrote += r.Bytes * sdMixWrites / 100
					}
				})
				log("%s, %s, run %d: %s MB/s, %s IOPS, %s on average, %s at 99%%, %s at most, processor %.0f%%, others %s.", t.code(), strings.ToLower(sdWayNames[way]), run+1,
					sdNumber(r.speed()), hpNumber(int64(r.iops())), sdWait(r.Avg), sdWait(r.P99), sdWait(r.Max), r.CPU*100, spSize(r.Others))
				n++
				time.Sleep(sdPause)
			}
			heat()
		}
	}
	return nil
}

func (j *sdJob) measure(l *sdLoad, base, share, limit float64) {
	j.mu.Lock()
	j.load, j.begun, j.base, j.share, j.limit = l, time.Now(), base, share, limit
	if j.st.Part = base; l != nil {
		l.live.Store(0)
		l.heard.Store(0)
	}
	j.mu.Unlock()
}

// readThrough reads everything on a volume once.
func (m *mvWindows) readThrough(load *sdLoad) error {
	j := &m.speed
	c := newSdCourse(load.size)
	j.set(func(s *sdStatus) { s.Doing, s.Result.Way = "Reading", c.way })
	begun, shown := time.Now(), time.Time{}
	update := func(f func()) {
		j.mu.Lock()
		defer j.mu.Unlock()
		f()
		w := c.way
		done := w.Read + int64(w.Failed)*sdPieceLen
		j.st.Part = float64(done) / float64(load.size)
		if now := time.Now(); now.Sub(shown) > time.Second && done > 0 {
			shown = now
			took := now.Sub(begun).Seconds()
			if n := len(w.Speeds); n > 0 {
				j.st.Speed = w.Speeds[n-1]
			}
			j.st.Left = time.Duration(took / float64(done) * float64(load.size-done) * float64(time.Second))
		}
	}
	j.mu.Lock()
	j.load, j.begun, j.limit = load, begun, 0
	j.mu.Unlock()
	_, _, err := load.run(sdJobOf{test: sdTest{sdPieceLen, false, 8, 1}, seen: func(at, bytes int64, now, waited float64, failed bool) {
		update(func() { c.took(at, bytes, now, waited, failed) })
	}})
	j.mu.Lock()
	j.load = nil
	c.end(c.way.Took)
	j.mu.Unlock()
	return err
}

func sdOnBattery() bool {
	var b [12]byte
	ok, _, _ := sdPower.Call(uintptr(unsafe.Pointer(&b[0])))
	return ok != 0 && b[0] == 0 // ACLineStatus
}

func sdOpen(path string, access, flags, how uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, access, sdShareAll, nil, how, flags, 0)
}

// sdProperty asks for one of Windows' descriptions of a drive.
func sdProperty(h windows.Handle, id uint32) []byte {
	ask, b, n := [12]byte{}, make([]byte, 1024), uint32(0)
	binary.LittleEndian.PutUint32(ask[:], id)
	if windows.DeviceIoControl(h, ioctlStorageQueryProperty, &ask[0], uint32(len(ask)), &b[0], uint32(len(b)), &n, nil) != nil {
		return nil
	}
	return b[:n]
}

// sdLook finds out about the drive of a letter. The handle gives Windows'
// counters for it; 0 when the letter stands for more than one drive.
func sdLook(letter string) (sdDrive, windows.Handle, error) {
	d := sdDrive{Name: "Drive " + letter + ":"}
	root := letter + `:\`
	p, _ := windows.UTF16PtrFromString(root)
	var free, size uint64
	if windows.GetDiskFreeSpaceEx(p, nil, &size, &free) != nil || size == 0 {
		return d, 0, errors.New("It is empty, locked or no longer connected.")
	}
	d.Bytes, d.Free = int64(size), int64(free)
	numbers, err := vmVolumeDiskNumbers(root)
	if err != nil || len(numbers) == 0 {
		return d, 0, nil // a network or RAM drive
	}
	d.Disks, d.Number = len(numbers), numbers[0]
	if d.Disks > 1 {
		d.Name = fmt.Sprintf("%s: over %d drives", letter, d.Disks)
		return d, 0, nil
	}
	h, err := acOpenDevice(fmt.Sprintf(`\\.\PhysicalDrive%d`, d.Number))
	if err != nil {
		return d, 0, nil
	}
	d.Name = vmNonEmpty(acModel(h), d.Name)
	if b := sdProperty(h, 0); len(b) >= 32 {
		bus := binary.LittleEndian.Uint32(b[28:])
		d.Bus = lkBuses[int64(bus)]
		if at := int(binary.LittleEndian.Uint32(b[24:])); at > 0 && at < len(b) {
			serial, _, _ := strings.Cut(string(b[at:]), "\x00")
			if serial = strings.TrimSpace(serial); serial != "" {
				f := fnv.New32a()
				_, _ = f.Write([]byte(serial))
				d.Same = fmt.Sprintf("%08x", f.Sum32())
			}
		}
	}
	turns := false
	if b := sdProperty(h, 7); len(b) >= 9 { // DEVICE_SEEK_PENALTY_DESCRIPTOR
		turns = b[8] != 0
	}
	d.Kind = sdKind(d.Bus, d.Name, turns)
	if d.Kind == sdNVMe {
		d.Link = sdLinkOf(d.Number)
	}
	return d, h, nil
}

// sdDeviceID is the name of a drive in Windows' tree of devices.
func sdDeviceID(number int) string {
	list, err := windows.CM_Get_Device_Interface_List("", &windows.GUID{Data1: 0x53f56307, Data2: 0xb6bf, Data3: 0x11d0, Data4: [8]byte{0x94, 0xf2, 0x00, 0xa0, 0xc9, 0x1e, 0xfb, 0x8b}}, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if err != nil {
		return ""
	}
	for _, path := range list {
		h, err := acOpenDevice(path)
		if err != nil {
			continue
		}
		var b [12]byte // STORAGE_DEVICE_NUMBER
		var n uint32
		err = windows.DeviceIoControl(h, 0x2D1080, nil, 0, &b[0], uint32(len(b)), &n, nil)
		windows.CloseHandle(h)
		if err != nil || int(binary.LittleEndian.Uint32(b[4:])) != number {
			continue
		}
		path = strings.TrimPrefix(path, `\\?\`)
		if end := strings.LastIndex(path, "#{"); end > 0 {
			return strings.ReplaceAll(path[:end], "#", `\`)
		}
	}
	return ""
}

// sdLinkOf asks how the controller of an NVMe drive is connected.
func sdLinkOf(number int) (l sdLink) {
	id := sdDeviceID(number)
	name, err := windows.UTF16PtrFromString(id)
	if err != nil || id == "" {
		return l
	}
	var node uint32
	if r, _, _ := hpLocate.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(name)), 0); r != 0 {
		return l
	}
	ask := func(pid uint32) int {
		key := windows.DEVPROPKEY{FmtID: windows.DEVPROPGUID{Data1: 0x3ab22e31, Data2: 0x8264, Data3: 0x4b4e, Data4: [8]byte{0x9a, 0xf5, 0xa8, 0xd2, 0xd8, 0xe3, 0x3e, 0x62}}, PID: windows.DEVPROPID(pid)}
		var kind, value uint32
		size := uint32(4)
		if r, _, _ := sdNodeProperty.Call(uintptr(node), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(&value)), uintptr(unsafe.Pointer(&size)), 0); r != 0 {
			return 0
		}
		return int(value)
	}
	for up := 0; up < 3; up++ {
		if r, _, _ := hpParent.Call(uintptr(unsafe.Pointer(&node)), uintptr(node), 0); r != 0 {
			return l
		}
		if l = (sdLink{ask(9), ask(10), ask(11), ask(12)}); l.known() {
			return l
		}
	}
	return sdLink{}
}

var sdNodeProperty = hpConfig.NewProc("CM_Get_DevNode_PropertyW")

// speedTarget makes the test file. Windows removes it when the last handle
// closes, also after a crash; only a power cut can leave it, so its place is
// written down first.
func (m *mvWindows) speedTarget(ask sdAsk, d sdDrive, load *sdLoad, log mvLog) (func(), error) {
	spare := growGiB
	if d.Bytes/20 < spare {
		spare = d.Bytes / 20
	}
	if d.Free < ask.Size+spare {
		return nil, fmt.Errorf("The test needs %s of free room on %s:, and %s is free. Choose a smaller test file.", vmFormatBytes(ask.Size+spare), ask.Letter, vmFormatBytes(d.Free))
	}
	id, err := randomHex(4)
	if err != nil {
		return nil, err
	}
	dir := ask.Letter + `:\` + sdFolder + id
	path := dir + `\` + sdFile
	record := m.speedFile("speed-test-file.txt")
	if err := os.WriteFile(record, []byte(path), 0600); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		_ = os.Remove(record)
		return nil, fmt.Errorf("Windows does not let the test write to %s:. %w", ask.Letter, err)
	}
	m.speed.set(func(s *sdStatus) { s.Doing = "Creating the test file" })
	file, err := sdOpen(path, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, sdNoBuffer|sdGoAway, windows.CREATE_NEW)
	if err != nil {
		_ = os.Remove(dir)
		_ = os.Remove(record)
		return nil, fmt.Errorf("Windows does not let the test write to %s:. %w", ask.Letter, err)
	}
	gone := func() {
		windows.CloseHandle(file)
		for try := 0; try < 20; try++ {
			if err = os.Remove(dir); err == nil || os.IsNotExist(err) {
				_ = os.Remove(record)
				log("The test file is removed.")
				return
			}
			time.Sleep(100 * time.Millisecond) // a virus scanner may still look at it
		}
		log("The empty folder %s could not be removed: %v", dir, err)
	}
	if err := sdMakeFile(file, ask.Size, load, func(part float64) { m.speed.set(func(s *sdStatus) { s.Part = part }) }); err != nil {
		return gone, err
	}
	load.open = func(write bool, flags uint32) (windows.Handle, error) {
		access := uint32(windows.GENERIC_READ)
		if write {
			access |= windows.GENERIC_WRITE
		}
		return sdOpen(path, access, sdNoBuffer|flags, windows.OPEN_EXISTING)
	}
	m.speed.set(func(s *sdStatus) { s.Result.Wrote, s.Part = ask.Size, 0 })
	time.Sleep(2 * sdPause)
	return gone, nil
}

// sdMakeFile fills a new file with random data. Packed by Windows, or never
// written, it would be read far too quickly.
func sdMakeFile(file windows.Handle, size int64, load *sdLoad, tell func(float64)) error {
	var n uint32
	none := [2]byte{}
	_ = windows.DeviceIoControl(file, 0x9C040 /* FSCTL_SET_COMPRESSION */, &none[0], 2, nil, 0, &n, nil)
	if err := load.fillPool(); err != nil {
		return err
	}
	high := int32(size >> 32)
	if _, err := windows.SetFilePointer(file, int32(size), &high, 0); err != nil {
		return sdNoRoom(err)
	}
	if err := windows.SetEndOfFile(file); err != nil {
		return sdNoRoom(err)
	}
	if _, err := windows.Seek(file, 0, 0); err != nil {
		return err
	}
	dice := sdDice(time.Now().UnixNano() | 1)
	const piece = 4 * growMiB
	for at := int64(0); at < size; at += piece {
		if load.stop.Load() {
			return context.Canceled
		}
		// Never the same content twice, for drives that notice.
		from := uintptr(dice.below((sdPool-piece)/4096+1) * 4096)
		data := unsafe.Slice((*byte)(spPtr(load.pool+from)), piece)
		binary.LittleEndian.PutUint64(data, dice.next())
		if err := windows.WriteFile(file, data, &n, nil); err != nil {
			return sdNoRoom(err)
		}
		if at%(64*growMiB) == 0 {
			tell(float64(at) / float64(size))
		}
	}
	return windows.FlushFileBuffers(file)
}

func sdNoRoom(err error) error {
	switch err {
	case windows.ERROR_DISK_FULL:
		return errors.New("The drive is full. Choose a smaller test file.")
	case windows.ERROR_INVALID_PARAMETER, windows.ERROR_FILE_TOO_LARGE:
		return errors.New("This drive cannot hold a file of this size, as FAT32 cannot from 4 GB on. Choose a smaller test file.")
	}
	return fmt.Errorf("The test file could not be written: %w", err)
}

// speedSweep removes a test file that a power cut left behind.
func (m *mvWindows) speedSweep() {
	m.speed.sweep.Lock()
	defer m.speed.sweep.Unlock()
	m.fullSweep()
	record := m.speedFile("speed-test-file.txt")
	raw, err := os.ReadFile(record)
	if err != nil {
		return
	}
	path := string(raw)
	if !sdOurs(path) {
		_ = os.Remove(record)
		return
	}
	dir := filepath.Dir(path)
	if vsCheckPlainPath(dir) == nil {
		_ = os.Remove(path) // a file or a link, never what a link leads to
		_ = os.Remove(dir)
	}
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		_ = os.Remove(record)
	}
}

// sdFromVolume reads what is on the volume already, below the file system.
func sdFromVolume(ask sdAsk, load *sdLoad) error {
	path := `\\.\` + ask.Letter + ":"
	h, err := sdOpen(path, windows.GENERIC_READ, 0, windows.OPEN_EXISTING)
	if err != nil {
		return fmt.Errorf("Windows does not let the test read %s:. %w", ask.Letter, err)
	}
	defer windows.CloseHandle(h)
	cluster, clusters, err := replNTFSGeometry(h)
	if err != nil {
		return errors.New("Reading what is on a drive works with NTFS only. This drive has another format. Use the speed test with a test file.")
	}
	bitmap, err := replVolumeBitmap(h, clusters)
	if err != nil {
		return err
	}
	most := ask.Size / sdPieceLen
	if ask.Through {
		most = 0
	}
	load.place = sdPieces(bitmap, clusters, cluster, most, ask.Through)
	if load.size = int64(len(load.place)) * sdPieceLen; load.size < 64*growMiB || !ask.Through && load.size < ask.Size {
		return errors.New("There is not enough on this drive to read. Choose a smaller size, or test with a test file.")
	}
	load.open = func(_ bool, flags uint32) (windows.Handle, error) {
		return sdOpen(path, windows.GENERIC_READ, sdNoBuffer|flags, windows.OPEN_EXISTING)
	}
	return nil
}
