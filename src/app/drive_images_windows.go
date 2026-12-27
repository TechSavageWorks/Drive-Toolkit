//go:build drivetoolkit

package main

// Windows opens disk images itself, through virtdisk.dll (rule 1015).

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	imAccessChange = 0x00020000 // VIRTUAL_DISK_ACCESS_ATTACH_RW
	imStays        = 0x00000004 // ATTACH_VIRTUAL_DISK_FLAG_PERMANENT_LIFETIME
	imReadOnly     = 0x00000004 // DEPENDENT_DISK_FLAG_READ_ONLY
	imHostOfDisk   = 0x00000003 // GET_STORAGE_DEPENDENCY_FLAG_HOST_VOLUMES | _DISK_HANDLE
	imDeviceNumber = 0x002D1080 // IOCTL_STORAGE_GET_DEVICE_NUMBER
)

var (
	imAllProc     = permVirtdiskDLL.NewProc("GetAllAttachedVirtualDiskPhysicalPaths")
	imDependsProc = permVirtdiskDLL.NewProc("GetStorageDependencyInformation")
)

func imError(code uintptr) error {
	switch err := syscall.Errno(code); err {
	case 0:
		return nil
	case windows.ERROR_SHARING_VIOLATION:
		return errors.New("Another program uses this file, or it is already open as a drive")
	case windows.ERROR_ACCESS_DENIED, windows.ERROR_WRITE_PROTECT:
		return errors.New("Windows may not change this file. Open it without Allow changes")
	case windows.ERROR_FILE_CORRUPT, windows.ERROR_UNRECOGNIZED_VOLUME, 0xC03A0005, 0xC03A0009:
		return errors.New("This file is damaged or is no disk image")
	default:
		return fmt.Errorf("Windows could not open the disk image: %w", err)
	}
}

func imOpen(file string, access uintptr) (windows.Handle, error) {
	kind := imKind(file)
	if kind == 0 {
		return 0, errors.New("Choose an ISO, VHD or VHDX file")
	}
	path, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return 0, err
	}
	storage := permVirtualStorageType{DeviceID: kind, VendorID: permMicrosoftVendorGUID}
	how := permOpenVirtualDiskParametersV1{Version: 1, RWDepth: 1}
	var h windows.Handle
	code, _, _ := permOpenVirtualDiskProc.Call(uintptr(unsafe.Pointer(&storage)), uintptr(unsafe.Pointer(path)), access, 0, uintptr(unsafe.Pointer(&how)), uintptr(unsafe.Pointer(&h)))
	return h, imError(code)
}

// imAttach shows a disk image as a drive until it is closed or Windows
// restarts, and returns Windows' name for that drive.
func imAttach(file string, change bool) (string, error) {
	access, flags := uintptr(virtualDiskAccessAttachRO|virtualDiskAccessGetInfo), uintptr(attachVirtualDiskFlagReadOnly|imStays)
	if change {
		access, flags = imAccessChange|virtualDiskAccessGetInfo, imStays
	}
	h, err := imOpen(file, access)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	how := permAttachVirtualDiskParametersV1{Version: 1}
	if code, _, _ := permAttachVirtualDiskProc.Call(uintptr(h), 0, flags, 0, uintptr(unsafe.Pointer(&how)), 0); code != 0 {
		return "", imError(code)
	}
	name := make([]uint16, 260)
	bytes := uint32(len(name) * 2)
	if code, _, _ := permGetVirtDiskPhysProc.Call(uintptr(h), uintptr(unsafe.Pointer(&bytes)), uintptr(unsafe.Pointer(&name[0]))); code != 0 {
		return "", imError(code)
	}
	return windows.UTF16ToString(name), nil
}

func imDetach(file string) error {
	h, err := imOpen(file, virtualDiskAccessDetach)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if code, _, _ := permDetachVirtualDiskProc.Call(uintptr(h), 0, 0); code != 0 {
		return fmt.Errorf("Windows could not close the disk image: %w", syscall.Errno(code))
	}
	return nil
}

func imNumber(device string) (int, bool) {
	const start = `\\.\physicaldrive`
	if !strings.HasPrefix(strings.ToLower(device), start) {
		return 0, false
	}
	n, err := strconv.Atoi(device[len(start):])
	return n, err == nil
}

// imAsk opens a drive only to ask Windows about it, not to read it.
func imAsk(device string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(device)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

// imDevice tells two names of the same drive apart from others.
func imDevice(device string) (kind, number uint32, ok bool) {
	h, err := imAsk(device)
	if err != nil {
		return 0, 0, false
	}
	defer windows.CloseHandle(h)
	out := make([]byte, 12)
	if n, err := vmDeviceIoControl(h, imDeviceNumber, nil, out); err != nil || n < 12 {
		return 0, 0, false
	}
	return binary.LittleEndian.Uint32(out), binary.LittleEndian.Uint32(out[4:]), true
}

func imLetters(device string) []string {
	kind, number, ok := imDevice(device)
	mask, err := windows.GetLogicalDrives()
	if !ok || err != nil {
		return nil
	}
	var out []string
	for i := 0; i < 26; i++ {
		letter := string(rune('A' + i))
		if mask&(1<<i) == 0 {
			continue
		}
		if k, n, ok := imDevice(`\\.\` + letter + ":"); ok && k == kind && n == number {
			out = append(out, letter)
		}
	}
	return out
}

// imFile finds the file behind a drive that Windows made from an image.
func imFile(device string) (file string, readOnly bool, err error) {
	name, err := windows.UTF16PtrFromString(device)
	if err != nil {
		return "", false, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", false, err
	}
	defer windows.CloseHandle(h)
	const head, entry = 8, 64
	room := make([]uint64, 1<<13) // the names lie behind the entries; keeps them aligned
	*(*uint32)(unsafe.Pointer(&room[0])) = 2
	used := uint32(0)
	if code, _, _ := imDependsProc.Call(uintptr(h), imHostOfDisk, uintptr(len(room)*8), uintptr(unsafe.Pointer(&room[0])), uintptr(unsafe.Pointer(&used))); code != 0 {
		return "", false, syscall.Errno(code)
	}
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&room[0])), len(room)*8)
	// An image can lie on the drive of another image. The nearest file is the
	// one that is open here.
	at, near := 0, uint32(0)
	for i := 0; i < int(binary.LittleEndian.Uint32(raw[4:])) && head+(i+1)*entry <= len(raw); i++ {
		if level := binary.LittleEndian.Uint32(raw[head+i*entry+28:]); at == 0 || level < near {
			at, near = head+i*entry, level
		}
	}
	if at == 0 {
		return "", false, errors.New("Windows named no file")
	}
	text := func(field int) string {
		from := uintptr(binary.LittleEndian.Uint64(raw[at+field:]))
		start := uintptr(unsafe.Pointer(&room[0]))
		if from < start || from >= start+uintptr(len(raw)) {
			return ""
		}
		var units []uint16
		for i := int(from - start); i+1 < len(raw); i += 2 {
			u := binary.LittleEndian.Uint16(raw[i:])
			if u == 0 {
				break
			}
			units = append(units, u)
		}
		return windows.UTF16ToString(units)
	}
	volume, inside := text(40), text(56)
	if inside == "" {
		return "", false, errors.New("Windows did not name the file")
	}
	root := strings.TrimSuffix(volume, `\`)
	if strings.HasPrefix(volume, `\\?\Volume{`) {
		if paths, err := imRoots(root + `\`); err == nil && len(paths) > 0 {
			root = strings.TrimSuffix(paths[0], `\`)
		}
	}
	return root + `\` + strings.TrimPrefix(inside, `\`), binary.LittleEndian.Uint32(raw[at:])&imReadOnly != 0, nil
}

func imRoots(volume string) ([]string, error) {
	name, err := windows.UTF16PtrFromString(volume)
	if err != nil {
		return nil, err
	}
	out, n := make([]uint16, 4096), uint32(0)
	if err := windows.GetVolumePathNamesForVolumeName(name, &out[0], uint32(len(out)), &n); err != nil {
		return nil, err
	}
	return imList(out), nil
}

// imList takes texts apart that Windows returns one behind the other.
func imList(units []uint16) (out []string) {
	for from, i := 0, 0; i < len(units); i++ {
		if units[i] != 0 {
			continue
		}
		if i == from {
			break
		}
		out = append(out, windows.UTF16ToString(units[from:i]))
		from = i + 1
	}
	return out
}

// Images lists the disk images that are open. It asks Windows and reads
// nothing from a drive.
func (m *mvWindows) Images() ([]imImage, error) {
	devices, err := imDevices()
	if err != nil {
		return nil, err
	}
	var out []imImage
	for _, device := range devices {
		file, readOnly, err := imFile(device)
		if err != nil {
			continue // one that Windows or another program keeps for itself
		}
		out = append(out, imImage{File: file, Device: device, ReadOnly: readOnly, Letters: imLetters(device)})
	}
	return out, nil
}

// imDevices names every drive that Windows made from an image.
func imDevices() ([]string, error) {
	bytes := uint32(16384)
	for try := 0; ; try++ {
		names := make([]uint16, bytes/2+1)
		code, _, _ := imAllProc.Call(uintptr(unsafe.Pointer(&bytes)), uintptr(unsafe.Pointer(&names[0])))
		if syscall.Errno(code) == windows.ERROR_INSUFFICIENT_BUFFER && try < 3 {
			continue
		}
		if code != 0 {
			return nil, fmt.Errorf("Windows did not list the open disk images: %w", syscall.Errno(code))
		}
		return imList(names), nil
	}
}

func (m *mvWindows) ImageOpen(file string, change bool) (imImage, error) {
	out := imImage{File: file, ReadOnly: !change}
	if !m.app.beginCriticalOperation() {
		return out, errors.New("An update is being installed")
	}
	defer m.app.endCriticalOperation()
	if change {
		if imKind(file) == imISO {
			return out, errors.New("An ISO file can only be read")
		}
		if v, _, _, _, err := bkLoad(file); err == nil {
			v.Close()
			return out, errors.New("This is a backup made by Drive Toolkit. It could no longer be restored after a change, so it opens only without Allow changes")
		}
	}
	if err := imPlace(filepath.Dir(file), false); err != nil {
		return out, err
	}
	device, err := imAttach(file, change)
	if err != nil {
		return out, err
	}
	out.Device = device
	if n, ok := imNumber(device); ok {
		if err := permBringDiskOnline(n); err != nil {
			return out, fmt.Errorf("The file is open, but Windows left the drive offline: %w", err)
		}
	}
	for until := time.Now().Add(8 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		if out.Letters = imLetters(device); len(out.Letters) > 0 || time.Now().After(until) {
			return out, nil
		}
	}
}

// ImageClose closes an image that nothing uses.
func (m *mvWindows) ImageClose(image imImage) error {
	if !m.app.beginCriticalOperation() {
		return errors.New("An update is being installed")
	}
	defer m.app.endCriticalOperation()
	// It may have been closed and another file opened in its place.
	if file, _, err := imFile(image.Device); err != nil || !strings.EqualFold(file, image.File) {
		return errors.New("This disk image is no longer open")
	}
	if n, ok := imNumber(image.Device); ok {
		list, err := vmDiskVolumes(n)
		if err != nil {
			return err
		}
		var locked []mvVolume
		defer func() {
			for _, v := range locked {
				v.Close()
			}
		}()
		for _, volume := range list {
			v, err := mvOpenVolume(volume.Name, 0)
			if err != nil {
				return fmt.Errorf("Windows could not check whether the drive is still used: %w", err)
			}
			locked = append(locked, v)
			for try := 0; ; try++ {
				if err = mvControl(v, fsctlLockVolume, nil); err == nil {
					break
				}
				if try == 6 {
					return errors.New("Programs still use files on it. Close them first. The Unlock page shows which ones")
				}
				time.Sleep(300 * time.Millisecond)
			}
			_ = mvControl(v, fsctlDismountVolume, nil)
		}
	}
	return imDetach(image.File)
}

// ImageCreate makes an empty disk image, opens it and formats it with NTFS.
func (m *mvWindows) ImageCreate(n imNew) (out imImage, err error) {
	if err := n.check(); err != nil {
		return out, err
	}
	if !m.app.beginCriticalOperation() {
		return out, errors.New("An update is being installed")
	}
	defer m.app.endCriticalOperation()
	folder := filepath.Dir(n.File)
	if err := imPlace(folder, n.Bytes >= 4*growGiB); err != nil {
		return out, err
	}
	if n.Whole {
		if free, err := bkFree(folder); err != nil {
			return out, err
		} else if free < n.Bytes+64*growMiB {
			return out, fmt.Errorf("Too little room there: %s is free", vmFormatBytes(free))
		}
	}
	if imKind(n.File) == imVHD {
		v, err := createVHD(n.File, n.Bytes, n.Whole)
		if err == nil {
			err = v.file.Close()
		}
		if err != nil {
			return out, imMade(err)
		}
	} else {
		v, err := createVHDXWithBlockSize(n.File, n.Bytes, bkBlock, n.Whole)
		if err == nil {
			err = v.Close()
		}
		if err != nil {
			return out, imMade(err)
		}
	}
	open := false
	defer func() {
		if err != nil {
			if open {
				_ = imDetach(n.File)
			}
			_ = bkClean(n.File) // made above, and empty
		}
	}()
	device, err := imAttach(n.File, true)
	if err != nil {
		return out, err
	}
	open = true
	number, ok := imNumber(device)
	if !ok {
		return out, errors.New("Windows opened the file as something other than a drive")
	}
	if err := permBringDiskOnline(number); err != nil {
		return out, err
	}
	find := func() (mvDisk, error) {
		for try := 0; ; try++ {
			f, err := m.fresh()
			if err != nil {
				return mvDisk{}, err
			}
			if d := f.disk(number); d != nil && d.Bytes == n.Bytes {
				return *d, nil
			}
			if try == 5 {
				return mvDisk{}, errors.New("Windows did not show the new drive")
			}
			time.Sleep(time.Second)
		}
	}
	d, err := find()
	if err != nil {
		return out, err
	}
	if st := m.change(ptChange{Do: ptSetUp, Disk: d}); st.Error != "" {
		return out, errors.New(st.Error)
	}
	if d, err = find(); err != nil {
		return out, err
	}
	free := ptFree(d)
	if len(free) == 0 {
		return out, errors.New(ptNoRoom)
	}
	if st := m.change(ptChange{Do: ptCreate, Disk: d, Part: free[0], Bytes: free[0].Bytes / growMiB * growMiB, Letter: n.Letter, Label: n.Label, FS: ptNTFS}); st.Error != "" {
		return out, errors.New(st.Error)
	}
	return imImage{File: n.File, Device: device, Letters: []string{n.Letter}}, nil
}

func imMade(err error) error {
	if errors.Is(err, os.ErrExist) {
		return errors.New("There is already a file with this name. Choose another name")
	}
	return fmt.Errorf("The disk image could not be created: %w", err)
}

// PickImage asks for a disk image, with all also an ISO file.
func (m *mvWindows) PickImage(title, at string, all bool) (string, error) {
	filter := "Backups (*.vhdx)\x00*.vhdx\x00\x00"
	if all {
		filter = "Disk images (*.iso, *.vhd, *.vhdx)\x00*.iso;*.vhd;*.vhdx\x00\x00"
	}
	path, ok, err := chooseFileWith(title, filter, at, 0)
	if err != nil || !ok {
		return "", err
	}
	return path, nil
}

// ImageShow opens a drive in Explorer.
func (m *mvWindows) ImageShow(letter string) error { return mvExplorer(letter + `:\`) }
