$root = Split-Path -Parent $PSScriptRoot
$Host.UI.RawUI.WindowTitle = 'GATEWAY SERVER'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8
chcp 65001 > $null
$Host.UI.RawUI.BackgroundColor = 'Black'
$Host.UI.RawUI.ForegroundColor = 'Gray'
$Host.UI.RawUI.WindowSize = New-Object System.Management.Automation.Host.Size(118, 34)
$Host.UI.RawUI.BufferSize = New-Object System.Management.Automation.Host.Size(118, 300)
Clear-Host
Set-Location $root
& (Join-Path $root 'bin\gateway.exe') -tcp 127.0.0.1:9000 -udp 127.0.0.1:9001 -web 127.0.0.1:8080
