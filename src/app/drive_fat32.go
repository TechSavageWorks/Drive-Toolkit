//go:build drivetoolkit

package main

// Formats a partition as FAT32 (rule 1016). Windows does it up to 32 GB;
// above that the few structures of an empty FAT32 volume are written here,
// after Microsoft's published description of the format.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
)

const (
	ptFAT32   = "FAT32"
	ftLeast   = 64 * growMiB
	ftLarge   = 260 * growMiB // the least with sectors above 512 bytes
	ftWindows = 31 * growGiB  // Windows formats up to this size; its limit is 32 GB
	ftRoot    = 2             // the first folder's cluster
	ftBackup  = 6             // the sector with the second boot sector
	ftSize    = "FAT32 works for partitions from 64 MB (260 MB on drives with large sectors) to just under 2 TB"
)

// ftFits says whether a partition can be FAT32.
func ftFits(bytes, sector int64) bool {
	if sector < 512 {
		sector = 512
	}
	least := int64(ftLeast)
	if sector > 512 {
		least = ftLarge
	}
	return bytes >= least && bytes <= 2<<40 && bytes/sector < 1<<32
}

// ftOwn says whether Windows cannot be relied on to format it.
func ftOwn(fs string, bytes int64) bool { return fs == ptFAT32 && bytes > ftWindows }

// ftPlan is where everything in an empty FAT32 volume goes, in sectors.
type ftPlan struct {
	Sector   int64
	Total    int64
	Each     int64 // in a cluster
	Table    int64 // in each of the two tables
	Reserved int64
	Clusters int64
	Hidden   uint32 // before the partition
	Serial   uint32
}

func ftLayout(bytes, sector, offset int64, serial uint32) (ftPlan, error) {
	if sector < 512 || sector > 4096 || sector&(sector-1) != 0 || !ftFits(bytes, sector) {
		return ftPlan{}, errors.New(ftSize)
	}
	cluster := int64(32 << 10)
	switch {
	case bytes <= 8*growGiB:
		cluster = 4 << 10
	case bytes <= 16*growGiB:
		cluster = 8 << 10
	case bytes <= 32*growGiB:
		cluster = 16 << 10
	}
	if bytes < ftLarge {
		cluster = 512 // FAT32 needs at least 65,525 clusters
		if sector > cluster {
			cluster = sector
		}
	}
	p := ftPlan{Sector: sector, Total: bytes / sector, Each: cluster / sector, Serial: serial}
	if before := offset / sector; before < 1<<32 {
		p.Hidden = uint32(before)
	}
	p.Table = ((p.Total/p.Each+2)*4 + sector - 1) / sector
	// Files start on a whole MB, which flash memory likes.
	step := growMiB / sector
	data := (32 + 2*p.Table + step - 1) / step * step
	p.Reserved = data - 2*p.Table
	p.Clusters = (p.Total - data) / p.Each
	if p.Clusters < 65525 {
		return ftPlan{}, errors.New(ftSize)
	}
	return p, nil
}

// size is how much is written: everything up to the end of the first folder.
func (p ftPlan) size() int64 { return (p.Reserved + 2*p.Table + p.Each) * p.Sector }

func (p ftPlan) boot() []byte {
	b, le := make([]byte, p.Sector), binary.LittleEndian
	copy(b, "\xEB\x58\x90MSWIN4.1")
	le.PutUint16(b[11:], uint16(p.Sector))
	b[13] = byte(p.Each)
	le.PutUint16(b[14:], uint16(p.Reserved))
	b[16], b[21] = 2, 0xF8
	le.PutUint16(b[24:], 63)
	le.PutUint16(b[26:], 255)
	le.PutUint32(b[28:], p.Hidden)
	le.PutUint32(b[32:], uint32(p.Total))
	le.PutUint32(b[36:], uint32(p.Table))
	le.PutUint32(b[44:], ftRoot)
	le.PutUint16(b[48:], 1)
	le.PutUint16(b[50:], ftBackup)
	b[64], b[66] = 0x80, 0x29
	le.PutUint32(b[67:], p.Serial)
	copy(b[71:], "NO NAME    FAT32   ")
	copy(b[90:], "\xCD\x18\xEB\xFE") // nothing to start here: go on with the next drive
	b[510], b[511] = 0x55, 0xAA
	return b
}

func (p ftPlan) info() []byte {
	b, le := make([]byte, p.Sector), binary.LittleEndian
	copy(b, "RRaA")
	copy(b[484:], "rrAa")
	le.PutUint32(b[488:], uint32(p.Clusters-1))
	le.PutUint32(b[492:], ftRoot+1)
	b[510], b[511] = 0x55, 0xAA
	return b
}

// fill makes what belongs at a place of the volume.
func (p ftPlan) fill(buf []byte, at int64) {
	for i := range buf {
		buf[i] = 0
	}
	put := func(sector int64, data []byte) {
		from := sector*p.Sector - at
		if from >= int64(len(buf)) || from+int64(len(data)) <= 0 {
			return
		}
		if from < 0 {
			data, from = data[-from:], 0
		}
		copy(buf[from:], data)
	}
	third := make([]byte, p.Sector)
	third[510], third[511] = 0x55, 0xAA
	for _, from := range []int64{0, ftBackup} {
		put(from, p.boot())
		put(from+1, p.info())
		put(from+2, third)
	}
	// The media type, the end mark, and the first folder with one cluster.
	first := []byte{0xF8, 0xFF, 0xFF, 0x0F, 0xFF, 0xFF, 0xFF, 0x0F, 0xFF, 0xFF, 0xFF, 0x0F}
	put(p.Reserved, first)
	put(p.Reserved+p.Table, first)
}

// ftWrite writes the volume and reads all of it back. The start comes last, so
// a format that was cut off never looks finished.
func ftWrite(ctx context.Context, dst mvTarget, p ftPlan) error {
	each := func(do func(buf []byte, at int64) error) error {
		buf := mvBuffer(mvChunk)
		for at := p.size(); at > 0; {
			if err := ctx.Err(); err != nil {
				return err
			}
			from := (at - 1) / mvChunk * mvChunk
			part := buf[:at-from]
			if err := do(part, from); err != nil {
				return err
			}
			at = from
		}
		return dst.Flush()
	}
	head := mvBuffer(mvHead)
	if err := mvWriteFull(ctx, dst, head, 0); err != nil {
		return err
	}
	err := each(func(buf []byte, at int64) error {
		p.fill(buf, at)
		if at == 0 {
			// Its own last write.
			if err := mvWriteFull(ctx, dst, buf[mvHead:], mvHead); err != nil {
				return err
			}
			if err := dst.Flush(); err != nil {
				return err
			}
			buf = buf[:mvHead]
		}
		return mvWriteFull(ctx, dst, buf, at)
	})
	if err != nil {
		return err
	}
	want := make([]byte, mvChunk)
	return each(func(buf []byte, at int64) error {
		if err := mvReadFull(ctx, dst, buf, at, "reading the new format back"); err != nil {
			return err
		}
		p.fill(want[:len(buf)], at)
		if !bytes.Equal(buf, want[:len(buf)]) {
			return errors.New("The drive did not keep what was written. Do not trust it with files")
		}
		return nil
	})
}
