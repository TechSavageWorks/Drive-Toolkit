//go:build drivetoolkit

package main

// The Windows side of FAT32 (rule 1016).

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/windows"
)

const ioctlSetPartitionInfo = 0x0007C008 // of an MBR drive: the type, one byte

// asFAT32 finishes a partition that Windows just formatted. A large one was
// formatted as exFAT, after all of the script's checks, and becomes FAT32
// here. Cameras and the like also want the right type in an MBR table.
func (m *mvWindows) asFAT32(c ptChange, log mvLog) error {
	size := c.Bytes
	if c.Do == ptFormat {
		size = c.Part.Bytes
	}
	find := func() (mvDisk, mvPart, error) {
		f, err := m.fresh()
		if err != nil {
			return mvDisk{}, mvPart{}, err
		}
		if d := f.disk(c.Disk.Number); d != nil && d.UniqueID == c.Disk.UniqueID && d.Serial == c.Disk.Serial && d.Bytes == c.Disk.Bytes {
			for _, p := range d.Parts {
				if p.Offset == c.Part.Offset && p.Bytes == size && p.Volume != "" {
					return *d, p, nil
				}
			}
		}
		return mvDisk{}, mvPart{}, errors.New("The partition did not come back. Press Refresh")
	}
	d, p, err := find()
	if err != nil {
		return err
	}
	own := ftOwn(c.FS, size)
	if !own && d.Style != "MBR" {
		return nil
	}
	if p.Needed || p.PageFile || p.Used > growGiB || own && p.FS != ptExFAT || !own && p.FS != ptFAT32 {
		return errors.New("This is not the partition that was just formatted. Nothing more was changed")
	}
	v, err := mvLockVolume(mvNewPart{Volume: p.Volume})
	if err != nil {
		return err
	}
	defer v.Close()
	if own {
		now := time.Now()
		plan, err := ftLayout(size, d.Sector, p.Offset, uint32(now.Unix())^uint32(now.Nanosecond()))
		if err != nil {
			return err
		}
		log("Writing FAT32: %d clusters of %d bytes, tables of %d sectors.", plan.Clusters, plan.Each*plan.Sector, plan.Table)
		if err := ftWrite(context.Background(), v, plan); err != nil {
			return fmt.Errorf("The partition could not be formatted as FAT32. Format it again: %w", err)
		}
	}
	if d.Style == "MBR" {
		if err := mvControl(v, ioctlSetPartitionInfo, []byte{0x0C}); err != nil {
			return fmt.Errorf("The partition is FAT32, but Windows did not mark it so in the partition table: %w", err)
		}
	}
	if err := mvRelease(v); err != nil {
		return err
	}
	v.Close()
	if !own {
		return nil
	}
	// Windows opens the volume anew and must see what was written.
	for try := 0; ; try++ {
		d, p, err = find()
		if err == nil && p.FS == ptFAT32 {
			break
		}
		if try == 10 {
			return fmt.Errorf("Windows does not open the new FAT32 partition. Unplug the drive, connect it again and press Refresh (%v)", err)
		}
		time.Sleep(time.Second)
	}
	root, _ := windows.UTF16PtrFromString(p.Volume)
	if c.Label != "" {
		name, err := windows.UTF16PtrFromString(c.Label)
		if err != nil {
			return err
		}
		if err := windows.SetVolumeLabel(root, name); err != nil {
			return fmt.Errorf("The partition is ready, but it did not get its name: %w", err)
		}
	}
	return nil
}
