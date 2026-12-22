#Requires -RunAsAdministrator
<#
.SYNOPSIS
    Installs CA Compliance Server (Offline LAN mode) or Tally Connector (Web mode) as Windows Services.
#>
param(
    [ValidateSet("offline_server", "web_connector")]
    [string]$Mode = "offline_server",
    [string]$InstallDir = "C:\Program Files\CAComplianceApp",
    [switch]$AllowOfficeLAN
)

$ErrorActionPreference = "Stop"

if ($Mode -eq "offline_server") {
    $serverExe = Join-Path $InstallDir "ca-server.exe"
    if (-not (Test-Path $serverExe)) {
        throw "ca-server.exe not found at $serverExe"
    }
    Write-Host "Installing CAComplianceServer Windows Service..."
    & $serverExe -service install
    & $serverExe -service start

    if ($AllowOfficeLAN) {
        Write-Host "Opening Private LAN firewall rule on TCP port 8080..."
        New-NetFirewallRule -DisplayName "CA Compliance Office LAN (8080)" `
            -Direction Inbound -Protocol TCP -LocalPort 8080 -Profile Private -Action Allow | Out-Null
    }
    Write-Host "CAComplianceServer installed and running."
} else {
    $connExe = Join-Path $InstallDir "ca-tally-connector.exe"
    if (-not (Test-Path $connExe)) {
        throw "ca-tally-connector.exe not found at $connExe"
    }
    Write-Host "Installing CAComplianceTallyConnector Windows Service..."
    & $connExe -service install
    & $connExe -service start
    Write-Host "CAComplianceTallyConnector installed and running."
}
