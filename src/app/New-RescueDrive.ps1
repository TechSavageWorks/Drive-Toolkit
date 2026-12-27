# Drive Toolkit: prepares what a rescue USB drive starts from (rule 1020).
#
# Copies this computer's own Windows Recovery image, puts this program and the
# computer's storage drivers in the copy and writes the start settings. All of
# it lands in the work folder. No drive, no boot setting and nothing of this
# Windows is changed here. The functions that find and change the image are
# those of Server Inventory and Migration Manager's script, read from it.
param(
    [Parameter(Mandatory = $true)][string]$Functions,
    [Parameter(Mandatory = $true)][string]$Program,
    [Parameter(Mandatory = $true)][string]$WorkPath,
    [Parameter(Mandatory = $true)][string]$ResultPath,
    [string]$Start = '--rescue'
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$utf = New-Object System.Text.UTF8Encoding($false)
[Console]::OutputEncoding = $utf
$result = [ordered]@{ ok = $false; error = ''; windows = '' }
$recovery = $null; $sdi = $null
try {
    $wanted = 'Write-Log', 'Invoke-Native', 'Find-RecoveryImage', 'Find-BootSdi', 'Test-AccessDenied', 'Test-InUse', 'Grant-AdminWrite', 'Invoke-Write', 'Get-OwnStorageDrivers', 'New-SwapImage'
    $faults = $null
    $tree = [Management.Automation.Language.Parser]::ParseFile($Functions, [ref]$null, [ref]$faults)
    if ($faults) { throw 'The program''s own script could not be read.' }
    foreach ($found in $tree.FindAll({ param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] }, $false)) {
        if ($wanted -contains $found.Name) { . ([scriptblock]::Create($found.Extent.Text)) }
    }
    foreach ($name in $wanted) { if (-not (Get-Command $name -CommandType Function -ErrorAction SilentlyContinue)) { throw "The program's own script has no $name." } }

    $recovery = Find-RecoveryImage $WorkPath
    if (-not $recovery) { throw 'This computer has no Windows Recovery image, and a rescue drive is made from it. Turn Windows Recovery on (reagentc /enable) or use another computer.' }
    Write-Log ('The recovery image is ' + $recovery.Path + ', ' + [int]((Get-Item -LiteralPath $recovery.Path -Force).Length / 1MB) + ' MB.')
    $signature = New-SwapImage $recovery.Path $Program $WorkPath '' 'boot.wim' $Start
    Write-Log ('This program is in the copy. Its signature: ' + $signature + '.')
    $image = Join-Path $WorkPath 'boot.wim'
    (Get-Item -LiteralPath $image -Force).Attributes = 'Normal'
    $result.windows = [string](Get-WindowsImage -ImagePath $image -Index 1).Version

    $sdi = Find-BootSdi $true
    Copy-Item -LiteralPath $sdi.Path -Destination (Join-Path $WorkPath 'boot.sdi') -Force
    (Get-Item -LiteralPath (Join-Path $WorkPath 'boot.sdi') -Force).Attributes = 'Normal'

    # A store of its own in a file; this computer's settings are not touched.
    $bcd = Join-Path $env:SystemRoot 'System32\bcdedit.exe'
    $store = Join-Path $WorkPath 'BCD'
    function Set-Store([string[]]$With) {
        $r = Invoke-Native $bcd (@('/store', $store) + $With)
        if ($r.Code -ne 0) { throw ('The start settings could not be written (' + ($With -join ' ') + '): ' + $r.Text) }
        return $r.Text
    }
    $r = Invoke-Native $bcd @('/createstore', $store)
    if ($r.Code -ne 0) { throw ('The start settings could not be written: ' + $r.Text) }
    [void](Set-Store @('/create', '{ramdiskoptions}'))
    [void](Set-Store @('/set', '{ramdiskoptions}', 'ramdisksdidevice', 'boot'))
    [void](Set-Store @('/set', '{ramdiskoptions}', 'ramdisksdipath', '\boot\boot.sdi'))
    if ((Set-Store @('/create', '/d', 'Drive Toolkit rescue', '/application', 'osloader')) -notmatch '(\{[0-9A-Fa-f]{8}-[0-9A-Fa-f-]{27}\})') { throw 'The start settings could not be written: no entry was made.' }
    $entry = $Matches[1]
    foreach ($pair in @('device', 'ramdisk=[boot]\sources\boot.wim,{ramdiskoptions}'), @('osdevice', 'ramdisk=[boot]\sources\boot.wim,{ramdiskoptions}'),
        @('path', '\windows\system32\winload.efi'), @('systemroot', '\windows'), @('winpe', 'yes'), @('detecthal', 'yes')) {
        [void](Set-Store @('/set', $entry, $pair[0], $pair[1]))
    }
    [void](Set-Store @('/create', '{bootmgr}', '/d', 'Windows Boot Manager'))
    [void](Set-Store @('/set', '{bootmgr}', 'device', 'boot'))
    [void](Set-Store @('/set', '{bootmgr}', 'timeout', '0'))
    [void](Set-Store @('/default', $entry))
    [void](Set-Store @('/displayorder', $entry))
    foreach ($name in 'boot.wim', 'boot.sdi', 'BCD') {
        if (-not (Test-Path -LiteralPath (Join-Path $WorkPath $name) -PathType Leaf)) { throw "$name was not made." }
    }
    $result.ok = $true
} catch { $result.error = $_.Exception.Message } finally {
    if ($sdi -and $sdi.Cleanup) { try { & $sdi.Cleanup } catch { } }
    if ($recovery -and $recovery.Cleanup) { try { & $recovery.Cleanup } catch { } }
}
[IO.File]::WriteAllText($ResultPath, ($result | ConvertTo-Json -Compress), $utf)
if (-not $result.ok) { exit 1 }
