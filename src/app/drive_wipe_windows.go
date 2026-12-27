//go:build drivetoolkit

package main

// The Windows side of erasing a drive for good (rule 1017).

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/maphash"
	"time"

	"golang.org/x/sys/windows"
)

const (
	ioctlReinitializeMedia = 0x002D9640
	wpWindows              = 20348 // the first Windows that passes it on
	wpOwnMost              = 3 * time.Hour
)

// PartStop ends an erase for good early. Every other change is one step of
// Windows' own and is never stopped.
func (m *mvWindows) PartStop() { m.wipe.stop(false) }

func (m *mvWindows) wipeDrive(ctx context.Context, c ptChange, log mvLog) (int64, error) {
	method, before := uint32(0), map[int64]uint64{}
	seed := maphash.MakeSeed()
	if c.How == wpOwn {
		// Everything that can be known is asked before anything is erased.
		disk, err := shOpenDisk(c.Disk.Number)
		if err != nil {
			return 0, err
		}
		for _, property := range []uint32{hpDeviceProtocol, hpAdapterProtocol} {
			if method == 0 {
				method = wpMethod(hpNVMePage(windows.Handle(disk.Fd()), property, 1, 1, 0, 4096))
			}
		}
		disk.Close()
		if build := windows.RtlGetVersion().BuildNumber; method == 0 || build < wpWindows {
			log("Its own erase: method %d, Windows build %d.", method, build)
			return 0, errors.New("This drive, or this version of Windows, does not offer the drive's own erase. Nothing was changed. Choose Overwrite")
		}
		if before, err = wpRead(ctx, c.Disk, seed); err != nil {
			return 0, err
		}
		log("Its own erase: method %d. %d samples to compare.", method, len(before))
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	c.Key = "wipe"
	if _, err := m.script(context.Background(), "Change", c); err != nil {
		return 0, err
	}
	m.wipe.set(func(s *mvStatus) { s.Step = wpStepWrite })
	disk, held, err := m.wipeOpen(c.Disk, log)
	if err != nil {
		return 0, err
	}
	defer func() {
		for _, v := range held {
			v.Close()
		}
		_ = mvControl(disk, ioctlDiskUpdateProperties, nil)
		disk.Close()
	}()
	if c.How != wpOwn {
		return wpOverwrite(ctx, disk, c.Disk.Bytes, func(step int) {
			m.wipe.set(func(s *mvStatus) { s.Step = step })
			log("%s.", wpStepNames[step])
		}, m.wipe.count)
	}
	in := make([]byte, 16)
	for i, v := range []uint32{16, 16, uint32(wpOwnMost / time.Second), method} {
		binary.LittleEndian.PutUint32(in[4*i:], v)
	}
	if err := mvControl(disk, ioctlReinitializeMedia, in); err != nil {
		return 0, fmt.Errorf("The drive refused to erase itself. Choose Overwrite instead: %w", err)
	}
	m.wipe.set(func(s *mvStatus) { s.Step = wpStepCheck })
	log("The drive says it has erased itself.")
	// It can be away for a moment. The same drive has to answer.
	for try := 0; ; try++ {
		if f, ferr := m.fresh(); ferr != nil {
			err = ferr
		} else {
			err = wpSame(f, c.Disk)
		}
		if err == nil || try == 30 {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		return 0, fmt.Errorf("The drive did not come back after its own erase: %w", err)
	}
	after, err := wpRead(ctx, c.Disk, seed)
	if err != nil {
		return 0, fmt.Errorf("The erased drive could not be checked: %w", err)
	}
	if kept := wpKept(before, after); kept > 0 {
		return 0, fmt.Errorf("The drive said it erased itself, but %d of %d samples are still there. Choose Overwrite instead", kept, len(before))
	}
	return 0, nil
}

// wpRead takes samples of a drive, past the file cache.
func wpRead(ctx context.Context, d mvDisk, seed maphash.Seed) (map[int64]uint64, error) {
	disk, err := mvOpenVolume(fmt.Sprintf(`\\.\PhysicalDrive%d`, d.Number), windows.FILE_FLAG_NO_BUFFERING)
	if err != nil {
		return nil, err
	}
	defer disk.Close()
	return wpSamplesOf(ctx, disk, d.Bytes, seed)
}

// wipeOpen opens a drive whose partitions were just removed, and then makes
// sure once more that it is the right one: while it is open, its number
// cannot go to another drive.
func (m *mvWindows) wipeOpen(was mvDisk, log mvLog) (disk mvVolume, held []mvVolume, err error) {
	disk, err = mvOpenVolume(fmt.Sprintf(`\\.\PhysicalDrive%d`, was.Number), windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_OVERLAPPED)
	if err != nil {
		return disk, nil, fmt.Errorf("opening the drive: %w", err)
	}
	defer func() {
		if err != nil {
			for _, v := range held {
				v.Close()
			}
			disk.Close()
		}
	}()
	f, err := m.fresh()
	if err != nil {
		return disk, nil, err
	}
	if err = wpSame(f, was); err != nil {
		return disk, nil, err
	}
	// A stick can hold a volume without any partition table.
	volumes, err := wpVolumes(was.Number)
	if err != nil {
		return disk, nil, err
	}
	for _, name := range volumes {
		v, verr := mvLockVolume(mvNewPart{Volume: name})
		if verr != nil {
			return disk, held, verr
		}
		held = append(held, v)
		if err = mvControl(v, fsctlDismountVolume, nil); err != nil {
			return disk, held, err
		}
		log("Closed %s, which had no partition.", name)
	}
	return disk, held, nil
}

// wpVolumes are the volumes Windows still has on a drive.
func wpVolumes(number int) (out []string, err error) {
	name := make([]uint16, windows.MAX_PATH+1)
	h, err := windows.FindFirstVolume(&name[0], uint32(len(name)))
	if err != nil {
		return nil, err
	}
	defer windows.FindVolumeClose(h)
	for {
		volume := windows.UTF16ToString(name)
		disks, derr := vmVolumeDiskNumbers(volume)
		for _, d := range disks {
			if derr == nil && d == number {
				if len(disks) > 1 {
					return nil, errors.New("A volume on this drive also uses another drive. Nothing was overwritten")
				}
				out = append(out, volume)
			}
		}
		if err := windows.FindNextVolume(h, &name[0], uint32(len(name))); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return out, nil
			}
			return nil, err
		}
	}
}
