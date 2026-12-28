//go:build drivetoolkit

package main

// Image backup (rule 1013): a whole drive in one VHDX file, and back. This is
// the part without any Windows call, so it is tested everywhere. The Windows
// side is drive_backup_windows.go.
//
// Windows opens the file as a drive. It holds everything at the place it had
// on the drive, and behind the end of the drive a record: what the drive was,
// its own partition table and a checksum of every part.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	bkSector   = 512
	bkBlock    = 2 << 20 // of the VHDX file
	bkMagic    = "DTBACKUP"
	bkMarker   = "DTRESTOR"
	bkVersion  = 1
	bkSumBytes = 24      // of one checksum in the record
	bkMostJSON = 4 << 20 // the largest sane description
	bkOften    = growGiB // a restore writes down how far it is this often
	bkStartGap = 2 << 20 // room before the first partition that comes along
)

var (
	bkReserved = vhdxGUID("E3C9E316-0B5C-4DB8-817D-F92DF00215AE")
)

// bkSlot is one partition as the drive's own table has it.
type bkSlot struct {
	Offset, Bytes int64
	Reserved      bool // Windows keeps nothing in it
}

// bkTable is a drive's partition table.
type bkTable struct {
	GPT   bool
	Head  []byte // the first sectors of the drive, with all entries
	Parts []bkSlot
	// Where the logical partitions of an MBR drive are listed, and the sectors.
	Links []vmCopyRange
	Lists [][]byte

	entries, count, size int64 // where the GPT entries lie, how many, how large
}

// bkReadTable reads the partition table of a drive with 512-byte sectors.
func bkReadTable(r io.ReaderAt, size int64) (bkTable, error) {
	var t bkTable
	read := func(at, n int64) ([]byte, error) {
		if at < 0 || n < 0 || at+n > size {
			return nil, errors.New("the partition table points outside the drive")
		}
		b := mvBuffer(n)
		if got, err := r.ReadAt(b, at); got < len(b) {
			return nil, fmt.Errorf("reading the partition table: %w", err)
		}
		return b, nil
	}
	first, err := read(0, bkSector)
	if err != nil {
		return t, err
	}
	if first[510] != 0x55 || first[511] != 0xAA {
		return t, errors.New("the drive has no partition table")
	}
	for i := 0; i < 4; i++ {
		t.GPT = t.GPT || first[446+16*i+4] == 0xEE
	}
	if !t.GPT {
		t.Head = first
		return t, t.readMBR(read)
	}
	head, err := read(bkSector, bkSector)
	if err != nil {
		return t, err
	}
	long := int64(binary.LittleEndian.Uint32(head[12:]))
	if string(head[:8]) != "EFI PART" || long < 92 || long > bkSector || bkCRC(head[:long], 16) != binary.LittleEndian.Uint32(head[16:]) {
		return t, errors.New("the drive's partition table is damaged")
	}
	t.entries, t.count, t.size = int64(binary.LittleEndian.Uint64(head[72:]))*bkSector, int64(binary.LittleEndian.Uint32(head[80:])), int64(binary.LittleEndian.Uint32(head[84:]))
	if t.entries < 2*bkSector || t.entries > growMiB || t.count < 1 || t.count > 1024 || t.size < 128 || t.size > 4096 || t.size%8 != 0 {
		return t, errors.New("the drive's partition table is not one this program knows")
	}
	if t.Head, err = read(0, t.entries+t.room()); err != nil {
		return t, err
	}
	list := t.Head[t.entries:][:t.count*t.size]
	if crc32.ChecksumIEEE(list) != binary.LittleEndian.Uint32(head[88:]) {
		return t, errors.New("the drive's partition table is damaged")
	}
	for i := int64(0); i < t.count; i++ {
		e := list[i*t.size:]
		if vmIsZero(e[:16]) {
			continue
		}
		from, to := binary.LittleEndian.Uint64(e[32:]), binary.LittleEndian.Uint64(e[40:])
		if to < from || to >= uint64(size/bkSector) || int64(from)*bkSector < int64(len(t.Head)) {
			return t, errors.New("a partition lies outside the drive")
		}
		t.Parts = append(t.Parts, bkSlot{int64(from) * bkSector, int64(to-from+1) * bkSector, bytes.Equal(e[:16], bkReserved[:])})
	}
	return t, t.sorted()
}

func (t *bkTable) readMBR(read func(at, n int64) ([]byte, error)) error {
	extended := func(kind byte) bool { return kind == 0x05 || kind == 0x0F || kind == 0x85 }
	place := func(e []byte) (int64, int64) {
		return int64(binary.LittleEndian.Uint32(e[8:])) * bkSector, int64(binary.LittleEndian.Uint32(e[12:])) * bkSector
	}
	for i := 0; i < 4; i++ {
		e := t.Head[446+16*i:][:16]
		at, n := place(e)
		if e[4] == 0 || n == 0 {
			continue
		}
		if !extended(e[4]) {
			t.Parts = append(t.Parts, bkSlot{Offset: at, Bytes: n})
			continue
		}
		for next, steps := at, 0; ; steps++ {
			if steps > 128 {
				return errors.New("the drive's partition table is damaged")
			}
			link, err := read(next, bkSector)
			if err != nil {
				return err
			}
			if link[510] != 0x55 || link[511] != 0xAA {
				return errors.New("the drive's partition table is damaged")
			}
			t.Links = append(t.Links, vmCopyRange{Start: next, Length: bkSector})
			t.Lists = append(t.Lists, link)
			if from, n := place(link[446:]); n > 0 && link[446+4] != 0 {
				t.Parts = append(t.Parts, bkSlot{Offset: next + from, Bytes: n})
			}
			from, n := place(link[462:])
			if n == 0 || !extended(link[462+4]) {
				break
			}
			next = at + from
		}
	}
	return t.sorted()
}

// sorted puts the partitions in their order and refuses ones that overlap.
func (t *bkTable) sorted() error {
	sort.Slice(t.Parts, func(a, b int) bool { return t.Parts[a].Offset < t.Parts[b].Offset })
	at := int64(len(t.Head))
	for _, p := range t.Parts {
		if p.Offset < at || p.Bytes <= 0 {
			return errors.New("the drive's partitions overlap")
		}
		at = p.Offset + p.Bytes
	}
	return nil
}

// room is what the GPT entries take, in whole sectors.
func (t bkTable) room() int64 { return (t.count*t.size + bkSector - 1) / bkSector * bkSector }

// need is the smallest drive that these partitions fit on.
func (t bkTable) need() int64 {
	end := int64(len(t.Head))
	if n := len(t.Parts); n > 0 {
		end = t.Parts[n-1].Offset + t.Parts[n-1].Bytes
	}
	if t.GPT {
		end += t.room() + bkSector // its second copy at the end
	}
	return end
}

// id is what Windows tells drives apart by.
func (t bkTable) id() string {
	if t.GPT {
		return fmt.Sprintf("%x", t.Head[bkSector+56:][:16])
	}
	return fmt.Sprintf("%x", t.Head[440:444])
}

// bkCRC is the checksum of a GPT header, whose own field counts as zero.
func bkCRC(b []byte, field int) uint32 {
	b = append([]byte{}, b...)
	copy(b[field:field+4], make([]byte, 4))
	return crc32.ChecksumIEEE(b)
}

// lay is this table for a drive of a size: what goes to its start and to its
// end. With fresh it gets identifiers of its own, so that Windows can show it
// beside the drive it came from.
func (t bkTable) lay(size int64, fresh bool) (head, tail []byte, err error) {
	if size%bkSector != 0 || size < t.need() {
		return nil, nil, errors.New("the partitions do not fit on this drive")
	}
	head = append([]byte{}, t.Head...)
	if !t.GPT {
		if fresh {
			id := vhdxRandomGUID()
			copy(head[440:444], id[:4])
		}
		return head, nil, nil
	}
	list := head[t.entries:][:t.count*t.size]
	if fresh {
		id := vhdxRandomGUID()
		copy(head[bkSector+56:], id[:])
		for i := int64(0); i < t.count; i++ {
			if e := list[i*t.size:]; !vmIsZero(e[:16]) {
				id := vhdxRandomGUID()
				copy(e[16:], id[:])
			}
		}
	}
	if sectors := size/bkSector - 1; head[446+4] == 0xEE && binary.LittleEndian.Uint32(head[446+8:]) == 1 {
		if sectors > 0xFFFFFFFF {
			sectors = 0xFFFFFFFF
		}
		binary.LittleEndian.PutUint32(head[446+12:], uint32(sectors))
	}
	h := head[bkSector : 2*bkSector]
	long := binary.LittleEndian.Uint32(h[12:])
	last := uint64(size/bkSector - 1)
	seal := func(h []byte, mine, other, entries uint64) {
		binary.LittleEndian.PutUint64(h[24:], mine)
		binary.LittleEndian.PutUint64(h[32:], other)
		binary.LittleEndian.PutUint64(h[48:], last-uint64(t.room()/bkSector)-1)
		binary.LittleEndian.PutUint64(h[72:], entries)
		binary.LittleEndian.PutUint32(h[88:], crc32.ChecksumIEEE(list))
		binary.LittleEndian.PutUint32(h[16:], bkCRC(h[:long], 16))
	}
	tail = append(append([]byte{}, head[t.entries:]...), h...)
	seal(tail[t.room():], last, 1, last-uint64(t.room()/bkSector))
	seal(h, 1, last, uint64(t.entries/bkSector))
	return head, tail, nil
}

// bkDisk is the drive a backup was made of.
type bkDisk struct {
	Name   string `json:"name"`
	Serial string `json:"serial,omitempty"`
	Bus    string `json:"bus,omitempty"`
	Bytes  int64  `json:"bytes"`
	Style  string `json:"style"`
}

// bkRecord is what a backup says about itself.
type bkRecord struct {
	Version  int       `json:"version"`
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Computer string    `json:"computer"`
	Program  string    `json:"program"`
	Disk     bkDisk    `json:"disk"`
	// Windows is the offset of the partition Windows ran from, 0 for none.
	Windows int64    `json:"windows,omitempty"`
	Parts   []mvPart `json:"parts"`
	Head    []byte   `json:"head"`
	Lists   [][]byte `json:"lists,omitempty"` // as in bkTable
	Links   []int64  `json:"links,omitempty"`
	Used    int64    `json:"used"` // bytes that the backup holds
}

// bkSum is one part of a backup and its checksum.
type bkSum struct {
	vmCopyRange
	Sum uint64
}

func bkHash(b []byte) uint64 {
	sum := sha256.Sum256(b)
	return binary.LittleEndian.Uint64(sum[:])
}

func (r bkRecord) table() (bkTable, error) {
	return bkReadTable(r, r.Disk.Bytes)
}

// keep takes over what table needs later.
func (r *bkRecord) keep(t bkTable) {
	r.Head, r.Lists = t.Head, t.Lists
	for _, l := range t.Links {
		r.Links = append(r.Links, l.Start)
	}
}

// ReadAt gives the sectors with the partition table back, and zeros elsewhere.
func (r bkRecord) ReadAt(b []byte, at int64) (int, error) {
	for i := range b {
		b[i] = 0
	}
	put := func(from int64, data []byte) {
		for i := range data {
			if to := from + int64(i) - at; to >= 0 && to < int64(len(b)) {
				b[to] = data[i]
			}
		}
	}
	put(0, r.Head)
	for i, from := range r.Links {
		if i < len(r.Lists) {
			put(from, r.Lists[i])
		}
	}
	return len(b), nil
}

// disk is the drive of the backup as the window draws one.
func (r bkRecord) disk() mvDisk {
	return mvDisk{Number: -1, Name: r.Disk.Name, Serial: r.Disk.Serial, Bus: r.Disk.Bus, Bytes: r.Disk.Bytes, Sector: bkSector, Style: r.Disk.Style, Parts: r.Parts}
}

func (r bkRecord) letter() string {
	for _, p := range r.Parts {
		if r.Windows != 0 && p.Offset == r.Windows {
			return p.Letter
		}
	}
	return ""
}

// bkSource is a part of the drive with what of it is read.
type bkSource struct {
	Name   string
	At     int64 // where it lies on the drive
	R      io.ReaderAt
	Ranges []vmCopyRange // from its own start
}

func (s bkSource) pieces() []mvPiece {
	head, rest := mvPieces(s.Ranges)
	return append(mvJoin(head), mvJoin(rest)...)
}

// bkSize is what sources hold: the bytes, the parts and the blocks of the
// VHDX file that they touch, which is the most room the file can take.
func bkSize(all []bkSource) (data, count, blocks int64) {
	last := int64(-1)
	for _, s := range all {
		for _, p := range s.pieces() {
			data += p.Length
			count++
			from, to := (s.At+p.Start)/bkBlock, (s.At+p.Start+p.Length-1)/bkBlock
			if from <= last {
				from = last + 1
			}
			if to >= from {
				blocks += to - from + 1
				last = to
			}
		}
	}
	return data, count, blocks
}

// bkShape is where things lie in the image.
type bkShape struct {
	record int64 // its place, behind the end of the drive
	size   int64 // of the image
}

func bkShapeOf(disk, text, count int64) bkShape {
	at := mvRoundUp(disk)
	return bkShape{at, at + mvRoundUp(text+count*bkSumBytes) + growMiB}
}

// bkWrite copies the sources to their places in the image and returns the
// checksums. step gets "copy" and the bytes.
func bkWrite(ctx context.Context, all []bkSource, dst io.WriterAt, step func(string, int64)) ([]bkSum, error) {
	var out []bkSum
	for _, s := range all {
		err := bkEach(ctx, s.R, s.pieces(), "reading "+s.Name, func(b mvLoad) error {
			if _, err := dst.WriteAt(b.buf[:b.Length], s.At+b.Start); err != nil {
				return fmt.Errorf("writing the backup: %w", err)
			}
			out = append(out, bkSum{vmCopyRange{Start: s.At + b.Start, Length: b.Length}, b.sum})
			step("copy", b.Length)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// bkEach reads pieces ahead and hands them to do in their order.
func bkEach(ctx context.Context, r io.ReaderAt, pieces []mvPiece, what string, do func(mvLoad) error) error {
	ctx, cancel := context.WithCancel(ctx)
	read := mvReadAhead(ctx, r, pieces, what, bkHash, nil)
	defer read.done.Wait()
	defer cancel()
	pace := mvNewPace(time.Now, read)
	for range pieces {
		b, ok := read.next(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		if !ok {
			return errors.New("reading ended early")
		}
		if b.err != nil {
			return b.err
		}
		if err := do(b); err != nil {
			return err
		}
		pace.moved(b.Length)
		read.free <- b.buf
	}
	return ctx.Err()
}

func bkPiecesOf(sums []bkSum) []mvPiece {
	out := make([]mvPiece, len(sums))
	for i, s := range sums {
		out[i] = mvPiece{s.vmCopyRange, []vmCopyRange{s.vmCopyRange}}
	}
	return out
}

// errBkDiffers is a part whose checksum is wrong.
type errBkDiffers struct{ at int64 }

func (e errBkDiffers) Error() string { return fmt.Sprintf("different data at byte %d", e.at) }

// bkCheck reads every part and compares it with its checksum. step gets
// "check" and the bytes.
func bkCheck(ctx context.Context, r io.ReaderAt, sums []bkSum, what string, step func(string, int64)) error {
	i := 0
	return bkEach(ctx, r, bkPiecesOf(sums), what, func(b mvLoad) error {
		if b.sum != sums[i].Sum {
			return errBkDiffers{b.Start}
		}
		i++
		step("check", b.Length)
		return nil
	})
}

// bkSeal writes the partition table and the record into an image, last of all.
func bkSeal(dst io.WriterAt, shape bkShape, r bkRecord, text []byte, sums []bkSum) error {
	t, err := r.table()
	if err != nil {
		return err
	}
	head, tail, err := t.lay(shape.size, true)
	if err != nil {
		return err
	}
	list := make([]byte, 0, len(text)+len(sums)*bkSumBytes)
	list = append(list, text...)
	for _, s := range sums {
		b := make([]byte, bkSumBytes)
		binary.LittleEndian.PutUint64(b, uint64(s.Start))
		binary.LittleEndian.PutUint64(b[8:], uint64(s.Length))
		binary.LittleEndian.PutUint64(b[16:], s.Sum)
		list = append(list, b...)
	}
	sum := sha256.Sum256(list)
	find := make([]byte, mvAlign)
	copy(find, bkMagic)
	binary.LittleEndian.PutUint32(find[8:], bkVersion)
	binary.LittleEndian.PutUint64(find[16:], uint64(shape.record))
	binary.LittleEndian.PutUint64(find[24:], uint64(len(text)))
	binary.LittleEndian.PutUint64(find[32:], uint64(len(sums)))
	copy(find[40:], sum[:])
	own := sha256.Sum256(find[:72])
	copy(find[72:], own[:])
	for _, w := range []struct {
		at int64
		b  []byte
	}{{shape.record, list}, {shape.size - growMiB, find}, {shape.size - int64(len(tail)), tail}, {0, head}} {
		if len(w.b) == 0 {
			continue
		}
		if _, err := dst.WriteAt(w.b, w.at); err != nil {
			return fmt.Errorf("writing the backup: %w", err)
		}
	}
	return nil
}

var errBkForeign = errors.New("This file is not a backup made by Drive Toolkit. You can open it under Disk images")

// bkOpen reads the record of an image. Nothing in the file is trusted.
func bkOpen(r io.ReaderAt, size int64) (bkRecord, []bkSum, error) {
	var out bkRecord
	damaged := errors.New("The record in this backup is damaged. The file may be incomplete, or it was changed after the backup")
	if size < 3*growMiB {
		return out, nil, errBkForeign
	}
	find := make([]byte, mvAlign)
	if _, err := r.ReadAt(find, size-growMiB); err != nil && err != io.EOF {
		return out, nil, err
	}
	if string(find[:8]) != bkMagic {
		return out, nil, errBkForeign
	}
	if own := sha256.Sum256(find[:72]); !bytes.Equal(own[:], find[72:104]) {
		return out, nil, damaged
	}
	if binary.LittleEndian.Uint32(find[8:]) != bkVersion {
		return out, nil, errors.New("A newer version of Drive Toolkit made this backup. Update this program first")
	}
	at, text, count := binary.LittleEndian.Uint64(find[16:]), binary.LittleEndian.Uint64(find[24:]), binary.LittleEndian.Uint64(find[32:])
	if at >= uint64(size) || text > bkMostJSON || count > uint64(size)/bkSumBytes || at+text+count*bkSumBytes > uint64(size-growMiB) {
		return out, nil, damaged
	}
	list := make([]byte, text+count*bkSumBytes)
	if _, err := r.ReadAt(list, int64(at)); err != nil && err != io.EOF {
		return out, nil, err
	}
	if sum := sha256.Sum256(list); !bytes.Equal(sum[:], find[40:72]) || json.Unmarshal(list[:text], &out) != nil {
		return out, nil, damaged
	}
	if out.Disk.Bytes <= 0 || uint64(out.Disk.Bytes) > at || out.ID == "" {
		return out, nil, damaged
	}
	t, err := out.table()
	if err != nil {
		return out, nil, damaged
	}
	sums, before := make([]bkSum, count), int64(len(t.Head))
	for i := range sums {
		b := list[text+uint64(i)*bkSumBytes:]
		s := bkSum{vmCopyRange{Start: int64(binary.LittleEndian.Uint64(b)), Length: int64(binary.LittleEndian.Uint64(b[8:]))}, binary.LittleEndian.Uint64(b[16:])}
		if s.Start < before || s.Length <= 0 || s.Length > mvChunk || s.Start+s.Length > out.Disk.Bytes || s.Start%bkSector != 0 || s.Length%bkSector != 0 {
			return out, nil, damaged
		}
		before = s.Start + s.Length
		sums[i] = s
	}
	return out, sums, nil
}

func bkBytes(sums []bkSum) int64 {
	n := int64(0)
	for _, s := range sums {
		n += s.Length
	}
	return n
}

// bkMark is the first sector of a drive that is being restored. It is no
// partition table, so nothing takes the drive for a finished one, and it says
// how much is written, to go on after an interruption.
func bkMark(id string, done int) []byte {
	b := mvBuffer(bkSector)
	copy(b, bkMarker)
	sum := sha256.Sum256([]byte(id))
	copy(b[8:], sum[:16])
	binary.LittleEndian.PutUint64(b[24:], uint64(done))
	binary.LittleEndian.PutUint32(b[32:], crc32.ChecksumIEEE(b[:32]))
	return b
}

// bkMarked is how many parts of a backup a drive has already, or -1.
func bkMarked(sector []byte, id string) int {
	if len(sector) < 36 || string(sector[:8]) != bkMarker || crc32.ChecksumIEEE(sector[:32]) != binary.LittleEndian.Uint32(sector[32:]) {
		return -1
	}
	if sum := sha256.Sum256([]byte(id)); !bytes.Equal(sum[:16], sector[8:24]) {
		return -1
	}
	return int(binary.LittleEndian.Uint64(sector[24:]))
}

// bkPour writes a backup to a drive and reads all of it back. The partition
// table is not written here: until the caller does it, the drive is no
// finished one. from is how many parts are there already.
func bkPour(ctx context.Context, src io.ReaderAt, r bkRecord, sums []bkSum, dst mvTarget, size int64, from int, step func(string, int64)) error {
	if from < 0 || from > len(sums) {
		from = 0
	}
	mark := func(done int) error {
		if err := dst.Flush(); err != nil {
			return fmt.Errorf("saving the drive's cache: %w", err)
		}
		if err := bkPut(ctx, dst, bkMark(r.ID, done), 0); err != nil {
			return err
		}
		return dst.Flush()
	}
	if from == 0 {
		if err := bkPut(ctx, dst, bkMark(r.ID, 0), 0); err != nil {
			return err
		}
		// What another table left at the end must not be taken for this one's.
		if err := bkPut(ctx, dst, mvBuffer(growMiB), size/bkSector*bkSector-growMiB); err != nil {
			return err
		}
	}
	step("copy", bkBytes(sums[:from]))
	i, since := from, int64(0)
	err := bkEach(ctx, src, bkPiecesOf(sums[from:]), "reading the backup", func(b mvLoad) error {
		if b.sum != sums[i].Sum {
			return errBkDiffers{b.Start}
		}
		if err := bkPut(ctx, dst, b.buf[:b.Length], b.Start); err != nil {
			return err
		}
		i++
		step("copy", b.Length)
		if since += b.Length; since >= bkOften {
			since = 0
			return mark(i)
		}
		return nil
	})
	var differs errBkDiffers
	if errors.As(err, &differs) {
		return fmt.Errorf("The backup is damaged or was changed: %w. The drive is not usable. Use another backup", err)
	}
	if err != nil {
		if i > from && mark(i) != nil {
			return err // the drive is gone; the last mark still counts
		}
		return err
	}
	if err := mark(i); err != nil {
		return err
	}
	if err := bkCheck(ctx, dst, sums, "reading the drive back", step); errors.As(err, &differs) {
		// Do not go on from here the next time.
		_ = bkPut(ctx, dst, bkMark(r.ID, 0), 0)
		return fmt.Errorf("The drive returned different data than was written, at byte %d. Don't use this drive or its cable", differs.at)
	} else if err != nil {
		return err
	}
	return nil
}

func bkPut(ctx context.Context, dst io.WriterAt, b []byte, at int64) error {
	return mvRetry(ctx, "writing the drive", at, mvRetryWait, func() error {
		_, err := dst.WriteAt(b, at)
		return err
	})
}

// bkFinish writes the partition table and compares it.
func bkFinish(dst mvTarget, t bkTable, size int64, fresh bool) error {
	head, tail, err := t.lay(size, fresh)
	if err != nil {
		return err
	}
	for _, w := range []struct {
		b  []byte
		at int64
	}{{tail, size - int64(len(tail))}, {head, 0}} {
		if len(w.b) == 0 {
			continue
		}
		out := mvBuffer(int64(len(w.b)))
		copy(out, w.b)
		if _, err := dst.WriteAt(out, w.at); err != nil {
			return fmt.Errorf("writing the partition table: %w", err)
		}
		if err := dst.Flush(); err != nil {
			return fmt.Errorf("saving the drive's cache: %w", err)
		}
		back := mvBuffer(int64(len(w.b)))
		if _, err := dst.ReadAt(back, w.at); err != nil || !bytes.Equal(back, w.b) {
			return fmt.Errorf("the partition table did not read back as written (%v)", err)
		}
	}
	return nil
}

// bkFAT finds where a FAT or exFAT partition keeps its data, from its first
// sector: the start of the first cluster, a cluster's size and how many.
func bkFAT(b []byte) (heap, cluster, count int64, ok bool) {
	if len(b) < 512 || b[510] != 0x55 || b[511] != 0xAA {
		return 0, 0, 0, false
	}
	two := func(i int) int64 { return int64(binary.LittleEndian.Uint16(b[i:])) }
	four := func(i int) int64 { return int64(binary.LittleEndian.Uint32(b[i:])) }
	if string(b[3:11]) == "EXFAT   " {
		if b[108] != 9 || b[109] > 16 {
			return 0, 0, 0, false
		}
		heap, cluster, count = four(88)*512, 512<<b[109], four(92)
		return heap, cluster, count, heap > 0 && count > 0
	}
	sector, per := two(11), int64(b[13])
	if sector != 512 || per == 0 || per&(per-1) != 0 || b[16] == 0 || two(14) == 0 {
		return 0, 0, 0, false
	}
	size, total := two(22), two(19)
	if size == 0 {
		size = four(36)
	}
	if total == 0 {
		total = four(32)
	}
	from := two(14) + int64(b[16])*size + (two(17)*32+511)/512
	if size == 0 || total <= from {
		return 0, 0, 0, false
	}
	return from * 512, per * 512, (total - from) / per, true
}

// What the page asks for.
const (
	bkBackup = iota
	bkRestore
	bkVerify
	bkStick // make a rescue USB drive
	bkFolderISO
	bkDiscISO
)

type bkAsk struct {
	Do    int
	File  string
	Disk  mvDisk // the drive to back up, or to erase
	Check bool   // read the whole backup before the drive is erased
	From  string // what an ISO file is made of: a folder, or the letter of a disc drive
	Label string // the disc name of an ISO file
}

type bkStatus struct {
	mvStatus
	Do   int
	File string
	Disk string // the name of the drive
	Size int64  // of the finished file
	Held string // why a restored drive was left offline
}

const (
	bkStepLook = iota
	bkStepSnapshot
	bkStepWrite
	bkStepCheck
)

const (
	bkInLook = iota
	bkInErase
	bkInWrite
	bkInTable
)

func (s bkStatus) names() []string {
	switch s.Do {
	case bkRestore:
		return []string{"Check the backup and the drive", "Erase the drive", "Write the backup and read it back", "Make the drive ready"}
	case bkVerify:
		return []string{"Read the whole backup and compare it"}
	case bkStick:
		return []string{"Check the USB drive", "Prepare a copy of Windows Recovery", "Erase the USB drive and copy to it", "Read the USB drive and compare it"}
	case bkFolderISO:
		return []string{"Look at the folder", "Write the ISO file", "Compare every file with the original"}
	case bkDiscISO:
		return []string{"Look at the disc", "Copy the disc", "Read the ISO file and compare it"}
	}
	return []string{"Check the drive and the place for the backup", "Take a snapshot of the drive", "Write the backup", "Read the backup and compare it"}
}

// bkSourceBlock says why a drive cannot be backed up, or "".
func bkSourceBlock(f mvFacts, d mvDisk) string {
	switch {
	case d.holds(f.Hold):
		return "A partition on this drive is still being moved. Finish that first"
	case d.Style == "Dynamic" || d.Clustered || d.Bus == "Spaces":
		return "What it holds is spread over several drives, which one file cannot hold"
	case d.Offline:
		return "This drive is offline"
	case d.Sector != bkSector:
		return fmt.Sprintf("It uses %d-byte sectors. Only drives with 512-byte sectors can be backed up", d.Sector)
	case d.empty() || len(d.Parts) == 0:
		return "There is nothing on this drive"
	}
	return ""
}

// bkTargetBlock says why a drive cannot take a backup that needs so much, or "".
func bkTargetBlock(f mvFacts, d mvDisk, need int64) string {
	for _, p := range d.Parts {
		if p.Letter != "" && p.Letter == f.Letter {
			return "Windows runs from this drive. A rescue USB drive can restore it"
		}
	}
	switch {
	case d.holds(f.Hold):
		return "A partition on this drive is still being moved. Finish that first"
	case d.Style == "Dynamic":
		return "In use: part of a dynamic volume, which Windows keeps outside its normal partitions"
	case d.Boot || d.System:
		return "This computer starts from this drive"
	case d.PageFile:
		return "Windows keeps a page file on this drive"
	case d.Clustered || d.Bus == "Spaces" || d.Bus == "iSCSI" || d.Bus == "Fibre Channel":
		return "Only a drive in or on this computer can be used"
	case d.ReadOnly:
		return "This drive is read-only"
	case d.Health != "" && d.Health != "Healthy":
		return "Windows reports a problem with this drive (" + d.Health + ")"
	case d.Sector != bkSector:
		return fmt.Sprintf("This drive uses %d-byte sectors, and the backup 512-byte ones", d.Sector)
	case d.Bytes < need:
		return fmt.Sprintf("Too small: %s needed", vmFormatBytes(need))
	}
	return ""
}

// bkFileName is a name for the backup that says what it is.
func bkFileName(d mvDisk, now time.Time) string {
	name := strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, mvDriveName(d))
	return strings.Trim(name, " .-") + " " + now.Format("2006-01-02")
}

// bkNameBlock says what is wrong with a typed file name, or "".
func bkNameBlock(name string) string {
	base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	switch {
	case strings.TrimSpace(name) == "":
		return "Type a name for the file."
	case strings.ContainsAny(name, `<>:"/\|?*`) || strings.IndexFunc(name, func(r rune) bool { return r < 32 }) >= 0:
		return `A name cannot hold any of these: < > : " / \ | ? *`
	case strings.HasSuffix(name, ".") || strings.HasSuffix(name, " "):
		return "A name cannot end with a dot or a space."
	case len([]rune(name)) > 120:
		return "This name is too long."
	case base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9':
		return "Windows keeps this name for itself."
	}
	return ""
}

// bkPlain reads a VHDX file through another handle, one that goes past
// Windows' memory of the file, so that a check reads the drive.
type bkPlain struct {
	v *vhdxFile
	f io.ReaderAt
}

func (p bkPlain) ReadAt(b []byte, off int64) (int, error) {
	total := 0
	for len(b) > 0 && off < p.v.size {
		inside, n := off%p.v.blockSize, int64(len(b))
		if n > p.v.blockSize-inside {
			n = p.v.blockSize - inside
		}
		if n > p.v.size-off {
			n = p.v.size - off
		}
		if at := p.v.blockOffset(off / p.v.blockSize); at == 0 {
			for i := range b[:n] {
				b[i] = 0
			}
		} else {
			from := (at + inside) / mvAlign * mvAlign
			to := (at + inside + n + mvAlign - 1) / mvAlign * mvAlign
			whole := mvBuffer(to - from)
			if got, err := p.f.ReadAt(whole, from); int64(got) < at+inside+n-from {
				if err == nil {
					err = io.ErrUnexpectedEOF
				}
				return total, err
			}
			copy(b[:n], whole[at+inside-from:])
		}
		b, off, total = b[n:], off+n, total+int(n)
	}
	if len(b) > 0 {
		return total, io.EOF
	}
	return total, nil
}

// bkClean removes a backup that was not finished.
func bkClean(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// bkInfo is what the window shows about a backup.
type bkInfo struct {
	Path   string
	Record bkRecord
	Need   int64 // the smallest drive it fits on
	Size   int64 // of the file
	Bytes  int64 // that are read
	On     []int // the drives the file lies on
}

// bkInOrder sorts sources by their place on the drive.
func bkInOrder(all []bkSource) {
	sort.SliceStable(all, func(a, b int) bool { return all[a].At+bkFirst(all[a]) < all[b].At+bkFirst(all[b]) })
}

func bkFirst(s bkSource) int64 {
	if len(s.Ranges) == 0 {
		return 0
	}
	return s.Ranges[0].Start
}

// bkFrom reads a part of a drive as if it began at 0.
type bkFrom struct {
	r  io.ReaderAt
	at int64
}

func (s bkFrom) ReadAt(b []byte, off int64) (int, error) { return s.r.ReadAt(b, s.at+off) }
