//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func flTestID3(version byte, frames ...string) []byte {
	var body []byte
	for i := 0; i+1 < len(frames); i += 2 {
		n := len(frames[i+1])
		body = append(body, frames[i]...)
		switch version {
		case 2:
			body = append(body, byte(n>>16), byte(n>>8), byte(n))
		case 3:
			body = append(binary.BigEndian.AppendUint32(body, uint32(n)), 0, 0)
		default:
			body = append(body, byte(n>>21&0x7F), byte(n>>14&0x7F), byte(n>>7&0x7F), byte(n&0x7F), 0, 0)
		}
		body = append(body, frames[i+1]...)
	}
	body = append(body, make([]byte, 20)...)
	n := len(body)
	return append([]byte{'I', 'D', '3', version, 0, 0, byte(n >> 21 & 0x7F), byte(n >> 14 & 0x7F), byte(n >> 7 & 0x7F), byte(n & 0x7F)}, body...)
}

func flTestComments(all ...string) []byte {
	le := binary.LittleEndian
	b := append(le.AppendUint32(nil, 4), "test"...)
	b = le.AppendUint32(b, uint32(len(all)))
	for _, c := range all {
		b = append(le.AppendUint32(b, uint32(len(c))), c...)
	}
	return b
}

func flTestAtom(name string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(body))), name...), body...)
}

func flTestSongs() map[string][]byte {
	wide := []byte{1, 0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune("Höhe")) {
		wide = binary.LittleEndian.AppendUint16(wide, u)
	}
	data := func(name, text string) []byte {
		return flTestAtom(name, flTestAtom("data", []byte{0, 0, 0, 1, 0, 0, 0, 0}, []byte(text)))
	}
	comments := flTestComments("title=Höhe", "ARTIST=The Band", "Album=Hills", "TRACKNUMBER=3/12")
	old := make([]byte, 128)
	copy(old, "TAG")
	copy(old[3:], "H\xf6he")
	copy(old[33:], "The Band")
	copy(old[63:], "Hills")
	old[126] = 3
	page := func(b []byte) []byte {
		out := append([]byte("OggS"), make([]byte, 22)...)
		n := len(b)
		var laces []byte
		for ; n >= 255; n -= 255 {
			laces = append(laces, 255)
		}
		laces = append(laces, byte(n))
		return append(append(append(out, byte(len(laces))), laces...), b...)
	}
	return map[string][]byte{
		"v2.mp3": append(flTestID3(2, "TT2", string(wide), "TP1", "\x00The Band", "TAL", "\x00Hills", "TRK", "\x003/12"), 0xFF, 0xFB),
		"v3.mp3": flTestID3(3, "APIC", strings.Repeat("x", 3000), "TIT2", string(wide), "TPE1", "\x00The Band", "TALB", "\x00Hills", "TRCK", "\x0003"),
		"v4.mp3": flTestID3(4, "TIT2", "\x03Höhe\x00", "TPE1", "\x03The Band\x00Second", "TALB", "\x03Hills", "TRCK", "\x033"),
		"v1.mp3": append(bytes.Repeat([]byte{0xFF, 0xFB}, 100), old...),
		"a.flac": bytes.Join([][]byte{[]byte("fLaC"), {0, 0, 0, 34}, make([]byte, 34), {0x84, 0, 0, byte(len(comments))}, comments}, nil),
		"a.ogg":  append(page([]byte("\x01vorbis")), page(append([]byte("\x03vorbis"), comments...))...),
		"a.opus": append(page([]byte("OpusHead")), page(append([]byte("OpusTags"), comments...))...),
		"a.m4a": append(flTestAtom("ftyp", []byte("M4A ")), flTestAtom("moov", flTestAtom("trak", make([]byte, 50)), flTestAtom("udta", flTestAtom("meta", make([]byte, 4),
			flTestAtom("hdlr", make([]byte, 25)), flTestAtom("ilst", data("\xa9nam", "Höhe"), data("\xa9ART", "The Band"), data("\xa9alb", "Hills"), data("trkn", "\x00\x00\x00\x03\x00\x0c\x00\x00")))))...),
	}
}

func TestMoveMusicTags(t *testing.T) {
	want := flMusic{"Höhe", "The Band", "Hills", 3}
	for name, raw := range flTestSongs() {
		got := flReadMusic(bytes.NewReader(raw), int64(len(raw)))
		if got == nil || *got != want {
			t.Errorf("%s: %+v", name, got)
		}
		// Whatever is broken in a file, reading it ends and never fails.
		for n := range raw {
			flReadMusic(bytes.NewReader(raw[:n]), int64(n))
			for _, v := range []byte{0, 0x7F, 0xFF} {
				bad := append([]byte{}, raw...)
				bad[n] = v
				flReadMusic(bytes.NewReader(bad), int64(len(bad)))
			}
		}
	}
	if flReadMusic(strings.NewReader("no music"), 8) != nil {
		t.Error("tags out of nothing")
	}
	for _, c := range []struct {
		m    *flMusic
		form int
		want string
	}{{&want, 0, "The Band - Höhe"}, {&want, 1, "03 Höhe"}, {&want, 2, "03 - The Band - Höhe"}, {&want, 3, "The Band - Hills - 03 - Höhe"}, {&want, 4, "Höhe"},
		{&flMusic{Title: `Who? A/B: "C".`, Artist: "AC/DC"}, 0, "AC-DC - Who A-B- C"},
		{&flMusic{Title: "x"}, 0, "! Its music tags have no artist"}, {&flMusic{Title: "x"}, 1, "! Its music tags have no track number"}, {nil, 0, "! It has no music tags"}} {
		name, why := flFromTags(c.m, c.form)
		if why != "" {
			name = "! " + why
		}
		if name != c.want {
			t.Errorf("%+v %d: %q instead of %q", c.m, c.form, name, c.want)
		}
	}
}

func TestMoveNamesFromMusic(t *testing.T) {
	f := &flFake{free: 1 << 40, all: map[string]string{`D:\P`: "/", `D:\P\Sub`: "/", `D:\P\note.txt`: "x", `D:\P\none.mp3`: "x"}}
	f.all[`D:\P\1.mp3`] = string(flTestSongs()["v3.mp3"])
	f.all[`D:\P\Sub\2.flac`] = string(flTestSongs()["a.flac"])
	j := &flJob{}
	rule := flRule{Deep: true, Changes: []flChange{{Do: flcMusic}}}
	j.finish(context.Background(), j.look(context.Background(), f, flAsk{Root: `D:\P`, Do: flRename, Music: rule.wantsMusic()}))
	p, err := flPlanRename(*j.status().Look, flTestGuard(), rule, nil, flNow)
	var got []string
	for _, s := range p.Steps {
		got = append(got, s.To)
	}
	if fmt.Sprint(got) != `[D:\P\Sub\The Band - Höhe.flac D:\P\The Band - Höhe.mp3]` || len(p.Skips) != 2 || err != nil {
		t.Fatal(got, p.Skips, err)
	}
}

func TestMoveNamesFromList(t *testing.T) {
	wide := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune("a.txt\tb\r\nc.txt\td.md\r\n")) {
		wide = binary.LittleEndian.AppendUint16(wide, u)
	}
	items := []flItem{{Path: "a.txt"}, {Path: `Sub\c.txt`}, {Path: "Sub", Dir: true}, {Path: "stay.txt"}}
	for _, c := range []struct{ raw, want, unfit string }{
		{"a.txt,b\nc.txt,d.md\n", "b.txt d.md Sub stay.txt", "[]"},
		{"\ufeffOld name;New name\nA.TXT;b, c\nSub/c;v1.2\nSub;Under\n", "b, c.txt v1.2.txt Under stay.txt", "[]"},
		{"No;To;From\n1;b;a\n2;x;gone\n3;z;a\n", "b.txt c.txt Sub stay.txt", "[gone]"},
		{string(wide), "b.txt d.md Sub stay.txt", "[]"},
		{"a.txt,H\xf6he\n", "Höhe.txt c.txt Sub stay.txt", "[]"},
	} {
		l, err := flReadList([]byte(c.raw))
		if err != nil {
			t.Errorf("%q: %v", c.raw, err)
			continue
		}
		p, err := flPlanRename(flLook{Root: `D:\P`, Items: items}, flTestGuard(), flRule{Deep: true, What: flBoth, Changes: []flChange{{Do: flcList, list: l}}}, nil, flNow)
		to := map[string]string{}
		for _, s := range p.Steps {
			to[s.From] = flBase(s.To)
		}
		var got []string
		for _, i := range items {
			if n := to[flJoin(`D:\P`, i.Path)]; n != "" {
				got = append(got, n)
			} else {
				got = append(got, i.name())
			}
		}
		if strings.Join(got, " ") != c.want || fmt.Sprint(p.Unfit) != c.unfit || err != nil {
			t.Errorf("%q: %v, %v, %v", c.raw, got, p.Unfit, err)
		}
	}
	for _, raw := range []string{"", "one\ntwo\n", "a\x00b,c\n", "old,new\n"} {
		if _, err := flReadList([]byte(raw)); err == nil {
			t.Errorf("%q is a list", raw)
		}
	}
}

func TestMoveFileDates(t *testing.T) {
	day := time.Date(2025, 7, 4, 9, 5, 6, 700, time.Local)
	item := flItem{Path: "a.jpg", When: day, Write: flTicksOf(day), Birth: flTicksOf(day.AddDate(1, 0, 0)), Taken: day.AddDate(-2, 0, 0)}
	if !flTimeOf(item.Write).Equal(day) {
		t.Fatal(flTimeOf(item.Write), day)
	}
	for _, c := range []struct {
		c          flChange
		want, born time.Time
	}{
		{flChange{N: 90, Form: 1}, day.Add(90 * time.Minute), time.Time{}},
		{flChange{Where: flEarlier, N: 2, Form: 2, Born: true}, day.Add(-48 * time.Hour), day.AddDate(1, 0, 0).Add(-48 * time.Hour)},
		{flChange{Where: flSetTo, Text: "2020-01-02 03:04"}, time.Date(2020, 1, 2, 3, 4, 0, 0, time.Local), time.Time{}},
		{flChange{Where: flSetPhoto}, item.Taken, time.Time{}},
	} {
		c.c.Do = flcDates
		p, err := flPlanRename(flLook{Root: `D:\P`, Items: []flItem{item, {Path: "Sub", Dir: true, Write: 5}}}, flTestGuard(), flRule{What: flBoth, Changes: []flChange{c.c}}, nil, flNow)
		if err != nil || len(p.Steps) != 1 || p.Steps[0].Stamp == nil {
			t.Fatal(c.c, p.Steps, p.Skips, err)
		}
		d := *p.Steps[0].Stamp
		if d.Was != item.Write || !flTimeOf(d.Now).Equal(c.want) || (d.BornNow == 0) != c.born.IsZero() || d.BornNow != 0 && !flTimeOf(d.BornNow).Equal(c.born) {
			t.Errorf("%+v: %v", c.c, flTimeOf(d.Now))
		}
	}
	for _, text := range []string{"tomorrow", "2026-13-01"} {
		if _, err := flPlanRename(flLook{Root: `D:\P`, Items: []flItem{item}}, flTestGuard(), flRule{Changes: []flChange{{Do: flcDates, Where: flSetTo, Text: text}}}, nil, flNow); err == nil {
			t.Error(text)
		}
	}
	p, _ := flPlanRename(flLook{Root: `D:\P`, Items: []flItem{item}}, flTestGuard(), flRule{Changes: []flChange{{Do: flcDates, Where: flEarlier, N: 30000, Form: 2}}}, nil, flNow)
	if len(p.Steps) != 0 || len(p.Skips) != 1 {
		t.Error("a date a drive cannot keep", p.Steps, p.Skips)
	}
}
