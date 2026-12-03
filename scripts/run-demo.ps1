$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$shots = Join-Path $root 'docs\screenshots'
$capture = Join-Path $root 'scripts\capture-window.ps1'

Set-Location $root
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
New-Item -ItemType Directory -Force -Path $shots | Out-Null
New-Item -ItemType Directory -Force -Path (Join-Path $root 'bin') | Out-Null

function Quote-Path([string]$Path) { return '"' + $Path + '"' }

function Start-WindowScript([string]$Name) {
    $path = Join-Path $root "scripts\$Name"
    Start-Process powershell -ArgumentList @(
        '-NoExit', '-ExecutionPolicy', 'Bypass', '-File', (Quote-Path $path)
    )
}

function Capture-Window([string]$Title, [string]$File) {
    & powershell -ExecutionPolicy Bypass -File $capture -Title $Title -Out (Join-Path $shots $File)
}

function Wait-Port([int]$Port, [int]$Attempts = 40) {
    for ($i = 0; $i -lt $Attempts; $i++) {
        try {
            $client = New-Object System.Net.Sockets.TcpClient
            $client.Connect('127.0.0.1', $Port)
            $client.Close()
            return $true
        } catch {
            Start-Sleep -Milliseconds 250
        }
    }
    return $false
}

Write-Host '[*] Збірка бінарників...'
go build -o (Join-Path $root 'bin\gateway.exe') .
if ($LASTEXITCODE -ne 0) { throw 'go build gateway failed' }
go build -o (Join-Path $root 'bin\dispatcher.exe') .\cmd\client
if ($LASTEXITCODE -ne 0) { throw 'go build dispatcher failed' }
go build -o (Join-Path $root 'bin\sensor.exe') .\cmd\sensor
if ($LASTEXITCODE -ne 0) { throw 'go build sensor failed' }

Get-Process gateway, dispatcher -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Get-Process powershell -ErrorAction SilentlyContinue |
    Where-Object { $_.MainWindowTitle -in @('GATEWAY SERVER', 'DISPATCHER 1', 'DISPATCHER 2', 'DISPATCHER 3', 'RACE DETECTOR') } |
    Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 500

Write-Host '[*] Запуск сервера...'
Start-WindowScript 'window-server.ps1'
if (-not (Wait-Port 8080)) { throw 'Сервер не піднявся' }
Start-Sleep -Milliseconds 700

Write-Host '[*] Запуск трьох TCP-диспетчерів...'
Start-WindowScript 'window-client2.ps1'
Start-Sleep -Milliseconds 700
Start-WindowScript 'window-client3.ps1'
Start-Sleep -Milliseconds 700
Start-WindowScript 'window-client1.ps1'

Start-Sleep -Seconds 8
Write-Host '[*] Надсилання UDP-телеметрії...'
& (Join-Path $root 'bin\sensor.exe') -addr 127.0.0.1:9001 -msg 'temp=24.5;press=750'
Start-Sleep -Seconds 1
& (Join-Path $root 'bin\sensor.exe') -addr 127.0.0.1:9001 -msg 'vibration=0.12;rpm=1450'
Start-Sleep -Seconds 2

Write-Host '[*] Скриншоти терміналів...'
Capture-Window 'GATEWAY SERVER' '01-server.png'
Capture-Window 'DISPATCHER 1' '02-dispatcher-1.png'
Capture-Window 'DISPATCHER 2' '03-dispatcher-2.png'
Capture-Window 'DISPATCHER 3' '04-dispatcher-3.png'

Write-Host '[*] Веб-консоль: підключення, команди, телеметрія...'
node (Join-Path $root 'scripts\capture-web.cjs')
Start-Sleep -Seconds 1
Capture-Window 'GATEWAY SERVER' '05-server-final.png'

Write-Host '[*] Graceful shutdown через Ctrl+C...'
$gateway = Get-Process gateway -ErrorAction SilentlyContinue | Select-Object -First 1
if ($null -ne $gateway) {
    $helperArgs = @(
        '-ExecutionPolicy', 'Bypass',
        '-File', (Quote-Path (Join-Path $root 'scripts\send-ctrl-c.ps1')),
        '-TargetPid', $gateway.Id,
        '-Event', '1'
    )
    Start-Process powershell -WindowStyle Hidden -Wait -ArgumentList $helperArgs
    Start-Sleep -Seconds 2
}

$alive = Get-Process gateway -ErrorAction SilentlyContinue
if ($null -ne $alive) {
    Write-Host '[!] Ctrl+C не спрацював, використовую команду SHUTDOWN...'
    & (Join-Path $root 'bin\dispatcher.exe') -addr 127.0.0.1:9000 -delay 100ms -stay 3s -script 'SHUTDOWN'
    Start-Sleep -Seconds 2
}

Capture-Window 'GATEWAY SERVER' '07-graceful-shutdown.png'
Capture-Window 'DISPATCHER 1' '09-shutdown-client.png'

Write-Host '[*] Перевірка race detector...'
Start-WindowScript 'window-race.ps1'
Start-Sleep -Seconds 16
Capture-Window 'RACE DETECTOR' '08-race-detector.png'

Get-Process powershell -ErrorAction SilentlyContinue |
    Where-Object { $_.MainWindowTitle -in @('GATEWAY SERVER', 'DISPATCHER 1', 'DISPATCHER 2', 'DISPATCHER 3', 'RACE DETECTOR') } |
    Stop-Process -Force -ErrorAction SilentlyContinue
Get-Process gateway, dispatcher -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue

Write-Host '[*] Готово.'
Get-ChildItem $shots | Select-Object Name, Length | Format-Table -AutoSize
