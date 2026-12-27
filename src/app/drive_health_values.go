//go:build drivetoolkit

package main

// Everything a drive reports about itself, in its own numbers (rule 1004): the
// whole NVMe health log, or all SMART attributes of a SATA drive with the
// limits their maker set.

import (
	"encoding/binary"
	"fmt"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// hpController reads what an NVMe controller says about itself.
func hpController(h *hpCheck, b []byte) {
	if len(b) < 4096 {
		return
	}
	a := &h.About
	a.Firmware = strings.TrimSpace(strings.Trim(string(b[64:72]), "\x00"))
	if v := binary.LittleEndian.Uint32(b[80:]); v>>16 > 0 {
		a.Standard = fmt.Sprintf("NVMe %d.%d", v>>16, v>>8&0xFF)
	}
	if a.Trim = -1; binary.LittleEndian.Uint16(b[520:])&(1<<2) != 0 {
		a.Trim = 1
	}
	degrees := func(at int) int {
		if k := int(binary.LittleEndian.Uint16(b[at:])); k > 273 && k < 273+200 {
			return k - 273
		}
		return 0
	}
	a.Warm, a.Hot = degrees(266), degrees(268)
}

// hpIdentity reads a SATA drive's IDENTIFY DEVICE data.
func hpIdentity(h *hpCheck, b []byte) {
	if len(b) < 512 {
		return
	}
	word := func(n int) int { return int(binary.LittleEndian.Uint16(b[2*n:])) }
	text := func(from, to int) string { // two letters a word, the second first
		var out []byte
		for n := from; n <= to; n++ {
			out = append(out, b[2*n+1], b[2*n])
		}
		return strings.TrimSpace(strings.Trim(string(out), "\x00"))
	}
	model := text(27, 46)
	if model == "" {
		return
	}
	a := &h.About
	a.Firmware = text(23, 26)
	speeds := []string{"", "1.5 Gb/s", "3 Gb/s", "6 Gb/s"}
	most := 0
	if can := word(76); can != 0 && can != 0xFFFF {
		for gen := 1; gen <= 3; gen++ {
			if can&(1<<gen) != 0 {
				most = gen
			}
		}
		now := word(77) >> 1 & 7
		switch {
		case now >= 1 && now <= 3:
			a.Link = "SATA " + speeds[now]
			if now < most {
				a.Slower = "It can use " + speeds[most] + ", so another port or cable may be faster."
			}
		case most > 0:
			a.Link = "SATA, up to " + speeds[most]
		}
	}
	if v := word(80); v != 0 && v != 0xFFFF {
		for bit := 14; bit >= 4; bit-- {
			if v&(1<<bit) != 0 {
				if a.Standard = fmt.Sprintf("ATA-%d", bit); bit >= 8 {
					a.Standard = fmt.Sprintf("ACS-%d", bit-7)
				}
				break
			}
		}
	}
	if n := word(217); n > 0x400 && n < 0xFFFF {
		a.Turns = n
	} else if n == 1 {
		if a.Trim = -1; word(169)&1 != 0 {
			a.Trim = 1
		}
	}
	hpSATATotals(h, model)
}

// hpSATATotals reads how much was read and written in the drive's life. Makers
// count it differently, so only those whose way is known are read.
func hpSATATotals(h *hpCheck, model string) {
	name := strings.ToUpper(model)
	written, read, unit := byte(0), byte(0), int64(512)
	switch {
	case strings.HasPrefix(name, "SAMSUNG SSD"):
		written = 241
	case strings.HasPrefix(name, "CT") && strings.Contains(name, "SSD"), strings.HasPrefix(name, "MICRON"):
		written = 246
	case strings.HasPrefix(name, "INTEL SSD"):
		written, read, unit = 241, 242, 32*growMiB
	case strings.HasPrefix(name, "ST") && h.About.Turns > 0:
		written, read = 241, 242
	}
	for _, x := range hpAttributes(h.SMART) {
		if x.id == written && x.raw > 0 && h.Written < 0 && x.raw < 1<<62/uint64(unit) {
			h.Written = int64(x.raw) * unit
		}
		if x.id == read && x.raw > 0 && h.Read < 0 && x.raw < 1<<62/uint64(unit) {
			h.Read = int64(x.raw) * unit
		}
	}
}

func hpAboutLine(a hpAbout) string {
	var out []string
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	add(a.Link)
	if a.Turns > 0 {
		add(hpNumber(int64(a.Turns)) + " turns a minute")
	}
	if a.Firmware != "" {
		add("firmware " + a.Firmware)
	}
	line := strings.Join(out, "  ·  ")
	if a.Slower != "" {
		line += ". " + a.Slower
	}
	return line
}

type hpAttribute struct {
	id           byte
	early        bool // at its limit, it foretells a failure
	value, worst byte
	raw          uint64
}

func hpAttributes(data []byte) (all []hpAttribute) {
	if len(data) < 362 {
		return nil
	}
	for at := 2; at < 362; at += 12 {
		if id := data[at]; id != 0 {
			var raw [8]byte
			copy(raw[:6], data[at+5:at+11])
			all = append(all, hpAttribute{id, data[at+1]&1 != 0, data[at+3], data[at+4], binary.LittleEndian.Uint64(raw[:])})
		}
	}
	return all
}

// hpNames are the attributes that mean the same on nearly all drives. The
// others are shown without a name rather than with a wrong one.
var hpNames = map[byte]string{
	1: "Read errors (a rate)", 2: "Throughput", 3: "Time to spin up", 4: "Spin-ups", 5: "Bad places replaced from the reserve",
	7: "Seek errors (a rate)", 8: "Seek speed", 9: "Hours on", 10: "Tries to spin up again", 11: "Calibration tries again", 12: "Times switched on",
	170: "Reserve left", 171: "Failed writes", 172: "Failed erases", 173: "Wear, average erases", 174: "Power lost without warning", 175: "Failed writes", 176: "Failed erases",
	177: "Wear, average erases", 179: "Reserve used", 180: "Reserve left", 181: "Failed writes", 182: "Failed erases", 183: "Slower connections", 184: "Errors inside the drive",
	187: "Errors it could not correct", 188: "Commands that took too long", 189: "Head too high", 190: "Temperature", 191: "Shocks", 192: "Power lost without warning", 193: "Heads parked",
	194: "Temperature", 195: "Errors it corrected", 196: "Times a bad place was replaced", 197: "Places waiting to be replaced", 198: "Places that cannot be read", 199: "Transfer errors (cable)",
	200: "Write errors", 202: "Life left", 206: "Write errors", 210: "Errors corrected by its own copies", 220: "Disk shift", 222: "Hours with heads loaded", 223: "Head load tries again",
	226: "Time to load heads", 231: "Life left", 232: "Reserve left", 233: "Wear", 235: "Power lost without warning", 240: "Hours heads were flying",
	241: "Written in all", 242: "Read in all", 246: "Written in all", 247: "Pages written by programs", 248: "Pages written by the drive", 254: "Falls",
}

// hpValues is the table of everything: the heads first, then a row for each.
func hpValues(h hpCheck) [][]string {
	if len(h.Log) >= 512 {
		return hpNVMeValues(h)
	}
	all := hpAttributes(h.SMART)
	if len(all) == 0 {
		return nil
	}
	limits := map[byte]string{}
	if len(h.Limits) >= 362 {
		for at := 2; at < 362; at += 12 {
			limits[h.Limits[at]] = fmt.Sprint(h.Limits[at+1])
		}
	}
	rows := [][]string{{"No.", "What", "Now", "Worst", "Limit", "Raw number"}}
	for _, x := range all {
		raw := hpNumber(int64(x.raw))
		if x.id == 190 || x.id == 194 {
			raw = fmt.Sprintf("%d °C", byte(x.raw))
		} else if x.raw>>32 != 0 && (x.id == 9 || x.id == 1 || x.id == 7 || x.id == 188 || x.id == 195 || x.id == 240) {
			raw = fmt.Sprintf("%012X", x.raw) // several numbers packed into one
		}
		name := vmNonEmpty(hpNames[x.id], "Known to its maker only")
		if x.early {
			name += " *"
		}
		rows = append(rows, []string{fmt.Sprint(x.id), name, fmt.Sprint(x.value), fmt.Sprint(x.worst), limits[x.id], raw})
	}
	return rows
}

func hpNVMeValues(h hpCheck) [][]string {
	b := h.Log
	rows := [][]string{{"What", "Value"}}
	add := func(name, value string) { rows = append(rows, []string{name, value}) }
	count := func(name string, at int) { add(name, hpNumber(hpCount(b[at:]))) }
	minutes := func(n int64) string {
		if n < 120 {
			return hpNumber(n) + " min"
		}
		return hpNumber(n/60) + " hours"
	}
	var warns []string
	for bit, text := range []string{"the reserve is nearly used up", "too hot or too cold", "no longer reliable", "can only be read", "can lose data when the power fails"} {
		if b[0]&(1<<bit) != 0 {
			warns = append(warns, text)
		}
	}
	add("Its own warnings", vmNonEmpty(strings.Join(warns, ", "), "none"))
	if h.Celsius != hpNone {
		add("Temperature", fmt.Sprintf("%d °C", h.Celsius))
	}
	for i := 0; i < 8; i++ {
		if k := int(binary.LittleEndian.Uint16(b[200+2*i:])); k > 273-60 && k < 273+200 {
			add(fmt.Sprintf("Temperature, sensor %d", i+1), fmt.Sprintf("%d °C", k-273))
		}
	}
	add("Reserve left", fmt.Sprintf("%d%% (it warns below %d%%)", b[3], b[4]))
	add("Life used", fmt.Sprintf("%d%%", b[5]))
	add("Read in all", vmFormatBytes(h.Read))
	add("Written in all", vmFormatBytes(h.Written))
	count("Read requests", 64)
	count("Write requests", 80)
	add("Busy", minutes(hpCount(b[96:])))
	count("Times switched on", 112)
	count("Hours on", 128)
	count("Power lost without warning", 144)
	count("Data it could not read or write correctly", 160)
	count("Entries in its list of errors", 176)
	add("Warm for", minutes(int64(binary.LittleEndian.Uint32(b[192:]))))
	add("Too hot for", minutes(int64(binary.LittleEndian.Uint32(b[196:]))))
	for i, name := range []string{"Slowed down a little to cool off", "Slowed down a lot to cool off"} {
		add(name, fmt.Sprintf("%s times, %s seconds", hpNumber(int64(binary.LittleEndian.Uint32(b[216+4*i:]))), hpNumber(int64(binary.LittleEndian.Uint32(b[224+4*i:])))))
	}
	return rows
}

// hpDetails is the short list above the table.
func hpDetails(d mvDisk, h hpCheck) [][]string {
	a := h.About
	var rows [][]string
	add := func(name, value string) {
		if value != "" {
			rows = append(rows, []string{name, value})
		}
	}
	add("Size", vmFormatBytes(d.Bytes))
	add("Connection", vmNonEmpty(a.Link, d.Bus)+mvIf(a.Slower != "", ". "+a.Slower))
	add("Firmware", a.Firmware)
	add("Standard", a.Standard)
	if a.Turns > 0 {
		add("Turns", hpNumber(int64(a.Turns))+" a minute")
	}
	add("TRIM (it is told which places are free)", map[int]string{1: "yes", -1: "no"}[a.Trim])
	if a.Warm > 0 {
		add("It warns from", fmt.Sprintf("%d °C", a.Warm))
	}
	if a.Hot > 0 {
		add("It must stay below", fmt.Sprintf("%d °C", a.Hot))
	}
	if h.Read >= 0 && len(h.Log) == 0 {
		add("Read in all", vmFormatBytes(h.Read))
	}
	if h.Written >= 0 && len(h.Log) == 0 {
		add("Written in all", vmFormatBytes(h.Written))
	}
	return rows
}

const hpHowTo = "Now, Worst and Limit are the drive's own marks, mostly from 100 or 200 down. At its limit, a value marked * foretells a failure."

// hpText is the same as text, without the serial number.
func hpText(d mvDisk, h hpCheck) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\r\n", mvDriveName(d), hpWords[h.Level].text)
	for _, w := range h.Why {
		fmt.Fprintf(&b, "%s\r\n", w)
	}
	for _, rows := range [][][]string{hpDetails(d, h), hpValues(h)} {
		b.WriteString("\r\n")
		for _, r := range rows {
			b.WriteString(strings.Join(r, "\t") + "\r\n")
		}
	}
	return b.String()
}

func (s *mvScreen) showValues(d mvDisk, h hpCheck) {
	rows := hpValues(h)
	body := ui.VBox(12, ui.NewMiniTable([]string{"About the drive", ""}, hpDetails(d, h), nil), ui.NewMiniTable(rows[0], rows[1:], nil))
	if len(h.SMART) > 0 {
		body.Children = append(body.Children, mvText(hpHowTo, 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	x := ui.NewDrawer(mvDriveName(d), body, ui.SecondaryButton("Copy", "copy", func() { ui.CopyNotice(s.Ctx(), hpText(d, h), "Values") }))
	x.Open(s.Ctx())
	s.Relay()
}
