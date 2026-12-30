# Downloads the newest published Drive Toolkit, or with -Before the newest one that
# is older than that version, and returns its version. It is signed already, so a
# test that needs a signed program uses no signature (rule 1023).
param([Parameter(Mandatory)][string]$Output, [version]$Before = '999.0.0')
$ErrorActionPreference = 'Stop'
$repo = if ($env:GITHUB_REPOSITORY) { $env:GITHUB_REPOSITORY } else { 'TechSavageWorks/Drive-Toolkit' }
$tags = @(& gh api "repos/$repo/releases?per_page=100" --jq '.[]|select((.draft or .prerelease)|not)|.tag_name')
if ($LASTEXITCODE -ne 0) { throw 'The releases could not be read' }
$version = @($tags | Where-Object { $_ -match '^v\d+\.\d+\.\d+$' } | ForEach-Object { [version]$_.Substring(1) } |
    Where-Object { $_ -lt $Before } | Sort-Object -Descending)[0]
if (-not $version) { throw "No version before $Before is published" }
$folder = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString('N'))
& gh release download "v$version" --repo $repo --pattern Drive-Toolkit.exe --dir $folder | Out-Host
if ($LASTEXITCODE -ne 0) { throw "Version $version could not be downloaded" }
$signature = Get-AuthenticodeSignature (Join-Path $folder 'Drive-Toolkit.exe')
if ($signature.Status -ne 'Valid') { throw "The published version $version is not validly signed: $($signature.StatusMessage)" }
$null = New-Item -ItemType Directory (Split-Path -Parent $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)) -Force
Move-Item (Join-Path $folder 'Drive-Toolkit.exe') $Output -Force
Remove-Item $folder -Recurse -Force
"$version"
