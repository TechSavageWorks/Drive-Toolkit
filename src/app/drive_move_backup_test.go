//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// bkMem is a drive in memory.
type bkMem struct {
	b     []byte
	wrote int64
	most  int64 // 0, or how much can be written before it is unplugged
	bad   int64 // a byte that comes back changed, 0 for none
}

func (m *bkMem) ReadAt(b []byte, at int64) (int, error) {
	if at >= int64(len(m.b)) {
		return 0, io.EOF
	}
	n := copy(b, m.b[at:])
	if m.bad >= at && m.bad < at+int64(n) && m.bad > 0 {
		b[m.bad-at] ^= 1
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

var errBkGone = errors.New("unplugged")

func (m *bkMem) WriteAt(b []byte, at int64) (int, error) {
	if m.most > 0 && m.wrote+int64(len(b)) > m.most {
		return 0, errBkGone
	}
	m.wrote += int64(len(b))
	return copy(m.b[at:], b), nil
}
func (m *bkMem) Flush() error { return nil }

const bkTestBytes = 64 << 20

// bkTestGPT is a drive with three partitions, the second of them reserved.
func bkTestGPT() []byte {
	b := make([]byte, bkTestBytes)
	rand.New(rand.NewSource(5)).Read(b)
	for i := range b[:growMiB] {
		b[i] = 0
	}
	b[446+4] = 0xEE
	binary.LittleEndian.PutUint32(b[446+8:], 1)
	binary.LittleEndian.PutUint32(b[446+12:], bkTestBytes/512-1)
	b[510], b[511] = 0x55, 0xAA
	for i, p := range []struct {
		kind     [16]byte
		from, to uint64
	}{{vhdxGUID("C12A7328-F81F-11D2-BA4B-00A0C93EC93B"), 2048, 10239}, {bkReserved, 10240, 12287}, {vhdxGUID("EBD0A0A2-B9E5-4433-87C0-68B6B72699C7"), 12288, 100351}} {
		e := b[1024+128*i:]
		copy(e, p.kind[:])
		e[16] = byte(i + 1)
		binary.LittleEndian.PutUint64(e[32:], p.from)
		binary.LittleEndian.PutUint64(e[40:], p.to)
	}
	h := b[512:]
	copy(h, "EFI PART")
	binary.LittleEndian.PutUint32(h[8:], 0x10000)
	binary.LittleEndian.PutUint32(h[12:], 92)
	binary.LittleEndian.PutUint64(h[24:], 1)
	binary.LittleEndian.PutUint64(h[32:], bkTestBytes/512-1)
	binary.LittleEndian.PutUint64(h[40:], 34)
	binary.LittleEndian.PutUint64(h[48:], bkTestBytes/512-34)
	h[56] = 77
	binary.LittleEndian.PutUint64(h[72:], 2)
	binary.LittleEndian.PutUint32(h[80:], 128)
	binary.LittleEndian.PutUint32(h[84:], 128)
	binary.LittleEndian.PutUint32(h[88:], crc32.ChecksumIEEE(b[1024:1024+128*128]))
	binary.LittleEndian.PutUint32(h[16:], bkCRC(h[:92], 16))
	return b
}

// bkTestMBR is a drive with a normal partition and two logical ones.
func bkTestMBR() []byte {
	b := make([]byte, bkTestBytes)
	rand.New(rand.NewSource(6)).Read(b)
	entry := func(at, i int, kind byte, from, n uint32) {
		e := b[at+446+16*i:]
		e[4] = kind
		binary.LittleEndian.PutUint32(e[8:], from)
		binary.LittleEndian.PutUint32(e[12:], n)
	}
	for _, at := range []int{0, 20480 * 512, 40960 * 512} {
		for i := range b[at : at+512] {
			b[at+i] = 0
		}
		b[at+510], b[at+511] = 0x55, 0xAA
	}
	copy(b[440:], "ABCD")
	entry(0, 0, 7, 2048, 16384)
	entry(0, 1, 0x0F, 20480, 60000)
	entry(20480*512, 0, 7, 2048, 16384)
	entry(20480*512, 1, 5, 20480, 30000)
	entry(40960*512, 0, 7, 2048, 16384)
	return b
}

func TestMoveBackupTables(t *testing.T) {
	gpt, err := bkReadTable(&bkMem{b: bkTestGPT()}, bkTestBytes)
	if err != nil || !gpt.GPT || len(gpt.Parts) != 3 || !gpt.Parts[1].Reserved || gpt.Parts[0].Reserved || gpt.need() != 100352*512+33*512 {
		t.Fatalf("%v %+v need %d", err, gpt.Parts, gpt.need())
	}
	mbr, err := bkReadTable(&bkMem{b: bkTestMBR()}, bkTestBytes)
	if err != nil || mbr.GPT || len(mbr.Parts) != 3 || len(mbr.Links) != 2 || mbr.Parts[2].Offset != (40960+2048)*512 {
		t.Fatalf("%v %+v %+v", err, mbr.Parts, mbr.Links)
	}
	// On a larger drive both copies are sound, and fresh means other names.
	for _, was := range []bkTable{gpt, mbr} {
		for _, fresh := range []bool{false, true} {
			big := &bkMem{b: make([]byte, bkTestBytes+3*growMiB)}
			for _, l := range was.Links {
				copy(big.b[l.Start:], bkTestMBR()[l.Start:l.Start+512])
			}
			if err := bkFinish(big, was, int64(len(big.b)), fresh); err != nil {
				t.Fatal(err)
			}
			now, err := bkReadTable(big, int64(len(big.b)))
			if err != nil || len(now.Parts) != 3 || now.Parts[2] != was.Parts[2] || (now.id() == was.id()) == fresh {
				t.Fatalf("fresh %t: %v, %s and %s", fresh, err, now.id(), was.id())
			}
			if was.GPT {
				last := big.b[len(big.b)-512:]
				if string(last[:8]) != "EFI PART" || bkCRC(last[:92], 16) != binary.LittleEndian.Uint32(last[16:]) || !bytes.Equal(big.b[len(big.b)-33*512:][:128*128], big.b[1024:][:128*128]) {
					t.Fatal("the copy at the end is wrong")
				}
			}
		}
	}
	if _, _, err := gpt.lay(gpt.need()-512, false); err == nil {
		t.Fatal("a drive that is too small was accepted")
	}
	// Damage is found, and never read past.
	for name, harm := range map[string]func([]byte){
		"no table":        func(b []byte) { b[510] = 0 },
		"entries":         func(b []byte) { b[1024+32]++ },
		"header":          func(b []byte) { b[512+72]++ },
		"links in a ring": nil,
	} {
		b := bkTestGPT()
		if harm == nil {
			b = bkTestMBR()
			binary.LittleEndian.PutUint32(b[40960*512+462+8:], 20480)
			binary.LittleEndian.PutUint32(b[40960*512+462+12:], 100)
			b[40960*512+462+4] = 5
		} else {
			harm(b)
		}
		if _, err := bkReadTable(&bkMem{b: b}, bkTestBytes); err == nil {
			t.Errorf("%s: not found", name)
		}
	}
}

// bkTestImage backs a drive up to a file. Of the last partition only some
// parts are in use.
func bkTestImage(t *testing.T, disk []byte) (*vhdxFile, bkRecord, []bkSum, []bkSource) {
	t.Helper()
	from := &bkMem{b: disk}
	table, err := bkReadTable(from, bkTestBytes)
	if err != nil {
		t.Fatal(err)
	}
	head := int64(len(table.Head))
	all := []bkSource{{"start", 0, from, []vmCopyRange{{Start: head, Length: table.Parts[0].Offset - head}}}}
	for _, l := range table.Links {
		all = append(all, bkSource{"links", l.Start, bkFrom{from, l.Start}, []vmCopyRange{{Start: 0, Length: 512}}})
	}
	for i, p := range table.Parts {
		ranges := []vmCopyRange{{Start: 0, Length: p.Bytes}}
		if i == 2 {
			ranges = []vmCopyRange{{Start: 0, Length: 5 * 4096}, {Start: 9 * 4096, Length: 4096}, {Start: growMiB, Length: 3 * growMiB}, {Start: p.Bytes - 512, Length: 512}}
		}
		if !p.Reserved {
			all = append(all, bkSource{"part", p.Offset, bkFrom{from, p.Offset}, ranges})
		}
	}
	bkInOrder(all)
	data, count, _ := bkSize(all)
	r := bkRecord{Version: 1, ID: "77", At: time.Now(), Computer: "PC", Disk: bkDisk{Name: "Example", Bytes: bkTestBytes, Style: "GPT"}, Used: data}
	r.keep(table)
	text, _ := json.Marshal(r)
	shape := bkShapeOf(bkTestBytes, int64(len(text)), count)
	path := filepath.Join(t.TempDir(), "a.vhdx")
	v, err := createVHDXWithBlockSize(path, shape.size, bkBlock, false)
	if err != nil {
		t.Fatal(err)
	}
	copied := int64(0)
	sums, err := bkWrite(context.Background(), all, v, func(_ string, n int64) { copied += n })
	if err != nil || copied != data || int64(len(sums)) != count {
		t.Fatal(err, copied, data, len(sums), count)
	}
	if err := bkSeal(v, shape, r, text, sums); err != nil {
		t.Fatal(err)
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	if v, err = openVHDX(path, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return v, r, sums, all
}

func bkNothing(string, int64) {}

func TestMoveBackupThereAndBack(t *testing.T) {
	ctx := context.Background()
	for name, disk := range map[string][]byte{"GPT": bkTestGPT(), "MBR": bkTestMBR()} {
		v, _, _, all := bkTestImage(t, disk)
		plain := bkPlain{v, v.file}
		r, sums, err := bkOpen(plain, v.size)
		if err != nil || r.Computer != "PC" {
			t.Fatal(name, err)
		}
		if err := bkCheck(ctx, plain, sums, "reading", bkNothing); err != nil {
			t.Fatal(name, err)
		}
		// The image is a drive that Windows can read, beside the first one.
		table, _ := r.table()
		if in, err := bkReadTable(v, v.size); err != nil || in.id() == table.id() || in.Parts[2] != table.Parts[2] {
			t.Fatal(name, err, in.Parts)
		}
		size := int64(bkTestBytes + 5*growMiB)
		to := &bkMem{b: bytes.Repeat([]byte{0xA5}, int(size))}
		if err := bkPour(ctx, v, r, sums, to, size, 0, bkNothing); err != nil {
			t.Fatal(name, err)
		}
		if bkMarked(to.b[:512], r.ID) != len(sums) || bkMarked(to.b[:512], "78") != -1 {
			t.Fatal(name, "the mark is wrong")
		}
		if err := bkFinish(to, table, size, false); err != nil {
			t.Fatal(name, err)
		}
		now, err := bkReadTable(to, size)
		if err != nil || now.id() != table.id() {
			t.Fatal(name, err)
		}
		for _, s := range all {
			for _, p := range s.Ranges {
				if at := s.At + p.Start; !bytes.Equal(to.b[at:at+p.Length], disk[at:at+p.Length]) {
					t.Fatalf("%s: %s differs at %d", name, s.Name, at)
				}
			}
		}
	}
}

func TestMoveBackupGoesOn(t *testing.T) {
	ctx := context.Background()
	v, _, _, _ := bkTestImage(t, bkTestGPT())
	r, sums, err := bkOpen(v, v.size)
	if err != nil {
		t.Fatal(err)
	}
	// Stopped by the user: what is written counts.
	stop, cancel := context.WithCancel(ctx)
	to, n := &bkMem{b: make([]byte, bkTestBytes)}, 0
	err = bkPour(stop, v, r, sums, to, bkTestBytes, 0, func(string, int64) {
		if n++; n == 5 {
			cancel()
		}
	})
	from := bkMarked(to.b[:512], r.ID)
	if err == nil || from < 1 || from >= len(sums) {
		t.Fatal(err, from)
	}
	if _, err := bkReadTable(to, bkTestBytes); err == nil {
		t.Fatal("an unfinished drive looks finished")
	}
	wrote := to.wrote
	if err := bkPour(ctx, v, r, sums, to, bkTestBytes, from, bkNothing); err != nil {
		t.Fatal(err)
	}
	if again := to.wrote - wrote; again > bkBytes(sums[from:])+4096 {
		t.Fatalf("%d bytes were written again", again-bkBytes(sums[from:]))
	}
	// Unplugged: the last mark still counts.
	to = &bkMem{b: make([]byte, bkTestBytes), most: 5 * growMiB}
	if err := bkPour(ctx, v, r, sums, to, bkTestBytes, 0, bkNothing); !errors.Is(err, errBkGone) || bkMarked(to.b[:512], r.ID) < 0 {
		t.Fatal(err)
	}
	// A drive that gives back something else, and then starts from nothing.
	to = &bkMem{b: make([]byte, bkTestBytes), bad: 2 * growMiB}
	if err := bkPour(ctx, v, r, sums, to, bkTestBytes, 0, bkNothing); err == nil || !strings.Contains(err.Error(), "returned different data") || bkMarked(to.b[:512], r.ID) != 0 {
		t.Fatal(err)
	}
}

func TestMoveBackupDamage(t *testing.T) {
	ctx := context.Background()
	v, _, sums, _ := bkTestImage(t, bkTestGPT())
	whole := make([]byte, v.size)
	if _, err := v.ReadAt(whole, 0); err != nil {
		t.Fatal(err)
	}
	open := func(harm func([]byte)) error {
		b := append([]byte{}, whole...)
		harm(b)
		_, _, err := bkOpen(&bkMem{b: b}, int64(len(b)))
		return err
	}
	if err := open(func([]byte) {}); err != nil {
		t.Fatal(err)
	}
	find := int(v.size - growMiB)
	if err := open(func(b []byte) { b[find] = 0 }); !errors.Is(err, errBkForeign) {
		t.Fatal(err)
	}
	for _, at := range []int{find + 16, find + 24, find + 32, find + 50, find + 80, mvRoundUpInt(bkTestBytes) + 5} {
		if err := open(func(b []byte) { b[at] ^= 0x80 }); err == nil || errors.Is(err, errBkForeign) {
			t.Fatalf("%d: %v", at, err)
		}
	}
	whole[sums[3].Start+7] ^= 1
	var differs errBkDiffers
	if err := bkCheck(ctx, &bkMem{b: whole}, sums, "reading", bkNothing); !errors.As(err, &differs) || differs.at != sums[3].Start {
		t.Fatal(err)
	}
	r, _, err := bkOpen(&bkMem{b: whole}, v.size)
	if err != nil {
		t.Fatal(err)
	}
	to := &bkMem{b: make([]byte, bkTestBytes)}
	if err := bkPour(ctx, &bkMem{b: whole}, r, sums, to, bkTestBytes, 0, bkNothing); err == nil || !strings.Contains(err.Error(), "backup is damaged") {
		t.Fatal(err)
	}
}

func mvRoundUpInt(n int64) int { return int(mvRoundUp(n)) }

func TestMoveBackupFAT(t *testing.T) {
	b := make([]byte, 512)
	b[510], b[511] = 0x55, 0xAA
	copy(b[3:], "EXFAT   ")
	b[108], b[109] = 9, 6
	binary.LittleEndian.PutUint32(b[88:], 4096)
	binary.LittleEndian.PutUint32(b[92:], 1000)
	if heap, size, n, ok := bkFAT(b); !ok || heap != 2<<20 || size != 32<<10 || n != 1000 {
		t.Fatal(heap, size, n, ok)
	}
	b = make([]byte, 512)
	b[510], b[511] = 0x55, 0xAA
	copy(b[3:], "MSDOS5.0")
	binary.LittleEndian.PutUint16(b[11:], 512)
	b[13], b[16] = 8, 2
	binary.LittleEndian.PutUint16(b[14:], 32)
	binary.LittleEndian.PutUint32(b[32:], 204800)
	binary.LittleEndian.PutUint32(b[36:], 200)
	if heap, size, n, ok := bkFAT(b); !ok || heap != 432*512 || size != 4096 || n != (204800-432)/8 {
		t.Fatal(heap, size, n, ok)
	}
	b[13] = 3
	if _, _, _, ok := bkFAT(b); ok {
		t.Fatal("nonsense was accepted")
	}
}

func TestMoveBackupRefuses(t *testing.T) {
	f := mvTestFacts()
	source, _ := f.source()
	if why := bkTargetBlock(f, *source, 1); why == "" {
		t.Fatal("Windows' own drive can be erased")
	}
	d := mvDisk{Number: 9, Name: "New", Bus: "USB", Bytes: 100 * growGiB, Sector: 512, Style: "RAW", Health: "Healthy"}
	if why := bkTargetBlock(f, d, 100*growGiB); why != "" {
		t.Fatal(why)
	}
	for name, change := range map[string]func(*mvDisk){
		"small":    func(d *mvDisk) { d.Bytes-- },
		"4K":       func(d *mvDisk) { d.Sector = 4096 },
		"starts":   func(d *mvDisk) { d.System = true },
		"locked":   func(d *mvDisk) { d.ReadOnly = true },
		"failing":  func(d *mvDisk) { d.Health = "Unhealthy" },
		"spaces":   func(d *mvDisk) { d.Bus = "Spaces" },
		"pagefile": func(d *mvDisk) { d.PageFile = true },
	} {
		d := d
		change(&d)
		if bkTargetBlock(f, d, 100*growGiB) == "" {
			t.Errorf("%s: accepted", name)
		}
	}
	if bkSourceBlock(f, d) == "" || bkSourceBlock(f, *source) != "" {
		t.Fatal("the wrong drives can be backed up")
	}
	for name, ok := range map[string]bool{"Example 2026-12-27": true, "": false, "a/b": false, "CON": false, "com1.old": false, "x ": false, strings.Repeat("a", 121): false} {
		if (bkNameBlock(name) == "") != ok {
			t.Errorf("%q: %q", name, bkNameBlock(name))
		}
	}
	d.Name = `A/B: "C" `
	if n := bkFileName(d, time.Date(2026, 12, 27, 0, 0, 0, 0, time.Local)); bkNameBlock(n) != "" || !strings.HasSuffix(n, "2026-12-27") {
		t.Fatal(n)
	}
	for _, n := range []imNew{{File: "a.iso", Bytes: growGiB, Letter: "E"}, {File: "a.vhd", Bytes: 2041 * growGiB, Letter: "E"}, {File: "a.vhdx", Bytes: 5, Letter: "E"}, {File: "a.vhdx", Bytes: growGiB, Letter: "C"}} {
		if n.check() == nil {
			t.Errorf("%+v: accepted", n)
		}
	}
	if err := (imNew{File: `D:\a.VHDX`, Bytes: growGiB, Letter: "E"}).check(); err != nil {
		t.Fatal(err)
	}
}
