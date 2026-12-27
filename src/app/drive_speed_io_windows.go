//go:build drivetoolkit

package main

// The requests of the speed test (rule 1002): straight to the drive without
// Windows' cache, a fixed number of them waiting at any moment, each timed
// with Windows' fine clock. Nothing is allocated and nothing is waited for
// but the drive while a run is measured, so that the program itself does not
// show in the numbers; TestMoveSpeedAgainstDiskSpd compares them with
// Microsoft's DiskSpd.

import (
	"crypto/rand"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	sdReadFile    = mvKernel.NewProc("ReadFile")
	sdWriteFile   = mvKernel.NewProc("WriteFile")
	sdAnswers     = mvKernel.NewProc("GetQueuedCompletionStatusEx")
	sdCounter     = mvKernel.NewProc("QueryPerformanceCounter")
	sdFrequency   = mvKernel.NewProc("QueryPerformanceFrequency")
	sdThreadTimes = mvKernel.NewProc("GetThreadTimes")
	sdCancelWait  = mvKernel.NewProc("CancelSynchronousIo")
	sdOwnCores    = mvKernel.NewProc("GetProcessAffinityMask")
	sdStayOn      = mvKernel.NewProc("SetThreadAffinityMask")
	sdPower       = mvKernel.NewProc("GetSystemPowerStatus")
)

const (
	sdNoBuffer  = 0x20000000 // FILE_FLAG_NO_BUFFERING
	sdAsync     = 0x40000000 // FILE_FLAG_OVERLAPPED
	sdGoAway    = 0x04000000 // FILE_FLAG_DELETE_ON_CLOSE
	sdPending   = syscall.Errno(997)
	sdPool      = 32 * growMiB
	sdShareAll  = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	sdMostFails = 64
)

// sdSlot is one request that is always on its way.
type sdSlot struct {
	over  windows.Overlapped // first, so that its address is the slot's
	buf   uintptr
	at    int64
	start int64
	write bool
}

type sdEntry struct {
	key   uintptr
	over  uintptr
	_     uintptr
	bytes uint32
	_     uint32
}

// sdClock reads the fine clock; place must not be on a stack that can move.
type sdClock struct {
	place *int64
	tick  float64 // nanoseconds
}

func newSdClock() sdClock {
	c := sdClock{place: new(int64)}
	sdFrequency.Call(uintptr(unsafe.Pointer(c.place)))
	c.tick = 1e9 / float64(*c.place)
	return c
}

func (c sdClock) now() int64 {
	syscall.Syscall(sdCounter.Addr(), 1, uintptr(unsafe.Pointer(c.place)), 0, 0)
	return int64(float64(*c.place) * c.tick)
}

// sdLoad is what the requests go to.
type sdLoad struct {
	open  func(write bool, flags uint32) (windows.Handle, error)
	size  int64
	place []int64 // where each megabyte lies, nil for one after the other
	pool  uintptr // random data to write
	stop  *atomic.Bool
	live  atomic.Int64 // bytes so far in this run
	heard atomic.Int64 // when the drive answered last
}

func (l *sdLoad) fillPool() error {
	at, err := windows.VirtualAlloc(0, uintptr(sdPool), windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		return err
	}
	l.pool = at
	_, err = rand.Read(unsafe.Slice((*byte)(spPtr(at)), sdPool))
	return err
}

func (l *sdLoad) free() {
	if l.pool != 0 {
		_ = windows.VirtualFree(l.pool, 0, windows.MEM_RELEASE)
		l.pool = 0
	}
}

type sdJobOf struct {
	test    sdTest
	way     int
	seconds float64 // 0 to go over everything once
	least   float64
	most    int64 // bytes written after which it may end
	seen    func(at, bytes int64, now, waited float64, failed bool)
}

// one says that a thread asks for one thing after the other and simply waits
// for each answer, as programs do, and as DiskSpd does it too. Any other way
// of waiting costs several microseconds for each request, which shows on a
// quick drive.
func (j sdJobOf) one() bool { return j.test.Queue == 1 && j.seconds > 0 }

type sdThread struct {
	bytes, count int64
	waits        sdWaits
	cpu          float64
	err          error
	handle       windows.Handle // for a thread that waits for each answer
}

// watch frees threads that wait for a drive that does not answer, once the
// test is stopped.
func (l *sdLoad) watch(threads []*sdThread, over chan struct{}) {
	for {
		select {
		case <-over:
			for _, t := range threads {
				if t.handle != 0 {
					windows.CloseHandle(t.handle)
				}
			}
			return
		case <-time.After(100 * time.Millisecond):
		}
		if l.stop.Load() {
			for _, t := range threads {
				if t.handle != 0 {
					sdCancelWait.Call(uintptr(t.handle))
				}
			}
		}
	}
}

// sdStay keeps this thread on one processor core, thread after thread on the
// next one, until the returned function is called. DiskSpd does the same: a
// thread that moves from core to core answers a quick drive later. Without
// the right to do it the thread simply stays free.
func sdStay(thread int) (back func()) {
	var mine, all uintptr
	ok, _, _ := sdOwnCores.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&mine)), uintptr(unsafe.Pointer(&all)))
	var cores []uintptr
	for bit := uintptr(1); bit != 0; bit <<= 1 {
		if mine&bit != 0 {
			cores = append(cores, bit)
		}
	}
	if ok == 0 || len(cores) == 0 {
		return func() {}
	}
	self := uintptr(windows.CurrentThread())
	was, _, _ := sdStayOn.Call(self, cores[thread%len(cores)])
	return func() {
		if was != 0 {
			sdStayOn.Call(self, was)
		}
	}
}

// run measures one run.
func (l *sdLoad) run(j sdJobOf) (sdRun, *sdWaits, error) {
	threads := make([]*sdThread, j.test.Threads)
	// A thread that waits for the drive keeps its place in the Go scheduler
	// for a while, so there has to be one for each and for the window.
	if want := runtime.NumCPU() + j.test.Threads; runtime.GOMAXPROCS(0) < want {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(want))
	}
	var ready, done sync.WaitGroup
	begin := make(chan struct{})
	var start, end, wrote atomic.Int64
	clock := newSdClock()
	l.live.Store(0)
	for i := range threads {
		i, t := i, &sdThread{}
		threads[i] = t
		ready.Add(1)
		done.Add(1)
		go func() {
			defer done.Done()
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			defer sdStay(i)()
			w, err := l.prepare(j, i)
			if err == nil && j.one() {
				self := windows.CurrentProcess()
				err = windows.DuplicateHandle(self, windows.CurrentThread(), self, &t.handle, 0, false, windows.DUPLICATE_SAME_ACCESS)
			}
			ready.Done()
			<-begin
			if err == nil {
				if j.one() {
					err = w.workOne(l, j, t, &start, &end, &wrote)
				} else {
					err = w.work(l, j, t, &start, &end, &wrote)
				}
			}
			if w != nil {
				w.close()
			}
			if t.err = err; err != nil {
				l.hold(&end, clock.now())
			}
		}()
	}
	ready.Wait()
	over := make(chan struct{})
	defer close(over)
	if j.one() {
		go l.watch(threads, over)
	}
	now := clock.now() + 2e6 // all threads begin at this moment
	l.heard.Store(now)
	start.Store(now)
	last := int64(1<<63 - 1)
	if j.seconds > 0 {
		last = now + int64(j.seconds*1e9)
	}
	end.Store(last)
	close(begin)
	done.Wait()
	all, r := &sdWaits{}, sdRun{}
	for _, t := range threads {
		if t.err != nil {
			return r, all, t.err
		}
		all.join(&t.waits)
		r.Bytes, r.Count = r.Bytes+t.bytes, r.Count+t.count
		if t.cpu > r.CPU {
			r.CPU = t.cpu
		}
	}
	to := end.Load()
	if j.seconds <= 0 {
		to = l.heard.Load()
	}
	r.Early = to < last
	if r.Time = float64(to-now) / 1e9; r.Time > 0 {
		r.CPU = r.CPU / r.Time
	}
	if all.seen > 0 {
		r.Avg, r.P99, r.Max = all.sum/float64(all.seen)/1e6, float64(all.within(0.99))/1e6, float64(all.max)/1e6
	}
	return r, all, nil
}

// hold ends the run at this moment, unless it ended before.
func (l *sdLoad) hold(end *atomic.Int64, now int64) {
	for {
		was := end.Load()
		if was <= now || end.CompareAndSwap(was, now) {
			return
		}
	}
}

type sdWorker struct {
	file    windows.Handle
	port    windows.Handle
	room    uintptr
	slots   []sdSlot
	entries []sdEntry
	dice    sdDice
	pos     int64
	blocks  int64
}

func (l *sdLoad) prepare(j sdJobOf, number int) (*sdWorker, error) {
	w := &sdWorker{slots: make([]sdSlot, j.test.Queue), entries: make([]sdEntry, j.test.Queue), blocks: l.size / j.test.Block}
	var seed [8]byte
	_, _ = rand.Read(seed[:])
	w.dice = sdDice(*(*uint64)(unsafe.Pointer(&seed)) | 1)
	w.pos = w.blocks / int64(j.test.Threads) * int64(number)
	var err error
	flags := uint32(sdAsync)
	if j.one() {
		flags = 0
	}
	if w.file, err = l.open(j.way != sdRead, flags); err != nil {
		return nil, err
	}
	if !j.one() {
		if w.port, err = windows.CreateIoCompletionPort(w.file, 0, 0, 1); err != nil {
			windows.CloseHandle(w.file)
			return nil, err
		}
	}
	room := uintptr(j.test.Block) * uintptr(j.test.Queue)
	if w.room, err = windows.VirtualAlloc(0, room, windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE); err != nil {
		w.close()
		return nil, err
	}
	for at := uintptr(0); at < room; at += 4096 {
		*(*byte)(spPtr(w.room + at)) = 1 // Windows hands out memory at its first use
	}
	for i := range w.slots {
		w.slots[i].buf = w.room + uintptr(i)*uintptr(j.test.Block)
	}
	return w, nil
}

func (w *sdWorker) close() {
	windows.CloseHandle(w.file)
	if w.port != 0 {
		windows.CloseHandle(w.port)
	}
	if w.room != 0 {
		_ = windows.VirtualFree(w.room, 0, windows.MEM_RELEASE)
	}
}

func sdThreadCPU(b *[4]windows.Filetime) float64 {
	const current = ^uintptr(1) // GetCurrentThread
	sdThreadTimes.Call(current, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&b[1])), uintptr(unsafe.Pointer(&b[2])), uintptr(unsafe.Pointer(&b[3])))
	of := func(f windows.Filetime) float64 { return float64(int64(f.HighDateTime)<<32|int64(f.LowDateTime)) / 1e7 }
	return of(b[2]) + of(b[3])
}

// choose fills in the next request: where, and whether it writes. It gives the
// function to call and the memory to use.
func (w *sdWorker) choose(l *sdLoad, j *sdJobOf, s *sdSlot) (do, buf uintptr) {
	n := w.pos
	if j.test.Random {
		n = w.dice.below(w.blocks)
	} else if w.pos++; w.pos >= w.blocks && j.seconds > 0 {
		w.pos = 0
	}
	s.at = n * j.test.Block
	if l.place != nil {
		s.at = l.place[s.at/sdPieceLen] + s.at%sdPieceLen
	}
	s.over = windows.Overlapped{Offset: uint32(s.at), OffsetHigh: uint32(s.at >> 32)}
	s.write = j.way == sdWrite || j.way == sdMix && w.dice.below(100) < sdMixWrites
	if s.write {
		return sdWriteFile.Addr(), l.pool + uintptr(w.dice.below((sdPool-j.test.Block)/4096+1)*4096)
	}
	return sdReadFile.Addr(), s.buf
}

// workOne asks, waits for the answer, and asks again.
func (w *sdWorker) workOne(l *sdLoad, j sdJobOf, t *sdThread, start, end, wrote *atomic.Int64) error {
	clock, got, s := newSdClock(), new(uint32), &w.slots[0]
	begin := start.Load()
	least := begin + int64(j.least*1e9)
	for clock.now() < begin {
	}
	times := &[4]windows.Filetime{}
	cpu := sdThreadCPU(times)
	defer func() { t.cpu = sdThreadCPU(times) - cpu }()
	now, block := clock.now(), j.test.Block
	for now < end.Load() {
		do, buf := w.choose(l, &j, s)
		ok, _, e := syscall.Syscall6(do, 5, uintptr(w.file), buf, uintptr(block), uintptr(unsafe.Pointer(got)), uintptr(unsafe.Pointer(&s.over)), 0)
		then := now
		now = clock.now()
		if l.stop.Load() {
			l.hold(end, now)
			return nil
		}
		if ok == 0 || int64(*got) != block {
			return fmt.Errorf("The drive could not answer a request: %w", e)
		}
		l.heard.Store(now)
		if now > end.Load() {
			if waited := now - then; waited > t.waits.max {
				t.waits.max = waited // it was on its way when the time was over
			}
			return nil
		}
		t.bytes += block
		t.count++
		t.waits.add(now - then)
		l.live.Add(block)
		if s.write && j.most > 0 && wrote.Add(block) >= j.most && now >= least {
			l.hold(end, now)
		}
	}
	return nil
}

func (w *sdWorker) work(l *sdLoad, j sdJobOf, t *sdThread, start, end, wrote *atomic.Int64) error {
	clock := newSdClock()
	begin := start.Load()
	least := begin + int64(j.least*1e9)
	for clock.now() < begin {
	}
	times := &[4]windows.Filetime{}
	cpu := sdThreadCPU(times)
	answers := sdAnswers.Addr()
	block, once := j.test.Block, j.seconds <= 0
	waiting, fails, canceled := 0, 0, false
	issue := func(s *sdSlot, now int64) error {
		if once && w.pos >= w.blocks {
			return nil
		}
		do, buf := w.choose(l, &j, s)
		s.start = now
		ok, _, e := syscall.Syscall6(do, 5, uintptr(w.file), buf, uintptr(block), 0, uintptr(unsafe.Pointer(&s.over)), 0)
		if ok == 0 && e != sdPending {
			if once && j.seen != nil {
				fails++
				j.seen(s.at, block, float64(clock.now()-begin)/1e9, float64(clock.now()-now)/1e6, true)
				if fails < sdMostFails && e != windows.ERROR_NOT_READY && e != windows.ERROR_DEV_NOT_EXIST && e != windows.ERROR_NO_SUCH_DEVICE {
					return errSdNext
				}
			}
			return fmt.Errorf("The drive refused a request: %w", e)
		}
		waiting++
		return nil
	}
	var broken error
	next := func(s *sdSlot, now int64) {
		for broken == nil {
			err := issue(s, now)
			if err == nil {
				return
			}
			if err != errSdNext {
				broken = err
				l.hold(end, now)
			}
		}
	}
	for i := range w.slots {
		next(&w.slots[i], clock.now())
	}
	first := uintptr(unsafe.Pointer(&w.slots[0]))
	removed := new(uint32)
	for waiting > 0 {
		ok, _, e := syscall.Syscall6(answers, 6, uintptr(w.port), uintptr(unsafe.Pointer(&w.entries[0])), uintptr(len(w.entries)), uintptr(unsafe.Pointer(removed)), 200, 0)
		now := clock.now()
		if l.stop.Load() {
			l.hold(end, now)
			if !canceled {
				canceled = true
				_ = windows.CancelIoEx(w.file, nil)
			}
		}
		if ok == 0 {
			if e != syscall.Errno(windows.WAIT_TIMEOUT) {
				w.room = 0 // the drive may still write there
				return fmt.Errorf("Windows did not hand over the answers: %w", e)
			}
			continue
		}
		l.heard.Store(now)
		until, bytes, put := end.Load(), int64(0), int64(0)
		for i := 0; i < int(*removed); i++ {
			s := &w.slots[(w.entries[i].over-first)/unsafe.Sizeof(sdSlot{})]
			waiting--
			waited := now - s.start
			failed := uint32(s.over.Internal)>>30 == 3 || int64(w.entries[i].bytes) != block
			if failed && !l.stop.Load() {
				fails++
				if !once || j.seen == nil || fails >= sdMostFails {
					if broken == nil {
						broken = fmt.Errorf("The drive could not answer a request: %w", windows.NTStatus(uint32(s.over.Internal)))
						l.hold(end, now)
					}
				}
			} else if !failed {
				fails = 0
			}
			if j.seen != nil && !l.stop.Load() {
				j.seen(s.at, block, float64(now-begin)/1e9, float64(waited)/1e6, failed)
			}
			if now <= until && !failed {
				bytes += block
				t.count++
				t.waits.add(waited)
				if s.write {
					put += block
				}
			} else if waited > t.waits.max && !failed {
				t.waits.max = waited // it was on its way when the time was over
			}
		}
		t.bytes += bytes
		l.live.Add(bytes)
		if put > 0 && j.most > 0 && wrote.Add(put) >= j.most && now >= least {
			l.hold(end, now)
		}
		if now >= end.Load() || broken != nil {
			continue
		}
		for i := 0; i < int(*removed); i++ {
			next(&w.slots[(w.entries[i].over-first)/unsafe.Sizeof(sdSlot{})], now)
		}
	}
	t.cpu = sdThreadCPU(times) - cpu
	runtime.KeepAlive(w)
	return broken
}

var errSdNext = errors.New("the next place")
