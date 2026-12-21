param([string]$Root = $PSScriptRoot)

$ErrorActionPreference = 'Stop'
$rootPath = (Resolve-Path -LiteralPath $Root).Path
$seen = [System.Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
foreach ($line in [IO.File]::ReadLines((Join-Path $rootPath 'SHA256SUMS'))) {
    if ($line -cnotmatch '^([a-f0-9]{64})  (.+)$') {
        throw 'Invalid checksum line'
    }
    $wanted = $Matches[1]
    $name = $Matches[2]
    if ($name -eq 'SHA256SUMS' -or [IO.Path]::IsPathRooted($name) -or
        ($name -split '[/\\]') -contains '..' -or !$seen.Add($name)) {
        throw "Invalid checksum path: $name"
    }
    $actual = (Get-FileHash -LiteralPath (Join-Path $rootPath $name) -Algorithm SHA256).Hash
    if ($actual.ToLowerInvariant() -cne $wanted) {
        throw "Checksum mismatch: $name"
    }
}
$files = Get-ChildItem -LiteralPath $rootPath -File -Recurse -Force |
    Where-Object { $_.Name -cne 'SHA256SUMS' }
foreach ($file in $files) {
    $relative = [IO.Path]::GetRelativePath($rootPath, $file.FullName).Replace('\', '/')
    if (!$seen.Contains($relative)) {
        throw "Unlisted evidence: $relative"
    }
}
if ($seen.Count -eq 0) { throw 'Empty checksum inventory' }
Write-Output "SHA-256 OK: $($seen.Count) files."

