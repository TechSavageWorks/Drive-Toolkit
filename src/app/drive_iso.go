//go:build drivetoolkit

package main

// ISO files made from a folder or from a CD, DVD or Blu-ray disc (rule 1021).
// The Windows side is drive_iso_windows.go.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	dscSector = 2048
	dscTries  = 3
	dscRunOut = 152 // sectors at the end of a burned disc that may hold nothing

	dscLabelMost = 32
	dscRoom      = 64 * growMiB // for what an ISO file holds beside the files
)

// The steps, in the order the page shows them.
const (
	dscStepLook = iota
	dscStepWrite
	dscStepCheck
)

// dscDisc is a drive for discs, with what is in it.
type dscDisc struct {
	Letter string
	Label  string
	Bytes  int64
	Why    string // why no ISO file can be made of it, or ""
}

func (d dscDisc) name() string {
	return d.Letter + ":" + mvIf(d.Label != "", " "+d.Label)
}

func (s bkStatus) iso() bool { return s.Do == bkFolderISO || s.Do == bkDiscISO }

// dscNode is a file or folder that goes into an ISO file.
type dscNode struct {
	Path   string // inside the folder, with \, and "" for the folder itself
	Name   string
	Dir    bool
	Hidden bool
	Bytes  int64
	When   time.Time
	Kids   []*dscNode
	Made   string // its name in the ISO file when that had to be shorter
}

type dscTree struct {
	Root  *dscNode
	Files int
	Bytes int64    // with every file filled up to whole sectors
	Links []string // links to other places, which are left out
	// Plain says why the file can only have the newer file system, UDF, or "".
	Plain string
}

// dscLook lists a folder. Nothing in it is opened.
func dscLook(ctx context.Context, from fs.FS, drive bool, hidden func(fs.FileInfo) bool) (dscTree, error) {
	t := dscTree{Root: &dscNode{Dir: true}}
	var walk func(n *dscNode, depth int) error
	walk = func(n *dscNode, depth int) error {
		at := strings.ReplaceAll(n.Path, `\`, "/")
		list, err := fs.ReadDir(from, vmNonEmpty(at, "."))
		if err != nil {
			return fmt.Errorf("The folder %s cannot be read: %w", vmNonEmpty(n.Path, "you chose"), dscCause(err))
		}
		for _, e := range list {
			if err := ctx.Err(); err != nil {
				return err
			}
			if drive && depth == 0 && (strings.EqualFold(e.Name(), "System Volume Information") || strings.EqualFold(e.Name(), "$RECYCLE.BIN")) {
				continue // Windows keeps these for itself on every drive
			}
			kid := &dscNode{Name: e.Name(), Path: strings.ReplaceAll(path.Join(at, e.Name()), "/", `\`), Dir: e.IsDir()}
			info, err := e.Info()
			if err != nil {
				return fmt.Errorf("%s cannot be read: %w", kid.Path, dscCause(err))
			}
			if !kid.Dir && !info.Mode().IsRegular() {
				t.Links = append(t.Links, kid.Path)
				continue
			}
			kid.When, kid.Hidden = info.ModTime(), hidden(info)
			switch {
			case len([]rune(kid.Name)) > 64 || len([]rune(kid.Path)) > 120:
				t.Plain = "of long names"
			case depth >= 7:
				t.Plain = "of folders deep inside each other"
			}
			if kid.Dir {
				if err := walk(kid, depth+1); err != nil {
					return err
				}
			} else {
				kid.Bytes = info.Size()
				t.Files++
				t.Bytes += (kid.Bytes + dscSector - 1) / dscSector * dscSector
				if kid.Bytes >= 2*growGiB {
					t.Plain = "of a file over 2 GB"
				}
			}
			n.Kids = append(n.Kids, kid)
		}
		return nil
	}
	if err := walk(t.Root, 0); err != nil {
		return t, err
	}
	if len(t.Root.Kids) == 0 {
		return t, errors.New("There is nothing in this folder")
	}
	return t, nil
}

func dscCause(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}

// each goes through everything, with the path that it has in the ISO file.
func (t dscTree) each(do func(n *dscNode, made string)) {
	var walk func(*dscNode, string)
	walk = func(n *dscNode, at string) {
		for _, k := range n.Kids {
			made := at + vmNonEmpty(k.Made, k.Name)
			do(k, made)
			walk(k, made+`\`)
		}
	}
	walk(t.Root, "")
}

func (t dscTree) files() (out []*dscNode) {
	t.each(func(n *dscNode, _ string) {
		if !n.Dir {
			out = append(out, n)
		}
	})
	return out
}

// dscSome names a few of many.
func dscSome(names []string) string {
	sort.Strings(names)
	if len(names) > 3 {
		return strings.Join(names[:3], ", ") + fmt.Sprintf(" and %s more", hpNumber(int64(len(names)-3)))
	}
	return strings.Join(names, ", ")
}

// dscInside says whether a folder is the other one or lies in it.
func dscInside(folder, of string) bool {
	a, b := strings.ToLower(filepath.Clean(folder)), strings.ToLower(filepath.Clean(of))
	return a == b || strings.HasPrefix(a, strings.TrimSuffix(b, string(filepath.Separator))+string(filepath.Separator))
}

// dscLabel makes a disc name out of the name of a folder.
func dscLabel(name string) string {
	r := []rune(strings.TrimSpace(name))
	if len(r) > dscLabelMost {
		r = r[:dscLabelMost]
	}
	return strings.TrimSpace(string(r))
}

func dscLabelBlock(label string) string {
	switch {
	case len([]rune(label)) > dscLabelMost:
		return fmt.Sprintf("A disc name has at most %d characters.", dscLabelMost)
	case strings.ContainsAny(label, `<>:"/\|?*;`) || strings.IndexFunc(label, func(r rune) bool { return r < 32 }) >= 0:
		return `A disc name cannot hold any of these: < > : " / \ | ? * ;`
	}
	return ""
}

// dscTracks reads the table of contents of a disc: how many tracks hold sound
// and how many hold files.
func dscTracks(toc []byte) (sound, data int) {
	for i := 4; i+8 <= len(toc); i += 8 {
		if track := toc[i+2]; track == 0 || track > 99 {
			continue // the end of the disc, or nothing
		}
		if toc[i+1]&4 == 0 {
			sound++
		} else {
			data++
		}
	}
	return sound, data
}

// dscHolds is how many bytes the file system on a disc takes, or 0 when it
// does not say so in the way of ISO 9660.
func dscHolds(r io.ReaderAt) int64 {
	b := make([]byte, dscSector)
	if _, err := r.ReadAt(b, 16*dscSector); err != nil && !errors.Is(err, io.EOF) {
		return 0
	}
	if b[0] != 1 || string(b[1:6]) != "CD001" || binary.LittleEndian.Uint16(b[128:]) != dscSector {
		return 0
	}
	return int64(binary.LittleEndian.Uint32(b[80:])) * dscSector
}

// dscCopy reads a whole disc. A place that fails is tried again sector by
// sector. A burned disc can end with a few sectors that never held anything;
// ends is where its file system stops, or 0 when that is not known. It returns
// how much was copied.
func dscCopy(ctx context.Context, from io.ReaderAt, size, ends int64, to io.Writer, count func(int64)) (int64, error) {
	buf := make([]byte, 32*dscSector)
	at := int64(0)
	read := func(b []byte) error {
		n, err := from.ReadAt(b, at)
		if n == len(b) {
			return nil
		}
		if err == nil || errors.Is(err, io.EOF) {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	for at < size {
		if err := ctx.Err(); err != nil {
			return at, err
		}
		b := buf
		if left := size - at; left < int64(len(b)) {
			b = b[:left]
		}
		if err := read(b); err != nil {
			b = b[:dscSector]
			for try := 1; ; try++ {
				if err = read(b); err == nil {
					break
				}
				if ctx.Err() != nil {
					return at, ctx.Err()
				}
				if ends > 0 && at >= ends && size-at <= dscRunOut*dscSector {
					return at, nil
				}
				if try == dscTries {
					return at, fmt.Errorf("The disc cannot be read at %s of %s. It may be scratched or dirty. Clean it and try again, or try another disc drive (%w)", spSize(at), spSize(size), err)
				}
			}
		}
		if _, err := to.Write(b); err != nil {
			return at, fmt.Errorf("writing the ISO file: %w", err)
		}
		at += int64(len(b))
		count(int64(len(b)))
	}
	return at, nil
}
