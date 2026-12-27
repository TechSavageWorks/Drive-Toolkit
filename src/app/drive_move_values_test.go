//go:build drivetoolkit

package main

import (
	"encoding/binary"
	"strings"
	"testing"
)

func hpExampleATA(model string, words map[int]uint16) []byte {
	b := make([]byte, 512)
	put := func(from, to int, text string) {
		text += strings.Repeat(" ", 2*(to-from+1)-len(text))
		for n := from; n <= to; n++ {
			b[2*n+1], b[2*n] = text[2*(n-from)], text[2*(n-from)+1]
		}
	}
	put(23, 26, "EX01")
	put(27, 46, model)
	for n, v := range words {
		binary.LittleEndian.PutUint16(b[2*n:], v)
	}
	return b
}

func hpFind(rows [][]string, name string) string {
	for _, r := range rows {
		if r[0] == name {
			return strings.Join(r, "|")
		}
	}
	return ""
}

func TestMoveShowsAllValuesOfADrive(t *testing.T) {
	h, _ := hpNVMe(hpExampleLog(func(b []byte) {
		binary.LittleEndian.PutUint64(b[144:], 31)
		binary.LittleEndian.PutUint16(b[200:], 273+44)
		binary.LittleEndian.PutUint32(b[192:], 300)
	}))
	about := make([]byte, 4096)
	copy(about[4:], "SECRET-SERIAL")
	copy(about[64:], "4B2QEXM7")
	binary.LittleEndian.PutUint32(about[80:], 2<<16)
	binary.LittleEndian.PutUint16(about[520:], 1<<2)
	binary.LittleEndian.PutUint16(about[266:], 273+82)
	binary.LittleEndian.PutUint16(about[268:], 273+85)
	hpController(&h, about)
	if a := h.About; a.Firmware != "4B2QEXM7" || a.Standard != "NVMe 2.0" || a.Trim != 1 || a.Warm != 82 || a.Hot != 85 {
		t.Fatalf("%+v", a)
	}
	v := hpValues(h)
	for name, want := range map[string]string{"Power lost without warning": "31", "Temperature, sensor 1": "44 °C", "Written in all": "39.6 TB", "Warm for": "5 hours", "Its own warnings": "none", "Reserve left": "100% (it warns below 10%)"} {
		if got := hpFind(v, name); got != name+"|"+want {
			t.Errorf("%s: %s", name, got)
		}
	}
	d := mvTestFacts().Disks[0]
	d.Serial = "SECRET-SERIAL"
	if text := hpText(d, h); strings.Contains(text, "SECRET") || !strings.Contains(text, "4B2QEXM7") {
		t.Fatal(text)
	}

	data := hpExampleSMART(map[byte][2]uint64{5: {100, 0}, 9: {95, 21000}, 12: {99, 1500}, 194: {66, 34 | 19<<16 | 51<<32}, 241: {99, 8_000_000_000}, 251: {100, 5}})
	h, _ = hpSATA(data, false)
	h.Limits = make([]byte, 512)
	h.Limits[2], h.Limits[3] = 5, 10
	hpIdentity(&h, hpExampleATA("Samsung SSD 870 EVO 1TB", map[int]uint16{76: 1<<1 | 1<<2 | 1<<3, 77: 2 << 1, 80: 1 << 11, 169: 1, 217: 1}))
	if a := h.About; a.Firmware != "EX01" || a.Link != "SATA 3 Gb/s" || !strings.Contains(a.Slower, "6 Gb/s") || a.Standard != "ACS-4" || a.Trim != 1 || a.Turns != 0 {
		t.Fatalf("%+v", a)
	}
	if h.Written != 8_000_000_000*512 {
		t.Fatal(h.Written)
	}
	v = hpValues(h)
	if got := hpFind(v, "5"); !strings.HasSuffix(got, "|100|0|10|0") {
		t.Error(got)
	}
	if got := hpFind(v, "194"); !strings.HasSuffix(got, "|34 °C") {
		t.Error(got)
	}
	if got := hpFind(v, "251"); !strings.Contains(got, "Known to its maker only") {
		t.Error(got)
	}
	// Nobody knows how this one counts, so nothing is claimed.
	x, _ := hpSATA(data, false)
	hpIdentity(&x, hpExampleATA("Example Disk", map[int]uint16{217: 7200}))
	if x.Written != hpNone || x.About.Turns != 7200 || x.About.Trim != 0 {
		t.Fatalf("%d %+v", x.Written, x.About)
	}
	hpIdentity(&x, nil)
	hpController(&x, nil)
	if hpValues(hpEmpty()) != nil {
		t.Fatal("a drive that says nothing has values")
	}
}

func TestMoveWindowAllValues(t *testing.T) {
	f := hpExampleFacts()
	f.Disks[0].Check.About = hpAbout{Firmware: "4B2QEXM7", Link: "PCIe 3.0 x4", Slower: "It can use PCIe 4.0 x4, so another slot may be faster.", Standard: "NVMe 2.0", Trim: 1, Warm: 82, Hot: 85}
	sata, _ := hpSATA(hpExampleSMART(map[byte][2]uint64{5: {100, 0}, 9: {95, 21000}, 12: {99, 1500}, 194: {66, 34}, 197: {100, 0}, 199: {100, 2}, 241: {99, 8_000_000_000}}), false)
	hpIdentity(&sata, hpExampleATA("Samsung SSD 870 EVO 1TB", map[int]uint16{76: 14, 77: 3 << 1, 80: 1 << 11, 169: 1, 217: 1}))
	f.Disks[1].Check = &sata
	m := mvUI(t, &mvFakeEngine{facts: f})
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabHealth)
	m.shows("firmware 4B2QEXM7", "another slot may be faster", "SATA 6 Gb/s")
	m.shot("8-health-more")
	for i, name := range []string{"8-health-values", "8-health-values-sata"} {
		m.s.showValues(m.s.facts.Disks[i], *m.s.facts.Disks[i].Check)
		if len(m.u.Overlays()) != 1 {
			t.Fatal("no drawer")
		}
		m.shot(name)
		m.u.CloseOverlay(m.u.Overlays()[0])
	}
}
