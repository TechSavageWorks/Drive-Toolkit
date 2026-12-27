//go:build drivetoolkit

package main

// The rescue USB drive (rule 1020): it starts a PC that no longer does, and
// restores a backup there. This is the part without any Windows call.

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	rsArg   = "--rescue"
	rsLabel = "RESCUE"
	rsNote  = "drive-toolkit-rescue.json" // on the USB drive, says what it is
	rsLeast = 1800 << 20                  // what is sold as 2 GB
	rsMost  = 32000 << 20                 // the largest FAT32 that Windows makes
	rsRoom  = 4 * growGiB                 // needed while the image is changed
	rsDeep  = 4                           // folders below a drive that are searched
)

const rsOldStart = "This computer starts in the older BIOS way, and a rescue drive starts only computers with UEFI"

// The steps of making one.
const (
	rsStepLook = iota
	rsStepImage
	rsStepWrite
	rsStepCheck
)

// rsBuses are the connections a rescue drive can have. The tests on virtual
// disks add theirs.
var rsBuses = map[string]bool{"USB": true, "SD": true, "MMC": true}

// rsBlock says why a drive cannot become a rescue drive, or "".
func rsBlock(f mvFacts, d mvDisk) string {
	if !rsBuses[d.Bus] {
		return "Not a USB drive"
	}
	if d.Bytes < rsLeast {
		return "Too small: 2 GB needed"
	}
	return bkTargetBlock(f, d, 0)
}

// rsFound is a backup that a search found.
type rsFound struct {
	File  string
	Drive string // the name of the drive it is on
	Info  bkInfo
}

// rsSearch looks for backups on a drive, not very deep, and never in
// Windows' own folders.
func rsSearch(root string, stop func() bool, found func(path string)) {
	skip := map[string]bool{"windows": true, "windows.old": true, "program files": true, "program files (x86)": true, "programdata": true,
		"$recycle.bin": true, "system volume information": true, "recovery": true, "appdata": true}
	var look func(folder string, deep int)
	look = func(folder string, deep int) {
		if stop() {
			return
		}
		list, err := os.ReadDir(folder)
		if err != nil {
			return
		}
		for _, e := range list {
			path := filepath.Join(folder, e.Name())
			switch {
			case e.Type().IsRegular() && strings.EqualFold(filepath.Ext(e.Name()), ".vhdx"):
				found(path)
			case e.IsDir() && deep < rsDeep && !skip[strings.ToLower(e.Name())]:
				look(path, deep+1)
			}
		}
	}
	look(root, 0)
}

func rsNewest(all []rsFound) {
	sort.SliceStable(all, func(i, j int) bool { return all[i].Info.Record.At.After(all[j].Info.Record.At) })
}

// rsKinds is what each partition of a GPT drive is for, by its place, and
// whether Windows spreads what the drive holds over several drives.
func (t bkTable) kinds() (kinds map[int64]string, style string) {
	kinds, style = map[int64]string{}, "MBR"
	if !t.GPT {
		for i := 0; i < 4; i++ {
			if t.Head[446+16*i+4] == 0x42 {
				style = "Dynamic"
			}
		}
		for _, p := range t.Parts {
			kinds[p.Offset] = "data"
		}
		return kinds, style
	}
	style = "GPT"
	known := []struct {
		id   string
		kind string
	}{
		{"C12A7328-F81F-11D2-BA4B-00A0C93EC93B", "start"},
		{"E3C9E316-0B5C-4DB8-817D-F92DF00215AE", "reserved"},
		{"DE94BBA4-06D1-4D40-A16A-BFD50179D6AC", "recovery"},
		{"EBD0A0A2-B9E5-4433-87C0-68B6B72699C7", "data"},
		{"5808C8AA-7E8F-42E0-85D2-E1E90434CFB3", "dynamic"},
		{"AF9B60A0-1431-4F62-BC68-3311714A69AD", "dynamic"},
		{"E75CAF8F-F680-4CEE-AFA3-B001E56EFC2D", "spaces"},
	}
	list := t.Head[t.entries:]
	for i := int64(0); i < t.count; i++ {
		e := list[i*t.size:][:t.size]
		if vmIsZero(e[:16]) {
			continue
		}
		at, kind := int64(e[32])|int64(e[33])<<8|int64(e[34])<<16|int64(e[35])<<24|int64(e[36])<<32|int64(e[37])<<40, "other"
		for _, k := range known {
			if id := vhdxGUID(k.id); bytes.Equal(e[:16], id[:]) {
				kind = k.kind
			}
		}
		switch kind {
		case "dynamic":
			kind, style = "other", "Dynamic"
		case "spaces":
			kind, style = "other", "Spaces"
		}
		kinds[at*bkSector] = kind
	}
	return kinds, style
}

// rsMark is written on a finished rescue drive.
type rsMark struct {
	Program string    `json:"program"`
	Made    time.Time `json:"made"`
	Windows string    `json:"windows"`
}
