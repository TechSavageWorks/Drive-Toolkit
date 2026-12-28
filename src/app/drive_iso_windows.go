//go:build drivetoolkit

package main

// ISO files from folders are made by Windows' own image writer, IMAPI2FS
// (imapi2fs.dll). Discs are copied sector by sector (rule 1021).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dscImageClass = windows.GUID{Data1: 0x2c941fc5, Data2: 0x975b, Data3: 0x59be, Data4: [8]byte{0xa9, 0x60, 0x9a, 0x2a, 0x26, 0x28, 0x53, 0xa5}}
	dscImageIID   = windows.GUID{Data1: 0x2c941fe1, Data2: 0x975b, Data3: 0x59be, Data4: [8]byte{0xa9, 0x60, 0x9a, 0x2a, 0x26, 0x28, 0x53, 0xa5}}

	dscCreate     = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	dscOleaut     = windows.NewLazySystemDLL("oleaut32.dll")
	dscTextNew    = dscOleaut.NewProc("SysAllocStringLen")
	dscTextFree   = dscOleaut.NewProc("SysFreeString")
	dscFileStream = windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHCreateStreamOnFileEx")
)

// The methods used here, by their place in the tables of IMAPI2FS.
const (
	dscRelease = 2

	dscStreamRead = 3 // IStream

	dscImageRoot      = 7 // IFileSystemImage
	dscImageRoomSet   = 11
	dscImageLabelSet  = 15
	dscImageKindsSet  = 29
	dscImageResult    = 39
	dscImageNewFolder = 48
	dscImageNewFile   = 49
	dscImageStageSet  = 54

	dscItemWhenSet   = 14 // IFsiItem
	dscItemHiddenSet = 16
	dscItemNameIn    = 17
	dscFolderAdd     = 26 // IFsiDirectoryItem
	dscFileDataSet   = 23 // IFsiFileItem

	dscResultStream = 7 // IFileSystemImageResult
	dscResultBlocks = 9

	dscKindAll   = 7 // ISO 9660, Joliet and UDF
	dscKindUDF   = 4
	dscMostBlock = 0x7fffffff
	dscNameSure  = 100 // names up to this length always stay as they are

	ioctlCDTracks      = 0x00024000 // IOCTL_CDROM_READ_TOC
	ioctlCDLastSession = 0x00024038 // IOCTL_CDROM_GET_LAST_SESSION
	ioctlDVDStructure  = 0x00335140 // IOCTL_DVD_READ_STRUCTURE
)

// dscObject is an object of Windows; its memory is not Go's.
type dscObject struct{ table *[64]uintptr }

//go:uintptrescapes
func (o *dscObject) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.table[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return dscCode(r)
	}
	return nil
}

func (o *dscObject) free() {
	if o != nil {
		_ = o.call(dscRelease)
	}
}

func dscCode(r uintptr) error {
	if uint32(r)>>16 == 0x8007 {
		return flUse(syscall.Errno(uint32(r) & 0xffff))
	}
	return fmt.Errorf("Windows' image writer said 0x%08X", uint32(r))
}

// dscText is a text as these objects want it (BSTR).
func dscText(text string) (uintptr, error) {
	units, err := windows.UTF16FromString(text)
	if err != nil {
		return 0, err
	}
	b, _, _ := dscTextNew.Call(uintptr(unsafe.Pointer(&units[0])), uintptr(len(units)-1))
	if b == 0 {
		return 0, windows.ERROR_NOT_ENOUGH_MEMORY
	}
	return b, nil
}

// dscNew asks an object for a new one with this name.
func (o *dscObject) dscNew(method int, name string) (out *dscObject, err error) {
	b, err := dscText(name)
	if err != nil {
		return nil, err
	}
	defer dscTextFree.Call(b)
	err = o.call(method, b, uintptr(unsafe.Pointer(&out)))
	return out, err
}

func dscHidden(i fs.FileInfo) bool {
	a, ok := i.Sys().(*syscall.Win32FileAttributeData)
	return ok && a.FileAttributes&windows.FILE_ATTRIBUTE_HIDDEN != 0
}

// dscPath is a path as flLong and flOpen want it, also in a network.
func dscPath(p string) string {
	if strings.HasPrefix(p, `\\`) {
		return `UNC\` + p[2:]
	}
	return p
}

// dscDate is a time as OLE writes it, in days.
func dscDate(t time.Time) uintptr {
	_, zone := t.Zone()
	days := float64(t.Unix()+int64(zone))/86400 + 25569
	return uintptr(math.Float64bits(days))
}

// dscOpenFile keeps a file open for the image writer. Nobody can change it
// until it is closed.
func dscOpenFile(path string) (*dscObject, error) {
	name, err := flLong(dscPath(path))
	if err != nil {
		return nil, err
	}
	const readKeep = 0x20 // STGM_READ, STGM_SHARE_DENY_WRITE
	var s *dscObject
	r, _, _ := dscFileStream.Call(uintptr(unsafe.Pointer(name)), readKeep, windows.FILE_ATTRIBUTE_NORMAL, 0, 0, uintptr(unsafe.Pointer(&s)))
	if int32(r) < 0 {
		return nil, dscCode(r)
	}
	return s, nil
}

// dscPlace says why an ISO file cannot be made there.
func dscPlace(file string, bytes int64) error {
	if imKind(file) != imISO {
		return errors.New("The name must end with .iso")
	}
	folder := filepath.Dir(file)
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return errors.New("The folder for the ISO file was not found")
	}
	if _, err := os.Lstat(file); err == nil {
		return errors.New("There is already a file with this name. Choose another name")
	}
	if err := imPlace(folder, bytes >= 4*growGiB-dscRoom); err != nil {
		return err
	}
	room, err := bkFree(folder)
	if err != nil {
		return err
	}
	if room < bytes+dscRoom {
		return fmt.Errorf("Too little room there: the ISO file takes about %s, and %s is free", spSize(bytes), spSize(room))
	}
	return nil
}

// dscWrite makes the file under another name, lets do fill and check it, and
// gives it its own name only then.
func dscWrite(file string, log mvLog, do func(partial string, to *os.File) error) (err error) {
	partial := strings.TrimSuffix(file, filepath.Ext(file)) + ".partial.iso"
	to, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s is left from an earlier try. Delete it first", partial)
	}
	if err != nil {
		return fmt.Errorf("creating the ISO file: %w", dscCause(err))
	}
	defer func() {
		to.Close()
		if err != nil {
			if gone := bkClean(partial); gone != nil {
				log("The unfinished file %s could not be removed: %v", partial, gone)
			}
		}
	}()
	if err = do(partial, to); err != nil {
		return err
	}
	if _, there := os.Lstat(file); there == nil {
		return errors.New("Meanwhile another file got this name. Choose another name")
	}
	if err = os.Rename(partial, file); err != nil {
		return fmt.Errorf("giving the finished ISO file its name: %w", dscCause(err))
	}
	if info, err := os.Stat(file); err == nil {
		bkNow.mu.Lock()
		bkNow.size = info.Size()
		bkNow.mu.Unlock()
		log("The ISO file takes %s.", spSize(info.Size()))
	}
	return nil
}

func dscSaved(to *os.File) error {
	err := to.Sync()
	if e := to.Close(); err == nil {
		err = e
	}
	if err != nil {
		return fmt.Errorf("saving the ISO file: %w", dscCause(err))
	}
	return nil
}

// makeFolderISO puts a folder into an ISO file.
func (m *mvWindows) makeFolderISO(ctx context.Context, ask bkAsk, log mvLog) error {
	m.bkStep(dscStepLook, log)
	if info, err := os.Stat(ask.From); err != nil || !info.IsDir() {
		return errors.New("The folder was not found")
	}
	if dscInside(filepath.Dir(ask.File), ask.From) {
		return errors.New("The ISO file cannot be saved in the folder it is made of. Choose another place")
	}
	drive := filepath.Clean(ask.From) == filepath.VolumeName(ask.From)+`\`
	t, err := dscLook(ctx, os.DirFS(ask.From), drive, dscHidden)
	if err != nil {
		return err
	}
	if err := dscPlace(ask.File, t.Bytes); err != nil {
		return err
	}
	log("%s: %d files, %s.", ask.From, t.Files, spSize(t.Bytes))
	for _, l := range t.Links {
		log("Left out, a link: %s", l)
	}

	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(1)) { // S_FALSE
		return fmt.Errorf("Windows' image writer did not start: %w", err)
	}
	defer windows.CoUninitialize()
	open := map[*dscNode]*dscObject{}
	defer func() {
		for _, s := range open {
			s.free()
		}
	}()
	// Every file is opened first, so that one in use is known before anything is written.
	var closed []string
	var why error
	for _, f := range t.files() {
		if err := ctx.Err(); err != nil {
			return err
		}
		s, err := dscOpenFile(filepath.Join(ask.From, f.Path))
		if err != nil {
			log("%s: %v", f.Path, err)
			closed, why = append(closed, f.Path), err
			continue
		}
		open[f] = s
	}
	if len(closed) == 1 {
		return fmt.Errorf("This file cannot be read, so no ISO file was made: %s (%w). Close the programs that use it and try again", closed[0], why)
	} else if len(closed) > 1 {
		return fmt.Errorf("%s files cannot be read, so no ISO file was made: %s. Close the programs that use them and try again", hpNumber(int64(len(closed))), dscSome(closed))
	}
	if len(t.Links) > 0 {
		m.bkNote("Links to other places were left out: " + dscSome(t.Links) + ".")
	}
	if t.Plain != "" {
		m.bkNote("Because " + t.Plain + ", this ISO file has only the newer file system (UDF). Windows, macOS and Linux read it, but some old devices do not.")
	}

	return dscWrite(ask.File, log, func(partial string, to *os.File) error {
		stream, free, err := dscBuild(ctx, t, open, ask.Label)
		defer free()
		if err != nil {
			return err
		}
		var short []string
		t.each(func(n *dscNode, _ string) {
			if n.Made != "" {
				short = append(short, n.Made)
				log("Shortened name: %s is %s in the ISO file.", n.Path, n.Made)
			}
		})
		if len(short) > 0 {
			m.bkNote("Some names are too long for an ISO file and were shortened: " + dscSome(short) + ". The log lists all of them.")
		}
		m.bkStep(dscStepWrite, log)
		bkNow.set(func(s *mvStatus) { s.Total = stream.size })
		buf := make([]byte, growMiB)
		done := int64(0)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := stream.read(buf)
			if err != nil {
				return fmt.Errorf("reading the files: %w", err)
			}
			if n == 0 {
				break
			}
			if _, err := to.Write(buf[:n]); err != nil {
				return fmt.Errorf("writing the ISO file: %w", dscCause(err))
			}
			done += int64(n)
			bkNow.count("copy", int64(n))
		}
		if done != stream.size {
			return fmt.Errorf("Windows' image writer stopped after %d of %d bytes", done, stream.size)
		}
		if err := dscSaved(to); err != nil {
			return err
		}
		m.bkStep(dscStepCheck, log)
		return dscCompare(ctx, partial, ask.From, t)
	})
}

type dscStream struct {
	*dscObject
	size int64
}

func (s dscStream) read(b []byte) (int, error) {
	var n uint32
	err := s.call(dscStreamRead, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n)))
	return int(n), err
}

// dscBuild tells Windows' image writer what belongs into the file.
func dscBuild(ctx context.Context, t dscTree, open map[*dscNode]*dscObject, label string) (out dscStream, free func(), err error) {
	var all []*dscObject
	free = func() {
		for i := len(all) - 1; i >= 0; i-- {
			all[i].free()
		}
	}
	var image *dscObject
	r, _, _ := dscCreate.Call(uintptr(unsafe.Pointer(&dscImageClass)), 0, 1, uintptr(unsafe.Pointer(&dscImageIID)), uintptr(unsafe.Pointer(&image)))
	if int32(r) < 0 {
		return out, free, fmt.Errorf("This Windows has no image writer, so it cannot make ISO files: %w", dscCode(r))
	}
	all = append(all, image)
	kinds := uintptr(dscKindAll)
	if t.Plain != "" {
		kinds = dscKindUDF
	}
	for _, set := range []struct {
		method int
		value  uintptr
	}{{dscImageKindsSet, kinds}, {dscImageRoomSet, dscMostBlock}, {dscImageStageSet, 0}} {
		if err := image.call(set.method, set.value); err != nil {
			return out, free, fmt.Errorf("preparing the ISO file: %w", err)
		}
	}
	if label != "" {
		b, err := dscText(label)
		if err != nil {
			return out, free, err
		}
		err = image.call(dscImageLabelSet, b)
		dscTextFree.Call(b)
		if err != nil {
			return out, free, fmt.Errorf("Windows refused this disc name: %w", err)
		}
	}
	var root *dscObject
	if err := image.call(dscImageRoot, uintptr(unsafe.Pointer(&root))); err != nil {
		return out, free, fmt.Errorf("preparing the ISO file: %w", err)
	}
	all = append(all, root)
	var fill func(folder *dscObject, n *dscNode) error
	add := func(folder *dscObject, k *dscNode) error {
		method := dscImageNewFile
		if k.Dir {
			method = dscImageNewFolder
		}
		item, err := image.dscNew(method, k.Name)
		if err != nil {
			return err
		}
		defer item.free()
		if err := item.call(dscItemWhenSet, dscDate(k.When)); err != nil {
			return err
		}
		if k.Hidden {
			if err := item.call(dscItemHiddenSet, 0xffff); err != nil {
				return err
			}
		}
		if !k.Dir {
			if err := item.call(dscFileDataSet, uintptr(unsafe.Pointer(open[k]))); err != nil {
				return err
			}
		}
		if err := folder.call(dscFolderAdd, uintptr(unsafe.Pointer(item))); err != nil {
			return err
		}
		if len([]rune(k.Name)) > dscNameSure {
			var b *uint16
			if err := item.call(dscItemNameIn, dscKindUDF, uintptr(unsafe.Pointer(&b))); err != nil {
				return err
			}
			if made := windows.UTF16PtrToString(b); made != k.Name {
				k.Made = made
			}
			dscTextFree.Call(uintptr(unsafe.Pointer(b)))
		}
		if k.Dir {
			return fill(item, k)
		}
		return nil
	}
	fill = func(folder *dscObject, n *dscNode) error {
		for _, k := range n.Kids {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := add(folder, k); err != nil {
				var named *dscNamed
				if errors.Is(err, context.Canceled) || errors.As(err, &named) {
					return err
				}
				return &dscNamed{k.Path, err}
			}
		}
		return nil
	}
	if err := fill(root, t.Root); err != nil {
		return out, free, err
	}
	var result *dscObject
	if err := image.call(dscImageResult, uintptr(unsafe.Pointer(&result))); err != nil {
		return out, free, fmt.Errorf("putting the ISO file together: %w", err)
	}
	all = append(all, result)
	var blocks int32
	if err := result.call(dscResultBlocks, uintptr(unsafe.Pointer(&blocks))); err != nil {
		return out, free, err
	}
	if err := result.call(dscResultStream, uintptr(unsafe.Pointer(&out.dscObject))); err != nil {
		return out, free, err
	}
	all = append(all, out.dscObject)
	out.size = int64(blocks) * dscSector
	return out, free, nil
}

// dscNamed is what went wrong with one file.
type dscNamed struct {
	path string
	err  error
}

func (e *dscNamed) Error() string {
	return fmt.Sprintf("%s could not be put into the ISO file: %v", e.path, e.err)
}
func (e *dscNamed) Unwrap() error { return e.err }

// dscCompare opens the new file the way a person would, without a drive
// letter, and compares every file in it with the original.
func dscCompare(ctx context.Context, partial, from string, t dscTree) error {
	h, err := imOpen(partial, virtualDiskAccessAttachRO|virtualDiskAccessGetInfo)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h) // this also closes the drive
	how := permAttachVirtualDiskParametersV1{Version: 1}
	if code, _, _ := permAttachVirtualDiskProc.Call(uintptr(h), 0, attachVirtualDiskFlagReadOnly|attachVirtualDiskFlagNoDriveLtr, 0, uintptr(unsafe.Pointer(&how)), 0); code != 0 {
		return imError(code)
	}
	device, err := imDrive(h)
	if err != nil {
		return err
	}
	disc := strings.TrimPrefix(device, `\\.\`)
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if _, err = os.ReadDir(`\\?\` + disc + `\`); err == nil {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(until) {
			return fmt.Errorf("Windows cannot read the new ISO file: %w", dscCause(err))
		}
	}
	err = nil
	t.each(func(f *dscNode, made string) {
		if err != nil {
			return
		}
		if err = ctx.Err(); err != nil {
			return
		}
		if f.Dir {
			_, err = os.Stat(`\\?\` + disc + `\` + made)
		} else {
			err = dscSame(ctx, disc+`\`+made, dscPath(filepath.Join(from, f.Path)), f.Bytes)
		}
		if err != nil && ctx.Err() == nil {
			err = fmt.Errorf("%s is not the same in the ISO file: %w", f.Path, dscCause(err))
		}
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func dscSame(ctx context.Context, made, original string, size int64) error {
	x, ix, err := flOpen(made, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(x)
	y, iy, err := flOpen(original, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(y)
	if flSize(ix) != flSize(iy) {
		return fmt.Errorf("it has %d bytes instead of %d", flSize(ix), flSize(iy))
	}
	if size == 0 && flSize(iy) == 0 {
		return nil
	}
	same, err := flSame(ctx, x, y, func(n int64) { bkNow.count("check", (n+dscSector-1)/dscSector*dscSector) })
	if err == nil && !same {
		err = errors.New("its content differs. The drive it is saved on may be failing")
	}
	return err
}

// Discs lists the drives for discs. It asks them what is in them, so it runs
// only after a button was pressed.
func (m *mvWindows) Discs() ([]dscDisc, error) {
	spQuiet.Do(func() { windows.SetErrorMode(windows.SEM_FAILCRITICALERRORS) })
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	var out []dscDisc
	for i := 0; i < 26; i++ {
		letter := string(rune('A' + i))
		root, _ := windows.UTF16PtrFromString(letter + `:\`)
		if mask&(1<<i) == 0 || windows.GetDriveType(root) != windows.DRIVE_CDROM {
			continue
		}
		d := dscDisc{Letter: letter}
		f, size, err := dscOpenDisc(letter)
		if err != nil {
			d.Why = "There is no disc in this drive, or it cannot be read"
		} else {
			d.Bytes, d.Why = size, dscDiscBlock(f)
			f.Close()
			var label [windows.MAX_PATH + 1]uint16
			_ = windows.GetVolumeInformation(root, &label[0], uint32(len(label)), nil, nil, nil, nil, 0)
			d.Label = windows.UTF16ToString(label[:])
		}
		out = append(out, d)
	}
	return out, nil
}

func dscOpenDisc(letter string) (*os.File, int64, error) {
	name, err := windows.UTF16PtrFromString(`\\.\` + letter + ":")
	if err != nil {
		return nil, 0, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, 0, err
	}
	length := make([]byte, 8)
	if _, err := vmDeviceIoControl(h, ioctlDiskGetLengthInfo, nil, length); err != nil {
		windows.CloseHandle(h)
		return nil, 0, err
	}
	size := int64(binary.LittleEndian.Uint64(length)) / dscSector * dscSector
	if size <= 0 {
		windows.CloseHandle(h)
		return nil, 0, errors.New("The disc is empty")
	}
	// The end of a disc can lie behind the end of its file system.
	_, _ = vmDeviceIoControl(h, fsctlAllowExtendedDASD, nil, nil)
	return os.NewFile(uintptr(h), letter+":"), size, nil
}

// dscDiscBlock says why no ISO file can be made of a disc, or "".
func dscDiscBlock(f *os.File) string {
	h := windows.Handle(f.Fd())
	toc := make([]byte, 4+100*8)
	if n, err := vmDeviceIoControl(h, ioctlCDTracks, nil, toc); err == nil {
		if sound, _ := dscTracks(toc[:n]); sound > 0 {
			return "This disc holds music tracks. An ISO file can hold only files"
		}
	}
	if dscSessions(f) > 1 {
		return "This disc was burned in several sessions, which an ISO file cannot hold. Make an ISO file from its files instead: choose this drive as the folder"
	}
	ask := make([]byte, 24) // DVD_READ_STRUCTURE
	ask[8] = 1              // DvdCopyrightDescriptor
	answer := make([]byte, 8)
	if n, err := vmDeviceIoControl(h, ioctlDVDStructure, ask, answer); err == nil && n >= 5 && answer[4] != 0 {
		return "This disc is copy-protected. Drive Toolkit does not copy such discs"
	}
	return ""
}

// dscSessions is in how many goes a disc was burned, or 0 when Windows does
// not know.
func dscSessions(f *os.File) int {
	last := make([]byte, 12) // CDROM_TOC_SESSION_DATA
	if n, err := vmDeviceIoControl(windows.Handle(f.Fd()), ioctlCDLastSession, nil, last); err != nil || n < 4 {
		return 0
	}
	return int(last[3])
}

// makeDiscISO copies a disc into an ISO file, byte for byte.
func (m *mvWindows) makeDiscISO(ctx context.Context, ask bkAsk, log mvLog) error {
	m.bkStep(dscStepLook, log)
	disc, size, err := dscOpenDisc(ask.From)
	if err != nil {
		return fmt.Errorf("The disc in %s: cannot be read: %w", ask.From, err)
	}
	defer disc.Close()
	if why := dscDiscBlock(disc); why != "" {
		return errors.New(why)
	}
	if err := dscPlace(ask.File, size); err != nil {
		return err
	}
	ends := int64(0)
	if dscSessions(disc) == 1 {
		ends = dscHolds(disc)
	}
	log("The disc in %s: holds %s.", ask.From, spSize(size))
	return dscWrite(ask.File, log, func(partial string, to *os.File) error {
		m.bkStep(dscStepWrite, log)
		bkNow.set(func(s *mvStatus) { s.Total = size })
		sum := sha256.New()
		done, err := dscCopy(ctx, disc, size, ends, io.MultiWriter(to, sum), func(n int64) { bkNow.count("copy", n) })
		if err != nil {
			return err
		}
		if done < size {
			log("The last %d sectors of the disc hold nothing and cannot be read, which is usual for a burned disc. They were left out.", (size-done)/dscSector)
			bkNow.set(func(s *mvStatus) { s.Total = done })
		}
		if err := dscSaved(to); err != nil {
			return err
		}
		m.bkStep(dscStepCheck, log)
		h, _, err := flOpen(dscPath(partial), windows.FILE_FLAG_NO_BUFFERING)
		if err != nil {
			return fmt.Errorf("opening the ISO file again: %w", err)
		}
		defer windows.CloseHandle(h)
		again, r := sha256.New(), newFlReader(h)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			b, err := r.next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return fmt.Errorf("reading the ISO file again: %w", err)
			}
			again.Write(b)
			bkNow.count("check", int64(len(b)))
		}
		if !bytes.Equal(sum.Sum(nil), again.Sum(nil)) {
			return errors.New("The ISO file is not the same as the disc. The drive it is saved on may be failing")
		}
		runtime.KeepAlive(disc)
		return nil
	})
}
