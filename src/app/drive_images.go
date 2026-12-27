//go:build drivetoolkit

package main

// Disk images opened as drives (rule 1015): ISO, VHD and VHDX files. The
// Windows side is drive_images_windows.go.

import (
	"errors"
	"path/filepath"
	"strings"
)

// imImage is a disk image that Windows shows as a drive.
type imImage struct {
	File     string
	Device   string // as Windows names it, such as \\.\PhysicalDrive3
	ReadOnly bool
	Letters  []string
}

// imNew is an empty disk image to make.
type imNew struct {
	File   string // ends with .vhdx or .vhd
	Bytes  int64
	Whole  bool // takes its full size at once
	Letter string
	Label  string
}

const (
	imISO  = 1 // Windows' own numbers for the kinds
	imVHD  = 2
	imVHDX = 3

	imLeast   = 16 * growMiB
	imMostVHD = 2040 * growGiB
	imMost    = 64 << 40
)

func imKind(file string) uint32 {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".iso":
		return imISO
	case ".vhd":
		return imVHD
	case ".vhdx":
		return imVHDX
	}
	return 0
}

func (n imNew) check() error {
	kind := imKind(n.File)
	switch {
	case kind != imVHD && kind != imVHDX:
		return errors.New("Choose VHDX or VHD")
	case n.Bytes < imLeast || n.Bytes%growMiB != 0:
		return errors.New("The smallest disk image is 16 MB")
	case kind == imVHD && n.Bytes > imMostVHD:
		return errors.New("A VHD file holds at most 2040 GB. Choose VHDX")
	case n.Bytes > imMost:
		return errors.New("A VHDX file holds at most 64 TB")
	case len(n.Letter) != 1 || n.Letter[0] < 'D' || n.Letter[0] > 'Z':
		return errors.New("Choose a drive letter")
	}
	return nil
}
