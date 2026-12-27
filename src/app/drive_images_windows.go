//go:build drivetoolkit

package main

// Windows opens disk images itself, through virtdisk.dll (rule 1015).

import (
	"context"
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
	imIsWritable   = 0x00070024 // IOCTL_DISK_IS_WRITABLE
	imDeviceNumber = 0x002D1080 // IOCTL_STORAGE_GET_DEVICE_NUMBER
)

var imAllProc = permVirtdiskDLL.NewProc("GetAllAttachedVirtualDiskPhysicalPaths")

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

// imOpenV2 is OPEN_VIRTUAL_DISK_PARAMETERS in its second version, which needs
// VIRTUAL_DISK_ACCESS_NONE and doesn't know ISO files.
type imOpenV2 struct {
	Version, GetInfoOnly, ReadOnly uint32
	Resiliency                     windows.GUID
	_                              [16]byte
}

func imOpen(file string, access uintptr) (windows.Handle, error) {
	how := permOpenVirtualDiskParametersV1{Version: 1, RWDepth: 1}
	return imOpenAs(file, access, unsafe.Pointer(&how))
}

// imOpened opens an image that is open as a drive already, and does something
// with it. Windows refuses the first way for one that may be changed (seen
// 2026-12-27), so the others follow.
func imOpened(file string, access uintptr, do func(windows.Handle) error) error {
	first := permOpenVirtualDiskParametersV1{Version: 1, RWDepth: 1}
	reads := permOpenVirtualDiskParametersV1{Version: 1}
	second, asks := imOpenV2{Version: 2}, imOpenV2{Version: 2, GetInfoOnly: 1}
	var failed []error
	for _, way := range []struct {
		access uintptr
		how    unsafe.Pointer
	}{{access, unsafe.Pointer(&first)}, {0, unsafe.Pointer(&second)}, {0, unsafe.Pointer(&asks)}, {access, unsafe.Pointer(&reads)}} {
		if way.access == 0 && imKind(file) == imISO {
			continue
		}
		h, err := imOpenAs(file, way.access, way.how)
		if err == nil {
			err = do(h)
			windows.CloseHandle(h)
		}
		if err == nil {
			return nil
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

func imOpenAs(file string, access uintptr, how unsafe.Pointer) (windows.Handle, error) {
	kind := imKind(file)
	if kind == 0 {
		return 0, errors.New("Choose an ISO, VHD or VHDX file")
	}
	path, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return 0, err
	}
	storage := permVirtualStorageType{DeviceID: kind, VendorID: permMicrosoftVendorGUID}
	var h windows.Handle
	code, _, _ := permOpenVirtualDiskProc.Call(uintptr(unsafe.Pointer(&storage)), uintptr(unsafe.Pointer(path)), access, 0, uintptr(how), uintptr(unsafe.Pointer(&h)))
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
	return imDrive(h)
}

// imDrive is Windows' name for the drive of an image that is open as one.
func imDrive(h windows.Handle) (string, error) {
	name := make([]uint16, 260)
	bytes := uint32(len(name) * 2)
	if code, _, _ := permGetVirtDiskPhysProc.Call(uintptr(h), uintptr(unsafe.Pointer(&bytes)), uintptr(unsafe.Pointer(&name[0]))); code != 0 {
		return "", imError(code)
	}
	return windows.UTF16ToString(name), nil
}

func imDetach(file string) error {
	err := imOpened(file, virtualDiskAccessDetach, func(h windows.Handle) error {
		if code, _, _ := permDetachVirtualDiskProc.Call(uintptr(h), 0, 0); code != 0 {
			return syscall.Errno(code)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("Windows could not close the disk image: %w", err)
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

// imFind asks Windows which drive an image is open as.
func imFind(file string) (imImage, error) {
	out := imImage{File: file, ReadOnly: true}
	err := imOpened(file, virtualDiskAccessGetInfo, func(h windows.Handle) (err error) {
		out.Device, err = imDrive(h)
		return err
	})
	if err != nil {
		return out, err
	}
	if imKind(file) == imISO {
		return out, nil
	}
	drive, err := imAsk(out.Device)
	if err != nil {
		return out, err
	}
	defer windows.CloseHandle(drive)
	_, err = vmDeviceIoControl(drive, imIsWritable, nil, nil)
	out.ReadOnly = err != nil
	return out, nil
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
	files, err := imFiles()
	if err != nil {
		return nil, err
	}
	var out []imImage
	for _, file := range files {
		image, err := imFind(file)
		if err != nil {
			continue // one that Windows or another program keeps for itself
		}
		image.Letters = imLetters(image.Device)
		out = append(out, image)
	}
	return out, nil
}

// imFiles names every image that is open as a drive. What Windows calls their
// physical paths here are the files, not the drives (seen 2026-12-27).
func imFiles() ([]string, error) {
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
	if now, err := imFind(image.File); err != nil || !strings.EqualFold(now.Device, image.Device) {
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
	if st := m.change(context.Background(), ptChange{Do: ptSetUp, Disk: d}); st.Error != "" {
		return out, errors.New(st.Error)
	}
	if d, err = find(); err != nil {
		return out, err
	}
	free := ptFree(d)
	if len(free) == 0 {
		return out, errors.New(ptNoRoom)
	}
	if st := m.change(context.Background(), ptChange{Do: ptCreate, Disk: d, Part: free[0], Bytes: free[0].Bytes / growMiB * growMiB, Letter: n.Letter, Label: n.Label, FS: ptNTFS}); st.Error != "" {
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
