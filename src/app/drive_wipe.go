//go:build drivetoolkit

package main

// Erases a drive for good (rule 1017): every byte is overwritten once and read
// back, or an NVMe drive is told to erase itself.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
)

// How a whole drive is erased.
const (
	wpQuick = ""    // only the partition table, as Windows does it
	wpAll   = "all" // every byte is overwritten
	wpOwn   = "own" // the drive's own erase
)

const (
	wpStepClear = iota
	wpStepWrite
	wpStepCheck
)

var wpStepNames = []string{"Remove the partitions", "Overwrite everything with zeros", "Read everything back"}

const (
	wpMostBad = 1000 // places of 4 KB; a drive with more is broken or gone
	wpSamples = 4096
	wpSample  = 4096
)

var errWipeGone = errors.New("The drive stopped answering, or it has too many places that cannot be written")

// wpEach goes through a drive in large pieces. Where one fails it is done
// again in smaller ones, so that only the bad places are left out. It gives
// the bytes that were left out.
func wpEach(ctx context.Context, size int64, do func(at, n int64) error, step func(int64)) (int64, error) {
	bad, places := int64(0), 0
	var piece func(at, n int64, units []int64) error
	piece = func(at, n int64, units []int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if do(at, n) == nil {
			return nil
		}
		if len(units) == 0 {
			bad += n
			if places++; places > wpMostBad {
				return errWipeGone
			}
			return nil
		}
		for end := at + n; at < end; at += units[0] {
			if err := piece(at, mvLeast(units[0], end-at), units[1:]); err != nil {
				return err
			}
		}
		return nil
	}
	for at := int64(0); at < size; at += mvChunk {
		n := mvLeast(mvChunk, size-at)
		if err := piece(at, n, []int64{64 << 10, 4 << 10}); err != nil {
			return bad, err
		}
		step(n)
	}
	return bad, nil
}

func mvLeast(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// wpOverwrite writes zeros over a whole drive and reads all of it back. It
// gives how many bytes could not be erased.
func wpOverwrite(ctx context.Context, dst mvTarget, size int64, next func(step int), step func(half string, n int64)) (int64, error) {
	next(wpStepWrite)
	zero, buf := mvBuffer(mvChunk), mvBuffer(mvChunk)
	_, err := wpEach(ctx, size, func(at, n int64) error {
		_, err := dst.WriteAt(zero[:n], at)
		return err
	}, func(n int64) { step("copy", n) })
	if err != nil {
		return 0, err
	}
	if err := dst.Flush(); err != nil {
		return 0, fmt.Errorf("saving the drive's cache: %w", err)
	}
	next(wpStepCheck)
	return wpEach(ctx, size, func(at, n int64) error {
		if got, err := dst.ReadAt(buf[:n], at); int64(got) != n {
			return fmt.Errorf("reading back: %v", err)
		}
		if !bytes.Equal(buf[:n], zero[:n]) {
			return errors.New("not zero")
		}
		return nil
	}, func(n int64) { step("check", n) })
}

// wpSamplesOf remembers what lies at places all over a drive, so that the
// drive's own erase can be checked. Places filled with one value say nothing.
func wpSamplesOf(ctx context.Context, src io.ReaderAt, size int64, seed maphash.Seed) (map[int64]uint64, error) {
	out := map[int64]uint64{}
	buf := mvBuffer(wpSample)
	gap := size / wpSamples / wpSample * wpSample
	if gap < wpSample {
		gap = wpSample
	}
	for at := int64(0); at+wpSample <= size; at += gap {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if n, _ := src.ReadAt(buf, at); n != wpSample {
			continue
		}
		if !bytes.Equal(buf[1:], buf[:wpSample-1]) {
			out[at] = maphash.Bytes(seed, buf)
		}
	}
	return out, nil
}

// wpKept counts the samples that are still there.
func wpKept(before, after map[int64]uint64) (kept int) {
	for at, sum := range before {
		if now, ok := after[at]; ok && now == sum {
			kept++
		}
	}
	return kept
}

// wpMethod is the best erase of its own that an NVMe drive says it has, from
// its Identify Controller page: 1 clears the memory, 2 throws away the key, 0
// is none.
func wpMethod(page []byte) uint32 {
	if len(page) < 332 {
		return 0
	}
	switch can := binary.LittleEndian.Uint32(page[328:]); {
	case can&2 != 0:
		return 1
	case can&1 != 0:
		return 2
	}
	return 0
}

// wpSame says whether this is the drive that was reviewed, after its
// partitions were removed. Its unique name may come from its partition table.
func wpSame(f mvFacts, was mvDisk) error {
	d := f.disk(was.Number)
	if d == nil || d.Name != was.Name || d.Serial != was.Serial || d.Bytes != was.Bytes || d.Sector != was.Sector || d.Device != "" && was.Device != "" && d.Device != was.Device {
		return errors.New("The drive is no longer there, or another one has its number. Nothing was overwritten")
	}
	if !d.empty() || d.inUse() || ptDrive(f, *d) != "" {
		return errors.New("Windows is using this drive. Nothing was overwritten")
	}
	return nil
}

// wpDone says how erasing for good ended.
func wpDone(c ptChange, bad int64) (string, bool) {
	name := mvDriveName(c.Disk)
	if bad > 0 {
		return fmt.Sprintf("%s was overwritten, except for %s that the drive could not write or read. Old data may still be there. Do not give this drive away; destroy it if it held anything private.", name, spSize(bad)), true
	}
	if c.How == wpOwn {
		return name + " has erased itself. Samples from all over the drive show that the old data is gone.", false
	}
	return name + " is erased for good. All of it was overwritten and read back.", false
}

// wpEnded says what an erase that did not finish leaves.
func wpEnded(st mvStatus, err error) string {
	left := "The partitions are gone, but files can still be recovered from this drive. Erase it again before you give it away."
	switch {
	case st.Step == wpStepClear && errors.Is(err, context.Canceled):
		return "You stopped before anything was erased."
	case st.Step == wpStepClear:
		return err.Error()
	case errors.Is(err, context.Canceled) && st.Step == wpStepCheck:
		return "You stopped while everything was read back. The whole drive was overwritten, but that was not checked."
	case errors.Is(err, context.Canceled):
		return fmt.Sprintf("You stopped after %s of %s. ", spSize(st.Copied), spSize(st.Total/2)) + left
	}
	return dlSentence(err.Error()) + " " + left
}

// wpNote is what someone should know before erasing for good.
func wpNote(d mvDisk, how string) string {
	switch how {
	case wpAll:
		note := "Everything is written once and read back once. For each TB that takes about 3 hours on a hard disk and 1 hour on an SSD. You can stop it, and do it again later."
		if d.Bus == "NVMe" {
			return note + " Every SSD keeps some memory in reserve, which overwriting cannot reach. The drive's own erase clears that too."
		}
		return note + " SSDs and USB sticks keep some memory in reserve, which overwriting cannot reach. For very private files on them, use BitLocker from the start."
	case wpOwn:
		return "It usually takes a few minutes and cannot be stopped. Leave the drive connected and the computer on. Samples from all over the drive are compared afterwards."
	}
	return ""
}
