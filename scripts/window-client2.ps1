$root = Split-Path -Parent $PSScriptRoot
$Host.UI.RawUI.WindowTitle = 'DISPATCHER 2'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8
chcp 65001 > $null
$Host.UI.RawUI.BackgroundColor = 'Black'
$Host.UI.RawUI.ForegroundColor = 'Gray'
$Host.UI.RawUI.WindowSize = New-Object System.Management.Automation.Host.Size(118, 28)
$Host.UI.RawUI.BufferSize = New-Object System.Management.Automation.Host.Size(118, 300)
Clear-Host
Set-Location $root
& (Join-Path $root 'bin\dispatcher.exe') -addr 127.0.0.1:9000 -delay 1200ms -stay 5m -script "ECHO Другий диспетчер на зв'язку;TIME"
