# Can another person on this PC read LocalSites' files? Makes a real second user, who tries every one of them.
# For a throwaway test machine only: it adds a user.
$ErrorActionPreference = 'Stop'
go build -o ls.exe ./cmd/localsites
if ($LASTEXITCODE) { exit 1 }
$env:LOCALSITES_SECRETS = 'file'
$open = 'C:\ls-open'      # both users may use this one
$data = 'C:\ls-data'      # new folders in C:\ can be read by everyone, unless LocalSites prevents it
$theirs = 'C:\ls-theirs'  # made by the second user
New-Item -ItemType Directory $open | Out-Null
icacls $open /grant '*S-1-1-0:(OI)(CI)F' | Out-Null
Set-Content "$open\control.txt" 'anyone may read this'

$password = ConvertTo-SecureString ("Aa1!" + [guid]::NewGuid()) -AsPlainText -Force
New-LocalUser other -Password $password | Out-Null
Add-LocalGroupMember -SID S-1-5-32-545 -Member other -ErrorAction SilentlyContinue
$login = [pscredential]::new("$env:COMPUTERNAME\other", $password)
function As-Other($script) {
  Set-Content "$open\run.ps1" $script
  Start-Process (Get-Process -Id $PID).Path -Credential $login -WorkingDirectory $open -Wait -ArgumentList '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "$open\run.ps1"
}

$env:LOCALSITES_HOME = $data
$service = Start-Process .\ls.exe daemon -PassThru -RedirectStandardError err.txt -RedirectStandardOutput out.txt
foreach ($i in 1..20) { Start-Sleep 1; if (Test-Path "$data\run\api.token") { break } }
# of the programs only the .exe files: the rest is thousands more in the same folders
$files = @(Get-ChildItem $data -Recurse -File -Force | ForEach-Object FullName | Where-Object { $_ -notlike "$data\programs\*" -or $_ -like '*.exe' })
"LocalSites made $($files.Count) files:"; $files | Where-Object { $_ -notlike '*_schema*' }
Set-Content "$open\list.txt" (@("$open\control.txt") + $files)
As-Other @"
foreach (`$f in Get-Content $open\list.txt) {
  try { `$s = [IO.File]::Open(`$f, 'Open', 'Read', 'ReadWrite,Delete'); `$s.Close(); Add-Content $open\read.txt `$f }
  catch { Add-Content $open\refused.txt "`$f `$(`$_.Exception.InnerException.GetType().Name)" }
}
try { `$c = [Net.Sockets.Socket]::new('Unix', 'Stream', 'Unspecified'); `$c.Connect([Net.Sockets.UnixDomainSocketEndPoint]::new('$data\run\api.sock')); Add-Content $open\read.txt 'CONNECTED to the service' }
catch { Add-Content $open\refused.txt "connecting to the service: `$(`$_.Exception.InnerException.Message)" }
try { Set-Content $data\planted.txt x -ErrorAction Stop; Add-Content $open\read.txt 'WROTE a file of their own' } catch {}
New-Item -ItemType Directory $theirs | Out-Null
icacls $theirs /grant '*S-1-1-0:(OI)(CI)F'
"@
Stop-Process $service -ErrorAction SilentlyContinue
$read = @(Get-Content "$open\read.txt" -ErrorAction SilentlyContinue)
"The second user could read:"; $read
"Refused:"; Get-Content "$open\refused.txt" -ErrorAction SilentlyContinue | Where-Object { $_ -notlike '*_schema*' }
$bad = @()
if (-not ($files -like '*api.token') -or -not ($files -like '*config*')) { $bad += 'the service never made its token and settings, so nothing was tested' }
if ((Test-Path "$data\mysql\8.4") -and -not ($files -like '*mysql.ibd')) { $bad += 'the database files were not found, so they were not tested' }
if ($read -notcontains "$open\control.txt") { $bad += 'the second user could not even read the open file, so nothing was tested' }
if ($read.Count -gt 1) { $bad += "the second user got in $($read.Count - 1) ways" }

# a data folder that belongs to someone else: they could change it back at any time
if (-not (Test-Path $theirs)) { $bad += 'the second user made no folder, so nothing was tested' }
$env:LOCALSITES_HOME = $theirs
$service = Start-Process .\ls.exe daemon -PassThru -RedirectStandardError err2.txt -RedirectStandardOutput out2.txt
if (-not $service.WaitForExit(10000)) { $bad += "the service started in another user's folder"; Stop-Process $service }
elseif (Test-Path "$theirs\run\api.token") { $bad += "a token was left in another user's folder" }
"In another user's folder it says:"; Get-Content out2.txt, err2.txt

if ($bad) { $bad | ForEach-Object { "FAILED: $_" }; exit 1 }
'Nobody else can read or write LocalSites'' files'
exit 0
