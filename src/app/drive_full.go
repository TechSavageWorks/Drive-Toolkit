//go:build drivetoolkit

package main

// The full test (rule 1006): fills the free space of a drive with numbered
// data, reads all of it back, and says how much the drive really keeps and
// where it is damaged. drive_full_windows.go reaches the drive; everything
// that decides is here, so that tests run it on drives that lie.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"regexp"
	"strings"
	"sync"
	"time"
	"unsafe"
)

const (
	fdFolder   = "Drive Toolkit full test "
	fdBlock    = 512
	fdPiece    = 4 * growMiB
	fdSmall    = 256 << 10 // what is asked for again after a piece could not be read
	fdFileMost = growGiB   // FAT32 cannot hold 4 GB
	fdParts    = 240       // of the map
	fdMostList = 200
	fdGiveUp   = 8 // files, or pieces, that fail one after the other
	fdLeast    = 64 * growMiB
)

// fdSizes are the amounts to choose from; 0 is all the free space.
var fdSizes = []int64{0, growGiB, 8 * growGiB, 32 * growGiB, 128 * growGiB}

// What became of a piece of the test, from the best to the worst.
const (
	fdNothing = iota // not written yet
	fdWritten
	fdGood
	fdBits   // a few bits differ
	fdLost   // nothing of what was written is there
	fdOther  // it holds what was written to another place
	fdUnread // the drive could not read it
	fdUnwritten
	fdKinds
)

var fdNames = [fdKinds]string{"Not tested", "Written", "Good", "Slightly changed", "Not kept", "Overwritten by other data", "Could not be read", "Could not be written"}

var (
	errFdFull = errors.New("the drive is full")
	errFdGone = errors.New("The drive is no longer connected.")
)

// fdDrive makes the files of the test. Make answers errFdFull when there is
// no room for one of this size.
type fdDrive interface {
	Make(number int, size int64) (fdFile, error)
}

type fdFile interface {
	Write(at int64, b []byte) error
	Read(at int64, b []byte) error
	Flush() error
}

type fdSpan struct {
	From int64 `json:"from"` // counted from the beginning of the test
	To   int64 `json:"to"`
	Kind int   `json:"kind"`
}

type fdResult struct {
	Of        int64          `json:"of"`   // bytes to test
	Size      int64          `json:"size"` // what the volume says it holds
	Used      int64          `json:"used"` // and what was in use before
	Part      bool           `json:"part"` // only a part of the free space was asked for
	Wrote     int64          `json:"wrote"`
	Read      int64          `json:"read"`  // bytes looked at again, also those that could not be read
	Kinds     [fdKinds]int64 `json:"kinds"` // bytes of each kind
	WriteTime float64        `json:"writeTime"`
	ReadTime  float64        `json:"readTime"`
	Map       []int          `json:"map"` // the worst of each part
	Bad       []fdSpan       `json:"bad"`
	Spans     int            `json:"spans"` // also of those not kept in the list
	GaveUp    string         `json:"gaveUp,omitempty"`
	last      fdSpan         // the bad place found last
}

func (r *fdResult) copy() *fdResult {
	c := *r
	c.Map, c.Bad = append([]int(nil), r.Map...), append([]fdSpan(nil), r.Bad...)
	return &c
}

func (r *fdResult) bad() int64 {
	n := int64(0)
	for k := fdBits; k < fdKinds; k++ {
		n += r.Kinds[k]
	}
	return n
}

// mark says what became of a stretch of the test.
func (r *fdResult) mark(from, to int64, kind int) {
	if to <= from {
		return
	}
	if r.Of > 0 && len(r.Map) == fdParts {
		for i := from * fdParts / r.Of; i <= (to-1)*fdParts/r.Of && i < fdParts; i++ {
			if r.Map[i] < kind {
				r.Map[i] = kind
			}
		}
	}
	if kind < fdGood {
		return
	}
	if r.Kinds[kind] += to - from; kind < fdBits {
		return
	}
	if r.last.Kind == kind && r.last.To == from && r.Spans > 0 {
		if r.last.To = to; r.Spans == len(r.Bad) {
			r.Bad[len(r.Bad)-1].To = to
		}
		return
	}
	r.last = fdSpan{from, to, kind}
	if r.Spans++; len(r.Bad) < fdMostList {
		r.Bad = append(r.Bad, r.last)
	}
}

// complete says that everything that was to be tested was.
func (r *fdResult) complete() bool { return r.Read > 0 && r.Read+r.Kinds[fdUnwritten] >= r.Of }

// real is how much the drive keeps: what it says, without what did not come
// back. A drive that wraps around keeps exactly one block in each of its real
// places, so this is right for it too.
func (r *fdResult) real() int64 {
	if n := r.Size - r.Kinds[fdLost] - r.Kinds[fdOther] - r.Kinds[fdUnread] - r.Kinds[fdUnwritten]; n > 0 {
		return n
	}
	return 0
}

func (r *fdResult) verdict() (level int, title, text string) {
	k := r.Kinds
	says := fmt.Sprintf("It says %s, but only about %s keeps what is written to it.", fdSay(r.Size), fdSay(r.real()))
	if r.Part || !r.complete() {
		says = fmt.Sprintf("%s of the %s looked at did not come back.", fdSay(k[fdLost]+k[fdOther]), fdSay(r.Read))
	}
	broken := k[fdUnread] + k[fdUnwritten]
	switch {
	case k[fdOther] >= growMiB:
		return sdSlow, "This drive holds less than it says",
			says + " Newer files overwrite older ones without a warning. Do not use it for anything you want to keep, and send it back if you can."
	case k[fdLost] >= growMiB:
		return sdSlow, "Part of this drive does not keep data",
			says + " Either it holds less than it says, or it is broken. Do not use it for anything you want to keep, and send it back if you can."
	case broken > 0:
		what := "read back"
		if k[fdUnread] == 0 {
			what = "written"
		} else if k[fdUnwritten] > 0 {
			what = "written or read back"
		}
		return sdSlow, "The drive is damaged",
			fmt.Sprintf("%s could not be %s. Save the files you cannot lose somewhere else first, then replace the drive.", fdSay(broken), what)
	case r.bad() > 0:
		return sdSlow, "Some data came back changed",
			fmt.Sprintf("%s differed from what was written. That points to the connection rather than the drive: try another cable, port or USB hub and test again. If it happens on every drive, the memory of this computer can be the cause.", fdSay(r.bad()))
	case r.Read == 0:
		return sdCannotSay, "", ""
	case !r.complete():
		return sdGood, "No errors so far", fmt.Sprintf("%s of %s were read back as they were written.", fdSay(r.Read), fdSay(r.Of))
	case r.Part:
		return sdGood, fmt.Sprintf("No errors in the %s that were tested", fdSay(r.Read)),
			"The rest of the drive was not tested, so this does not prove its size. Choose all the free space for that."
	}
	text = fmt.Sprintf("%s were written and came back without an error.", fdSay(r.Read))
	if r.Used > r.Size/20 {
		text += fmt.Sprintf(" The %s that were in use already were not tested.", fdSay(r.Used))
	} else {
		text += fmt.Sprintf(" It really holds the %s it says.", fdSay(r.Size))
	}
	return sdGood, "The drive keeps everything written to it", text
}

func fdSay(n int64) string {
	switch {
	case n <= 0:
		return "0 MB"
	case n >= growGiB:
		return vmFormatBytes(n)
	case n >= growMiB:
		return fmt.Sprintf("%d MB", n/growMiB)
	case n >= 1024:
		return fmt.Sprintf("%d KB", n/1024)
	}
	return fmt.Sprintf("%d bytes", n)
}

func (r *fdResult) speeds() (write, read float64) {
	if r.WriteTime > 0 {
		write = float64(r.Wrote) / r.WriteTime / 1e6
	}
	if r.ReadTime > 0 {
		read = float64(r.Read) / r.ReadTime / 1e6
	}
	return write, read
}

// fdPlace is where in the test something is.
func fdPlace(n int64) string {
	if n < growGiB {
		return fmt.Sprintf("%.1f MB", float64(n)/float64(growMiB))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/float64(growGiB))
}

func (s fdSpan) row() []string {
	return []string{fdNames[s.Kind], fdPlace(s.From) + " to " + fdPlace(s.To), fdSay(s.To - s.From)}
}

func (r *fdResult) lines() []string {
	_, title, text := r.verdict()
	write, read := r.speeds()
	out := []string{title + ". " + text, "",
		fmt.Sprintf("Size        %s, of which %s were in use before", fdSay(r.Size), fdSay(r.Used)),
		fmt.Sprintf("Written     %s of %s at %s MB/s", fdSay(r.Wrote), fdSay(r.Of), sdNumber(write)),
		fmt.Sprintf("Read back   %s at %s MB/s", fdSay(r.Read), sdNumber(read))}
	for k := fdGood; k < fdKinds; k++ {
		if r.Kinds[k] > 0 {
			out = append(out, fmt.Sprintf("  %-26s %s", fdNames[k], fdSay(r.Kinds[k])))
		}
	}
	if r.GaveUp != "" {
		out = append(out, r.GaveUp)
	}
	if len(r.Bad) > 0 {
		out = append(out, "", "Places, counted from the beginning of the test:")
		for _, s := range r.Bad {
			out = append(out, "  "+strings.Join(s.row(), ": "))
		}
		if r.Spans > len(r.Bad) {
			out = append(out, fmt.Sprintf("  and %s more", hpNumber(int64(r.Spans-len(r.Bad)))))
		}
	}
	return out
}

// fdFill writes the content of the blocks from this number on: the number,
// the mark of this run, and data that follows from both.
func fdFill(b []byte, seed uint64, block int64) {
	for ; len(b) >= fdBlock; b, block = b[fdBlock:], block+1 {
		binary.LittleEndian.PutUint64(b, uint64(block))
		binary.LittleEndian.PutUint64(b[8:], seed)
		x := (seed ^ uint64(block)*0x9E3779B97F4A7C15) | 1
		x ^= x >> 29
		for at := 16; at < fdBlock; at += 8 {
			x ^= x << 13
			x ^= x >> 7
			x ^= x << 17
			binary.LittleEndian.PutUint64(b[at:], x)
		}
	}
}

// fdJudge says what one block holds instead of want.
func fdJudge(got, want []byte, seed uint64, most int64) int {
	if bytes.Equal(got, want) {
		return fdGood
	}
	number := int64(binary.LittleEndian.Uint64(got))
	if binary.LittleEndian.Uint64(got[8:]) == seed && number >= 0 && number < most {
		var other [fdBlock]byte
		if fdFill(other[:], seed, number); bytes.Equal(got, other[:]) {
			return fdOther
		}
	}
	differ := 0
	for at := 0; at < fdBlock; at += 8 {
		differ += bits.OnesCount64(binary.LittleEndian.Uint64(got[at:]) ^ binary.LittleEndian.Uint64(want[at:]))
	}
	if differ <= 64 { // of 4096; any other content differs in about half of them
		return fdBits
	}
	return fdLost
}

// fdCompare lists what a piece holds, with places counted from its beginning.
func fdCompare(got, want []byte, seed uint64, block, most int64) []fdSpan {
	fdFill(want[:len(got)], seed, block)
	if bytes.Equal(got, want[:len(got)]) {
		return []fdSpan{{0, int64(len(got)), fdGood}}
	}
	var out []fdSpan
	for at := 0; at < len(got); at += fdBlock {
		kind := fdJudge(got[at:at+fdBlock], want[at:at+fdBlock], seed, most)
		if n := len(out); n > 0 && out[n-1].Kind == kind {
			out[n-1].To += fdBlock
		} else {
			out = append(out, fdSpan{int64(at), int64(at) + fdBlock, kind})
		}
	}
	return out
}

// fdMemory is room that a drive can read into without Windows' cache: it
// begins at a whole page.
func fdMemory(n int64) []byte {
	b := make([]byte, n+4096)
	skip := (4096 - uintptr(unsafe.Pointer(&b[0]))%4096) % 4096
	return b[skip : int64(skip)+n]
}

type fdRun struct {
	drive   fdDrive
	seed    uint64
	stopped func() bool
	// change runs f while nobody looks at the result.
	change func(f func(*fdResult))
	log    mvLog
	each   func() // after every file
	now    func() time.Time
}

type fdPart struct {
	file fdFile
	from int64 // the place of its first byte in the test
	size int64 // what was written of it
}

// do fills and reads back. A drive that fails is a result, not an error.
func (t *fdRun) do(of int64) error {
	files, err := t.fill(of)
	if err != nil {
		return err
	}
	return t.check(files, of)
}

func (t *fdRun) fill(of int64) ([]fdPart, error) {
	var files []fdPart
	now, next := fdMemory(fdPiece), fdMemory(fdPiece)
	begun := t.now()
	fails, most, at := 0, int64(fdFileMost), int64(0)
	for number := 1; at < of; number++ {
		size := of - at
		if size > most {
			size = most
		}
		file, err := t.drive.Make(number, size)
		if t.stopped() {
			return nil, context.Canceled
		}
		if errors.Is(err, errFdFull) {
			// Something else took room meanwhile, or the drive's own lists did.
			if most = size / 2 / growMiB * growMiB; most < growMiB {
				break
			}
			continue
		}
		if errors.Is(err, errFdGone) {
			return nil, err
		}
		if err != nil && len(files) == 0 {
			return nil, err
		}
		wrote := int64(0)
		if err == nil {
			fdFill(now[:fdLess(fdPiece, size)], t.seed, at/fdBlock)
			for wrote < size && err == nil {
				n := fdLess(fdPiece, size-wrote)
				after := fdLess(fdPiece, size-wrote-n)
				var made sync.WaitGroup
				made.Add(1)
				go func(from int64) { defer made.Done(); fdFill(next[:after], t.seed, from/fdBlock) }(at + wrote + n)
				err = file.Write(wrote, now[:n])
				made.Wait()
				now, next = next, now
				if t.stopped() {
					return nil, context.Canceled
				}
				if err == nil {
					from := at + wrote
					wrote += n
					t.change(func(r *fdResult) {
						r.Wrote += n
						r.WriteTime = t.now().Sub(begun).Seconds()
						r.mark(from, from+n, fdWritten)
					})
				}
			}
			if e := file.Flush(); err == nil {
				err = e
			}
			if t.stopped() {
				return nil, context.Canceled
			}
			if wrote > 0 {
				files = append(files, fdPart{file, at, wrote})
			}
		}
		full := errors.Is(err, errFdFull)
		switch {
		case errors.Is(err, errFdGone):
			return nil, err
		case full:
			of = at + wrote
		case err != nil:
			// The file stays where it is, so that the next one gets another
			// place on the drive.
			t.log("File %d could not be written after %s: %v", number, fdPlace(at+wrote), err)
			from, to := at+wrote, at+size
			t.change(func(r *fdResult) { r.mark(from, to, fdUnwritten) })
			if fails++; fails == fdGiveUp {
				if to < of {
					t.change(func(r *fdResult) { r.mark(to, of, fdUnwritten) })
				}
				t.change(func(r *fdResult) { r.GaveUp = "The drive stopped taking data, so the rest was not written." })
				of = to
			}
		default:
			fails = 0
		}
		at += size
		t.each()
	}
	if at < of {
		of = at
	}
	t.change(func(r *fdResult) {
		if r.GaveUp == "" && of < r.Of { // the drive was full a little earlier
			r.Of = of
			r.Map = make([]int, fdParts)
			for _, f := range files {
				r.mark(f.from, f.from+f.size, fdWritten)
			}
			for _, b := range r.Bad {
				for i := b.From * fdParts / of; i <= (b.To-1)*fdParts/of && i < fdParts; i++ {
					r.Map[i] = b.Kind
				}
			}
		}
	})
	if len(files) == 0 {
		return nil, errors.New("Nothing could be written to this drive.")
	}
	return files, nil
}

func fdLess(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func (t *fdRun) check(files []fdPart, of int64) error {
	now, next, want := fdMemory(fdPiece), fdMemory(fdPiece), make([]byte, fdPiece)
	begun, fails := t.now(), 0
	look := func(b []byte, at int64) []fdSpan { return fdCompare(b, want, t.seed, at/fdBlock, of/fdBlock) }
	keep := func(from, n int64, found []fdSpan) {
		t.change(func(r *fdResult) {
			r.Read += n
			r.ReadTime = t.now().Sub(begun).Seconds()
			for _, s := range found {
				r.mark(from+s.From, from+s.To, s.Kind)
			}
		})
	}
	for _, f := range files {
		// While one piece is compared the next one is read.
		var found chan []fdSpan
		var last, lastSize int64
		done := func() {
			if found != nil {
				keep(last, lastSize, <-found)
				found = nil
			}
		}
		for at := int64(0); at < f.size; at += fdPiece {
			n := fdLess(fdPiece, f.size-at)
			err := f.file.Read(at, now[:n])
			done()
			if t.stopped() {
				return context.Canceled
			}
			if errors.Is(err, errFdGone) {
				return err
			}
			if err == nil {
				fails = 0
				c, b, from := make(chan []fdSpan, 1), now[:n], f.from+at
				found, last, lastSize = c, from, n
				go func() { c <- look(b, from) }()
				now, next = next, now
				continue
			}
			t.log("%s after the beginning could not be read: %v", fdPlace(f.from+at), err)
			good := false
			for small := int64(0); small < n; small += fdSmall {
				m := fdLess(fdSmall, n-small)
				from := f.from + at + small
				err := f.file.Read(at+small, now[:m])
				if t.stopped() {
					return context.Canceled
				}
				if errors.Is(err, errFdGone) {
					return err
				}
				if err != nil {
					keep(from, m, []fdSpan{{0, m, fdUnread}})
					continue
				}
				good = true
				keep(from, m, look(now[:m], from))
			}
			if fails++; good {
				fails = 0
			}
			if fails == fdGiveUp {
				t.change(func(r *fdResult) {
					r.GaveUp = "The drive stopped answering, so the rest was not read back."
				})
				return nil
			}
		}
		done()
		t.each()
	}
	return nil
}

var fdOurFolder = regexp.MustCompile(`^[A-Z]:\\` + fdFolder + `[0-9A-F]{8}$`)
var fdOurFile = regexp.MustCompile(`^[0-9]{5}\.test$`)

func fdFileName(number int) string { return fmt.Sprintf("%05d.test", number) }

// fdOurs says whether a folder is one of this test; nothing else is ever
// removed.
func fdOurs(folder string) bool { return fdOurFolder.MatchString(folder) }

// fdSpare is what stays free. Windows needs room to work on its own drive.
func fdSpare(size int64, system bool) int64 {
	if !system {
		return 16 * growMiB
	}
	if size/10 > 10*growGiB {
		return size / 10
	}
	return 10 * growGiB
}

// fdPlan is how much is tested.
func fdPlan(size, free, part int64, system bool) (int64, error) {
	of := (free - fdSpare(size, system)) / growMiB * growMiB
	if part > 0 && part < of {
		of = part
	}
	if of < fdLeast {
		if system {
			return 0, fmt.Errorf("Windows runs from this drive, so the test leaves %s free. There is not enough free room to test.", fdSay(fdSpare(size, system)))
		}
		return 0, errors.New("There is not enough free room on this drive to test. Move some files away first.")
	}
	return of, nil
}

// fdRecord adds a folder to the list of those to remove, or takes it away.
func fdRecord(old, folder string, add bool) string {
	var out []string
	for _, line := range strings.Split(old, "\n") {
		if line = strings.TrimSpace(line); line != "" && line != folder && fdOurs(line) {
			out = append(out, line)
		}
	}
	if add {
		out = append(out, folder)
	}
	return strings.Join(out, "\n")
}

func fdJoin(folder string, number int) string {
	return folder + `\` + fdFileName(number)
}

// fdPace says how fast it goes now and how long it will still take.
type fdPace struct {
	at   time.Time
	done int64
}

func (p *fdPace) show(s *sdStatus, now time.Time) {
	r := s.Result.Full
	done, all := r.Wrote+r.Read, 2*r.Of
	reading := r.Read > 0
	if reading {
		s.Doing = "Reading back"
		done, all = r.Of+r.Read+r.Kinds[fdUnwritten], 2*r.Of
	}
	if s.Part = float64(done) / float64(all); s.Part > 1 {
		s.Part = 1
	}
	took := now.Sub(p.at).Seconds()
	if done < p.done {
		p.at, p.done = now, done
	} else if took >= 2 {
		s.Speed = float64(done-p.done) / took / 1e6
		p.at, p.done = now, done
	}
	write, read := r.speeds()
	if !reading {
		read = write // nobody knows yet; most drives read faster
	}
	if read > 0 && write > 0 {
		left := float64(r.Of-r.Read) / read
		if !reading {
			left += float64(r.Of-r.Wrote) / write
		}
		s.Left = time.Duration(left / 1e6 * float64(time.Second))
	}
}
