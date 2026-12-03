$ErrorActionPreference = 'Stop'
$target = [IO.Path]::GetFullPath($env:ZETS_INSTALL_TARGET)
$stage = [IO.Path]::GetFullPath($env:ZETS_INSTALL_STAGE)
$installDir = [IO.Path]::GetDirectoryName($target)
if ([IO.Path]::GetDirectoryName($stage) -ine $installDir -or
    [IO.Path]::GetFileName($stage) -notmatch '^\.zets-update-[0-9]+$' -or
    [IO.Path]::GetExtension($target) -ine '.exe') { exit 2 }
$candidate = Join-Path $stage 'candidate.exe'
$backup = Join-Path $stage 'previous.exe'
$ready = Join-Path $stage 'ready'
$failure = Join-Path $stage 'failure.txt'
$oldExited = $false
$ownsMutex = $false
$handedOff = $false
function Start-Zets {
    $launch = [Diagnostics.ProcessStartInfo]::new()
    $launch.FileName = $target
    $launch.WorkingDirectory = $installDir
    $launch.UseShellExecute = $false
    $launch.CreateNoWindow = $true
    foreach ($name in @('ZETS_INSTALL_TARGET','ZETS_INSTALL_STAGE','ZETS_INSTALL_PID','ZETS_INSTALL_SHA')) {
        $launch.EnvironmentVariables.Remove($name)
    }
    return [Diagnostics.Process]::Start($launch)
}
try {
    $parent = [Diagnostics.Process]::GetProcessById([int]$env:ZETS_INSTALL_PID)
    $null = $parent.Handle
    if ($parent.MainModule.FileName -ine $target) { throw 'Путь запущенной программы изменился.' }
    $key = [Security.Cryptography.SHA256]::Create().ComputeHash([Text.Encoding]::UTF8.GetBytes($target.ToUpperInvariant()))
    $mutex = [Threading.Mutex]::new($false, ('Local\ZetsUpdate-' + [BitConverter]::ToString($key)))
    try { $ownsMutex = $mutex.WaitOne(0) } catch [Threading.AbandonedMutexException] { $ownsMutex = $true }
    if (!$ownsMutex) { throw 'Другая копия программы уже устанавливает обновление.' }
    $stream = [IO.File]::OpenRead($candidate)
    try { $actual = [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($stream)).Replace('-','') }
    finally { $stream.Dispose() }
    if ($actual -ine $env:ZETS_INSTALL_SHA) {
        throw 'Контрольная сумма загруженного файла изменилась.'
    }
    [IO.File]::WriteAllText($ready, 'ready')
    $handedOff = $true
    if (!$parent.WaitForExit(60000)) { throw 'Предыдущая копия программы не закрылась.' }
    $oldExited = $true
    $deadline = [DateTime]::UtcNow.AddSeconds(12)
    while ($true) {
        try {
            [IO.File]::Replace($candidate, $target, $backup, $true)
            break
        } catch [IO.IOException] {
            if ([DateTime]::UtcNow -gt $deadline -or [IO.File]::Exists($backup)) { throw }
            Start-Sleep -Milliseconds 250
        }
    }
    $newProcess = Start-Zets
    if ($newProcess.WaitForExit(2500) -and $newProcess.ExitCode -ne 0) {
        throw 'Новая версия завершилась с ошибкой при запуске.'
    }
    try { [IO.File]::Delete($backup) } catch { Write-Warning $_ }
} catch {
    $reason = $_.Exception.Message
    if (!$handedOff) {
        [IO.File]::WriteAllText($failure, $reason)
        exit 1
    }
    if ($oldExited) {
        try {
            if ([IO.File]::Exists($backup)) {
                if ([IO.File]::Exists($target)) { [IO.File]::Replace($backup, $target, $candidate, $true) }
                else { [IO.File]::Move($backup, $target) }
            }
            $null = Start-Zets
        } catch { $reason += [Environment]::NewLine + $_.Exception.Message + [Environment]::NewLine + $backup }
    }
    Add-Type -AssemblyName System.Windows.Forms
    [void][Windows.Forms.MessageBox]::Show($reason, 'Не удалось установить обновление Zets')
    exit 1
} finally {
    if ($ownsMutex) { $mutex.ReleaseMutex() }
    if ($null -ne $mutex) { $mutex.Dispose() }
    if ($handedOff) {
        foreach ($file in @($candidate,$ready)) { if ([IO.File]::Exists($file)) { [IO.File]::Delete($file) } }
        if ([IO.Directory]::Exists($stage) -and [IO.Directory]::GetFileSystemEntries($stage).Length -eq 0) {
            [IO.Directory]::Delete($stage)
        }
    }
}
