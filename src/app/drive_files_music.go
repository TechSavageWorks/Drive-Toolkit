//go:build drivetoolkit

package main

// What the tags of a music file say (rule 1010): ID3 of MP3 files, the
// comments of FLAC, Ogg and Opus, and the names in M4A files. Files come from
// anywhere, so every length in them is checked before it is used.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type flMusic struct {
	Title, Artist, Album string
	Track                int
}

// flOpened is a file that is only read.
type flOpened interface {
	io.ReaderAt
	io.Closer
	Size() int64
}

var flMusics = map[string]bool{".mp3": true, ".flac": true, ".ogg": true, ".oga": true, ".opus": true, ".m4a": true, ".m4b": true}

const (
	flTagMost  = 4 << 10   // of one text
	flTagPart  = 256 << 10 // of what is read in one go
	flTagSteps = 4000      // parts looked at in one file
)

// How a music file is named. The letters stand for artist, album, track and
// title.
var flMusicForms = []struct{ Name, Form string }{{"Artist - Title", "a t"}, {"Track Title", "n+t"}, {"Track - Artist - Title", "n a t"}, {"Artist - Album - Track - Title", "a l n t"}, {"Title", "t"}}

// flFromTags gives the name a form makes, or why it cannot.
func flFromTags(m *flMusic, form int) (name, why string) {
	if m == nil {
		return "", "It has no music tags"
	}
	parts := map[rune][2]string{'t': {m.Title, "title"}, 'a': {m.Artist, "artist"}, 'l': {m.Album, "album"}}
	if m.Track > 0 {
		parts['n'] = [2]string{fmt.Sprintf("%02d", m.Track), ""}
	} else {
		parts['n'] = [2]string{"", "track number"}
	}
	for _, c := range flMusicForms[form%len(flMusicForms)].Form {
		switch c {
		case ' ':
			name += " - "
		case '+':
			name += " "
		default:
			text := flTagName(parts[c][0])
			if text == "" {
				return "", "Its music tags have no " + parts[c][1]
			}
			name += text
		}
	}
	return name, ""
}

// flTagName leaves out what a file name cannot hold.
func flTagName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`/\|:`, r):
			return '-'
		case strings.ContainsRune(`<>"?*`, r) || unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
	return strings.Trim(flSpaces.ReplaceAllString(s, " "), " .")
}

func (m *flMusic) empty() bool { return *m == flMusic{} }

// take keeps the first value that is found for a field.
func (m *flMusic) take(field, value string) {
	value = strings.TrimSpace(strings.SplitN(value, "\x00", 2)[0])
	if value == "" || !utf8.ValidString(value) {
		return
	}
	set := func(to *string) {
		if *to == "" {
			*to = value
		}
	}
	switch strings.ToLower(field) {
	case "title", "tit2", "tt2", "©nam":
		set(&m.Title)
	case "artist", "tpe1", "tp1", "©art":
		set(&m.Artist)
	case "album", "talb", "tal", "©alb":
		set(&m.Album)
	case "tracknumber", "trck", "trk":
		if n, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(value, "/", 2)[0])); err == nil && n > 0 && n < 10000 && m.Track == 0 {
			m.Track = n
		}
	}
}

// flReadMusic gives nil when a file has no tags.
func flReadMusic(f io.ReaderAt, size int64) *flMusic {
	m := &flMusic{}
	at := flID3(f, size, m)
	head := flBytes(f, at, 12)
	switch {
	case bytes.HasPrefix(head, []byte("fLaC")):
		flFlac(f, at+4, m)
	case bytes.HasPrefix(head, []byte("OggS")):
		flOgg(flUpTo(f, at, flTagPart), m)
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		steps := flTagSteps
		flAtoms(f, 0, size, "", m, &steps)
	}
	if end := flBytes(f, size-128, 128); end != nil && string(end[:3]) == "TAG" {
		m.take("title", flLatin(end[3:33]))
		m.take("artist", flLatin(end[33:63]))
		m.take("album", flLatin(end[63:93]))
		if end[125] == 0 && end[126] != 0 {
			m.take("trck", strconv.Itoa(int(end[126])))
		}
	}
	if m.empty() {
		return nil
	}
	return m
}

// flBytes reads exactly n bytes, or gives nil.
func flBytes(f io.ReaderAt, at int64, n int) []byte {
	if at < 0 || n <= 0 || n > flTagPart {
		return nil
	}
	b := make([]byte, n)
	if got, _ := f.ReadAt(b, at); got != n {
		return nil
	}
	return b
}

func flUpTo(f io.ReaderAt, at int64, n int) []byte {
	b := make([]byte, n)
	got, _ := f.ReadAt(b, at)
	return b[:got]
}

func flLatin(b []byte) string {
	r := make([]rune, 0, len(b))
	for _, c := range b {
		r = append(r, rune(c))
	}
	return string(r)
}

func flSevens(b []byte) int64 {
	return int64(b[0]&0x7F)<<21 | int64(b[1]&0x7F)<<14 | int64(b[2]&0x7F)<<7 | int64(b[3]&0x7F)
}

// flID3 reads the tag at the beginning of a file and says where it ends.
func flID3(f io.ReaderAt, size int64, m *flMusic) int64 {
	h := flBytes(f, 0, 10)
	if h == nil || string(h[:3]) != "ID3" || h[3] < 2 || h[3] > 4 {
		return 0
	}
	version, flags := h[3], h[5]
	length := flSevens(h[6:])
	after := 10 + length
	if version == 4 && flags&0x10 != 0 {
		after += 10
	}
	from, at := f, int64(10)
	end := 10 + length
	if end > size {
		end = size
	}
	if flags&0x80 != 0 && version < 4 { // a zero was put behind every 0xFF
		most := flTagPart
		if length < int64(most) {
			most = int(length)
		}
		raw := bytes.ReplaceAll(flUpTo(f, 10, most), []byte{0xFF, 0}, []byte{0xFF})
		from, at, end = bytes.NewReader(raw), 0, int64(len(raw))
	}
	if flags&0x40 != 0 && version > 2 {
		x := flBytes(from, at, 4)
		if x == nil {
			return after
		}
		if version == 4 {
			at += flSevens(x)
		} else {
			at += 4 + int64(binary.BigEndian.Uint32(x))
		}
	}
	name, head := 4, 10
	if version == 2 {
		name, head = 3, 6
	}
	for n := 0; n < flTagSteps && at+int64(head) <= end; n++ {
		b := flBytes(from, at, head)
		if b == nil || b[0] == 0 {
			break
		}
		var long int64
		skip := 0
		switch version {
		case 2:
			long = int64(b[3])<<16 | int64(b[4])<<8 | int64(b[5])
		case 3:
			long = int64(binary.BigEndian.Uint32(b[4:]))
			if b[9]&0xC0 != 0 { // packed or locked
				skip = -1
			}
		default:
			long = flSevens(b[4:])
			if b[9]&0x0C != 0 {
				skip = -1
			} else if b[9]&1 != 0 {
				skip = 4
			}
		}
		at += int64(head)
		if long <= 0 || long > end-at {
			break
		}
		if b[0] == 'T' && skip >= 0 && long > int64(skip)+1 && long <= flTagMost {
			if text := flBytes(from, at+int64(skip), int(long)-skip); text != nil {
				m.take(string(b[:name]), flID3Text(text))
			}
		}
		at += long
	}
	return after
}

func flID3Text(b []byte) string {
	kind, b := b[0], b[1:]
	switch kind {
	case 0:
		return flLatin(b)
	case 1, 2:
		var order binary.ByteOrder = binary.BigEndian
		if kind == 1 && len(b) >= 2 {
			if b[0] == 0xFF && b[1] == 0xFE {
				order = binary.LittleEndian
			}
			b = b[2:]
		}
		return flWide(b, order)
	case 3:
		return string(b)
	}
	return ""
}

func flWide(b []byte, order binary.ByteOrder) string {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = order.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}

func flFlac(f io.ReaderAt, at int64, m *flMusic) {
	for n := 0; n < flTagSteps; n++ {
		h := flBytes(f, at, 4)
		if h == nil {
			return
		}
		long := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		if h[0]&0x7F == 4 {
			if long > flTagPart {
				long = flTagPart
			}
			flComments(flUpTo(f, at+4, long), m)
			return
		}
		if h[0]&0x80 != 0 {
			return
		}
		at += 4 + int64(long)
	}
}

// flComments reads the list "NAME=value" that FLAC, Ogg and Opus share.
func flComments(b []byte, m *flMusic) {
	next := func() []byte {
		if len(b) < 4 {
			b = nil
			return nil
		}
		n := binary.LittleEndian.Uint32(b)
		if b = b[4:]; uint64(n) > uint64(len(b)) {
			b = nil
			return nil
		}
		out := b[:n]
		b = b[n:]
		return out
	}
	next() // the program that wrote it
	if len(b) < 4 {
		return
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	for n := uint32(0); n < count && n < flTagSteps && len(b) > 0; n++ {
		if c := next(); len(c) <= flTagMost {
			if name, value, ok := strings.Cut(string(c), "="); ok {
				m.take(name, value)
			}
		}
	}
}

func flOgg(b []byte, m *flMusic) {
	var data []byte
	for len(b) > 27 && string(b[:4]) == "OggS" {
		parts, long := int(b[26]), 0
		if len(b) < 27+parts {
			break
		}
		for _, n := range b[27 : 27+parts] {
			long += int(n)
		}
		if b = b[27+parts:]; long > len(b) {
			long = len(b)
		}
		data = append(data, b[:long]...)
		b = b[long:]
	}
	for _, mark := range []string{"\x03vorbis", "OpusTags"} {
		if at := bytes.Index(data, []byte(mark)); at >= 0 {
			flComments(data[at+len(mark):], m)
			return
		}
	}
}

// flAtoms goes to moov, udta, meta, ilst, where the names are.
func flAtoms(f io.ReaderAt, at, end int64, in string, m *flMusic, steps *int) {
	for at+8 <= end && *steps > 0 {
		*steps--
		h := flBytes(f, at, 8)
		if h == nil {
			return
		}
		long, name, head := int64(binary.BigEndian.Uint32(h)), string(h[4:]), int64(8)
		if long == 1 {
			big := flBytes(f, at+8, 8)
			if big == nil {
				return
			}
			long, head = int64(binary.BigEndian.Uint64(big)), 16
		} else if long == 0 {
			long = end - at
		}
		if long < head || long > end-at {
			return
		}
		body, close := at+head, at+long
		switch in + "/" + name {
		case "/moov", "/moov/udta", "/moov/udta/meta/ilst":
			flAtoms(f, body, close, in+"/"+name, m, steps)
		case "/moov/udta/meta":
			flAtoms(f, body+4, close, in+"/"+name, m, steps)
		default:
			// A name holds a part "data": 8 bytes of it, 8 more of its kind.
			if in == "/moov/udta/meta/ilst" && close-body > 16 && close-body <= flTagMost {
				if b := flBytes(f, body, int(close-body)); b != nil && string(b[4:8]) == "data" {
					if name == "trkn" && len(b) >= 20 {
						m.take("trck", strconv.Itoa(int(binary.BigEndian.Uint16(b[18:]))))
					} else if name != "trkn" {
						m.take(flLatin([]byte(name)), string(b[16:]))
					}
				}
			}
		}
		at += long
	}
}
