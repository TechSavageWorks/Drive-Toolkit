//go:build drivetoolkit

package main

// Finds partitions that are no longer in a drive's partition table (rule
// 1018), by the first sector of their file system or the copy that file
// systems keep of it. The drive is only ever read. Written from the published
// descriptions of the formats.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf16"
)

// lpFind is a partition that was found.
type lpFind struct {
	Kind   string // NTFS, exFAT, FAT32, FAT16 or BitLocker
	Offset int64
	Bytes  int64 // 0 when nobody can say
	Label  string
	boot   []byte
}

func (f lpFind) readable() bool { return f.Kind != lpLocked }

const (
	lpLocked = "BitLocker"
	lpExFAT  = "exFAT"
	lpFAT16  = "FAT16"
	lpBefore = 4 << 10 // of a place where a partition may start, the quick
	lpBehind = 8 << 10 // search reads this much on both sides
	lpLanes  = 8
)

// lpDisk reads any stretch of a drive, which itself gives whole sectors only.
type lpDisk struct {
	r    io.ReaderAt
	size int64
}

func (d lpDisk) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= d.size {
		return 0, io.EOF
	}
	want := p
	if int64(len(want)) > d.size-off {
		want = want[:d.size-off]
	}
	for done := 0; done < len(want); {
		at := off + int64(done)
		from := at / mvAlign * mvAlign
		n := mvLeast(mvChunk, (at-from+int64(len(want)-done)+mvAlign-1)/mvAlign*mvAlign)
		n = mvLeast(n, d.size-from)
		buf := mvBuffer(n)
		if got, err := d.r.ReadAt(buf, from); int64(got) < n {
			if err == nil || errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return done, err
		}
		done += copy(want[done:], buf[at-from:])
	}
	if len(want) < len(p) {
		return len(want), io.EOF
	}
	return len(p), nil
}

// lpPart is a partition's own stretch of the drive.
type lpPart struct {
	d    lpDisk
	base int64
}

func (v lpPart) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, io.EOF
	}
	return v.d.ReadAt(p, v.base+off)
}

func lpPower(n, least, most int64) bool { return n >= least && n <= most && n&(n-1) == 0 }

// lpStarts says where a partition would start whose first sector, or the copy
// of it, is this one.
func lpStarts(b []byte, at int64) (kind string, starts []int64) {
	if len(b) < 512 || b[510] != 0x55 || b[511] != 0xAA {
		return "", nil
	}
	le := binary.LittleEndian
	sector := int64(le.Uint16(b[11:]))
	switch {
	case string(b[3:11]) == "-FVE-FS-":
		return lpLocked, []int64{at}
	case string(b[3:11]) == "NTFS    ":
		if total := le.Uint64(b[40:]); lpPower(sector, 256, 4096) && total > 0 && total < 1<<50 {
			return ptNTFS, []int64{at, at - int64(total)*sector}
		}
	case string(b[3:11]) == "EXFAT   ":
		if b[108] >= 9 && b[108] <= 12 {
			return lpExFAT, []int64{at, at - 12<<b[108]}
		}
	case string(b[82:90]) == "FAT32   ":
		if lpPower(sector, 512, 4096) {
			return ptFAT32, []int64{at, at - int64(le.Uint16(b[50:]))*sector}
		}
	case string(b[54:62]) == "FAT16   ":
		if lpPower(sector, 512, 4096) {
			return lpFAT16, []int64{at}
		}
	}
	return "", nil
}

// lpProve reads a little of what the first sector promises, so that a chance
// likeness or an overwritten partition is not listed.
func lpProve(d lpDisk, kind string, start int64, boot []byte) (lpFind, bool) {
	f := lpFind{Kind: kind, Offset: start, boot: append([]byte(nil), boot...)}
	if start < 0 || start >= d.size {
		return f, false
	}
	v := lpPart{d, start}
	switch kind {
	case lpLocked:
		f.Bytes = int64(binary.LittleEndian.Uint64(boot[40:])) * 512
		if f.Bytes < 0 || f.Bytes > d.size-start {
			f.Bytes = 0
		}
		return f, true
	case ptNTFS:
		n, ok := lpNTFS(boot)
		if !ok {
			return f, false
		}
		f.Bytes = (int64(binary.LittleEndian.Uint64(boot[40:])) + 1) * int64(binary.LittleEndian.Uint16(boot[11:]))
		rec := make([]byte, n.Record)
		if _, err := v.ReadAt(rec, n.Table); err != nil || !ntFix(rec) {
			return f, false
		}
		// The table's first record says where the table is.
		right := false
		ntEach(rec, func(kind uint32, a []byte) {
			if kind == 0x80 && a[8] != 0 && a[9] == 0 && len(a) >= 64 && binary.LittleEndian.Uint64(a[16:]) == 0 {
				if at := int(binary.LittleEndian.Uint16(a[32:])); at < len(a) {
					runs, err := ntRuns(a[at:], n.Cluster)
					right = err == nil && len(runs) > 0 && runs[0].at == n.Table
				}
			}
		})
		if !right {
			return f, false
		}
		if _, err := v.ReadAt(rec, n.Table+3*n.Record); err == nil && ntFix(rec) {
			ntEach(rec, func(kind uint32, a []byte) {
				if kind == 0x60 {
					f.Label = string(ntName(nil, ntInside(a)))
				}
			})
		}
		return f, true
	}
	t, ok := lpTable(v, kind, boot)
	if !ok {
		return f, false
	}
	f.Bytes = t.bytes
	first := make([]byte, 8)
	if _, err := v.ReadAt(first, t.fat); err != nil {
		return f, false
	}
	entry := binary.LittleEndian.Uint32(first)
	switch kind {
	case lpExFAT:
		ok = entry == 0xFFFFFFF8
	case ptFAT32:
		ok = entry&0x0FFFFF00 == 0x0FFFFF00 && byte(entry) == boot[21]
	default:
		ok = entry&0xFF00 == 0xFF00 && byte(entry) == boot[21]
	}
	if ok {
		f.Label = t.label()
	}
	return f, ok
}

// lpNTFS reads an NTFS boot sector. Length is not in it.
func lpNTFS(b []byte) (ntVolume, bool) {
	le := binary.LittleEndian
	sector, each := int64(le.Uint16(b[11:])), int64(b[13])
	if each > 0x80 {
		each = 1 << (256 - each) // clusters above 64 KB
	}
	v := ntVolume{Cluster: sector * each}
	if !lpPower(sector, 256, 4096) || !lpPower(each, 1, 1<<13) || !lpPower(v.Cluster, 512, 2<<20) {
		return v, false
	}
	table := le.Uint64(b[48:])
	if v.Record = int64(int8(b[64])) * v.Cluster; int8(b[64]) < 0 {
		v.Record = 1 << -int8(b[64])
	}
	if table == 0 || table > 1<<50/uint64(v.Cluster) || !lpPower(v.Record, 512, 16384) {
		return v, false
	}
	v.Table = int64(table) * v.Cluster
	return v, true
}

// lpSearch is one search of a drive.
type lpSearch struct {
	d     lpDisk
	parts []mvPart // what the partition table has now
	found func([]lpFind)
	step  func(done, of int64)

	mu    sync.Mutex
	finds []lpFind
	bad   atomic.Int64 // bytes that could not be read
}

func (s *lpSearch) known(kind string, start int64) bool {
	for _, p := range s.parts {
		if p.Offset == start && (strings.EqualFold(p.FS, kind) || p.BitLocker && kind == lpLocked || kind == lpFAT16 && strings.HasPrefix(p.FS, "FAT")) {
			return true
		}
	}
	return false
}

// look checks every sector of what was read at one place of the drive.
func (s *lpSearch) look(b []byte, at int64) (ends []int64) {
	for ; len(b) >= 512; b, at = b[512:], at+512 {
		if b[510] != 0x55 || b[511] != 0xAA {
			continue
		}
		kind, starts := lpStarts(b, at)
		for _, start := range starts {
			if start < 0 {
				continue
			}
			f, ok := lpProve(s.d, kind, start, b[:512])
			if !ok {
				continue
			}
			if ends = append(ends, start+f.Bytes); !s.known(kind, start) {
				s.add(f)
			}
			break
		}
	}
	return ends
}

func (s *lpSearch) add(f lpFind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.finds {
		if o.Offset == f.Offset && o.Kind == f.Kind {
			return
		}
	}
	s.finds = append(s.finds, f)
	sort.Slice(s.finds, func(a, b int) bool { return s.finds[a].Offset < s.finds[b].Offset })
	s.found(append([]lpFind(nil), s.finds...))
}

// read gives a stretch, or as much of it as the drive can still read.
func (s *lpSearch) read(ctx context.Context, buf []byte, at int64) {
	if _, err := s.d.ReadAt(buf, at); err == nil || errors.Is(err, io.EOF) || ctx.Err() != nil {
		return
	}
	for from := 0; from < len(buf) && ctx.Err() == nil; from += 64 << 10 {
		piece := buf[from:]
		if len(piece) > 64<<10 {
			piece = piece[:64<<10]
		}
		if _, err := s.d.ReadAt(piece, at+int64(from)); err != nil && !errors.Is(err, io.EOF) {
			s.bad.Add(int64(len(piece)))
			for i := range piece {
				piece[i] = 0
			}
		}
	}
}

func (s *lpSearch) probe(ctx context.Context, at int64) []int64 {
	from := at - lpBefore
	if from < 0 {
		from = 0
	}
	if from >= s.d.size {
		return nil
	}
	buf := make([]byte, mvLeast(at+lpBehind, s.d.size)-from)
	s.read(ctx, buf, from)
	return s.look(buf, from)
}

// each calls do for the numbers below n, several at once.
func (s *lpSearch) each(ctx context.Context, n int64, do func(i int64)) error {
	var next, done atomic.Int64
	var wait sync.WaitGroup
	for lane := 0; lane < lpLanes; lane++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for ctx.Err() == nil {
				i := next.Add(1) - 1
				if i >= n {
					return
				}
				do(i)
				if d := done.Add(1); d%16 == 0 || d == n {
					s.step(d, n)
				}
			}
		}()
	}
	wait.Wait()
	return ctx.Err()
}

// quick looks where partitions start: first where today's begin and end and
// right behind each one that is found, then at every whole MB that belongs to
// none of them.
func (s *lpSearch) quick(ctx context.Context) error {
	edges := []int64{0, 63 * 512, growMiB}
	for _, p := range s.parts {
		edges = append(edges, p.Offset, p.Offset+p.Bytes, mvRoundUp(p.Offset+p.Bytes))
	}
	seen := map[int64]bool{}
	for len(edges) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		at := edges[0]
		edges = edges[1:]
		if seen[at] || at < 0 || at >= s.d.size {
			continue
		}
		seen[at] = true
		for _, end := range s.probe(ctx, at) {
			edges = append(edges, end, mvRoundUp(end))
		}
	}
	taken := func(at int64) bool {
		for _, p := range s.parts {
			if at > p.Offset && at < p.Offset+p.Bytes {
				return true
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, f := range s.finds {
			if at > f.Offset && at < f.Offset+f.Bytes {
				return true
			}
		}
		return false
	}
	return s.each(ctx, s.d.size/growMiB, func(i int64) {
		if at := i * growMiB; !seen[at] && !taken(at) {
			s.probe(ctx, at)
		}
	})
}

// thorough looks at every sector of the drive.
func (s *lpSearch) thorough(ctx context.Context) error {
	pool := sync.Pool{New: func() any { b := make([]byte, mvChunk); return &b }}
	return s.each(ctx, (s.d.size+mvChunk-1)/mvChunk, func(i int64) {
		buf := pool.Get().(*[]byte)
		defer pool.Put(buf)
		at := i * mvChunk
		b := (*buf)[:mvLeast(mvChunk, s.d.size-at)]
		s.read(ctx, b, at)
		s.look(b, at)
	})
}

// lpFAT is a FAT16, FAT32 or exFAT volume.
type lpFAT struct {
	r       io.ReaderAt
	kind    string
	bytes   int64
	cluster int64
	fat     int64 // where the table is
	data    int64 // where cluster 2 is
	count   uint32
	root    uint32
	rootAt  int64 // FAT16 has the first folder in a place of its own
	rootLen int64

	mu    sync.Mutex
	pages map[int64][]byte // of the table
}

func lpTable(r io.ReaderAt, kind string, b []byte) (*lpFAT, bool) {
	le := binary.LittleEndian
	t := &lpFAT{r: r, kind: kind, pages: map[int64][]byte{}}
	if kind == lpExFAT {
		sector := int64(1) << b[108]
		if b[108] < 9 || b[108] > 12 || b[109] > 25-b[108] {
			return t, false
		}
		t.cluster = sector << b[109]
		t.bytes = int64(le.Uint64(b[72:])) * sector
		t.fat, t.data = int64(le.Uint32(b[80:]))*sector, int64(le.Uint32(b[88:]))*sector
		t.count, t.root = le.Uint32(b[92:]), le.Uint32(b[96:])
	} else {
		sector, each := int64(le.Uint16(b[11:])), int64(b[13])
		reserved, copies := int64(le.Uint16(b[14:])), int64(b[16])
		total, long := int64(le.Uint16(b[19:])), int64(le.Uint16(b[22:]))
		if total == 0 {
			total = int64(le.Uint32(b[32:]))
		}
		if !lpPower(sector, 512, 4096) || !lpPower(each, 1, 128) || reserved == 0 || copies < 1 || copies > 2 {
			return t, false
		}
		if kind == ptFAT32 {
			long, t.root = int64(le.Uint32(b[36:])), le.Uint32(b[44:])
		}
		t.cluster, t.bytes, t.fat = sector*each, total*sector, reserved*sector
		t.rootAt = (reserved + copies*long) * sector
		t.rootLen = (int64(le.Uint16(b[17:]))*32 + sector - 1) / sector * sector
		t.data = t.rootAt + t.rootLen
		if long == 0 || t.data >= t.bytes || (t.rootLen == 0) != (kind == ptFAT32) {
			return t, false
		}
		t.count = uint32((t.bytes - t.data) / t.cluster)
	}
	return t, t.bytes > 0 && t.bytes < 1<<60 && t.fat > 0 && t.data > t.fat && t.count > 0 && (t.root >= 2 && t.root < t.count+2 || kind == lpFAT16)
}

var errLost = errors.New("Its place on the drive was used for something else or is damaged")

// next is the cluster that follows one, 0 at the end.
func (t *lpFAT) next(c uint32) (uint32, error) {
	wide := int64(4)
	if t.kind == lpFAT16 {
		wide = 2
	}
	const page = 64 << 10
	at := int64(c) * wide
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.pages[at/page]
	if b == nil {
		if len(t.pages) >= 256 {
			t.pages = map[int64][]byte{}
		}
		b = make([]byte, page)
		if n, err := t.r.ReadAt(b, t.fat+at/page*page); n < page && !errors.Is(err, io.EOF) {
			return 0, err
		}
		t.pages[at/page] = b
	}
	b = b[at%page:]
	switch t.kind {
	case lpFAT16:
		if c = uint32(binary.LittleEndian.Uint16(b)); c >= 0xFFF8 {
			return 0, nil
		}
	case ptFAT32:
		if c = binary.LittleEndian.Uint32(b) & 0x0FFFFFFF; c >= 0x0FFFFFF8 {
			return 0, nil
		}
	default:
		if c = binary.LittleEndian.Uint32(b); c >= 0xFFFFFFF8 {
			return 0, nil
		}
	}
	if c < 2 || c >= t.count+2 {
		return 0, errLost
	}
	return c, nil
}

// runs is where so many bytes of a file are; -1 is all of a folder.
func (t *lpFAT) runs(c uint32, bytes int64, straight bool) ([]ntRun, error) {
	if bytes == 0 {
		return nil, nil
	}
	if c < 2 || c >= t.count+2 {
		return nil, errLost
	}
	place := func(c uint32) int64 { return t.data + int64(c-2)*t.cluster }
	if straight {
		if (bytes+t.cluster-1)/t.cluster > int64(t.count+2-c) {
			return nil, errLost
		}
		return []ntRun{{place(c), bytes}}, nil
	}
	var out []ntRun
	most := int64(t.count)
	if bytes > 0 {
		most = (bytes + t.cluster - 1) / t.cluster
	}
	for n := int64(0); ; {
		if k := len(out); k > 0 && out[k-1].at+out[k-1].bytes == place(c) {
			out[k-1].bytes += t.cluster
		} else {
			out = append(out, ntRun{place(c), t.cluster})
		}
		if n++; bytes > 0 && n == most {
			return out, nil
		}
		next, err := t.next(c)
		if err != nil || n > most {
			return nil, vmFirstError(err, errLost)
		}
		if next == 0 {
			if bytes > 0 {
				return nil, errLost // it ends before the file does
			}
			return out, nil
		}
		c = next
	}
}

func vmFirstError(all ...error) error {
	for _, err := range all {
		if err != nil {
			return err
		}
	}
	return nil
}

const lpMostFolder = 256 << 20

func (t *lpFAT) folder(c uint32, bytes int64, straight bool) ([]byte, error) {
	if bytes < 0 && t.kind == lpFAT16 && c == 0 {
		b := make([]byte, t.rootLen)
		_, err := t.r.ReadAt(b, t.rootAt)
		return b, err
	}
	runs, err := t.runs(c, bytes, straight)
	if err != nil {
		return nil, err
	}
	total := int64(0)
	for _, r := range runs {
		total += r.bytes
	}
	if total > lpMostFolder {
		return nil, errLost
	}
	b := make([]byte, total)
	return b, ntRead(t.r, runs, b, 0)
}

func (t *lpFAT) label() string {
	at, long := t.rootAt, t.rootLen
	if t.kind != lpFAT16 {
		at, long = t.data+int64(t.root-2)*t.cluster, t.cluster
	}
	b := make([]byte, long)
	if _, err := t.r.ReadAt(b, at); err != nil {
		return ""
	}
	for ; len(b) >= 32 && b[0] != 0; b = b[32:] {
		if t.kind == lpExFAT && b[0] == 0x83 && b[1] <= 11 {
			return string(ntName(nil, b[2:2+2*int(b[1])]))
		}
		if t.kind != lpExFAT && b[0] != 0xE5 && b[11]&0x3F == 8 {
			return lpOEM(bytes.TrimRight(b[:11], " "))
		}
	}
	return ""
}

func lpOEM(b []byte) string {
	out := make([]rune, len(b))
	for i, c := range b {
		out[i] = rune(c)
	}
	return string(out)
}

// lpEntry is one file or folder of a FAT or exFAT folder.
type lpEntry struct {
	name     string
	dir      bool
	first    uint32
	bytes    int64
	valid    int64 // what follows was never written and reads as zeros
	straight bool  // its clusters follow each other and are not in the table
	when     uint32
}

func (t *lpFAT) entries(b []byte) []lpEntry {
	if t.kind == lpExFAT {
		return lpExEntries(b)
	}
	var out []lpEntry
	var long []uint16
	var sum byte
	le := binary.LittleEndian
	for ; len(b) >= 32 && b[0] != 0; b = b[32:] {
		if b[0] == 0xE5 {
			long = nil
			continue
		}
		if b[11]&0x3F == 0x0F {
			// Parts of a long name, the last one first.
			part := make([]uint16, 0, 13)
			for _, at := range []int{1, 3, 5, 7, 9, 14, 16, 18, 20, 22, 24, 28, 30} {
				part = append(part, le.Uint16(b[at:]))
			}
			if b[0]&0x40 != 0 {
				long, sum = nil, b[13]
			}
			long = append(part, long...)
			continue
		}
		e := lpEntry{dir: b[11]&0x10 != 0, bytes: int64(le.Uint32(b[28:])), first: uint32(le.Uint16(b[26:])), when: lpWhen(uint32(le.Uint16(b[24:]))<<16 | uint32(le.Uint16(b[22:])))}
		if t.kind == ptFAT32 {
			e.first |= uint32(le.Uint16(b[20:])) << 16
		}
		e.valid = e.bytes
		have := byte(0)
		for _, c := range b[:11] {
			have = have>>1 | have<<7
			have += c
		}
		if len(long) > 0 && sum == have {
			for i, c := range long {
				if c == 0 {
					long = long[:i]
					break
				}
			}
			e.name = string(utf16.Decode(long))
		} else {
			raw := append([]byte(nil), b[:11]...)
			if raw[0] == 5 {
				raw[0] = 0xE5
			}
			stem, ext := lpOEM(bytes.TrimRight(raw[:8], " ")), lpOEM(bytes.TrimRight(raw[8:], " "))
			if b[12]&8 != 0 {
				stem = strings.ToLower(stem)
			}
			if b[12]&16 != 0 {
				ext = strings.ToLower(ext)
			}
			e.name = stem + mvIf(ext != "", "."+ext)
		}
		long = nil
		if b[11]&8 != 0 || e.name == "." || e.name == ".." || e.name == "" {
			continue
		}
		out = append(out, e)
	}
	return out
}

func lpExEntries(b []byte) []lpEntry {
	var out []lpEntry
	le := binary.LittleEndian
	for len(b) >= 32 && b[0] != 0 {
		more := int(b[1])
		if b[0] != 0x85 || more < 2 || len(b) < 32*(more+1) || b[32] != 0xC0 {
			b = b[32:]
			continue
		}
		e := lpEntry{dir: le.Uint16(b[4:])&0x10 != 0, when: lpWhen(le.Uint32(b[12:]))}
		s := b[32:]
		e.straight, e.valid, e.first, e.bytes = s[1]&2 != 0, int64(le.Uint64(s[8:])), le.Uint32(s[20:]), int64(le.Uint64(s[24:]))
		var name []byte
		for i := 2; i <= more; i++ {
			if n := b[32*i:]; n[0] == 0xC1 {
				name = append(name, n[2:32]...)
			}
		}
		if n := 2 * int(s[3]); n < len(name) {
			name = name[:n]
		}
		e.name = string(ntName(nil, name))
		if e.bytes >= 0 && e.valid >= 0 && e.valid <= e.bytes && e.name != "" {
			out = append(out, e)
		}
		b = b[32*(more+1):]
	}
	return out
}
