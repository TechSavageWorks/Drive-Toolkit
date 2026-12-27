# Development handoff

Everything needed to continue Drive Toolkit from this repository alone. `AGENTS.md` has the build, test and release commands; this file has the state, the owner's working rules and the open work.

## State

- Moved here on 2026-12-26 from [Server Inventory and Migration Manager's repository](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager), with the history of its own files. Pull request numbers in older commits point there.
- Version: `release/VERSION`. Shared code: the commit `shared` is fixed at.
- Installed copies up to 0.8.15 look for updates at the old place. The bridge, 0.8.16 there, sends them here. See "The old place" in `AGENTS.md`.

## Independent of the other program

- Drive Toolkit is developed on its own and must not hold up Server Inventory and Migration Manager (owner, 2026-12-26). Nothing here runs in its workflows, and its releases wait for nothing here.
- Only a change to shared code needs a pull request there (see `AGENTS.md`). Prefer a file of our own; ask before taking its `release/next`, and never merge there while a release of it is being cut. The pin protects this program from changes made there.
- Both repositories share GitHub's build machines. Cancel runs that a newer push has replaced, and let an urgent fix of either program go first.

## How the owner wants it done

- Publish as soon as the needed checks pass; merging on green checks needs no further approval. Test only what changed before a release, and everything after it (rules 463, 469). Never repeat a check that passed on the same files.
- After each release: README and screenshots.
- Simple to use, plain words, everything important visible first. Optional safety steps stay optional; never erase or change a drive without a preview and a tick.
- Do what can be done without asking. Ask only for what the owner alone can do.
- Drives in the order of the disks where the disk itself matters (Partitions, Move Windows, Drive health), in the order of letters everywhere else (rule 498).
- Never test on a real drive of anyone's computer.

## Open work

| What | Where |
| --- | --- |
| Tests of what 0.8.17 brought, on real Windows: `TestMoveUnlockForReal`, `TestMoveSpeedForReal`, `TestMoveActivityForReal`, and the comparison with DiskSpd | the run after the release |
| Screenshots of Unlock, the speed test and the Activity columns for the README | after 0.8.17 |
| Take Drive Toolkit out of the old repository, once the bridge is published | its `drive_*` files except `drive_expand*`, `drive_entry_windows.go` and `drive_extender*`, its workflows, scripts and documents |
| Ideas offered, not approved | a smaller target drive, an image backup with a rescue USB drive, startup repair, secure erase, BIOS to UEFI |

## Layout exceptions

- `shared/` is a submodule, not a copy. There is no `go.mod` in the root; Go runs in `build/tree`.

## Known limits

- UEFI and GPT system drives only. Moving Windows was done once on a real computer; moving partitions is tested on virtual disks only.
- A power cut while Windows shrinks a partition is not tested.
- Starting from a drive that was copied in a USB enclosure and then put inside is not covered by an automatic test.
- The button test (`scripts/test_drive_toolkit_buttons.sh`) takes about 15 minutes, the checks on virtual disks about 25, a whole Windows move in a VM most of an hour.

## Speed test: open work (handed over 2026-12-26, branch `claude/speed-lab`)

- **State:** in 0.8.17, rules 1002 to 1004. Compared with DiskSpd on GitHub's NVMe drive (560 to 570 MB/s) twice, 7 runs each: with up to 32 requests waiting the medians are within 3.8%. `drive-toolkit-speed.yml` repeats it.
- **Not compared:** a real hard disk, a USB drive, a faster NVMe drive. Read from Windows' cache at about 9 GB/s it came out up to 7% lower than DiskSpd, so a very fast drive may read a little low.
- **Not tried on real hardware:** the read test, and "Show all values" with a SATA drive or a USB adapter.
- **This branch** is not for `main` as it is: `release/VERSION` and `docs/releases/0.8.18.md` only ask for a signed test program. Worth taking over is the `PAIR` line in `TestMoveSpeedAgainstDiskSpd`: it prints each pair with its time, so pairs measured while the disk was busy can be left out.
- **Hard disk comparison:** VM DTSPEED on the lab computer (off, disk T:, DiskSpd inside) needs the test program signed (`[signed tests]`) and the host's disk idle.
- **Also open:** pictures of the speed test, read test and all values for the README. The `test` job prints them as `PICTURE` lines.
