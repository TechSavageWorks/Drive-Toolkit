# Rule index

Every rule of Drive Toolkit. They were written in the repository it came from and keep their numbers; a number missing here is a rule of that program. New rules are numbered from 1001, in `rules/1001-1010.md`.

In rules 440 to 499 "the app" is Server Inventory and Migration Manager, and `release/DRIVE_TOOLKIT`, `docs/drive-toolkit/`, `release/next` and tags `drive-toolkit-v…` stand for `release/VERSION`, `docs/releases/`, `main` and `v…` here.

| Rule | Title |
|---|---|
| [440](rules/431-440.md#rule-440) | Drive Toolkit, a separate program: moves Windows to a new drive, extends drives, moves partitions |
| [442](rules/441-450.md#rule-442) | Drive Toolkit asks each drive for its own health report and warns before copying |
| [443](rules/441-450.md#rule-443) | Drive Toolkit shows what uses a drive's space and cleans up only what is ticked |
| [444](rules/441-450.md#rule-444) | Drive Toolkit brings what changed since the copy over before it switches drives |
| [448](rules/441-450.md#rule-448) | Drive Toolkit reads the drive's file table and shows one scan as map, rings, folders, files, types, age and changes |
| [449](rules/441-450.md#rule-449) | Drive Toolkit's partition tools: one page, a preview, protected partitions, tested on virtual disks |
| [450](rules/441-450.md#rule-450) | Drive Toolkit's organizing tools: a list first, checked moves, always an undo, protected folders |
| [452](rules/451-460.md#rule-452) | Drive Toolkit finishes a copy that stopped: the last step repeats itself, and Continue keeps what was copied |
| [453](rules/451-460.md#rule-453) | Drive Toolkit's map: two levels, whole names, one Everything else block; a drive is scanned once while the app is open |
| [454](rules/451-460.md#rule-454) | Drive Toolkit's Space page looks through folders too, kept and shown like drives |
| [455](rules/451-460.md#rule-455) | Drive Toolkit opens without administrator rights; Restart as administrator, and a setting to always start that way |
| [456](rules/451-460.md#rule-456) | Drive Toolkit's Space page: choices for map, columns and units in one place; files with several names count once, and the app explains it |
| [457](rules/451-460.md#rule-457) | Drive Toolkit's Space page: closed folders are named as such; a folder shows its size with each file once and with every name |
| [458](rules/451-460.md#rule-458) | Drive Toolkit renames files and folders with a list of changes, a tick for each name, and what lies deeper first |
| [459](rules/451-460.md#rule-459) | Drive Toolkit has Windows write out its settings right before every snapshot |
| [460](rules/451-460.md#rule-460) | Drive Toolkit moves a folder and leaves a link, whole or not at all; creates, finds, repairs and removes links |
| [461](rules/461-470.md#rule-461) | Drive Toolkit reads a drive only after a button is pressed: no scan or list at startup |
| [462](rules/461-470.md#rule-462) | Drive Toolkit's finest map draws all that fits, and its pale blocks say what they stand for |
| [463](rules/461-470.md#rule-463) | A Drive Toolkit release tests what changed: no Windows move in a VM for other changes, nothing twice |
| [464](rules/461-470.md#rule-464) | Drive Toolkit asks Windows for all drives at once and shows them before their details; changes are checked fresh |
| [465](rules/461-470.md#rule-465) | Drive Toolkit reads and copies several things at once where the drive gains from it; every check stays |
| [466](rules/461-470.md#rule-466) | Drive Toolkit's Activity page shows live which drive is busy, with which programs and files, and why |
| [469](rules/461-470.md#rule-469) | Every Drive Toolkit release is published first and then tested in full |
| [470](rules/461-470.md#rule-470) | Drive Toolkit keeps one readable log of everything it did |
| [471](rules/471-480.md#rule-471) | Drive Toolkit says when a drive keeps freezing |
| [472](rules/471-480.md#rule-472) | Every page of Drive Toolkit has a way back |
| [473](rules/471-480.md#rule-473) | Every page of Drive Toolkit stays open while work runs |
| [494](rules/491-500.md#rule-494) | A Catch up of Drive Toolkit reads only what changed |
| [495](rules/491-500.md#rule-495) | A catch-up turns the computer off, or says why it did not |
| [498](rules/491-500.md#rule-498) | Extending says how much to add; free space in the Space map folds; numbers in lists are never cut |
| [1001](rules/1001-1010.md#rule-1001) | The file unlocker asks programs to close and never touches their handles |
| [1002](rules/1001-1010.md#rule-1002) | The speed test: how it measures, what makes a number doubtful, checked against DiskSpd |
| [1003](rules/1001-1010.md#rule-1003) | The read test finds pauses, slow parts and unreadable places |
| [1004](rules/1001-1010.md#rule-1004) | All values a drive reports about itself, in a drawer |
| [1005](rules/1001-1010.md#rule-1005) | Each person chooses the columns of the Activity lists |
| [1006](rules/1001-1010.md#rule-1006) | The full test finds drives that claim more room than they have |
| [1007](rules/1001-1010.md#rule-1007) | The health history: what is kept, and what counts as worse |
| [1008](rules/1001-1010.md#rule-1008) | The background health check: off at first, never as administrator |
| [1009](rules/1001-1010.md#rule-1009) | Copy and sync folders: one way, set aside instead of deleted, checked, undone |
| [1010](rules/1001-1010.md#rule-1010) | Rename from music tags or a list, and change the dates of files |
| [1011](rules/1011-1020.md#rule-1011) | Sorting rules of one's own |
| [1012](rules/1011-1020.md#rule-1012) | Drive Toolkit in Explorer's right-click menu, off until turned on |
| [1013](rules/1011-1020.md#rule-1013) | A backup holds a whole drive in one VHDX file, read back before it gets its name |
| [1014](rules/1011-1020.md#rule-1014) | A restore checks the backup first, goes on after an interruption, and never puts two copies of one Windows in use |
| [1015](rules/1011-1020.md#rule-1015) | Disk images open as drives, for reading only unless asked otherwise |
| [1016](rules/1011-1020.md#rule-1016) | FAT32 up to 2 TB is written by the program itself and read back; GPT or MBR can be chosen |
| [1017](rules/1011-1020.md#rule-1017) | Erasing a drive for good overwrites it once and reads it all back; an NVMe drive can erase itself |
| [1018](rules/1011-1020.md#rule-1018) | Finding lost partitions only reads the drive and puts nothing back |
| [1019](rules/1011-1020.md#rule-1019) | Files from a lost partition go to another drive, each compared, with a reason for what is left out |
| [1020](rules/1011-1020.md#rule-1020) | The rescue USB drive: made from this computer's Windows Recovery, restores without PowerShell |
| [1021](rules/1021-1030.md#rule-1021) | ISO files from a folder or a disc: made with Windows' own writer, compared, nothing worked around |
| [1022](rules/1021-1030.md#rule-1022) | Every tool about one file, folder, drive or disk image is in Explorer's menu, and only opens its page |
| [1023](rules/1021-1030.md#rule-1023) | A file that is already signed and has not changed is never signed again |
