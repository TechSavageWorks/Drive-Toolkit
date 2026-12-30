# AGENTS.md

Read this file and `DEVELOPMENT_HANDOFF.md` before making changes, then [`docs/REPOSITORY_STANDARDS.md`](docs/REPOSITORY_STANDARDS.md). Every tool uses this one file (`CLAUDE.md` imports it).

Drive Toolkit is a portable native Windows program (x64, Go 1.20.14, no web page). It moves a running Windows to another drive, changes partitions, shows drive health, space and activity, and organizes files.

## Two sources, one program

- **This repository** holds what is only Drive Toolkit's: `src/app/drive_*`, `src/app/Move-WindowsDrive.ps1`, its tests, workflows, documents and releases.
- **`shared/`** is the repository of [Server Inventory and Migration Manager](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager), a submodule fixed at one commit. From there come the native window (`src/app/nativeui`), the updater (`update*.go`), extending a drive (`drive_expand*`, `Expand-WindowsDrive.ps1`) and the general helpers. Nothing of it is copied into this repository, so a fault is fixed once.
- `scripts/assemble.py` puts both together in `build/tree`, where Go builds and tests run. A file here wins over a shared file of the same name. Never edit `build/tree`.
- **To change shared code:** open a pull request in the other repository, and after it is merged move the pin here (`git -C shared fetch origin && git -C shared checkout <commit>`, then commit `shared`). Pin only commits that are on its `main` or `release/next`, or the tag `shared-for-drive-toolkit-0.9` (2026-12-28: that repository was replaced by a clean copy, so commits from before then no longer exist there; the tag is the code 0.9.1 used, with example names in comments). Newer shared code needs `drive_toolkit_windows.go` changed first: `relaunchElevatedWith` takes the arguments as a list now. Never commit a change made inside `shared/`.
- Move the pin on purpose, in a pull request of its own or with the feature that needs it, and read what changed in the shared files first.

## Rules

The full rules are in [`docs/agents/`](docs/agents/README.md). They came from the other repository with their numbers, so "rule 463" means the same in both. Search them for the feature you touch and read those rules first. A new rule gets the next free number from 1001 on, so the two repositories never give one number to two rules.

- **Never test on a real drive of anyone's computer.** `scripts/Test-DriveToolkit*.ps1` create and erase virtual disks: throwaway machines only.
- The old drive is only read during a move. The drive to erase is named, checked again and ticked. Every byte written is read back (rule 440).
- Drives are read only after a button is pressed (rule 461), except by the background check a person turned on (rule 1008). Files are changed only after a list was shown, with an undo (rule 450).
- Never download, install or restart automatically. Keep the program's name, its `%LOCALAPPDATA%\Drive Toolkit` folder, `applicationID` and the `SICM_BINARY_ID|Drive-Toolkit|` mark: installed copies check them.
- Everything shipped is signed ([code signing](docs/CODE_SIGNING.md)), and what is already signed is never signed again (rule 1023). No secrets, no customer data, and only example data in tests and screenshots.
- One look for every window, light and dark; plain words; every page has a way back (rules 472, 473).
- Built-in Windows mechanisms only, no third-party tools.

## Build and test

```powershell
git submodule update --init
npm ci --prefix .\shared\scripts\icon-tools
python .\scripts\build_drive_toolkit.py --tests
go test -C build/tree -tags drivetoolkit ./src/app -run TestMove
go vet -C build/tree -tags drivetoolkit ./src/app ./src/app/nativeui/...
```

After a change to a source file run `python scripts/assemble.py` (the build does it too) before `go test`. The tests also run on Linux, except those that need Windows. `scripts/test_drive_toolkit_buttons.sh` presses every button (rule 469). `python scripts/check_layout.py` checks the root and the size of this file.

## Release

1. Write `docs/releases/<version>.md`, one to eight plain bullets without Markdown, and change `release/VERSION`.
2. Merge the pull request into `main` on green checks. `drive-toolkit.yml` signs (or takes the program the branch already signed, rule 1023), tests an update from the published version, publishes `v<version>` once as the latest release, and updates an older signed copy from it.
3. Afterwards `drive-toolkit-full.yml` tests every button and feature of what was published (rule 469).

When the owner wants a release before its long checks, put `[test after release]` in the message of the commit on `main`: signing and the update test still come first, and the full test then runs on what was published.

A signed build that is not published: change `release/VERSION` on a `claude/…` branch and push. Do it once, with the final files. With `[signed tests]` in the commit message the test program is signed too, for lab machines that run only signed programs.

A published release, tag or file is never replaced. Only what changed is tested before a release (rule 463). Update README and screenshots when what they show changes.

**The old place.** Versions up to 0.8.15 were released in the other repository under tags `drive-toolkit-v…` and look for updates there. The owner decided against a last version there that would send them here (2026-12-26), so such a copy needs one download by hand. Never release anything there again.

## Working

Short-lived branches, one focused pull request into `main`, merge on green checks. Record tag, commit, hash, results and limits of a release in `DEVELOPMENT_HANDOFF.md`.
