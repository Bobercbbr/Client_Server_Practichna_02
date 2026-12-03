$root = Split-Path -Parent $PSScriptRoot
$Host.UI.RawUI.WindowTitle = 'RACE DETECTOR'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8
chcp 65001 > $null
$Host.UI.RawUI.BackgroundColor = 'Black'
$Host.UI.RawUI.ForegroundColor = 'Gray'
$Host.UI.RawUI.WindowSize = New-Object System.Management.Automation.Host.Size(118, 32)
$Host.UI.RawUI.BufferSize = New-Object System.Management.Automation.Host.Size(118, 400)
Clear-Host
Set-Location $root
Write-Host '=== ДЕТЕКТОР ГОНИТВИ ПАМЯТІ: go test -race ===' -ForegroundColor Cyan
Write-Host ''
go test -race -count=1 -v ./internal/gateway -run "TestBroadcastFromManyClients|TestCommands"
Write-Host ''
go test -race -count=1 ./...
Write-Host ''
if ($LASTEXITCODE -eq 0) {
    Write-Host 'RESULT: no data races detected (exit code 0)' -ForegroundColor Green
} else {
    Write-Host "RESULT: go test failed (exit code $LASTEXITCODE)" -ForegroundColor Red
}
