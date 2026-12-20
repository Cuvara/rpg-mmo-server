# G3 Windows client host bootstrap (run on the temporary instance over SSH, as Administrator).
#
# Expects in C:\g3\bundle: rpg-factory.zip (git archive of the testlab revision),
# rpg-mmo-server.zip (git archive of the server revision under test) and player.zip (the
# testlab player build directory). Installs Python, lays out a workspace the testlab
# recognises (C:\g3\ws\{rpg-factory,rpg-mmo-server,IndieRPGMMOAdventure}), creates an ssh key
# for the stack host, and configures console auto-logon so the rendered players run in an
# interactive desktop session (session 1) started by a scheduled task, not over RDP.
#
# Nothing here prints a secret: the auto-logon password is generated, set and stored only in
# the registry of this temporary instance, which is terminated after the run.
param(
    [string]$PythonVersion = '3.14.4',
    [switch]$SkipAutoLogon
)
$ErrorActionPreference = 'Stop'
$root = 'C:\g3'
New-Item -ItemType Directory -Force -Path "$root\ws", "$root\player", "$root\runs", "$root\logs" | Out-Null

# Python (all users, on PATH).
$py = "C:\Program Files\Python$($PythonVersion.Split('.')[0])$($PythonVersion.Split('.')[1])\python.exe"
if (-not (Test-Path $py)) {
    $inst = "$root\python-$PythonVersion-amd64.exe"
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    Invoke-WebRequest -UseBasicParsing -Uri "https://www.python.org/ftp/python/$PythonVersion/python-$PythonVersion-amd64.exe" -OutFile $inst
    Start-Process -Wait -FilePath $inst -ArgumentList '/quiet', 'InstallAllUsers=1', 'PrependPath=1', 'Include_test=0'
}
& $py --version

# Workspace and player.
foreach ($z in 'rpg-factory', 'rpg-mmo-server') {
    if (-not (Test-Path "$root\ws\$z")) { Expand-Archive -Path "$root\bundle\$z.zip" -DestinationPath "$root\ws\$z" }
}
New-Item -ItemType Directory -Force -Path "$root\ws\IndieRPGMMOAdventure" | Out-Null
if (-not (Test-Path "$root\player\StandaloneWindows64")) { Expand-Archive -Path "$root\bundle\player.zip" -DestinationPath "$root\player" }
Get-ChildItem "$root\player\StandaloneWindows64\IndieRPGMMOAdventure.exe" | Select-Object Name, Length

# ssh key for the stack host (public half is added to the stack host by the operator, then removed).
if (-not (Test-Path "$root\vmkey")) { & ssh-keygen.exe -q -t ed25519 -N '""' -C 'g3-win-soak-client' -f "$root\vmkey" }
icacls.exe "$root\vmkey" /inheritance:r /grant 'Administrators:F' /grant 'SYSTEM:F' | Out-Null

# Console auto-logon, so a scheduled task with /IT runs in an interactive desktop session.
if (-not $SkipAutoLogon) {
    Add-Type -AssemblyName System.Web
    $pw = [System.Web.Security.Membership]::GeneratePassword(24, 4)
    net.exe user Administrator $pw | Out-Null
    $k = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
    Set-ItemProperty -Path $k -Name AutoAdminLogon -Value '1'
    Set-ItemProperty -Path $k -Name DefaultUserName -Value 'Administrator'
    Set-ItemProperty -Path $k -Name DefaultPassword -Value $pw
    Set-ItemProperty -Path $k -Name DefaultDomainName -Value $env:COMPUTERNAME
    Remove-Variable pw
    Write-Output 'auto-logon configured (password not shown); reboot to start the console session'
}
Write-Output 'g3-bootstrap: done'
