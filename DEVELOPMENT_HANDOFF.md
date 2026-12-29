# Development handoff

Everything needed to continue Drive Toolkit from this repository alone. `AGENTS.md` has the build, test and release commands; this file has the state, the owner's working rules and the open work.

## State

- Moved here on 2026-12-26 from [Server Inventory and Migration Manager's repository](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager), with the history of its own files. Pull request numbers in older commits point there.
- Version: `release/VERSION`. Shared code: the commit `shared` is fixed at.
- Copies up to 0.8.15 look for updates at the old place and need one download by hand. See "The old place" in `AGENTS.md`.

## Latest release

**0.9.3**, 2026-12-28, tag `v0.9.3` on commit `ada9a8d`: ISO files (rule 1021) and one menu with every fitting tool in Explorer (rule 1022), pull requests 16 and 17. SHA-256 of `Drive-Toolkit.exe`: `6d13bc537d66442abf8d4843d9b55d0bc7ded72f4bc9ef663adaf1f1c618d08c`.

- Passed before it was published, on commit 7cb7116: the window tests, the checks on virtual disks, every button, and in a VM a whole Windows backed up and restored and a start from a rescue drive (runs 52388000858, 52388000928 and 52388001018). Then signing and the update between two signed versions (run 52397414399).
- Passed afterwards, in the same run 52397414399: the update of an older copy from the published release, and the full test of the published version, with a whole Windows moved, one backed up and restored, and the rescue drive.
- Not tested: a real CD, DVD or Blu-ray drive, and Windows' permission question from an entry of the menu.

**0.9.2** is 0.9.1 with example names in the comments of the shared code; nothing works differently. The record below is of 0.9.1.

**0.9.1**, 2026-12-27, tag `v0.9.1` on commit `d2eaad5`. SHA-256 of `Drive-Toolkit.exe`: `a5d984654a944dcfaec521ed1b7d0049930e55146cfcf3e7f880534bb4add97b`.

- Passed before it was published: the Windows checks with virtual disks on the same program (run 52151661906), a start from a rescue drive with a restore of Windows in a VM (run 52151661855), signing, and the update between two signed versions (run 52158342331).
- Passed afterwards: the update of an older copy from the published release. The full test of the published version, with a whole Windows move, is in the same run 52158342331; look there for its result.
- 0.9.0 (tag `v0.9.0`, commit `5ba033b`) passed its full test, with a whole Windows moved and one backed up and restored (runs 52101714765 and 52108844068).
- Never tried on real hardware: the rescue drive with a real USB stick on a real computer, an NVMe drive's own erase, a stick that claims more room than it has, and the background check on NVMe and SATA drives without administrator rights.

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
| Restart Explorer as administrator on Windows Server 2012, where 0.8.17 left no taskbar | 0.8.18 fixes it; tested on GitHub's Windows Server 2025 with a desktop of fewer rights, not yet on Server 2012 |
| Take Drive Toolkit out of the old repository | a pull request there from `claude/project-thread-jqdojg`; it merges after the other program's 3.6.75 |
| Full test on a real counterfeit drive, and the background check on real NVMe and SATA drives without administrator rights | rules 1006 and 1008 |
| Two-way sync of folders | not begun; one way is in (rule 1009). It needs a record of what both folders had, to tell a deleted file from a new one |
| The erase of an NVMe drive by itself, on a spare real drive. Virtual disks have none, so it has never run | rule 1017 |
| Ideas offered, not approved | a smaller target drive, startup repair, BIOS to UEFI |

## Layout exceptions

- `shared/` is a submodule, not a copy. There is no `go.mod` in the root; Go runs in `build/tree`.

## Known limits

- UEFI and GPT system drives only. Moving Windows was done once on a real computer; moving partitions is tested on virtual disks only.
- Backups: only drives with 512-byte sectors, and the restored drive must hold the partitions at their old size.
- ISO files: copying a disc was tested with opened ISO files, never with a real CD, DVD or Blu-ray drive. The refusals of music CDs, copy-protected discs and discs with several sessions follow Windows' documents and were never seen on a real disc. ISO files from folders do not start a computer.
- The rescue drive starts only computers with UEFI and sees neither BitLocker drives nor network folders. It was never started on a real computer, only in a virtual machine.
- A power cut while Windows shrinks a partition is not tested.
- Starting from a drive that was copied in a USB enclosure and then put inside is not covered by an automatic test.
- The button test (`scripts/test_drive_toolkit_buttons.sh`) takes about 15 minutes, the checks on virtual disks about 25, a whole Windows move in a VM most of an hour.
