//go:build drivetoolkit

package main

// Making the rescue USB drive, and what is different when the program was
// started from it (rule 1020). Windows Recovery has no PowerShell, so there
// everything is asked of Windows directly.

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed New-RescueDrive.ps1
var rsScript []byte

// rsHere is set when the program was started from a rescue drive.
var rsHere bool

// rsProgram is the program that the rescue drive starts, and rsStart how. The
// tests put their own there.
var rsProgram, rsStart = "", rsArg

// rsFile is one file of the USB drive.
type rsFile struct{ from, to string }

func (m *mvWindows) makeRescue(ctx context.Context, ask bkAsk, log mvLog) error {
	m.bkStep(rsStepLook, log)
	f, d, err := m.reviewed(ask.Disk)
	if err != nil {
		return err
	}
	if !f.UEFI {
		return errors.New(rsOldStart)
	}
	if why := rsBlock(f, d); why != "" {
		return errors.New(why)
	}
	base := filepath.Join(m.app.update.appDataRoot, "Rescue-Drive")
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	if err := vsCheckPlainPath(base); err != nil {
		return err
	}
	if free, err := bkFree(base); err != nil {
		return err
	} else if free < rsRoom {
		return fmt.Errorf("Too little room on %s: for this: %s is free, and %s is needed for a few minutes", f.Letter, vmFormatBytes(free), vmFormatBytes(rsRoom))
	}
	work, err := os.MkdirTemp(base, "run-")
	if err != nil {
		return err
	}
	if err := replProtectFolder(work); err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(work); err != nil {
			log("The work folder %s could not be removed: %v", work, err)
		}
	}()

	m.bkStep(rsStepImage, log)
	made, err := m.rescueImage(work, log)
	if err != nil {
		return err
	}
	files := []rsFile{
		{filepath.Join(work, "boot.wim"), `sources\boot.wim`},
		{filepath.Join(work, "boot.sdi"), `boot\boot.sdi`},
		{filepath.Join(work, "BCD"), `EFI\Microsoft\Boot\BCD`},
	}
	// The start program that this computer uses now is one its Secure Boot
	// accepts. The copy inside Windows can be older or newer than that.
	start, err := rsStartProgram(f, work)
	if err != nil {
		return err
	}
	files = append(files, rsFile{start, `EFI\Boot\bootx64.efi`}, rsFile{start, `EFI\Microsoft\Boot\bootmgfw.efi`})
	// Windows Recovery has no upright Segoe UI and shows the slanted one.
	for _, name := range rsFonts {
		if from := filepath.Join(os.Getenv("SystemRoot"), "Fonts", name); (flWindows{}).Exists(from) {
			files = append(files, rsFile{from, `Fonts\` + name})
		}
	}
	note, err := json.Marshal(rsMark{Program: appVersion, Made: time.Now(), Windows: made})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(work, rsNote), note, 0600); err != nil {
		return err
	}
	files = append(files, rsFile{filepath.Join(work, rsNote), rsNote}) // last: it says that the rest is there
	total := int64(0)
	for _, file := range files {
		info, err := os.Stat(file.from)
		if err != nil {
			return err
		}
		if info.Size() >= 4*growGiB-1 {
			return errors.New("The recovery image of this computer is too large for a USB drive that every computer can start from")
		}
		total += info.Size()
	}
	if total+64*growMiB > d.Bytes {
		return fmt.Errorf("This USB drive is too small: %s needed", vmFormatBytes(total+64*growMiB))
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	m.bkStep(rsStepWrite, log)
	if _, d, err = m.reviewed(ask.Disk); err != nil {
		return err
	}
	bkNow.set(func(s *mvStatus) { s.Erased, s.Total = true, total })
	root, err := rsFormat(d, work, log)
	if err != nil {
		return err
	}
	for _, file := range files {
		if err := rsCopy(ctx, file.from, root+file.to, bkNow.count); err != nil {
			return fmt.Errorf("writing to the USB drive: %w", err)
		}
	}
	m.bkStep(rsStepCheck, log)
	for _, file := range files {
		if err := rsSame(ctx, file.from, root+file.to, bkNow.count); err != nil {
			return err
		}
	}
	return nil
}

// rescueImage prepares the files in the work folder. It is not stopped part
// way: Windows would keep the opened image.
func (m *mvWindows) rescueImage(work string, log mvLog) (windowsVersion string, err error) {
	program := rsProgram
	if program == "" {
		if program, err = os.Executable(); err != nil {
			return "", err
		}
	}
	script, functions, result := filepath.Join(work, "New-RescueDrive.ps1"), filepath.Join(work, "functions.ps1"), filepath.Join(work, "result.json")
	if err := os.WriteFile(script, rsScript, 0600); err != nil {
		return "", err
	}
	if err := os.WriteFile(functions, bhScriptData, 0600); err != nil {
		return "", err
	}
	cmd := exec.Command(m.app.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script,
		"-Functions", functions, "-Program", program, "-WorkPath", work, "-ResultPath", result, "-Start", rsStart)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	said, err := cmd.CombinedOutput()
	lines := bufio.NewScanner(bytes.NewReader(said))
	for lines.Scan() {
		if text := strings.TrimSpace(lines.Text()); text != "" {
			log("%s", text)
		}
	}
	var out struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Windows string `json:"windows"`
	}
	if raw, readErr := os.ReadFile(result); readErr != nil || json.Unmarshal(raw, &out) != nil {
		return "", fmt.Errorf("Windows PowerShell did not prepare the recovery image (%v)", err)
	}
	if !out.OK {
		return "", errors.New(vmNonEmpty(out.Error, "The recovery image could not be prepared"))
	}
	return out.Windows, nil
}

func rsStartProgram(f mvFacts, work string) (string, error) {
	to := filepath.Join(work, "bootmgfw.efi")
	for _, d := range f.Disks {
		for _, p := range d.Parts {
			if d.System && p.Kind == "start" && p.Volume != "" {
				if mvCopyFile(strings.TrimSuffix(p.Volume, `\`)+`\EFI\Microsoft\Boot\bootmgfw.efi`, to) == nil {
					return to, nil
				}
			}
		}
	}
	if err := mvCopyFile(filepath.Join(os.Getenv("SystemRoot"), `Boot\EFI\bootmgfw.efi`), to); err != nil {
		return "", fmt.Errorf("Windows' start program was not found: %w", err)
	}
	return to, nil
}

// rsFormat erases the drive and makes one FAT32 partition, which is what every
// UEFI computer starts from. It returns the new partition's folder.
func rsFormat(d mvDisk, work string, log mvLog) (string, error) {
	size := d.Bytes - 8*growMiB
	if size > rsMost {
		size = rsMost
	}
	lines := []string{
		fmt.Sprintf("select disk %d", d.Number), "attributes disk clear readonly noerr", "online disk noerr", "clean", "convert mbr noerr",
		fmt.Sprintf("create partition primary size=%d", size/growMiB), "format fs=fat32 quick label=" + rsLabel, "assign noerr"}
	path := filepath.Join(work, "diskpart.txt")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\r\n")+"\r\n"), 0600); err != nil {
		return "", err
	}
	// Never stopped part way, and the number still means the reviewed drive.
	said, err := mvRun(context.Background(), "diskpart.exe", "/s", path)
	log("%s", strings.Join(strings.Fields(said), " "))
	if err != nil {
		return "", fmt.Errorf("Windows could not erase and format the USB drive. Close what uses it and try again (%w)", err)
	}
	for until := time.Now().Add(30 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		list, _ := vmDiskVolumes(d.Number)
		if len(list) == 1 && strings.HasPrefix(strings.ToUpper(list[0].FileSystem), "FAT32") {
			return strings.TrimSuffix(list[0].Name, `\`) + `\`, nil
		}
		if time.Now().After(until) {
			return "", errors.New("Windows did not show the formatted USB drive. Unplug it, plug it in and try again")
		}
	}
}

// rsFolder makes a folder and those above it. os.MkdirAll can't on a path that
// begins with the name of a volume: it tries to make the volume.
func rsFolder(path string) error {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return nil // also the root of the volume, which can't be made
	}
	err := os.Mkdir(path, 0755)
	if errors.Is(err, os.ErrNotExist) && len(filepath.Dir(path)) < len(path) {
		if err = rsFolder(filepath.Dir(path)); err == nil {
			err = os.Mkdir(path, 0755)
		}
	}
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func rsCopy(ctx context.Context, from, to string, step func(string, int64)) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := rsFolder(filepath.Dir(to)); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer out.Close()
	b := make([]byte, mvChunk)
	for wrote := int64(0); ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(in, b)
		if n > 0 {
			if _, err := out.Write(b[:n]); err != nil {
				return err
			}
			// Written out now and then, so that the numbers are true and
			// Cancel does not wait for a full cache.
			if wrote += int64(n); wrote%(32*growMiB) == 0 {
				if err := out.Sync(); err != nil {
					return err
				}
			}
			step("copy", int64(n))
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			if err := out.Sync(); err != nil {
				return err
			}
			return out.Close()
		}
		if err != nil {
			return err
		}
	}
}

// rsSame reads a file back from the USB drive itself, not from memory.
func rsSame(ctx context.Context, from, to string, step func(string, int64)) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	name, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_NO_BUFFERING, 0)
	if err != nil {
		return fmt.Errorf("reading the USB drive: %w", err)
	}
	defer windows.CloseHandle(h)
	want, got := make([]byte, mvChunk), mvBuffer(mvChunk)
	for at := int64(0); ; at += mvChunk {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(in, want)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		if n == 0 {
			return nil
		}
		// One call for each part: os.File asks again behind a short last one,
		// where Windows refuses a reading past its memory.
		m, place := uint32(0), windows.Overlapped{Offset: uint32(at), OffsetHigh: uint32(at >> 32)}
		if err := windows.ReadFile(h, got, &m, &place); err != nil && err != windows.ERROR_HANDLE_EOF {
			return fmt.Errorf("reading the USB drive: %w", err)
		}
		if int(m) != n || !bytes.Equal(want[:n], got[:m]) {
			return errors.New("The USB drive returned different data than was written. Don't use this drive")
		}
		step("check", int64(n))
		if n < len(want) {
			return nil
		}
	}
}

// rsStarted prepares the program for Windows Recovery, or says that this is
// none.
func rsStarted() error {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\MiniNT`, registry.QUERY_VALUE)
	if err != nil {
		return errors.New("This only works on a computer that was started from a rescue drive.")
	}
	key.Close()
	rsHere = true
	home := filepath.Join(vmNonEmpty(os.Getenv("SystemDrive"), "X:")+`\`, "Drive Toolkit")
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	// Mouse, keyboard and USB drives work once Windows has looked for devices.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := os.Stat(mvSystemTool("wpeinit.exe")); err == nil {
		_, _ = mvRun(ctx, "wpeinit.exe")
	}
	rsAddFonts(home)
	return os.Setenv("LOCALAPPDATA", home)
}

var (
	rsFonts           = []string{"segoeui.ttf", "seguisb.ttf", "segoeuib.ttf"}
	rsAddFontResource = windows.NewLazySystemDLL("gdi32.dll").NewProc("AddFontResourceW")
)

// rsAddFonts takes this computer's fonts from the rescue drive. They are copied
// first, so the drive can be unplugged. Without them the text is slanted.
func rsAddFonts(home string) {
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(time.Second) {
		f, _ := rsLook()
		for _, d := range f.Disks {
			for _, p := range d.Parts {
				if !d.System || p.Volume == "" {
					continue
				}
				for _, name := range rsFonts {
					to := filepath.Join(home, name)
					if mvCopyFile(strings.TrimSuffix(p.Volume, `\`)+`\Fonts\`+name, to) != nil {
						continue
					}
					if path, err := windows.UTF16PtrFromString(to); err == nil {
						_, _, _ = rsAddFontResource.Call(uintptr(unsafe.Pointer(path)))
					}
				}
				return
			}
		}
	}
}

// rsLook reads the drives without WMI and PowerShell.
func rsLook() (mvFacts, error) {
	f := mvFacts{Computer: os.Getenv("COMPUTERNAME"), Letter: strings.ToUpper(vmNonEmpty(os.Getenv("SystemDrive"), "X:")[:1]), UEFI: replFirmware() == "uefi", RecDisk: -1}
	for n := 0; n < vmMaxPhysicalDisks; n++ {
		h, err := vmOpenDiskHandle(n, false)
		if err != nil {
			continue
		}
		raw := os.NewFile(uintptr(h), "a drive")
		info, err := vmQueryDiskInfo(h, n)
		if err != nil || info.Size == 0 {
			raw.Close()
			continue
		}
		device, _ := vmStorageDescriptor(h)
		d := mvDisk{Number: n, Name: strings.TrimSpace(strings.TrimSpace(info.Vendor) + " " + strings.TrimSpace(info.Product)), Serial: strings.TrimSpace(info.Serial), Bus: rsBus(device.Bus),
			Bytes: info.Size, Sector: info.SectorSize, Style: "RAW", Offline: info.Offline}
		d.UniqueID = vmNonEmpty(d.Serial, info.Identity())
		d.ReadOnly = rsReadOnly(h)
		if info.SectorSize == bkSector {
			if t, err := bkReadTable(raw, info.Size); err == nil {
				rsParts(&d, t)
			}
		}
		raw.Close()
		f.Disks = append(f.Disks, d)
	}
	if len(f.Disks) == 0 {
		return f, errors.New("Windows Recovery shows no drive. It may lack the driver of this computer's storage controller")
	}
	return f, nil
}

// rsBus gives a connection the name that Windows' own list of drives uses.
func rsBus(name string) string {
	for number, other := range replWindowsBusNames {
		if other == name && lkBuses[int64(number)] != "" {
			return lkBuses[int64(number)]
		}
	}
	return vmNonEmpty(name, lkBuses[0])
}

func rsReadOnly(h windows.Handle) bool {
	out := make([]byte, 16)
	_, err := vmDeviceIoControl(h, ioctlDiskGetDiskAttributes, nil, out)
	return err == nil && binary.LittleEndian.Uint64(out[8:])&diskAttributeReadOnly != 0
}

func rsParts(d *mvDisk, t bkTable) {
	kinds, style := t.kinds()
	if d.Style = style; style == "Spaces" {
		d.Style, d.Bus = "GPT", "Spaces"
	}
	volumes := map[int64]vmVolumeOnDisk{}
	list, _ := vmDiskVolumes(d.Number)
	for _, v := range list {
		volumes[v.Start] = v
	}
	for i, slot := range t.Parts {
		p := mvPart{Number: i + 1, Offset: slot.Offset, Bytes: slot.Bytes, Kind: kinds[slot.Offset]}
		if v, ok := volumes[slot.Offset]; ok {
			p.Volume = v.Name
			for _, at := range v.Mounts {
				if len(at) == 3 && at[1] == ':' {
					p.Letter = strings.ToUpper(at[:1])
				}
			}
			p.FS, p.Label, p.Used, p.Cluster = rsVolume(v.Name)
			if _, err := os.Stat(strings.TrimSuffix(v.Name, `\`) + `\` + rsNote); err == nil {
				d.System = true // the rescue drive itself
			}
		}
		d.Parts = append(d.Parts, p)
	}
}

func rsVolume(name string) (fs, label string, used, cluster int64) {
	root, err := windows.UTF16PtrFromString(strings.TrimSuffix(name, `\`) + `\`)
	if err != nil {
		return
	}
	called, kind := make([]uint16, 64), make([]uint16, 64)
	if windows.GetVolumeInformation(root, &called[0], uint32(len(called)), nil, nil, nil, &kind[0], uint32(len(kind))) != nil {
		return
	}
	var free, all uint64
	if windows.GetDiskFreeSpaceEx(root, nil, &all, &free) == nil {
		used = int64(all - free)
	}
	return strings.ToUpper(windows.UTF16ToString(kind)), windows.UTF16ToString(called), used, 0
}

// looked reads the drives anew, right before one is changed.
func (m *mvWindows) looked() (mvFacts, error) {
	if rsHere {
		return rsLook()
	}
	return m.fresh()
}

// rsErase empties a drive that was reviewed. Its volumes are closed first.
func rsErase(d mvDisk) error {
	list, err := vmDiskVolumes(d.Number)
	if err != nil {
		return err
	}
	for _, volume := range list {
		v, err := mvOpenVolume(volume.Name, 0)
		if err != nil {
			continue // one that Windows cannot read either
		}
		defer v.Close()
		for try := 0; ; try++ {
			if err = mvControl(v, fsctlLockVolume, nil); err == nil {
				break
			}
			if try == 10 {
				return errors.New("Windows Recovery still uses this drive. Restart from the rescue drive and try again. Nothing was erased")
			}
			time.Sleep(300 * time.Millisecond)
		}
		_ = mvControl(v, fsctlDismountVolume, nil)
	}
	disk, err := vmReviewedDiskAccess(d.Number, "", "", false)
	if err != nil {
		return err
	}
	defer disk.Close()
	if disk.info.Size != d.Bytes || disk.info.SectorSize != bkSector {
		return errors.New("A different drive has this number now. Nothing was erased")
	}
	none := mvBuffer(growMiB)
	for _, at := range []int64{0, (d.Bytes - growMiB) / bkSector * bkSector} {
		if _, err := disk.WriteAt(none, at); err != nil {
			return fmt.Errorf("erasing the drive: %w", err)
		}
	}
	return disk.Flush()
}

// rsEngine is the engine on a computer that was started from a rescue drive.
type rsEngine struct{ *mvWindows }

func (e rsEngine) Look(_ bool, _ func(mvFacts)) (mvFacts, error) { return rsLook() }

// FindBackups looks for backups on every connected drive.
func (m *mvWindows) FindBackups() ([]rsFound, error) {
	f, err := m.looked()
	if err != nil {
		return nil, err
	}
	until := time.Now().Add(2 * time.Minute)
	var all []rsFound
	for _, d := range f.Disks {
		for _, p := range d.Parts {
			// Only a path with a letter tells the restore which drive it is on.
			if p.Letter == "" || p.FS == "" {
				continue
			}
			rsSearch(p.Letter+`:\`, func() bool { return time.Now().After(until) }, func(path string) {
				if info, err := m.BackupInfo(path); err == nil {
					all = append(all, rsFound{File: path, Drive: mvDriveName(d), Info: info})
				}
			})
		}
	}
	rsNewest(all)
	return all, nil
}

// rsKeepLog copies the log to the rescue drive: what Windows Recovery writes
// is gone after the restart.
func rsKeepLog(j *bkJob) {
	path := j.status().Log
	if !rsHere || path == "" {
		return
	}
	f, err := rsLook()
	if err != nil {
		return
	}
	for _, d := range f.Disks {
		for _, p := range d.Parts {
			if !d.System || p.Volume == "" {
				continue
			}
			folder := strings.TrimSuffix(p.Volume, `\`) + `\Logs`
			if rsFolder(folder) == nil {
				_ = mvCopyFile(path, filepath.Join(folder, filepath.Base(path)))
			}
		}
	}
}

// Leave ends the rescue drive's Windows Recovery.
func (m *mvWindows) Leave(restart bool) error {
	if !rsHere {
		return errors.New("This only works on a computer that was started from a rescue drive")
	}
	how := "shutdown"
	if restart {
		how = "reboot"
	}
	_, err := mvRun(context.Background(), "wpeutil.exe", how)
	return err
}
