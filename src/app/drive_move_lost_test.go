//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func lpExample() []lpFind {
	return []lpFind{
		{Kind: ptNTFS, Offset: growMiB, Bytes: 500 * growGiB, Label: "Family photos"},
		{Kind: ptFAT32, Offset: 501 * growGiB, Bytes: 32 * growGiB},
		{Kind: lpLocked, Offset: 600 * growGiB, Bytes: 100 * growGiB}}
}

func lpExampleFiles() *spIndex {
	x := newSpIndex("Family photos")
	photos := x.add(0, "Photos", spDir, 0, 1700000000)
	summer := x.add(photos, "Summer", spDir, 0, 1700000000)
	x.add(photos, "Birthday.jpg", 0, 4<<20, 1700000000)
	x.add(photos, "Broken.jpg", 0, 3<<20, 1700000000)
	x.add(summer, "Lake.jpg", 0, 5<<20, 1700000000)
	x.add(0, "Letter.docx", 0, 90<<10, 1700000000)
	x.arrange(true)
	return x
}

// lpBlock is a drive that takes only whole, aligned sectors, as Windows does.
type lpBlock struct {
	r    io.ReaderAt
	size int64
	bad  int64 // a place that cannot be read
}

func (b lpBlock) ReadAt(p []byte, off int64) (int, error) {
	if off%4096 != 0 || int64(len(p))%512 != 0 || off+int64(len(p)) > b.size {
		return 0, fmt.Errorf("not whole sectors: %d at %d", len(p), off)
	}
	if b.bad > 0 && off <= b.bad && b.bad < off+int64(len(p)) {
		return 0, errors.New("bad sector")
	}
	n, err := b.r.ReadAt(p, off)
	if n == len(p) {
		err = nil
	}
	return n, err
}

func lpLook(t *testing.T, r io.ReaderAt, size int64, parts []mvPart, thorough bool) []lpFind {
	t.Helper()
	s := &lpSearch{d: lpDisk{r, size}, parts: parts, found: func([]lpFind) {}, step: func(_, _ int64) {}}
	do := s.quick
	if thorough {
		do = s.thorough
	}
	if err := do(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s.finds
}

// lpHeld is a folder in memory.
type lpHeld struct {
	files map[string][]byte
	full  bool
}

func (h *lpHeld) Folder(path string) error { h.files[path+`\`] = nil; return nil }
func (h *lpHeld) Write(_ context.Context, path string, bytesOf int64, _ uint32, fill func(io.Writer) error) error {
	var b bytes.Buffer
	if h.full {
		return lpDest{errors.New("the disk is full")}
	}
	if err := fill(&b); err != nil {
		return err
	}
	if int64(b.Len()) != bytesOf {
		return fmt.Errorf("%d bytes instead of %d", b.Len(), bytesOf)
	}
	h.files[path] = b.Bytes()
	return nil
}

func lpAll(t *testing.T, d lpDisk, f lpFind) (map[string][]byte, lpResult) {
	t.Helper()
	v, err := lpOpen(context.Background(), d, f, func(int64) {})
	if err != nil {
		t.Fatalf("%s: %v", f.Kind, err)
	}
	items, _ := lpPlan(v.x, []int32{v.x.root})
	h := &lpHeld{files: map[string][]byte{}}
	out, err := lpCopy(context.Background(), v, items, h, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	return h.files, out
}

// lpPutFAT makes a FAT32 or exFAT volume by hand with a folder and files whose
// clusters are scattered.
func lpPutExFAT(b []byte, content []byte) {
	const cluster, fat, data, count = 4096, 64 * 512, 128 * 512, 200
	copy(b, "\xEB\x76\x90EXFAT   ")
	ntU64(b, 72, data/512+count*8)
	ntU32(b, 80, fat/512)
	ntU32(b, 84, 64)
	ntU32(b, 88, data/512)
	ntU32(b, 92, count)
	ntU32(b, 96, 2)
	b[108], b[109], b[110], b[510], b[511] = 9, 3, 1, 0x55, 0xAA
	copy(b[12*512:], b[:512])
	set := func(c, next int) { ntU32(b, fat+4*c, next) }
	set(0, 0xFFFFFFF8)
	set(1, 0xFFFFFFFF)
	set(2, 0xFFFFFFFF)
	at := func(c int) []byte { return b[data+(c-2)*cluster:] }
	entry := func(to []byte, name string, dir, straight bool, first int, valid, size int64) {
		u := utf16.Encode([]rune(name))
		n := (len(u) + 14) / 15
		to[0], to[1] = 0x85, byte(n+1)
		if dir {
			to[4] = 0x10
		}
		ntU32(to, 12, (46<<9|5<<5|17)<<16|12<<11)
		to[32], to[33], to[35] = 0xC0, 1, byte(len(u))
		if straight {
			to[33] = 3
		}
		ntU64(to, 32+8, valid)
		ntU32(to, 32+20, first)
		ntU64(to, 32+24, size)
		for i, c := range u {
			to[64+32*(i/15)] = 0xC1
			ntU16(to, 64+32*(i/15)+2+2*(i%15), int(c))
		}
	}
	root := at(2)
	root[0], root[1] = 0x83, 4
	for i, c := range "Card" {
		ntU16(root, 2+2*i, int(c))
	}
	entry(root[32:], "A folder with a long name", true, true, 10, cluster, cluster)
	entry(root[32+4*32:], "empty", true, false, 0, 0, 0)
	entry(root[32+7*32:], "empty too", true, false, 0, 0, 0)
	entry(at(10), "scattered.bin", false, false, 20, int64(len(content))-1000, int64(len(content)))
	entry(at(10)[96:], "lost.bin", false, false, 50, 9000, 9000) // its chain is gone
	for i, c := range []int{20, 23, 21} {
		copy(at(c)[:cluster], content[i*cluster:])
	}
	set(20, 23)
	set(23, 21)
	set(21, 0xFFFFFFFF)
}

func TestMoveLostFindsAndReadsExFATAndFAT32(t *testing.T) {
	content := make([]byte, 3*4096-77)
	rand.New(rand.NewSource(9)).Read(content)
	const size = 200 * growMiB
	disk := make([]byte, size)
	lpPutExFAT(disk[3*growMiB:], content)
	p, err := ftLayout(ftLeast, 512, 100*growMiB, 7)
	if err != nil {
		t.Fatal(err)
	}
	fat := &mvMemory{data: disk[100*growMiB : 100*growMiB+ftLeast]}
	if err := ftWrite(context.Background(), fat, p); err != nil {
		t.Fatal(err)
	}
	r := lpBlock{r: bytes.NewReader(disk), size: size}
	want := map[string][]byte{`A folder with a long name\scattered.bin`: append(append([]byte{}, content[:len(content)-1000]...), make([]byte, 1000)...)}
	for _, thorough := range []bool{false, true} {
		for _, broken := range []bool{false, true} {
			if broken { // only the copies of the first sectors are left
				copy(disk[3*growMiB:], make([]byte, 512))
				copy(disk[100*growMiB:], make([]byte, 512))
			}
			finds := lpLook(t, r, size, nil, thorough)
			if len(finds) != 2 || finds[0].Kind != lpExFAT || finds[0].Offset != 3*growMiB || finds[0].Label != "Card" || finds[1].Kind != ptFAT32 || finds[1].Offset != 100*growMiB || finds[1].Bytes != ftLeast {
				t.Fatalf("%v %v: %+v", thorough, broken, finds)
			}
			files, out := lpAll(t, lpDisk{r, size}, finds[0])
			if len(out.Skips) != 1 || out.Skips[0].Path != `A folder with a long name\lost.bin` || out.Files != 1 || len(files) != 4 {
				t.Fatalf("%+v %d", out, len(files))
			}
			for name, b := range want {
				if !bytes.Equal(files[name], b) {
					t.Fatalf("%s differs", name)
				}
			}
			if files, out = lpAll(t, lpDisk{r, size}, finds[1]); len(files) != 0 || len(out.Skips) != 0 {
				t.Fatalf("%v", files)
			}
		}
		lpPutExFAT(disk[3*growMiB:], content)
		p.fill(disk[100*growMiB:100*growMiB+512], 0)
	}
	// Partitions of today are not lost, and nothing is found in what they hold.
	today := []mvPart{{Offset: 3 * growMiB, Bytes: 50 * growMiB, FS: "EXFAT"}, {Offset: 90 * growMiB, Bytes: 100 * growMiB, FS: ptNTFS}}
	if finds := lpLook(t, r, size, today, false); len(finds) != 0 {
		t.Fatalf("%+v", finds)
	}
	if finds := lpLook(t, r, size, today, true); len(finds) != 1 || finds[0].Kind != ptFAT32 {
		t.Fatalf("%+v", finds)
	}
	// A place that cannot be read does not end the search.
	r.bad = 60 * growMiB
	s := &lpSearch{d: lpDisk{r, size}, found: func([]lpFind) {}, step: func(_, _ int64) {}}
	if err := s.thorough(context.Background()); err != nil || len(s.finds) != 2 || s.bad.Load() != 64<<10 {
		t.Fatalf("%v %+v %d", err, s.finds, s.bad.Load())
	}
}

// TestMoveLostReadsRealVolumes makes volumes with the tools of a Linux
// computer, where they are installed. Windows' own are tested on Windows.
func TestMoveLostReadsRealVolumes(t *testing.T) {
	for _, tool := range []string{"mkntfs", "ntfs-3g", "mkfs.fat", "mcopy", "umount"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	run := func(name string, args ...string) error {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %v %s", name, err, out)
		}
		return nil
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	want := map[string][]byte{}
	random := rand.New(rand.NewSource(5))
	put := func(name string, b []byte) {
		must(os.MkdirAll(filepath.Dir(filepath.Join(tree, name)), 0700))
		must(os.WriteFile(filepath.Join(tree, name), b, 0600))
		want[strings.ReplaceAll(name, "/", `\`)] = b
	}
	noise := make([]byte, 700001)
	random.Read(noise)
	put("small.txt", []byte("a few words"))
	put("empty.txt", nil)
	put("Größe/A long name with ünicode.bin", noise)
	put("Größe/deep/er/words.txt", bytes.Repeat([]byte("Drive Toolkit reads this. "), 40000))
	for i := 0; i < 300; i++ {
		put(fmt.Sprintf("many/file %d.txt", i), []byte(strings.Repeat(fmt.Sprint(i), i)))
	}
	mixed := append(append(append([]byte{}, noise[:200000]...), make([]byte, 300000)...), bytes.Repeat([]byte{1, 2, 3}, 90000)...)
	put("mixed.bin", mixed)

	const size = 700 * growMiB
	image := filepath.Join(dir, "disk")
	f, err := os.Create(image)
	must(err)
	defer f.Close()
	must(f.Truncate(size))
	place := func(volume string, at int64) {
		in, err := os.Open(volume)
		must(err)
		defer in.Close()
		_, err = f.Seek(at, io.SeekStart)
		must(err)
		_, err = io.Copy(f, in)
		must(err)
	}
	volume := func(name string, bytes int64) string {
		path := filepath.Join(dir, name)
		v, err := os.Create(path)
		must(err)
		must(v.Truncate(bytes))
		must(v.Close())
		return path
	}
	kinds := []string{}
	for i, how := range []string{"", "compression"} {
		v := volume("ntfs"+how, 100*growMiB)
		must(run("mkntfs", "-F", "-q", "-L", "Pictures", v))
		at := filepath.Join(dir, "mount"+how)
		must(os.Mkdir(at, 0700))
		if err := run("ntfs-3g", v, at, "-o", "compression"); err != nil {
			t.Skip("cannot mount here:", err)
		}
		if how != "" {
			// The folder is marked compressed, and so is what is put into it.
			if err := run("python3", "-c", "import os,sys; os.setxattr(sys.argv[1], 'system.ntfs_attrib_be', bytes([0, 0, 8, 0x10]))", at); err != nil {
				_ = run("umount", at)
				t.Fatal(err)
			}
		}
		err := run("cp", "-r", tree+"/.", at)
		// A file with holes.
		h, herr := os.Create(filepath.Join(at, "holes.bin"))
		if herr == nil {
			_, _ = h.WriteAt([]byte("start"), 0)
			_, herr = h.WriteAt([]byte("end"), 5*growMiB)
			h.Close()
		}
		must(run("umount", at))
		must(err)
		must(herr)
		place(v, int64(1+i*150)*growMiB)
		kinds = append(kinds, ptNTFS)
	}
	want["holes.bin"] = append(append([]byte("start"), make([]byte, 5*growMiB-5)...), "end"...)
	for i, bits := range []string{"16", "32"} {
		v := volume("fat"+bits, 100*growMiB)
		must(run("mkfs.fat", "-F", bits, "-s", map[string]string{"16": "4", "32": "1"}[bits], "-n", "CARD", v))
		must(run("sh", "-c", "cd "+tree+" && LC_ALL=C.UTF-8 MTOOLS_SKIP_CHECK=1 mcopy -s -i "+v+" * ::"))
		place(v, int64(301+i*150)*growMiB)
		kinds = append(kinds, "FAT"+bits)
	}
	r := lpBlock{r: f, size: size}
	finds := lpLook(t, r, size, nil, false)
	if len(finds) != 4 {
		t.Fatalf("%+v", finds)
	}
	for i, find := range finds {
		if find.Kind != kinds[i] || find.Offset != int64(1+i*150)*growMiB || find.Label != []string{"Pictures", "Pictures", "CARD", "CARD"}[i] {
			t.Fatalf("%+v", find)
		}
		files, out := lpAll(t, lpDisk{r, size}, find)
		if len(out.Skips) != 0 {
			t.Fatalf("%s: %+v", find.Kind, out.Skips)
		}
		n := 0
		for name, b := range want {
			if name == "holes.bin" && find.Kind != ptNTFS {
				continue
			}
			got, ok := files[name]
			if n++; !ok || !bytes.Equal(got, b) {
				t.Errorf("%s %d: %s differs (%t, %d of %d bytes)", find.Kind, i, name, ok, len(got), len(b))
			}
		}
		if int64(n) != out.Files {
			t.Errorf("%s: %d files instead of %d", find.Kind, out.Files, n)
		}
	}
	// Every sector gives the same, and the last sector alone is enough.
	for _, i := range []int64{1, 151} {
		_, err := f.WriteAt(make([]byte, 512), i*growMiB)
		must(err)
	}
	if again := lpLook(t, r, size, nil, true); len(again) != 4 {
		t.Fatalf("%+v", again)
	}
}

func TestMoveLostUnpacksWhatNTFSPacks(t *testing.T) {
	packed, err := hex.DecodeString("38b08846232000204720410010a24701a045204400084501507900c045200524138805b4024a44ef0358028c091601484500be009e000401189000")
	if err != nil {
		t.Fatal(err)
	}
	want := "F# F# G A A G F# E D D E F# F# E E F# F# G A A G F# E D D E F# E D D E E F# D E F# G F# D E F# G F# E D E A F# F# G A A G F# E D D E F# E D D\x00"
	got, ok := lpLZNT1(packed, 65536)
	if !ok || len(got) != 65536 || string(got[:len(want)]) != want || !bytes.Equal(got[len(want):], make([]byte, 65536-len(want))) {
		t.Fatalf("%v %q", ok, got[:200])
	}
	// Anything can lie there after it was overwritten.
	random := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		b := make([]byte, random.Intn(300))
		random.Read(b)
		if len(b) > 1 {
			b[1] = 0xB0 | b[1]&0
		}
		if out, ok := lpLZNT1(b, 65536); ok && len(out) != 65536 {
			t.Fatal("not the full size")
		}
	}
}

func TestMoveLostNamesStayInTheirFolder(t *testing.T) {
	for name, want := range map[string]string{"..": "_", `..\..\x`: "", "CON": "_CON", "a:b": "a_b", "ends.": "ends_", "fine.txt": "fine.txt", "": "_", "a/b": "a_b"} {
		got := lpName(name, true)
		if want != "" && name != ".." && got != want || strings.ContainsAny(got, `\/:`) || strings.Trim(got, ".") == "" || flBadName(got, true) != "" {
			t.Errorf("%q became %q", name, got)
		}
	}
	x := newSpIndex("X")
	x.add(0, "a:b", 0, 1, 0)
	x.add(0, "A?B", 0, 1, 0)
	own := x.add(0, spRecordsName, spDir|spGroup, 0, 0)
	x.add(own, "$MFT", 0, 1, 0)
	x.arrange(true)
	items, bytesOf := lpPlan(x, []int32{0})
	if len(items) != 2 || bytesOf != 2 || strings.EqualFold(items[0].path, items[1].path) {
		t.Fatalf("%+v", items)
	}
	// The place they go to fails: that is no fault of the files.
	v := &lpVolume{x: x, copy: func(context.Context, int32, io.Writer) error { return nil }}
	if out, err := lpCopy(context.Background(), v, items, &lpHeld{files: map[string][]byte{}, full: true}, func(int64) {}); err == nil || len(out.Skips) != 0 {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestMoveWindowLostPartitions(t *testing.T) {
	f := ptTestFacts()
	e := &mvFakeEngine{facts: f}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabParts)
	// Also on the drive Windows runs from: nothing is written.
	m.pick(0, 401*growGiB)
	m.press("Find lost partitions…")
	m.press("Back")
	m.pick(7, growMiB)
	m.press("Find lost partitions…")
	m.shows("Looks where partitions usually start", "The drive is only read")
	m.press("Search")
	e.with(func() {
		e.lost.Finds, e.lost.Done, e.lost.Of, e.lost.Left = lpExample()[:1], 25, 100, 600
	})
	m.until("a find", func() bool { return len(m.s.lost.st.Finds) == 1 })
	m.shows("25%", "about 10 minutes left", "Family photos")
	m.shot("13-lost-search")
	if m.s.mayClose("") {
		t.Fatal("closes without a question")
	}
	m.s.shell.asking.Close()
	m.press("Stop")
	m.until("the end", func() bool { return !m.s.lost.st.Running })
	m.shows("You stopped the search")
	e.with(func() { e.lost.Finds, e.lost.Canceled = lpExample(), false })
	m.s.lost.st = e.LostStatus()
	m.s.render()
	m.shows("Partition without a name", "BitLocker")
	m.shot("13-lost")
	e.with(func() { e.lost.Finds = lpExample()[:1] })
	m.s.lost.st = e.LostStatus()
	m.s.render()
	m.press("Show files")
	m.shows("Reading the list of files")
	e.with(func() { e.lost.Running, e.lost.Index = false, lpExampleFiles() })
	m.until("the files", func() bool { return m.s.lost.st.Index != nil && !m.s.lost.st.Running })
	rows := func() string {
		l, all := m.s.lost.list, []string{}
		for _, k := range l.Rows() {
			all = append(all, l.Columns[0].Text(k))
		}
		return strings.Join(all, ", ")
	}
	if m.shows("Tick the files"); rows() != `Photos\, Letter.docx` {
		t.Fatal(rows())
	}
	if !m.button("Copy to…").Disabled {
		t.Fatal("copies nothing")
	}
	x := m.s.lost.st.Index
	photos := x.find(`Family photos\Photos`)
	l := m.s.lost.list
	l.Checked[fmt.Sprint(photos)] = true
	l.OnChecked()
	m.shows("3 files", "12")
	m.shot("13-lost-files")
	l = m.s.lost.list
	l.OnOpen(fmt.Sprint(photos))
	if m.shows("This whole folder is ticked"); rows() != `Summer\, Birthday.jpg, Broken.jpg` {
		t.Fatal(rows())
	}
	m.press("Up")
	e.picks = []string{`E:\Back`}
	m.press("Copy to…")
	m.until("the copy", func() bool { return m.s.lost.st.Running })
	if len(e.wanted) != 1 || e.wanted[0] != photos {
		t.Fatal(e.wanted)
	}
	e.with(func() {
		e.lost.Running, e.lost.Result = false, &lpResult{Folder: `E:\Back\Recovered`, Files: 2, Of: 3, Skips: []lpSkip{{`Photos\Broken.jpg`, errLost.Error()}}}
	})
	m.until("the result", func() bool { return !m.s.lost.st.Running })
	m.shows("2 files copied", "1 file or folder could not be copied")
	m.shot("13-lost-copied")
	m.press("What was not copied")
	m.shows("Not copied")
	m.press("Back")
	m.press("Back")
	m.press("Back")
	if m.s.lost.on {
		t.Fatal("no way back")
	}
}
