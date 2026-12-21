# Run from the project root with PowerShell 7, Node.js 24 and Go 1.27 on PATH.
param([Parameter(Mandatory=$true)][string]$Check)
$ErrorActionPreference='Stop'
$Check=(Resolve-Path -LiteralPath $Check).Path
$cli=Join-Path $Check $(if($IsWindows){'hashcrab.exe'}else{'hashcrab'})
$dir=Join-Path ([IO.Path]::GetTempPath()) ('twins-review-'+[guid]::NewGuid())
New-Item -ItemType Directory -Path $dir | Out-Null
$source=(Resolve-Path 'internal/twins/measurement_test.go').Path
$fixture=Join-Path $dir 'provider_test.go'
$original=[IO.File]::ReadAllText($source)
$text=$original.Replace('tc.Providers == 2 && n%2 == 0','tc.Providers == 2 && n <= 2*tc.Cells[0]')
$text=$text.Replace('x, want := m.Coverage, tc.Expected', 'if !m.ProviderDependent { t.Fatal("single-provider sensitivity flag missing") }
            for _,p := range m.Providers { t.Logf("%s without delta=%.2f",p.Provider,p.Without.Delta) }
            x, want := m.Coverage, tc.Expected')
if (!$text.Contains('n <= 2*tc.Cells[0]') -or !$text.Contains('single-provider sensitivity')) {throw 'Fixture changed, check the overlay'}
[IO.File]::WriteAllText($fixture,$text)
$extra=Join-Path $PWD 'internal/twins/coord_retry_test.go'
$overlay=Join-Path $dir 'overlay.json'
[IO.File]::WriteAllText($overlay,(@{Replace=@{$source=$fixture; $extra=(Join-Path $PSScriptRoot 'retry-test.go.txt')}}|ConvertTo-Json))
$old=$env:HASHCRAB_TWINS_TEST_CLI
try {
  $env:HASHCRAB_TWINS_TEST_CLI=$cli
  go test -mod=readonly -overlay $overlay -count=1 -v -run '^TestPublishedPairsThroughEventIntake$/^example$' ./internal/twins
  if ($LASTEXITCODE) {throw 'Provider scenario failed'}
  go test -mod=readonly -overlay $overlay -count=1 -v -run '^TestAuditRetryAfter$' ./internal/twins
  if ($LASTEXITCODE) {throw 'Retry-After failed'}
} finally {
  $env:HASHCRAB_TWINS_TEST_CLI=$old
}
