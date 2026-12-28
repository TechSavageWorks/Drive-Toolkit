//go:build drivetoolkit

package main

import "io"

// mvEngine is everything the window asks of Windows.
type mvEngine interface {
	// Look reads the drives. show gets what is known so far, which may be
	// used for nothing but showing it. With again Windows looks for changes
	// first.
	Look(again bool, show func(mvFacts)) (mvFacts, error)
	Start(mvPlan) error
	Status() mvStatus
	Cancel()
	// CatchUp brings a finished copy on a drive up to date, or finishes one
	// that stopped. With whole it compares everything, otherwise only what may
	// have changed, when that is known. Status and Cancel are those of the copy.
	CatchUp(disk int, whole bool) error
	// Switch turns the computer off to swap the drives, or with keep
	// restarts it once from the drive with the finished copy.
	Switch(disk int, keep, off bool) error
	// Moved is the record when this Windows runs from a finished copy.
	Moved() *mvMoved
	// Settle finishes the first start; the notes say what is left.
	Settle() ([]string, error)
	StartHere() error
	// UseOld takes the old drive offline ("offline"), or connects it for
	// reading only ("read") or as a normal drive ("use").
	UseOld(how string) error

	// Shift moves a partition by so many bytes inside its drive; it can be
	// paused at any moment and continued later, also after a power cut.
	Shift(disk int, guid string, by int64) error
	ContinueShift() error
	PauseShift()
	ShiftStatus() mvStatus
	Shifting() (*shJob, error)

	// Part makes one reviewed change to a partition; Limits says how small
	// one can get, which takes a while.
	Part(ptChange) error
	PartStatus() ptStatus
	PartStop() // only erasing for good can be stopped
	Limits(ptChange) (ptLimits, error)

	// The search for lost partitions (rules 1018 and 1019) only reads the
	// drive: LostLook finds them, LostOpen lists the files of one, and
	// LostCopy copies some of them into a new folder on another drive.
	LostLook(d mvDisk, thorough bool) error
	LostOpen(find int) error
	LostCopy(ids []int32, folder string) error
	LostStatus() lpStatus
	LostStop()

	// The organizing tools: look, then carry a plan out or undo one.
	FilesLook(flAsk) error
	FilesRun(flPlan) error
	FilesUndo(journal string) error
	FilesStatus() flStatus
	FilesStop()
	FilesLast() (journal string, head flLine, steps int)
	FilesGuard() flGuard
	LinkSpot(at, to string) flSpot
	PathThere(path string) bool
	PickFile(title, at string) (string, error)
	ReadList(path string) ([]byte, error)
	FilesThere(root, dest string) flThere
	PickFolder(title, at string) (string, error)

	// Letters lists the drive letters without asking a drive. Volumes also
	// asks for names and sizes, which can wake one that sleeps.
	Letters() ([]spVolume, error)
	Volumes() ([]spVolume, error)
	// Scan finds what uses a volume's space; it only reads.
	Scan(letter string) error
	ScanStatus() spScan
	StopScan()
	Show(path string) error
	SaveTable(name string, write func(io.Writer) error) (path string, err error)
	// Measure finds what Windows can clean up on a volume and how much
	// that frees; Clean removes only the named ones.
	Measure(letter string) error
	Clean(letter string, keys []string) error
	StopClean()
	CleanStatus() spCleanStatus

	// WatchStart begins to watch what the drives do (rule 466), WatchStop
	// ends it. Watching reads nothing from a drive. Watch is what was seen.
	WatchStart() error
	WatchStop()
	Watch(acAsk) acView

	// The unlocker (rule 1001): UnlockLook finds who uses a file or folder,
	// UnlockClose asks programs to close, UnlockEnd ends one, UnlockAgain
	// starts a service that was stopped.
	UnlockLook(path string) error
	UnlockStop()
	UnlockStatus() ulStatus
	UnlockClose(keys []string) error
	UnlockEnd(key string) error
	UnlockAgain(key string) error
	PickBusy(title, at string) (string, error)
	Recycle(path string) error
	RecycleLater(path string) error

	// SpeedStart begins the speed test, the read test or the full test
	// (rules 1002, 1003 and 1006),
	// SpeedStop ends it early. Earlier results are kept until SpeedForget.
	SpeedStart(sdAsk) error
	SpeedStop()
	SpeedStatus() sdStatus
	SpeedPast() []sdResult
	SpeedForget(id string) error

	// Backup saves a drive in one file, checks such a file or restores it to a
	// drive (rules 1013 and 1014). BackupStop ends it early.
	Backup(bkAsk) error
	BackupStop()
	BackupStatus() bkStatus
	BackupInfo(path string) (bkInfo, error)
	// On a computer started from a rescue drive (rule 1020): the backups on all
	// connected drives, newest first, and the way out.
	FindBackups() ([]rsFound, error)
	Leave(restart bool) error
	PickImage(title, at string, all bool) (string, error)

	// Disk images that Windows shows as drives (rule 1015).
	Images() ([]imImage, error)
	ImageOpen(file string, change bool) (imImage, error)
	ImageClose(imImage) error
	ImageShow(letter string) error
	ImageCreate(imNew) (imImage, error)
	// Discs looks into the disc drives (rule 1021). Backup makes the ISO file.
	Discs() ([]dscDisc, error)

	// The health history (rule 1007). Nothing here asks a drive; Look adds to
	// it. SetHealthWatch turns the check in the background (rule 1008) on,
	// with the hours between two checks, or off with 0; HealthSeen says that a
	// person saw its message.
	HealthPast() []hhDrive
	HealthForget(key string) error
	HealthWatch() hhWatch
	SetHealthWatch(hours int) error
	HealthSeen() error
}
