# Run in Windows PowerShell 5.1 or later as the signed-in archive owner.
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][ValidatePattern('^[a-zA-Z0-9][a-zA-Z0-9.-]*$')][string]$Server,
    [Parameter(Mandatory=$true)][string]$Key,
    [Parameter(Mandatory=$true)][string]$Python,
    [ValidatePattern('^[a-z_][a-z0-9_-]*$')][string]$Account = 'agent',
    [ValidateRange(0,23)][int]$Hour = 21,
    [switch]$Schedule
)
$ErrorActionPreference = 'Stop'
$task = 'HashCrab-Daily-Archive'
$identity = [System.Security.Principal.WindowsIdentity]::GetCurrent()
$homeFolder = Join-Path $HOME 'HashCrab'
$root = Join-Path $homeFolder 'backups'
$entry = Join-Path $homeFolder 'pull.py'
$source = Join-Path $PSScriptRoot 'pull.py'
$Python = (Resolve-Path -LiteralPath $Python).Path
$Key = (Resolve-Path -LiteralPath $Key).Path
if ([IO.Path]::GetFileName($Python) -ne 'python.exe') { throw 'Pass an absolute path to python.exe' }
$windowless = Join-Path (Split-Path -Parent $Python) 'pythonw.exe'
if ($Schedule -and !(Test-Path -LiteralPath $windowless -PathType Leaf)) { throw 'pythonw.exe required' }
if (!(Test-Path -LiteralPath $homeFolder)) {
    $null = New-Item -ItemType Directory -Path $homeFolder
    $acl = New-Object System.Security.AccessControl.DirectorySecurity
    $acl.SetAccessRuleProtection($true, $false)
    foreach ($sid in @($identity.User, [System.Security.Principal.SecurityIdentifier]::new('S-1-5-18'))) {
        $rule = [System.Security.AccessControl.FileSystemAccessRule]::new(
            $sid, 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow')
        $acl.AddAccessRule($rule)
    }
    Set-Acl -LiteralPath $homeFolder -AclObject $acl
}
$acl = Get-Acl -LiteralPath $homeFolder
$rules = @($acl.GetAccessRules($true,$true,[System.Security.Principal.SecurityIdentifier]))
if (!$acl.AreAccessRulesProtected -or @($rules | Where-Object {
    $_.IdentityReference.Value -notin @($identity.User.Value,'S-1-5-18')
}).Count) { throw 'Archive folder needs a private ACL' }
if (!(Test-Path -LiteralPath $root)) { $null = New-Item -ItemType Directory -Path $root }
foreach ($path in @($homeFolder,$root,$entry)) {
    if ((Test-Path -LiteralPath $path) -and ((Get-Item -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Refusing redirected paths'
    }
}
Copy-Item -LiteralPath $source -Destination $entry -Force
if ((Get-FileHash -LiteralPath $entry).Hash -ne (Get-FileHash -LiteralPath $source).Hash) { throw 'Copy mismatch' }
# First pull never sends a cleanup request.
& $Python -I -B $entry --host $Server --key $Key --account $Account --out $root
if ($LASTEXITCODE -ne 0) { throw 'Initial verified download failed. No task registered.' }
if ($Schedule) {
    $description = 'HashCrab verified daily archive pull via OpenSSH'
    $prior = Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
    if ($prior -and ($prior.Description -ne $description -or $prior.State -eq 'Running')) { throw 'Existing task conflict' }
    $arguments = '-I -B "{0}" --host {1} --key "{2}" --account {3} --out "{4}" --ack' -f $entry,$Server,$Key,$Account,$root
    $action = New-ScheduledTaskAction -Execute $windowless -Argument $arguments -WorkingDirectory $homeFolder
    $trigger = New-ScheduledTaskTrigger -Daily -At ([DateTime]::Today.AddHours($Hour))
    $principal = New-ScheduledTaskPrincipal -UserId $identity.Name -LogonType Interactive -RunLevel Limited
    $settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -MultipleInstances IgnoreNew -RunOnlyIfNetworkAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 30) -ExecutionTimeLimit (New-TimeSpan -Hours 6)
    $null = Register-ScheduledTask -TaskName $task -Description $description -Principal $principal -Settings $settings -Trigger $trigger -Action $action -Force
    Get-ScheduledTaskInfo -TaskName $task | Select-Object TaskName,NextRunTime
}
