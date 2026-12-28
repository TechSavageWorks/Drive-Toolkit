# Checks Drive Toolkit's tools for partitions and files on virtual disks with
# Windows' own tools as the judge. Test-DriveToolkitDrives.ps1 checks what must
# be left alone. Run on a throwaway machine only.
param([string]$TestBinary = '.\build\drive-toolkit.test.exe', [string]$Work = (Join-Path $env:TEMP 'drive-toolkit-tools'))
$ErrorActionPreference = 'Stop'
$binary = (Resolve-Path $TestBinary).Path
New-Item -ItemType Directory $Work -Force | Out-Null
$images = New-Object Collections.ArrayList
function Invoke-DiskPart([string[]]$Lines) {
    $script = Join-Path $Work 'diskpart.txt'
    Set-Content -LiteralPath $script -Encoding Ascii -Value $Lines
    $out = & diskpart.exe /s $script
    if ($LASTEXITCODE -ne 0) { throw ($out -join ' ') }
}
function New-TestDisk([string]$Name, [int]$SizeMB) {
    $path = Join-Path $Work $Name
    Invoke-DiskPart ('create vdisk file="' + $path + '" maximum=' + $SizeMB + ' type=expandable')
    $null = $images.Add($path)
    $null = Mount-DiskImage -ImagePath $path -NoDriveLetter
    return [int](Get-DiskImage -ImagePath $path | Get-Disk).Number
}
function Get-SpareLetter([string[]]$Not) {
    [char[]](90..71) | ForEach-Object { [string]$_ } | Where-Object { $_ -notin $Not -and -not (Test-Path ($_ + ':\')) } | Select-Object -First 1
}
function Invoke-Test([string]$Name) {
    & $binary '-test.v' '-test.run' ('^' + $Name + '$')
    if ($LASTEXITCODE -ne 0) { throw "$Name failed" }
}
try {
    # Every tool on an empty virtual drive.
    $env:DRIVE_TOOLKIT_TARGET = [string](New-TestDisk 'tools.vhdx' 3072)
    $env:DRIVE_TOOLKIT_PART = 'all'
    Invoke-Test 'TestMovePartitionToolsForReal'

    # FAT32 above what Windows formats, a drive erased for good, and lost
    # partitions with their files.
    foreach ($tool in @('fat32', 102400, 'TestMoveFAT32ForReal'), @('wipe', 300, 'TestMoveWipeForReal'), @('lost', 3072, 'TestMoveLostForReal')) {
        $env:DRIVE_TOOLKIT_PART = $tool[0]
        $env:DRIVE_TOOLKIT_TARGET = [string](New-TestDisk ($tool[0] + '.vhdx') $tool[1])
        Invoke-Test $tool[2]
    }

    # Files moved to drives of both kinds, sorted, renamed, and all of it undone.
    $other = @()
    foreach ($kind in 'NTFS', 'exFAT') {
        $number = New-TestDisk ("files-$kind.vhdx") 1024
        Initialize-Disk -Number $number -PartitionStyle GPT
        $spare = Get-SpareLetter $other
        $part = New-Partition -DiskNumber $number -UseMaximumSize -DriveLetter $spare
        $null = Format-Volume -Partition $part -FileSystem $kind -NewFileSystemLabel $kind -Confirm:$false
        $other += $spare
    }
    $env:DRIVE_TOOLKIT_OTHER = $other -join ','
    Invoke-Test 'TestMoveRescueReads'
    Invoke-Test 'TestMoveFullForReal'
    Invoke-Test 'TestMoveFilesForReal'
    Invoke-Test 'TestMoveFilesSpeedForReal'
    Invoke-Test 'TestMoveFilesEndedForReal'

    # Folders moved with a link left behind, links of every kind, and moves
    # ended halfway.
    Invoke-Test 'TestMoveLinksFolderForReal'
    Invoke-Test 'TestMoveLinksForReal'
    Invoke-Test 'TestMoveLinksEndedForReal'

    # Disk images made, opened and closed, with an ISO file made by Windows.
    $folder = New-Item -ItemType Directory (Join-Path $Work 'images') -Force
    $env:DRIVE_TOOLKIT_FOLDER = $folder.FullName
    $iso = Join-Path $Work 'example.iso'
    $content = New-Item -ItemType Directory (Join-Path $Work 'iso') -Force
    Set-Content -LiteralPath (Join-Path $content.FullName 'note.txt') -Value 'example'
    Add-Type -TypeDefinition @'
using System; using System.IO; using System.Runtime.InteropServices; using System.Runtime.InteropServices.ComTypes;
public static class LabStream {
    public static void Save(object from, string path) {
        var stream = (IStream)from; var buffer = new byte[65536]; var got = Marshal.AllocHGlobal(4);
        try { using (var to = File.Create(path)) for (;;) {
            stream.Read(buffer, buffer.Length, got); int n = Marshal.ReadInt32(got);
            if (n <= 0) break; to.Write(buffer, 0, n); } }
        finally { Marshal.FreeHGlobal(got); }
    }
}
'@
    $disc = New-Object -ComObject IMAPI2FS.MsftFileSystemImage
    $disc.FileSystemsToCreate = 3
    $disc.VolumeName = 'EXAMPLE'
    $disc.Root.AddTree($content.FullName, $false)
    [LabStream]::Save($disc.CreateResultImage().ImageStream, $iso)
    $env:DRIVE_TOOLKIT_ISO = $iso
    # A fault here does not keep the backups below from being checked.
    $failed = @()
    try { Invoke-Test 'TestMoveImagesForReal' } catch { $failed += $_ }
    # ISO files made from folders, opened, and copied again like discs.
    try { Invoke-Test 'TestMoveISOForReal' } catch { $failed += $_ }

    # Whole drives backed up, opened and restored: one like a drive with
    # Windows, one with the old kind of partition table.
    $random = New-Object Random 7
    function Add-Files([string]$Root, [int]$Count) {
        for ($i = 0; $i -lt $Count; $i++) {
            $data = New-Object byte[] ($random.Next(1, 9000000))
            $random.NextBytes($data)
            $null = New-Item -ItemType Directory "$Root\folder$($i % 5)" -Force
            [IO.File]::WriteAllBytes("$Root\folder$($i % 5)\file$i.bin", $data)
        }
        for ($i = 0; $i -lt $Count; $i += 3) { Remove-Item "$Root\folder$($i % 5)\file$i.bin" }
    }
    $gpt = New-TestDisk 'backup-gpt.vhdx' 3072
    Initialize-Disk -Number $gpt -PartitionStyle GPT
    $free = Get-SpareLetter $other
    $start = New-Partition -DiskNumber $gpt -Size 100MB -DriveLetter $free
    $null = Format-Volume -Partition $start -FileSystem FAT32 -NewFileSystemLabel 'START' -Confirm:$false
    Add-Files "${free}:" 4
    Remove-PartitionAccessPath -DiskNumber $gpt -PartitionNumber $start.PartitionNumber -AccessPath "${free}:"
    Set-Partition -DiskNumber $gpt -PartitionNumber $start.PartitionNumber -GptType '{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}'
    $one = Get-SpareLetter $other
    $null = Format-Volume -Partition (New-Partition -DiskNumber $gpt -Size 1800MB -DriveLetter $one) -FileSystem NTFS -NewFileSystemLabel 'Like Windows' -Confirm:$false
    Add-Files "${one}:" 90
    $null = New-Item -ItemType Directory "${one}:\Windows\System32\config" -Force
    & reg.exe save HKLM\SYSTEM "${one}:\Windows\System32\config\SYSTEM" /y
    if ($LASTEXITCODE -ne 0) { throw 'The registry could not be saved' }
    $two = Get-SpareLetter ($other + $one)
    $null = Format-Volume -Partition (New-Partition -DiskNumber $gpt -UseMaximumSize -DriveLetter $two) -FileSystem exFAT -NewFileSystemLabel 'Card' -Confirm:$false
    Add-Files "${two}:" 40

    $mbr = New-TestDisk 'backup-mbr.vhdx' 2048
    $three = Get-SpareLetter ($other + $one + $two)
    $four = Get-SpareLetter ($other + $one + $two + $three)
    Invoke-DiskPart "select disk $mbr", 'attributes disk clear readonly noerr', 'online disk noerr', 'convert mbr noerr',
        'create partition primary size=600', "format fs=ntfs quick label=First", "assign letter=$three",
        'create partition extended', 'create partition logical size=500', "format fs=fat32 quick label=SECOND", "assign letter=$four",
        'create partition logical', 'format fs=ntfs quick label=Third'
    Add-Files "${three}:" 30
    Add-Files "${four}:" 30
    foreach ($disk in $gpt, $mbr) {
        $number = New-TestDisk "restore-$disk.vhdx" 5120
        Initialize-Disk -Number $number -PartitionStyle GPT
        $env:DRIVE_TOOLKIT_SOURCE, $env:DRIVE_TOOLKIT_TARGET = [string]$disk, [string]$number
        try { Invoke-Test 'TestMoveBackupForReal' } catch { $failed += $_; continue }
        foreach ($part in Get-Partition -DiskNumber $number | Where-Object { $_.Type -notin 'Reserved', 'Extended' }) {
            $path = [string](@($part.AccessPaths | Where-Object { $_ -like '\\?\Volume*' })[0])
            if ((Get-Volume -Path $path).FileSystem -ne 'NTFS') { continue }
            $check = & chkdsk.exe $path.TrimEnd('\') /f /x
            if ($LASTEXITCODE -ne 0) { throw ("chkdsk ended with ${LASTEXITCODE}: " + ($check -join ' ')) }
            Write-Output "Restored partition $($part.PartitionNumber): chkdsk clean."
        }
    }
    if ($failed) { throw ($failed -join ', ') }

    # The program ends halfway through a shrink: the files must be the same
    # and the drive sound.
    $random = New-Object Random 11
    $sign = Join-Path $Work 'shrinking'
    $number = New-TestDisk 'shrink.vhdx' 4096
    Initialize-Disk -Number $number -PartitionStyle GPT
    $letter = Get-SpareLetter $other
    $part = New-Partition -DiskNumber $number -Size 3800MB -DriveLetter $letter
    $null = Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel 'Shrink' -Confirm:$false
    for ($i = 0; $i -lt 165; $i++) {
        $data = New-Object byte[] (20MB + $random.Next(1, 900000))
        $random.NextBytes($data)
        [IO.File]::WriteAllBytes($letter + ":\file$i.bin", $data)
    }
    # Most of what stays lies near the end and has to be moved.
    for ($i = 0; $i -lt 110; $i++) { if ($i % 10) { [IO.File]::Delete($letter + ":\file$i.bin") } }
    $files = { @(Get-ChildItem ($letter + ':\') -Filter '*.bin' | Sort-Object Name | ForEach-Object { $_.Name + ' ' + (Get-FileHash $_.FullName).Hash }) }
    $before = & $files
    $env:DRIVE_TOOLKIT_PART, $env:DRIVE_TOOLKIT_SIGN, $env:DRIVE_TOOLKIT_TARGET = 'shrink', $sign, [string]$number
    $run = Start-Process $binary -ArgumentList '-test.v', '-test.run', '^TestMovePartitionShrinkForReal$' -PassThru -NoNewWindow -RedirectStandardOutput "$sign.txt"
    $null = $run.Handle
    while (-not (Test-Path $sign) -and -not $run.HasExited) { Start-Sleep -Milliseconds 50 }
    $done = $run.WaitForExit(3500)
    if (-not $done) { $run.Kill() }
    Get-Content "$sign.txt" | Write-Output
    Write-Output $(if ($done) { 'The shrink was already finished.' } else { 'The program was ended halfway.' })
    # Windows goes on shrinking without the program. A chkdsk before that ends
    # takes the drive away from it halfway, and judges that instead.
    $wait = (Get-Date).AddMinutes(8)
    while (@(Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" | Where-Object { $_.CommandLine -match 'Move-WindowsDrive\.ps1' }).Count) {
        if ((Get-Date) -gt $wait) { throw 'Windows is still shrinking after 8 minutes' }
        Start-Sleep -Seconds 1
    }
    Start-Sleep -Seconds 3
    # The files first: a chkdsk that finds something ends the script.
    $after = & $files
    if ($before.Count -lt 60 -or (Compare-Object $before $after)) { throw 'Files differ after the interrupted shrink' }
    Write-Output "Shrink: $($after.Count) files the same."
    # Without /f it reads a snapshot, which Windows drops while it still moves
    # files. With /f it has the drive to itself, and 0 says nothing was wrong.
    $check = & chkdsk.exe ($letter + ':') /f /x
    if ($LASTEXITCODE -ne 0) { throw ("chkdsk ended with ${LASTEXITCODE}: " + ($check -join ' ')) }
    Write-Output "Shrink: chkdsk clean, $([int]((Get-Partition -DriveLetter $letter).Size / 1MB)) MB."
} finally {
    foreach ($path in $images) { Dismount-DiskImage -ImagePath $path -ErrorAction SilentlyContinue | Out-Null }
}
