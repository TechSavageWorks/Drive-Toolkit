//go:build drivetoolkit

package main

// Lists and reads the files of a partition that was found (rule 1019), without
// Windows' help and without writing to its drive.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"
)

// lpVolume is an opened lost partition.
type lpVolume struct {
	x    *spIndex
	copy func(ctx context.Context, id int32, w io.Writer) error
}

// lpWhen turns a FAT date and time, which are local, into Unix time.
func lpWhen(v uint32) uint32 {
	day, clock := v>>16, v&0xFFFF
	t := time.Date(1980+int(day>>9), time.Month(day>>5&15), int(day&31), int(clock>>11), int(clock>>5&63), int(clock&31)*2, 0, time.Local).Unix()
	if day>>5&15 == 0 || day&31 == 0 || t < 0 || t >= 1<<32 {
		return 0
	}
	return uint32(t)
}

func lpOpen(ctx context.Context, d lpDisk, f lpFind, count func(files int64)) (*lpVolume, error) {
	part := lpPart{d, f.Offset}
	name := vmNonEmpty(f.Label, "Lost partition")
	switch f.Kind {
	case ptNTFS:
		return lpOpenNTFS(ctx, part, f, name, count)
	case ptFAT32, lpFAT16, lpExFAT:
		return lpOpenFAT(ctx, part, f, name, count)
	}
	return nil, errors.New("BitLocker protects this partition. Its files cannot be read here")
}

func lpOpenFAT(ctx context.Context, r io.ReaderAt, f lpFind, name string, count func(int64)) (*lpVolume, error) {
	t, ok := lpTable(r, f.Kind, f.boot)
	if !ok {
		return nil, errLost
	}
	x := newSpIndex(name)
	all := []lpEntry{{dir: true, first: t.root, bytes: -1}}
	been := map[uint32]bool{t.root: true}
	files := int64(0)
	for id := 0; id < len(all); id++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := all[id]
		if !e.dir {
			continue
		}
		b, err := t.folder(e.first, e.bytes, e.straight)
		if err == nil && id > 0 && f.Kind != lpExFAT && (len(b) < 64 || string(b[:11]) != ".          ") {
			err = errLost
		}
		if err != nil {
			if id == 0 {
				return nil, err
			}
			x.nodes[id].Flags |= spShut
			continue
		}
		for _, k := range t.entries(b) {
			flags, bytes := uint8(0), k.bytes
			if k.dir {
				if k.first != 0 && been[k.first] {
					continue // a folder is in one place only
				}
				been[k.first] = true
				if flags, bytes = spDir, 0; f.Kind != lpExFAT {
					k.bytes = -1
				}
			} else {
				files++
			}
			if len(all) >= spMaxRecords || len(k.name) > 1<<15 {
				return nil, errLost
			}
			x.add(int32(id), k.name, flags, bytes, k.when)
			all = append(all, k)
		}
		count(files)
	}
	x.arrange(true)
	return &lpVolume{x: x, copy: func(ctx context.Context, id int32, w io.Writer) error {
		e := all[id]
		runs, err := t.runs(e.first, e.bytes, e.straight)
		if err != nil {
			return err
		}
		return lpWrite(ctx, r, runs, e.valid, e.bytes, w)
	}}, nil
}

// lpWrite writes a file that lies in runs. What follows valid is zeros.
func lpWrite(ctx context.Context, r io.ReaderAt, runs []ntRun, valid, bytes int64, w io.Writer) error {
	buf := make([]byte, mvLeast(growMiB, bytes))
	for at := int64(0); at < bytes; {
		if err := ctx.Err(); err != nil {
			return err
		}
		b := buf[:mvLeast(int64(len(buf)), bytes-at)]
		if err := lpFill(r, runs, b, at, valid); err != nil {
			return err
		}
		if _, err := w.Write(b); err != nil {
			return lpDest{err}
		}
		at += int64(len(b))
	}
	return nil
}

// lpDest is a fault of the place that files are copied to.
type lpDest struct{ error }

func (e lpDest) Unwrap() error { return e.error }

// lpFill reads a stretch of a file. Holes and what follows valid are zeros.
func lpFill(r io.ReaderAt, runs []ntRun, b []byte, at, valid int64) error {
	for i := range b {
		b[i] = 0
	}
	if at >= valid {
		return nil
	}
	b = b[:mvLeast(int64(len(b)), valid-at)]
	for _, run := range lpSlice(runs, at, int64(len(b))) {
		if run.at >= 0 {
			if n, err := r.ReadAt(b[:run.bytes], run.at); int64(n) < run.bytes {
				return fmt.Errorf("The drive could not read a part of it: %w", vmFirstError(err, io.ErrUnexpectedEOF))
			}
		}
		b = b[run.bytes:]
	}
	if len(b) > 0 {
		return errLost
	}
	return nil
}

// lpSlice is the part of runs from one place on.
func lpSlice(runs []ntRun, at, bytes int64) (out []ntRun) {
	for _, run := range runs {
		if bytes == 0 {
			break
		}
		if at >= run.bytes {
			at -= run.bytes
			continue
		}
		if run.bytes = mvLeast(run.bytes-at, bytes); run.at >= 0 {
			run.at += at
		}
		out = append(out, run)
		bytes, at = bytes-run.bytes, 0
	}
	return out
}

// lpStream is a file's content as NTFS tells of it.
type lpStream struct {
	inside []byte
	runs   []ntRun
	bytes  int64
	valid  int64
	unit   int64 // of a compressed file, in bytes
	holes  bool
	secret bool
}

func lpOpenNTFS(ctx context.Context, r io.ReaderAt, f lpFind, name string, count func(int64)) (*lpVolume, error) {
	v, ok := lpNTFS(f.boot)
	if !ok {
		return nil, errLost
	}
	rec := make([]byte, v.Record)
	if _, err := r.ReadAt(rec, v.Table); err != nil {
		return nil, err
	}
	if !ntFix(rec) {
		return nil, errLost
	}
	ntEach(rec, func(kind uint32, a []byte) {
		if kind == 0x80 && a[8] != 0 && a[9] == 0 && len(a) >= 64 && binary.LittleEndian.Uint64(a[16:]) == 0 {
			v.Length = int64(binary.LittleEndian.Uint64(a[56:])) / v.Record * v.Record
		}
	})
	quit := &atomic.Bool{}
	ended := make(chan struct{})
	defer close(ended)
	go func() {
		select {
		case <-ctx.Done():
			quit.Store(true)
		case <-ended:
		}
	}()
	var files atomic.Int64
	x, err := ntScan(r, v, name+`\`, quit, func(_, n int64) { count(files.Add(n)) })
	if errors.Is(err, errSpaceStopped) {
		return nil, context.Canceled
	}
	if errors.Is(err, errNtfs) {
		err = errors.New("The list of its files was overwritten or is damaged")
	}
	if err != nil {
		return nil, err
	}
	table, err := ntTable(r, v)
	if err != nil {
		return nil, err
	}
	x.arrange(true)
	return &lpVolume{x: x, copy: func(ctx context.Context, id int32, w io.Writer) error {
		s, err := lpNTStream(r, v, table, int64(id))
		if err != nil {
			return err
		}
		if s.inside != nil {
			if _, err := w.Write(s.inside); err != nil {
				return lpDest{err}
			}
			return nil
		}
		if s.unit > 0 {
			return lpUnpack(ctx, r, s, w)
		}
		return lpWrite(ctx, r, s.runs, s.valid, s.bytes, w)
	}}, nil
}

// lpNTStream finds the content of a file through its record and the further
// records that a very scattered file needs.
func lpNTStream(r io.ReaderAt, v ntVolume, table []ntRun, id int64) (s lpStream, err error) {
	rec := make([]byte, v.Record)
	read := func(number int64) error {
		if err := ntRead(r, table, rec, number*v.Record); err != nil {
			return err
		}
		if !ntFix(rec) {
			return errLost
		}
		return nil
	}
	if err := read(id); err != nil {
		return s, err
	}
	list, err := ntListed(r, v, rec)
	if err != nil {
		return s, errLost
	}
	next, found, point := int64(0), false, uint32(0)
	take := func(kind uint32, a []byte) {
		if kind == 0xC0 {
			if c := ntInside(a); len(c) >= 4 {
				point = binary.LittleEndian.Uint32(c)
			}
		}
		if kind != 0x80 || a[9] != 0 {
			return
		}
		how := binary.LittleEndian.Uint16(a[12:])
		s.secret = s.secret || how&0x4000 != 0
		if a[8] == 0 {
			s.inside, found = append([]byte{}, ntInside(a)...), true
			return
		}
		at := int(binary.LittleEndian.Uint16(a[32:]))
		if len(a) < 64 || at > len(a) || int64(binary.LittleEndian.Uint64(a[16:])) != next {
			err = errLost
			return
		}
		if next == 0 {
			found, s.holes = true, how&0x8000 != 0
			s.bytes, s.valid = int64(binary.LittleEndian.Uint64(a[48:])), int64(binary.LittleEndian.Uint64(a[56:]))
			if how&0xFF != 0 && a[34] > 0 && a[34] < 16 {
				s.unit = v.Cluster << a[34]
			}
		}
		runs, rerr := ntRuns(a[at:], v.Cluster)
		if rerr != nil {
			err = errLost
			return
		}
		for _, run := range runs {
			next += run.bytes / v.Cluster
		}
		s.runs = append(s.runs, runs...)
	}
	ntEach(rec, take)
	done := map[int64]bool{id: true}
	for _, number := range list {
		if done[number] || err != nil {
			continue
		}
		done[number] = true
		if err := read(number); err != nil {
			return s, err
		}
		ntEach(rec, take)
	}
	switch {
	case err != nil:
		return s, err
	case s.secret:
		return s, errors.New("It is encrypted (EFS)")
	case point == 0x80000017 && s.holes:
		return s, errors.New("Windows packed it in a way that cannot be read here (CompactOS)")
	case point == 0x80000013:
		return s, errors.New("Its content is in the drive's data deduplication store")
	case point&0xFFFF0FFF == 0x9000001A && s.holes:
		return s, errors.New("Its content is only in the cloud")
	case point == 0xA0000003 || point == 0xA000000C:
		return s, errors.New("It is a link")
	case !found:
		return s, errors.New("It has no content")
	case s.bytes < 0 || s.valid < 0:
		return s, errLost
	}
	s.valid = mvLeast(s.valid, s.bytes)
	return s, nil
}

// lpUnpack writes a compressed file. NTFS packs it in units of 16 clusters; a
// unit that takes less room than its content is packed.
func lpUnpack(ctx context.Context, r io.ReaderAt, s lpStream, w io.Writer) error {
	buf := make([]byte, s.unit)
	for at := int64(0); at < s.bytes; at += s.unit {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := mvLeast(s.unit, s.bytes-at)
		out := buf[:n]
		runs := lpSlice(s.runs, at, s.unit)
		room, whole := int64(0), int64(0)
		for _, run := range runs {
			if whole += run.bytes; run.at >= 0 {
				room += run.bytes
			}
		}
		switch {
		case at >= s.valid || room == 0 && whole > 0:
			for i := range out {
				out[i] = 0
			}
		case room == s.unit:
			if err := lpFill(r, runs, out, 0, s.valid-at); err != nil {
				return err
			}
		default:
			packed := make([]byte, 0, room)
			for _, run := range runs {
				if run.at < 0 {
					continue
				}
				b := make([]byte, run.bytes)
				if err := lpFill(r, []ntRun{run}, b, 0, run.bytes); err != nil {
					return err
				}
				packed = append(packed, b...)
			}
			plain, ok := lpLZNT1(packed, int(s.unit))
			if !ok {
				return errLost
			}
			copy(out, plain)
			for i := s.valid - at; i < n; i++ {
				out[i] = 0
			}
		}
		if _, err := w.Write(out); err != nil {
			return lpDest{err}
		}
	}
	return nil
}

// lpLZNT1 unpacks what NTFS packed, after Microsoft's published description
// ([MS-XCA] 2.5). The result always has the full size.
func lpLZNT1(in []byte, size int) ([]byte, bool) {
	out := make([]byte, 0, size)
	for len(in) >= 2 && len(out) < size {
		head := int(binary.LittleEndian.Uint16(in))
		if head == 0 {
			break
		}
		n := head&0xFFF + 1
		if in = in[2:]; n > len(in) {
			return nil, false
		}
		chunk := in[:n]
		in = in[n:]
		from := len(out)
		if head&0x8000 == 0 {
			out = append(out, chunk...)
		}
		for head&0x8000 != 0 && len(chunk) > 0 {
			flags := chunk[0]
			chunk = chunk[1:]
			for bit := 0; bit < 8 && len(chunk) > 0; bit++ {
				if flags>>bit&1 == 0 {
					out, chunk = append(out, chunk[0]), chunk[1:]
					continue
				}
				at := len(out) - from
				if len(chunk) < 2 || at == 0 {
					return nil, false
				}
				word := int(binary.LittleEndian.Uint16(chunk))
				chunk = chunk[2:]
				bits := 12 // of the length; more for the distance as the chunk grows
				for i := at - 1; i >= 16; i >>= 1 {
					bits--
				}
				long, back := word&(1<<bits-1)+3, word>>bits+1
				if back > at || at+long > 4096 {
					return nil, false
				}
				for ; long > 0; long-- {
					out = append(out, out[len(out)-back])
				}
			}
		}
		if len(out)-from > 4096 {
			return nil, false
		}
		for len(out)-from < 4096 {
			out = append(out, 0)
		}
	}
	for len(out) < size {
		out = append(out, 0)
	}
	return out[:size], true
}

// lpItem is one thing to copy, with its place below the new folder.
type lpItem struct {
	id    int32
	path  string
	dir   bool
	bytes int64
}

type lpSkip struct{ Path, Why string }

// lpName makes a name that Windows takes, and that stays in its folder.
func lpName(name string, dir bool) string {
	if flBadName(name, dir) == "" {
		return name
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	if u := utf16.Encode([]rune(name)); len(u) > 200 {
		name = string(utf16.Decode(u[:200]))
	}
	if t := strings.TrimRight(name, " ."); t != name {
		name = t + "_"
	}
	if flBadName(name, dir) != "" {
		name = "_" + name
	}
	return name
}

// lpPlan lists what the ticked entries mean, folders first. NTFS's own records
// are left out.
func lpPlan(x *spIndex, ticked []int32) (items []lpItem, bytes int64) {
	names := map[int32]string{x.root: ""}
	taken := map[string]bool{}
	var place func(id int32) string
	place = func(id int32) string {
		if at, ok := names[id]; ok {
			return at
		}
		up, name := place(x.nodes[id].Up), lpName(x.name(id), x.has(id, spDir))
		at := up + mvIf(up != "", `\`) + name
		for n := 2; taken[strings.ToLower(at)]; n++ {
			at = up + mvIf(up != "", `\`) + fmt.Sprintf("(%d) ", n) + name
		}
		taken[strings.ToLower(at)] = true
		names[id] = at
		items = append(items, lpItem{id, at, x.has(id, spDir), 0})
		if !x.has(id, spDir) {
			items[len(items)-1].bytes = x.sizes[id]
			bytes += x.sizes[id]
		}
		return at
	}
	for _, id := range ticked {
		if id < 0 || int(id) >= len(x.nodes) || x.at[id] < 0 {
			continue
		}
		for _, i := range append([]int32{id}, x.under(id)...) {
			if x.real(i) {
				place(i)
			}
		}
	}
	return items, bytes
}

// lpPlace is the folder that files are copied to.
type lpPlace interface {
	Folder(path string) error
	// Write makes a new file, never over another, and reads it back.
	Write(ctx context.Context, path string, bytes int64, when uint32, fill func(io.Writer) error) error
}

// lpResult is how copying ended.
type lpResult struct {
	Folder string
	Files  int64
	Bytes  int64
	Of     int64 // files that should have been copied
	Skips  []lpSkip
	More   int // skipped ones that are not listed
}

const lpMostSkips = 10000

// lpCopy copies files one after the other. A file that cannot be read is
// skipped and named; a fault of the place they go to ends it.
func lpCopy(ctx context.Context, v *lpVolume, items []lpItem, to lpPlace, step func(bytes int64)) (lpResult, error) {
	var out lpResult
	skip := func(path string, err error) {
		if len(out.Skips) >= lpMostSkips {
			out.More++
			return
		}
		out.Skips = append(out.Skips, lpSkip{path, strings.TrimSpace(err.Error())})
	}
	for _, i := range items {
		if !i.dir {
			out.Of++
		}
	}
	for _, i := range items {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var err error
		if i.dir {
			if err = to.Folder(i.path); err == nil {
				if v.x.has(i.id, spShut) {
					skip(i.path, errors.New("What was in this folder cannot be found anymore"))
				}
				continue
			}
			return out, err
		}
		err = to.Write(ctx, i.path, i.bytes, v.x.nodes[i.id].When, func(w io.Writer) error { return v.copy(ctx, i.id, w) })
		var dest lpDest
		switch {
		case ctx.Err() != nil:
			return out, ctx.Err()
		case errors.As(err, &dest):
			return out, dest.error
		case err != nil:
			skip(i.path, err)
		default:
			out.Files++
			out.Bytes += i.bytes
		}
		step(i.bytes)
	}
	return out, nil
}

// lpSay puts the result into words.
func (r lpResult) say() (string, bool) {
	left := int64(len(r.Skips) + r.More)
	text := fmt.Sprintf("%s copied to %s and read back.", spCount(r.Files, "file"), r.Folder)
	if left > 0 {
		text += fmt.Sprintf(" %s could not be copied.", spCount(left, "file or folder"))
	}
	// The copy matches what lies there, which can be something newer.
	return text + " Open a few of them: what was written over since the partition was lost can be damaged.", left > 0
}

// What the search for lost partitions does.
const (
	lpDoLook = iota
	lpDoOpen
	lpDoCopy
)

type lpStatus struct {
	Running  bool
	Do       int
	Finds    []lpFind
	Unread   int64 // bytes that the drive could not read
	Done, Of int64
	Left     float64 // seconds, 0 when nobody can say yet
	Files    int64
	Open     int // the find whose files Index lists, or -1
	Index    *spIndex
	Result   *lpResult
	Canceled bool
	Error    string
}
