param(
    [Parameter(Mandatory = $true)][int]$TargetPid,
    [string]$LogPath = '',
    [int]$Event = 0
)

Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;

public class ConsoleCtrl
{
    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool FreeConsole();

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool AttachConsole(uint dwProcessId);

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool GenerateConsoleCtrlEvent(uint dwCtrlEvent, uint dwProcessGroupId);

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool SetConsoleCtrlHandler(IntPtr handler, bool add);
}
"@

$result = 'unknown'
try {
    [ConsoleCtrl]::FreeConsole() | Out-Null

    if (-not [ConsoleCtrl]::AttachConsole([uint32]$TargetPid)) {
        throw "AttachConsole failed, Win32 error $([Runtime.InteropServices.Marshal]::GetLastWin32Error())"
    }

    # Сам helper ігнорує Ctrl+C, щоб не завершитися разом із цільовим процесом.
    [ConsoleCtrl]::SetConsoleCtrlHandler([IntPtr]::Zero, $true) | Out-Null

    if (-not [ConsoleCtrl]::GenerateConsoleCtrlEvent([uint32]$Event, 0)) {
        throw "GenerateConsoleCtrlEvent failed, Win32 error $([Runtime.InteropServices.Marshal]::GetLastWin32Error())"
    }

    $result = 'CTRL_C_SENT'
    Start-Sleep -Milliseconds 600
    [ConsoleCtrl]::FreeConsole() | Out-Null
} catch {
    $result = "ERROR: $($_.Exception.Message)"
}

if ($LogPath) {
    Set-Content -Path $LogPath -Value $result -Encoding UTF8
}
