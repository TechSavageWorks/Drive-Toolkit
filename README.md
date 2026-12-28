<p align="center"><img src="docs/images/logo.png" width="112" alt="Drive Toolkit icon"></p>

<h1 align="center">Drive Toolkit</h1>

<p align="center"><b>Move Windows to a new drive, change partitions, and see how healthy, how fast and how full your drives are.</b></p>

<p align="center">
<a href="https://github.com/TechSavageWorks/Drive-Toolkit/releases/latest"><img src="https://img.shields.io/github/v/release/TechSavageWorks/Drive-Toolkit" alt="Latest release"></a>
<img src="https://img.shields.io/badge/platform-Windows%20x64-2563eb" alt="Windows x64">
<img src="https://img.shields.io/badge/code--signed-yes-15803d" alt="Code-signed">
</p>

<p align="center"><a href="#download">Download</a> · <a href="#getting-started">Get started</a> · <a href="#features">Features</a> · <a href="#screenshots">Screenshots</a> · <a href="#updates-and-settings">Updates</a> · <a href="#development">Development</a></p>

<p align="center"><img src="docs/images/hero.png" width="900" alt="Drive Toolkit showing the drive Windows runs from and the new drive to move it to"></p>

## Features

For anyone whose Windows drive is too small, or whose partitions are in the wrong place.

<table>
<tr>
<td width="33%" valign="top"><h3>💽 Move Windows</h3>Copies Windows, your programs and your files to another drive and makes it start.</td>
<td width="33%" valign="top"><h3>📏 Change partitions</h3>Create, delete, format, shrink, extend and rename, with a preview of the drive.</td>
<td width="33%" valign="top"><h3>↔️ Move a partition</h3>Moves a partition into the free space next to it.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>🔒 The old drive stays</h3>Moving Windows only reads the old drive, so you can go back to it.</td>
<td width="33%" valign="top"><h3>✅ Checked copies</h3>Everything written is read back and compared.</td>
<td width="33%" valign="top"><h3>⏯️ Continues after a stop</h3>A partition move goes on where it stopped, also after a power cut.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>🩺 Drive health</h3>Shows wear, temperature and errors, and warns before you copy from or to a failing drive. A full test finds drives that claim more room than they have.</td>
<td width="33%" valign="top"><h3>🗺️ What uses the space</h3>Map, rings, folders, largest files, types, age, and what grew since last time.</td>
<td width="33%" valign="top"><h3>🧹 Clean up</h3>Lets Windows remove temporary files, old updates and more. Only what you tick.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>📁 Organize</h3>Move, sort and rename many files at once, after you have seen the list.</td>
<td width="33%" valign="top"><h3>👯 Duplicates</h3>Finds files that are there more than once and sets the extra ones aside.</td>
<td width="33%" valign="top"><h3>↩️ Undo</h3>Takes a change to your files back, also one that was stopped halfway.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>📈 Live activity</h3>Shows which drive is busy now, which programs and files cause it, and why.</td>
<td width="33%" valign="top"><h3>🔓 Unlock</h3>Shows which programs keep a file or folder in use, and closes them so that you can delete, rename or move it.</td>
<td width="33%" valign="top"><h3>🔁 Copy and sync</h3>Keeps a second folder up to date. Every copy is read back and compared.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>🗄️ Back up a drive</h3>Saves a whole drive in one file while you keep working.</td>
<td width="33%" valign="top"><h3>♻️ Restore</h3>Puts a backup back on a drive, or lets you copy single files out of it.</td>
<td width="33%" valign="top"><h3>💿 Disk images</h3>Opens ISO, VHD and VHDX files as drives, and makes new ones, also ISO files from a folder or a disc.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>🛟 Lost partitions</h3>Finds deleted partitions and copies their files to another drive.</td>
</tr>
</table>

### Move Windows

- **Choose the size:** C: gets all of the new drive, the same size as now, or a size you type. The rest stays free right behind C: for another partition.
- **Keep both drives in, or swap them.** With both in, the new Windows keeps the old drive offline until you press a button.
- **You can keep working** during the copy, and for days after it.
- **Catch up before you switch:** Drive Toolkit reads and copies only what changed since the last copy, then restarts or turns the computer off. It can also compare both drives completely, which checks the rest of the copy too.

### Partitions

- **One page for every drive,** USB drives too. Click a partition or free room to see what can be done with it, and why something is not possible.
- **Create, delete, format, shrink, rename, change the drive letter and check for errors.** Each change shows the drive as it is and as it will be first.
- **Set up or erase a whole drive,** such as a new one or one from a Mac or another computer. Choose GPT, or MBR for older devices.
- **FAT32 up to 2 TB,** for cameras, consoles and firmware updates. Windows itself stops at 32 GB. A single file on FAT32 can have at most 4 GB.
- **Erase a drive for good** before you sell it or give it away. **For good** overwrites everything once and reads it back. **Drive's own** lets an NVMe drive erase itself, also the spare memory that overwriting cannot reach, if the drive and Windows support it. The drive's own erase has not been tried on a real drive yet.
- **Find lost partitions** that were deleted or that a new partition table no longer lists: NTFS, exFAT, FAT32 and FAT16. Look at their files and copy them to another drive; each copy is compared. The drive with the lost files is only read, and the partition is not put back. BitLocker partitions are named but cannot be opened.
- **Protected:** what Windows and the computer need to start cannot be deleted, formatted or moved.
- **Extend** into free space, with Windows Recovery moved out of the way when it stands behind C:. Type how much to add, or press a button from +10 GB to +1 TB.
- **Move a partition** without copying it elsewhere first. Windows cannot use that partition until the move is finished.

### Health and space

- **Drives are read only when you press a button.** Opening the app or a page, or picking a drive, reads nothing, unless you turn on the background check. After the press the drives show first; their health and what is on them follow, also when a drive has to wake up.
- **Speed test** measures large files and small pieces, reading and writing, with the tests other programs use too (SEQ1M Q8T1, RND4K Q1T1 and so on). It says whether the drive is as fast as its kind should be, and marks a number that something else may have changed. Before it starts it says how much it writes. The test file is removed afterwards, also after a crash. A test that only reads is there too.
- **Read test** reads everything stored on a drive once and shows where it pauses, gets slow or cannot be read. Nothing is written.
- **Full test** fills the free space of a drive, or as much as you choose, reads all of it back and compares it. It finds USB sticks and cards that claim more room than they have, places that do not keep data, and data that a bad cable changes. Your files are not touched, and the test files are removed afterwards, also after a crash. Only free space can be tested, so it says most on an empty drive.
- **Health history** keeps what each drive says about itself every time **Condition** reads it. It shows what got worse in the last month, draws temperature, wear, errors and more over time, and saves everything as a table.
- **Background check,** off until you turn it on under **Health history**: Windows starts Drive Toolkit every hour, every 6 hours or once a day, without a window and without administrator rights. It reads what the drives say about themselves and shows a message when one gets worse. Drives that sleep are left alone. Most USB drives and virtual drives give no report this way.
- **Earlier results** are kept on this computer, so that you can compare drives, and one drive over time.
- **Show all values** lists everything a drive reports about itself, with its firmware and connection.
- **Drive health** is what the drive itself reports. Drives behind common ASMedia, Realtek and JMicron USB adapters are asked through the adapter. Others pass no report on, and then it says so. Not yet tested with a physical USB adapter.
- **One look, seven views:** a map of the largest folders, rings, a folder tree, the largest files with a search, file types, age, and what grew. They all show the folder you opened and the file you picked. Press **Scan C:** to look through a drive. The result stays while the app is open; **Refresh** scans it again. **Scan a folder…** does the same for one folder.
- **Fast:** on NTFS drives Drive Toolkit reads the drive's own list of files. Other drives are read folder by folder, which takes longer.
- **Explained:** click the page file, WinSxS and other large things of Windows to see what they are for and whether they can go.
- **Your choice of view:** press the button beside **Scan a folder…** for a more detailed map (**All that fits** draws single files, as many as there is room for; the palest blocks are everything too small to draw), the free space in it (click that block to make it a narrow strip, and again to bring it back), the map beside or below the folder list, the columns of that list, and the unit of sizes.
- **Counts files once:** Windows gives many of its files several names. Programs that count every name show more than is really in use; click **Other programs may show more** to see how much. A folder that shares files with another one shows both sizes when you click it. **Count a file at each of its names** in the page's options makes all sizes comparable with such a program.
- **The Space page only looks.** It deletes nothing and does not download files that are kept online.
- **Clean up** uses Windows' own Disk Cleanup. Nothing is ticked in advance, and each entry says what cannot be undone.

### Activity

- **Press Start watching** to see how busy each drive is, now and in the last minute. Watching reads nothing from the drives and changes nothing.
- **A plain answer first:** which drive is busiest, the program behind most of it, and why. It also says when a drive is slow to answer.
- **Programs or Files,** now, in the last minute, or since you started. **Share of the work** is the time the drive needed for it, so many tiny requests count for what they cost.
- **The program that made a change counts,** also when Windows writes it to the drive a few seconds later.
- **Choose the columns:** press **Columns…** above the list. **Folder** shows where a program, service or file is. More can be added: the file a program uses most, its program file, its maker and process ID, read and write speed, requests and the time for each, when it was last active, and for files who uses them. Programs and Files each keep their own choice, and it stays for the next start.
- **One volume on two drives,** such as a mirror, has a card for each drive: H: drive 1 of 2 and H: drive 2 of 2.
- **Click a drive** to see only that one. **Click a program or file** to see what it uses, or who uses it, and to show it in Explorer.
- Without administrator rights only the drives are shown.

### Unlock

- **For "the file is open in another program".** Choose the file or folder, or drop it on the page when Drive Toolkit runs without administrator rights. **Find what uses it** in the menus of Organize and Activity leads here too.
- **See who uses it:** each program, what it is, and which files it keeps in use. For a folder, everything in it is checked. Looking changes nothing.
- **Ask to close** is like clicking the X of a window, so the program can still ask you to save. A service is stopped and can be started again on the same page. Explorer is restarted.
- **End it…** is there for a program without a window, or one that stays open after it was asked. What is not saved in it is lost, so it needs a tick first.
- **Then delete, rename or move it.** Deleting uses the recycle bin, and renaming and moving can be undone.
- **Delete at the next restart…** when a program cannot be closed. This is for good and needs administrator rights.
- **Protected:** programs that Windows needs, virus protection, and the files and folders of Windows. Programs of other people can only be closed with administrator rights.

### Backup

- **A whole drive in one file:** Windows, programs, settings and files. Only what is in use is saved, the drive is only read, and you can keep working. The finished file is read back and compared.
- **Get single files out:** a backup is a normal VHDX file. Double-click it, or open it under **Disk images**, and copy what you need.
- **Restore** it to any drive that is large enough. For the drive Windows runs from, start from a rescue USB drive. The backup is checked before anything is erased, and everything written is read back. A restore that was interrupted goes on where it stopped.
- **A restored Windows** is prepared to start from an NVMe or a SATA drive. While the drive it came from is still connected, the restored one stays offline, because Windows cannot use both.
- **Rescue USB drive:** starts a computer whose Windows no longer starts, finds your backups on the connected drives and restores one. It is made from this computer's own Windows Recovery. The computer needs UEFI, and the backup must be on a drive that is not locked by BitLocker.
- **Disk images:** open an ISO, VHD or VHDX file as a drive, for reading only unless you tick **Allow changes**. Make an empty VHDX or VHD file that works like a drive of its own.
- **ISO files:** **New ISO file…** under **Disk images** puts a folder into an ISO file, or copies a CD, DVD or Blu-ray disc into one. Every file, or the whole disc, is compared afterwards. Music CDs and copy-protected discs cannot be copied, and an ISO file made from a folder does not start a computer.
- **Not protected by BitLocker:** a backup can be read by anyone who has the file, also when the drive uses BitLocker.

### Organize

- **Move to another place:** a folder, or only the files you name, also to another drive. There each file is copied, read back and compared before the original is removed.
- **Leave a link:** when a whole folder moves, a link can take its old place, so programs and shortcuts still find it. For the folder of a program or a game this is chosen for you. The whole folder is copied and compared first, with who may use it, its dates and the links in it. Only then the two change places and the old files are removed. **Undo** or **Move the folder back here…** brings it back.
- **Create a link:** choose a folder or a file, where the link goes and its name. Drive Toolkit picks the kind that fits, and you can choose another: a folder link, a symbolic link, a second name of a file, or a shortcut.
- **Links in a folder:** every link and shortcut in a folder or on a drive, where it points, and whether it still works. Remove the ones you tick, or let them point to a new place, for example after a drive letter has changed. The files they point to are never touched.
- **Copy and sync folders:** copy what is new or changed from one folder to another. **Make identical** also takes out what the first folder does not have. Nothing is deleted: what is replaced or taken out goes into the folder **Set aside by sync**. Every copy is read back and compared, and pairs of folders can be saved.
- **Sort into folders:** the loose files of a folder, by kind, ending, year, month or size, or by **My rules**: files with these words, of this kind, age or size go to this folder, also on another drive. Rules are saved and only run when you press **Sort**.
- **Rename files and folders:** pick files, folders or both, then add changes one after the other: replace, add or remove words, upper and lower case, tidy up, numbers, dates (also when a photo was taken), the folder's name, the ending, music tags such as artist and title, or a list of names from Excel. The dates of files can be changed too. The list shows every new name while you type, and each has a tick. Sets of changes can be saved.
- **Find duplicates:** files with the same content. The extra ones go into the folder **Duplicates set aside**. Nothing is deleted.
- **Find empty folders** and remove them.
- **A list first, an undo after.** You see every change before it happens, and what is left alone and why.
- **Protected:** folders of Windows, folders of programs (these only move with a link), and files that are kept online.
- **In Explorer's right-click menu,** when you turn it on in **Settings**: a menu **Drive Toolkit** on files, folders, drives and disk images, with the tools that fit.
- **Favorites and saved filters** for folders and files you come back to.

## Screenshots

These are drawn by the app's own window on Windows, with example drives.

<details><summary><b>Review before anything is erased</b></summary><br><img src="docs/images/review.png" width="900" alt="The review page with the drive now and after, and the size of C:"></details>

<details><summary><b>Partitions</b></summary><br><img src="docs/images/partitions.png" width="900" alt="Every drive drawn with its partitions, and the tools for the picked one at the bottom"></details>

<details><summary><b>A new partition</b></summary><br><img src="docs/images/new-partition.png" width="900" alt="The drive now and after, with the size, letter, name and format of the new partition"></details>

<details><summary><b>A FAT32 partition of 128 GB</b></summary><br><img src="docs/images/fat32.png" width="900" alt="A new partition with FAT32 chosen, and a hint about the 4 GB limit and older devices"></details>

<details><summary><b>Erase a drive for good</b></summary><br><img src="docs/images/erase-for-good.png" width="900" alt="The drive now and after, the three ways to erase it, and a tick before it starts"></details>

<details><summary><b>Lost partitions</b></summary><br><img src="docs/images/lost-partitions.png" width="900" alt="Three deleted partitions that were found on a drive, with their format and size"></details>

<details><summary><b>Files of a lost partition</b></summary><br><img src="docs/images/lost-files.png" width="900" alt="The files of a deleted partition with a tick for each, and the button Copy to"></details>

<details><summary><b>Drive health</b></summary><br><img src="docs/images/health.png" width="900" alt="Each drive with its condition, life used, temperature and errors"></details>

<details><summary><b>All values of a drive</b></summary><br><img src="docs/images/health-values.png" width="900" alt="Every value a drive reports about itself, with what it means"></details>

<details><summary><b>Speed test</b></summary><br><img src="docs/images/speed.png" width="900" alt="The speed of a drive for large files and small pieces, reading and writing, and whether that is normal for its kind"></details>

<details><summary><b>Read test</b></summary><br><img src="docs/images/read-test.png" width="900" alt="The reading speed from the beginning to the end of a drive, with the place where it paused"></details>

<details><summary><b>Full test of a drive</b></summary><br><img src="docs/images/full-test.png" width="900" alt="A drive that says it holds 119 GB but keeps only about 29 GB, with a map of the good and the overwritten parts"></details>

<details><summary><b>Health history</b></summary><br><img src="docs/images/health-history.png" width="900" alt="A drive that is failing, with a graph of the bad places it replaced and a list of what got worse"></details>

<details><summary><b>Background check</b></summary><br><img src="docs/images/background-check.png" width="900" alt="A temperature graph, and below it the choice to check the drives in the background, which is off"></details>

<details><summary><b>What uses the space</b></summary><br><img src="docs/images/space.png" width="900" alt="A map of the largest folders on C:, each with its name and size"></details>

<details><summary><b>A map with as many files as fit</b></summary><br><img src="docs/images/space-every-file.png" width="900" alt="The same map with the folders and files inside each main folder, one color for each"></details>

<details><summary><b>Folders with a map beside them</b></summary><br><img src="docs/images/space-folders.png" width="900" alt="The folders of C: with their share and size, and a map of the picked folder beside them"></details>

<details><summary><b>Clean up</b></summary><br><img src="docs/images/clean.png" width="900" alt="What Windows can remove, with the size of each and two of them ticked"></details>

<details><summary><b>Move a folder and leave a link</b></summary><br><img src="docs/images/move-with-link.png" width="900" alt="The folder of a game with its new place on another drive, and Leave a link chosen for the old place"></details>

<details><summary><b>Links in a folder</b></summary><br><img src="docs/images/links.png" width="900" alt="Each link and shortcut in a folder with its kind, where it points and whether it works"></details>

<details><summary><b>Sort into folders</b></summary><br><img src="docs/images/organize.png" width="900" alt="The loose files of a folder with the folder each would go into, and a tick for each"></details>

<details><summary><b>Sort by your own rules</b></summary><br><img src="docs/images/sort-rules.png" width="900" alt="Two rules with the words or kind they look for and the folder they go to, and the files they take below"></details>

<details><summary><b>Copy and sync folders</b></summary><br><img src="docs/images/sync.png" width="900" alt="Two folders, how to sync them, and a list of what is new and what is replaced"></details>

<details><summary><b>Rename files and folders</b></summary><br><img src="docs/images/rename.png" width="900" alt="Three changes on the left, and each name now and after with a tick on the right"></details>

<details><summary><b>What uses the drives right now</b></summary><br><img src="docs/images/activity.png" width="900" alt="Each drive with how busy it is, and the programs using them with their share of the work, their folder and the reason"></details>

<details><summary><b>Unlock a file that is in use</b></summary><br><img src="docs/images/unlock.png" width="900" alt="The programs that use a file, what each one is, and the button to ask one to close"></details>

<details><summary><b>Copying, in the dark look</b></summary><br><img src="docs/images/copy-dark.png" width="900" alt="The copy with its progress and steps in the dark look"></details>

<details><summary><b>Back up a drive</b></summary><br><img src="docs/images/backup.png" width="900" alt="The drive to back up with its partitions, and the folder and name of the file"></details>

<details><summary><b>Restore a backup</b></summary><br><img src="docs/images/restore.png" width="900" alt="The backup with its date and partitions, and the drives it can be restored to"></details>

<details><summary><b>Rescue USB drive</b></summary><br><img src="docs/images/rescue-drive.png" width="900" alt="The USB drives that can become a rescue drive, with a box to tick before one is erased"></details>

<details><summary><b>Disk images</b></summary><br><img src="docs/images/disk-images.png" width="900" alt="An ISO file and a VHDX file open as drives, each with buttons to show its files and close it"></details>

<details><summary><b>An ISO file from a folder</b></summary><br><img src="docs/images/iso-from-folder.png" width="900" alt="The folder that goes into the ISO file, where to save it, and the names of the file and the disc"></details>

<details><summary><b>An ISO file from a disc</b></summary><br><img src="docs/images/iso-from-disc.png" width="900" alt="The disc drives of the computer with one picked, and where to save the ISO file"></details>

<details><summary><b>Explorer's right-click menu</b></summary><br><img src="docs/images/explorer-menu.png" width="782" alt="The menu Drive Toolkit on drive C: in Explorer, with entries to show what fills it, clean up, check its health, test its speed, back it up and change its partitions"></details>

<details><summary><b>Settings and updates</b></summary><br><img src="docs/images/settings.png" width="900" alt="Settings with the look, the entries for Explorer and the update page"></details>

## Download

**⬇️ [Get the latest release](https://github.com/TechSavageWorks/Drive-Toolkit/releases/latest)** · [All releases](https://github.com/TechSavageWorks/Drive-Toolkit/releases)

| File | What it is |
| --- | --- |
| `Drive-Toolkit.exe` | The program. Nothing to install. |
| `Drive-Toolkit.exe.sha256.txt` | Its SHA-256 checksum. |
| `update-manifest.json` | What the built-in updater reads. |

## Requirements

- Windows x64. **Space**, **Organize** and **Unlock** work without administrator rights, and **Activity** shows the drives; everything else needs them.
- To move Windows: a computer that starts with UEFI, a GPT system drive, and a new drive with room for the whole C: partition as large as it is now.
- To move a partition: an NTFS data partition on a GPT drive, with free space next to it. C: of the running Windows cannot be moved.
- Tested on Windows Server 2025 with virtual drives, and with a whole Windows 11 in a virtual machine. Moving Windows has also been done on a real computer. Moving partitions has only been tested on virtual drives.

## Getting started

1. Make a backup of anything you cannot lose.
2. Connect the new drive, inside the computer or over USB.
3. Run `Drive-Toolkit.exe`, open **Move Windows**, press **Restart as administrator** and allow it.
4. Pick the new drive and press **Review**.
5. Choose how much C: gets, check the drive's name and serial number, tick the box and press **Erase and copy**. Everything on the new drive is erased.
6. When the copy is done, choose **Keep both drives in** or **Swap the drives**. For a drive in a USB enclosure the choices are **Put the new drive inside, keep the old one** or **Swap the drives**. Save your work, close your programs and press **Catch up and restart** or **Catch up and turn off**. When there is a warning to read first, the computer stays on, and **Restart now** or **Turn off now** goes on.

## How to use

- **Keep both drives in:** press **Catch up and restart**. When Windows runs from it, open Drive Toolkit and press **Always start from this drive**.
- **Switch on another day:** open Drive Toolkit again and press **Catch up…** on the new drive. **Catch up only** brings the copy up to date and leaves the computer on, as often as you like. This works until the new Windows has started once.
- **Check the whole copy:** tick **Compare both drives completely** before a Catch up. Choose it when the new drive may be faulty; it takes about as long as reading the old drive once. The first Catch up of a copy made before version 0.8.14 always does this.
- **Finish a copy that stopped:** press **Continue**, or open Drive Toolkit later and press **Continue…** on the new drive. What is already copied is compared and kept. This also works after you moved the new drive from USB to a slot inside.
- **Use the old drive again:** in the new Windows, press **Open it read-only** or **Use it as a normal drive**.
- **Change a partition:** open **Partitions**, click it in the drawing and choose what to do at the bottom, such as **Extend…**, **Shrink…** or **Format…**.
- **Make a new partition:** click free room and press **New partition…**. On a new drive press **Set up this drive…** first.
- **Move a partition:** click it and press **Move…**. **Pause** stops it safely. The partition can be used again once the move is finished.
- **Format a stick or card as FAT32:** on **Partitions**, click its partition, press **Format…** and choose **FAT32**. If the device does not accept it, press **Erase the whole drive…** first and choose **MBR** as the table.
- **Erase a drive before you give it away:** on **Partitions**, click the drive, press **Erase the whole drive…** and choose **For good**. A large hard disk takes many hours. When you stop it, the drive is not erased yet.
- **Get files back from a deleted partition:** write nothing more to that drive. On **Partitions**, click it and press **Find lost partitions…**, start with **Quick**, press **Show files**, tick what you want and press **Copy to…**. If nothing is found, try **Thorough**.
- **Back up a drive:** open **Backup**, click the drive, choose a folder on another drive and press **Back up**.
- **Restore a drive:** open **Backup**, then **Restore a backup**, and choose the file. Click the drive to restore to, check its name and serial number, tick the box and press **Erase and restore**.
- **Make a rescue drive:** open **Backup**, then **Rescue USB drive**. Click a USB drive of 2 GB or more, tick the box and press **Erase and make it**.
- **Restore the drive Windows runs from:** connect the rescue drive and the drive with the backup, turn the computer on and choose the USB drive in its start menu. Press **Find my backups**, then **Use this backup**.
- **Open an ISO file:** open **Backup**, then **Disk images**, and press **Open a disk image…**. **Close** takes the drive away again and keeps the file.
- **Start as administrator:** press **Restart as administrator** where it is offered, or in **Settings**. Tick **Always start as administrator** there to start that way every time; Windows still asks for your permission.
- **Test a new USB stick or card:** open **Health and speed**, then **Full test**, pick the drive, tick the box and press **Start the test**. It can take hours. **Stop** ends it at any time and removes the test files.
- **Be told when a drive gets worse:** open **Health and speed**, then **Health history**, and tick **Check the drives in the background and tell me when one gets worse**.
- **See what fills a drive:** open **Space** and pick the drive. Click anything to see what it is; double-click a folder to open it. Right-click for more, such as **Show in Explorer**.
- **Look through one folder:** on **Space**, press **Scan a folder…**. Network folders work too. The folder gets a card beside the drives.
- **Go through the folders:** on **Space**, open **Folders**. The map beside the list shows the folder you pick. **Open levels…** opens the whole list so many levels deep.
- **Find files:** on **Space**, open **Largest files** and type part of a name, or an ending such as `*.mp4`. Pick a kind or an age to narrow it down.
- **See what grew:** open **Space** now and again another day. **What grew** lists what changed in between.
- **Keep a list:** **Export…** saves what is shown as a table for Excel.
- **Free space:** on **Space**, open **Clean up**, tick what you want gone and press **Clean up**. Old Windows updates can take several minutes.
- **Move a folder to another drive:** open **Organize**, choose the folder and the new place, look at the list and press **Move**. Or right-click the folder on **Space** and choose **Move to another place…**.
- **Make room on C: for a game or a program:** close it, open **Organize**, choose its folder and the new place. **Leave a link** is chosen for you. Press **Move**. To bring it back, open **Links in a folder**, pick the link and press **Move the folder back here…**.
- **Tidy a folder:** on **Organize**, pick what to do and choose the folder. Take the tick off what you want to keep as it is.
- **Keep a second copy of a folder:** on **Organize**, open **Copy and sync folders**, choose both folders, look at the list and press **Copy**. Press **Save this pair** to have both at hand next time.
- **Sort by your own rules:** open **Sort into folders**, choose **My rules** and press **Add a rule**. Type words such as `*.pdf invoice` and a folder such as `Invoices`. The first rule that fits a file decides.
- **Rename from a list:** make two columns in Excel, the name now and the new name, and save it as CSV. Under **Rename files and folders**, add **Names from a list**.
- **Open it from Explorer:** in **Settings**, tick **Show Drive Toolkit when I right-click files, folders and drives**. On Windows 11 the menu **Drive Toolkit** is under **Show more options**. Take the tick off before you delete the program.

  | Right-click | What the menu offers |
  | --- | --- |
  | A file | What uses this?, Create a link to it |
  | A folder | Show what fills this folder, Organize, Copy or sync, Rename files, Find duplicates, Make an ISO file, Move to another place, What uses this?, Create a link to it |
  | The empty space in an open folder | Show what fills this folder, Organize, Copy or sync, Rename files, Find duplicates, Make an ISO file |
  | A drive | Show what fills this drive, Clean up, Check its health, Test its speed, Back up, Change its partitions |
  | An ISO, VHD or VHDX file | Open as a drive (for reading only), and for VHDX also Restore or check this backup |

  An entry only opens the right page with what you clicked. Entries with a shield need administrator rights, so Windows asks for your permission first.
- **Get rid of duplicates:** press **Set aside**, check that you miss nothing, then delete the folder **Duplicates set aside** in Explorer. That frees the room.
- **Take a change back:** press **Undo** at the top of **Organize**. Undoing again takes back the change before it.

## Updates and settings

Drive Toolkit checks GitHub when it opens, every 5 minutes while it is open, and when you come back to it. It never downloads or installs by itself. An update must match the published SHA-256 and carry the same signature, the previous version is kept, and it comes back if the new one does not open. Turn the checks off under **Settings**.

Versions up to 0.8.15 look in the old place and find nothing new. Download the [latest release](https://github.com/TechSavageWorks/Drive-Toolkit/releases/latest) once and replace the file; your settings stay.

| What | Where |
| --- | --- |
| Look, window size and place, start as administrator, saved rules and filters | `%LOCALAPPDATA%\Drive Toolkit\Settings` |
| Health history, the background check and earlier tests | `health-history.json`, `health-watch.json` and `speed-tests.json` in the same folder |
| The background check itself, when it is on | Windows' Task Scheduler, **Drive Toolkit health check** |
| Earlier looks at a drive, for **What grew** | `%LOCALAPPDATA%\Drive Toolkit\Space` |
| Log of everything the app did | `%LOCALAPPDATA%\Drive Toolkit\Logs\Drive Toolkit log.txt`, with a file for each piece of work in `Details` |
| Log of updates | `%LOCALAPPDATA%\Drive Toolkit\Logs\Updates.log` |
| What **Undo** needs, for the last 20 changes | `%LOCALAPPDATA%\Drive Toolkit\Organize` |
| Entries in Explorer's menu, when turned on | `HKEY_CURRENT_USER\Software\Classes`, only keys that begin with `DriveToolkit.` |
| Previous version | `%LOCALAPPDATA%\Drive Toolkit\Rollback` |

## Troubleshooting

- **A partition is missing after a crash during a move:** open Drive Toolkit. It shows the unfinished move and continues it. Do not create or format anything on that drive first.
- **The copy of Windows stopped:** your Windows drive is not changed. Leave the new drive as it is and press **Continue**. Do not format it or change its partitions.
- **The computer still starts from the old drive:** choose the new drive in the firmware's start menu, then press **Always start from this drive** in Drive Toolkit.
- **The background check does not run after you deleted Drive Toolkit or moved it:** open it once from its new place. Before you delete Drive Toolkit for good, turn the background check off.
- **A restore stopped:** restore the same backup to the same drive again. What is already written is kept.
- **BitLocker was on:** the copy is written without it. Turn it on again after you start from the new drive.

## Development

Read [AGENTS.md](AGENTS.md), [the handoff](DEVELOPMENT_HANDOFF.md) and [the rules](docs/agents/README.md) first.

```powershell
git submodule update --init
npm ci --prefix .\shared\scripts\icon-tools
python .\scripts\build_drive_toolkit.py --tests
go test -C build/tree -tags drivetoolkit ./src/app -run TestMove
```

`scripts/Test-DriveToolkit.ps1` and `scripts/Test-DriveToolkitTools.ps1` create and erase virtual disks, so run them on a throwaway machine only.
