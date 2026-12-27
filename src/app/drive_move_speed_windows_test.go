//go:build drivetoolkit

package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func sdFinish(t *testing.T, m *mvWindows, within time.Duration) sdStatus {
	t.Helper()
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if st := m.SpeedStatus(); !st.Running {
			return st
		}
	}
	t.Fatalf("still running: %+v", m.SpeedStatus())
	return sdStatus{}
}

// TestMoveSpeedForReal runs small tests on the system drive and looks for
// anything they leave behind.
func TestMoveSpeedForReal(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_SPACE") == "" {
		t.Skip("DRIVE_TOOLKIT_SPACE is not set")
	}
	t.Setenv("TMP", t.TempDir()) // where the results and the record go
	letter := strings.ToUpper(os.Getenv("SystemDrive")[:1])
	m := &mvWindows{}
	left := func() {
		t.Helper()
		if all, _ := filepath.Glob(letter + `:\` + sdFolder + "*"); len(all) > 0 {
			t.Fatalf("left behind: %v", all)
		}
		if _, err := os.Stat(m.speedFile("speed-test-file.txt")); !os.IsNotExist(err) {
			t.Fatal("the record is still there")
		}
	}
	ask := sdAsk{Letter: letter, Size: 256 * growMiB, Runs: 2, Seconds: 1, Mix: true, Tests: sdSets[sdSetUsual].tests}
	if err := m.SpeedStart(ask); err != nil {
		t.Fatal(err)
	}
	if m.SpeedStart(ask) == nil {
		t.Fatal("two tests at once")
	}
	st := sdFinish(t, m, 3*time.Minute)
	if st.Error != "" {
		t.Fatal(st.Error)
	}
	left()
	for i, test := range ask.Tests {
		for _, way := range ask.ways() {
			s := st.Result.score(i, way)
			b, _ := s.best()
			if len(s) != 2 || b.speed() <= 0 || b.Avg <= 0 || b.Max < b.P99 || b.P99*1.04 < b.Avg/100 {
				t.Errorf("%s, %s: %+v", test.code(), sdWayNames[way], s)
			}
			// Requests waiting = rate x wait: true for every such test, so the
			// speed and the waits are checked against each other. Those still
			// on their way when the time is over count in neither, and none of
			// them waited longer than Max: on a drive that stalls just then,
			// that part of the run is missing.
			most := float64(test.Queue * test.Threads)
			least := math.Min(0.85, 0.98-b.Max/1e3/b.Time) * most
			if q := b.iops() * b.Avg / 1e3; q > 0 && (q < least || q > 1.15*most) {
				t.Errorf("%s, %s: %.2f requests were waiting, not %.2f to %.2f: %+v", test.code(), sdWayNames[way], q, least, 1.15*most, b)
			}
		}
	}
	var text strings.Builder
	_ = st.Result.write(&text)
	t.Logf("%s\n%+v", text.String(), st.Result.Drive)
	if len(m.SpeedPast()) != 1 {
		t.Fatal("the result was not kept")
	}
	if m.SpeedForget(st.Result.ID) != nil || len(m.SpeedPast()) != 0 {
		t.Fatal("it could not be removed")
	}
	// Stopped while the file is written, and while it is read.
	for _, after := range []time.Duration{50 * time.Millisecond, 4 * time.Second} {
		ask.Seconds = 5
		if err := m.SpeedStart(ask); err != nil {
			t.Fatal(err)
		}
		time.Sleep(after)
		m.SpeedStop()
		if st := sdFinish(t, m, 5*time.Second); !st.Canceled {
			t.Fatalf("%+v", st)
		}
		left()
	}
	// A power cut leaves the file; the next start removes it, and only it.
	path := letter + `:\` + sdFolder + "0a1b2c3d" + `\` + sdFile
	other := filepath.Join(t.TempDir(), "mine.txt")
	for _, p := range []string{path, other} {
		_ = os.MkdirAll(filepath.Dir(p), 0700)
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(m.speedFile("speed-test-file.txt"), []byte(p), 0600); err != nil {
			t.Fatal(err)
		}
		m.speedSweep()
		left()
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("somebody else's file was removed")
	}
	if !isAdministrator() {
		return
	}
	ask.NoWrite, ask.Seconds, ask.Runs = true, 1, 1
	if err := m.SpeedStart(ask); err != nil {
		t.Fatal(err)
	}
	if st = sdFinish(t, m, time.Minute); st.Error != "" || st.Result.Wrote != 0 || st.Result.speed(false, sdRead, false) <= 0 {
		t.Fatalf("%+v", st)
	}
	if err := m.SpeedStart(sdAsk{Letter: letter, Through: true}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(8 * time.Second)
	m.SpeedStop()
	st = sdFinish(t, m, 10*time.Second)
	if w := st.Result.Way; w == nil || w.Read < 64*growMiB || w.Failed > 0 || w.speed() <= 0 {
		t.Fatalf("%+v %+v", st, w)
	}
	t.Log(strings.Join(st.Result.Way.lines(), "\n"))
}

// TestMoveSpeedAgainstDiskSpd measures the same file with the same settings in
// turns, here and with Microsoft's DiskSpd, and compares.
//
//	DRIVE_TOOLKIT_DISKSPD  its program
//	DRIVE_TOOLKIT_SPEED_IN the folder for the test file
//	DRIVE_TOOLKIT_ROUNDS   how often each is measured, 5 if not set
func TestMoveSpeedAgainstDiskSpd(t *testing.T) {
	program := os.Getenv("DRIVE_TOOLKIT_DISKSPD")
	if program == "" {
		t.Skip("DRIVE_TOOLKIT_DISKSPD is not set")
	}
	rounds, _ := strconv.Atoi(vmNonEmpty(os.Getenv("DRIVE_TOOLKIT_ROUNDS"), "5"))
	const seconds, size = 3.0, growGiB
	path := filepath.Join(vmNonEmpty(os.Getenv("DRIVE_TOOLKIT_SPEED_IN"), t.TempDir()), fmt.Sprintf("speed-%d.tmp", time.Now().UnixNano()))
	file, err := sdOpen(path, windows.GENERIC_READ|windows.GENERIC_WRITE, sdNoBuffer, windows.CREATE_NEW)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	load := &sdLoad{size: size, stop: new(atomic.Bool)}
	defer load.free()
	err = sdMakeFile(file, size, load, func(float64) {})
	windows.CloseHandle(file)
	if err != nil {
		t.Fatal(err)
	}
	cached := false
	load.open = func(write bool, flags uint32) (windows.Handle, error) {
		access := uint32(windows.GENERIC_READ)
		if write {
			access |= windows.GENERIC_WRITE
		}
		if !cached {
			flags |= sdNoBuffer
		}
		return sdOpen(path, access, flags, windows.OPEN_EXISTING)
	}
	took, bytes, wait := regexp.MustCompile(`<TestTimeSeconds>([\d.]+)<`), regexp.MustCompile(`<BytesCount>(\d+)<`), regexp.MustCompile(`<AverageTotalMilliseconds>([\d.]+)<`)
	theirs := func(test sdTest, way int) sdRun {
		args := []string{fmt.Sprintf("-b%dK", test.Block/1024), fmt.Sprintf("-o%d", test.Queue), fmt.Sprintf("-t%d", test.Threads),
			fmt.Sprintf("-w%d", map[int]int{sdRead: 0, sdWrite: 100, sdMix: sdMixWrites}[way]), "-W0", "-L", fmt.Sprintf("-d%d", int(seconds)), "-Z32M", "-Rxml"}
		if test.Random {
			// Without a new number each time it asks for the same places in
			// every run, and the drive's own cache knows them by then.
			args = append(args, "-r", fmt.Sprintf("-z%d", time.Now().UnixNano()%1e9))
		}
		if !cached {
			args = append(args, "-Su")
		}
		out, err := exec.Command(program, append(args, path)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		number := func(all [][]byte) float64 {
			if len(all) < 2 {
				t.Fatalf("no number in %s", out)
			}
			v, _ := strconv.ParseFloat(string(all[1]), 64)
			return v
		}
		r := sdRun{Time: number(took.FindSubmatch(out)), Avg: number(wait.FindSubmatch(out))}
		for _, m := range bytes.FindAllSubmatch(out, -1) {
			r.Bytes += int64(number(m))
		}
		r.Count = r.Bytes / test.Block
		return r
	}
	ours := func(test sdTest, way int) sdRun {
		r, _, err := load.run(sdJobOf{test: test, way: way, seconds: seconds})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	tests := append(append([]sdTest{}, sdSets[sdSetUsual].tests...), sdTest{4096, true, 32, 16})
	line := "%-14s %-15s %9s %9s %7s | %9s %9s %7s | %8s %8s | %s\n"
	report := fmt.Sprintf(line, "MB/s", "", "DiskSpd", "ours", "", "DiskSpd", "ours", "", "wait", "wait", "how much the runs of DiskSpd and ours differ")
	report += fmt.Sprintf(line, "", "", "median", "median", "", "best", "best", "", "DiskSpd", "ours", "")
	// The last round reads from Windows' cache, in both programs: far more
	// requests than any drive answers, to see what the programs themselves cost.
	const fromCache = sdWays
	for _, way := range []int{sdRead, sdWrite, sdMix, fromCache} {
		name := "From the cache"
		if cached = way == fromCache; cached {
			way = sdRead
			if f, err := os.Open(path); err == nil { // now it is in the cache
				_, _ = io.Copy(io.Discard, f)
				f.Close()
			}
		} else {
			name = sdWayNames[way]
		}
		for _, test := range tests {
			var a, b sdScore
			for i := 0; i < rounds; i++ {
				if i%2 == 0 { // neither always comes first
					a, b = append(a, theirs(test, way)), append(b, ours(test, way))
				} else {
					b, a = append(b, ours(test, way)), append(a, theirs(test, way))
				}
			}
			x, _ := a.best()
			y, _ := b.best()
			off, offBest := b.middle()/a.middle()-1, y.speed()/x.speed()-1
			report += fmt.Sprintf(line, name, test.code(), sdNumber(a.middle()), sdNumber(b.middle()), fmt.Sprintf("%+.1f%%", off*100),
				sdNumber(x.speed()), sdNumber(y.speed()), fmt.Sprintf("%+.1f%%", offBest*100), sdWait(x.Avg), sdWait(y.Avg), fmt.Sprintf("%.1f%% %.1f%%", a.spread()*100, b.spread()*100))
			// More than the noise of the machine is a fault of ours.
			if limit := math.Max(0.05, a.spread()); !cached && math.Abs(off) > limit && math.Abs(offBest) > limit {
				t.Errorf("%s, %s: %+.1f%% from DiskSpd", name, test.code(), off*100)
			}
		}
	}
	d, h, _ := sdLook(strings.ToUpper(path[:1]))
	if h != 0 {
		windows.CloseHandle(h)
	}
	t.Logf("SPEED %s (%s), %d runs of %g s each, in turns\n%s", d.Name, d.kind(), rounds, seconds, report)
}
