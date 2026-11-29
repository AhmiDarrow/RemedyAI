param(
    [ValidateSet('Run', 'Restore', 'Probe')]
    [string]$Mode = 'Run'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$phrase = 'disposable fixture archive passphrase'
$fixtureSession = 'fixture-session'
$attachment = "attachments/$fixtureSession/fixture.txt"
$turn = "sessions/$fixtureSession/turns/fixture-turn.jsonl"

function Invoke-FixtureRuntime($runtime, $profilePath, [scriptblock]$check) {
    $env:REMEDY_HOME = $profilePath
    $env:REMEDY_API_AUTH = '1'
    $env:REMEDY_API_KEY = [guid]::NewGuid().ToString('N')
    $stderr = Join-Path $profilePath 'fixture-runtime.stderr.log'
    $stdout = Join-Path $profilePath 'fixture-runtime.stdout.log'
    $process = Start-Process -FilePath $runtime -ArgumentList @('-serve', '-smoke-fixture', '-listen', '127.0.0.1:0') `
        -RedirectStandardError $stderr -RedirectStandardOutput $stdout -WindowStyle Hidden -PassThru
    try {
        $deadline = [DateTime]::UtcNow.AddSeconds(30)
        do {
            $bound = Select-String -LiteralPath $stderr -Pattern 'remedy-runtime listening on (http://127\.0\.0\.1:\d+)' | Select-Object -First 1
            if ($bound) {
                break
            }
            if ($process.HasExited) {
                throw "Fixture runtime exited before binding (exit $($process.ExitCode))."
            }
            Start-Sleep -Milliseconds 100
        } while ([DateTime]::UtcNow -lt $deadline)
        if (!$bound) {
            throw 'Fixture runtime did not bind within 30 seconds.'
        }
        $baseURL = $bound.Matches[0].Groups[1].Value
        & $check $baseURL @{ Authorization = "Bearer $env:REMEDY_API_KEY" }
    } finally {
        if (!$process.HasExited) {
            Stop-Process -InputObject $process
            $process.WaitForExit()
        }
        Remove-Item Env:REMEDY_API_KEY
    }
}

if ($Mode -ne 'Run') {
    $fixture = $PSScriptRoot
    $runtime = Join-Path $fixture 'remedy-runtime.exe'
    $restored = Join-Path $fixture 'output/restored'
    $paths = @('memory.db', $attachment, $turn)
    if ($Mode -eq 'Restore') {
        $phrase | & $runtime --home (Join-Path $fixture 'output/cli') memory recover-profile (Join-Path $fixture 'backup.age') $restored
        $result = & $runtime --home $restored memory search ultramarine
        if (($result -join " ") -notmatch 'ultramarine cross-account fixture') {
            throw 'Recovered memory is missing from search.'
        }
        if ((Get-Content -Raw -LiteralPath (Join-Path $restored $attachment)).Trim() -ne 'fixture attachment' -or
            (Get-Content -Raw -LiteralPath (Join-Path $restored $turn)).Trim() -ne '{"t":"status"}') {
            throw 'Recovered attachment or turn log differs from the source.'
        }
        Invoke-FixtureRuntime $runtime $restored {
            param($url, $headers)
            $result = Invoke-RestMethod "$url/api/sessions" -Headers $headers
            $saved = @($result.sessions | Where-Object { $_.title -eq 'Cross-account session fixture' })
            if ($saved.Count -ne 1) {
                throw 'Recovered session is missing from the live runtime.'
            }
        }
        exit 0
    }

    # Confirm the second identity can access the public fixture before checking
    # that the files inside the private directory return access denied.
    if ((Get-Content -Raw -LiteralPath (Join-Path $fixture 'sentinel.txt')).Trim() -ne 'public fixture') {
        exit 2
    }
    foreach ($path in $paths) {
        try {
            $stream = [IO.File]::OpenRead((Join-Path $restored $path))
            $stream.Dispose()
            exit 3
        } catch {
            if ($_.Exception.GetBaseException() -isnot [UnauthorizedAccessException]) {
                exit 4
            }
        }
    }
    exit 0
}

$principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run this fixture only in an elevated disposable Windows VM.'
}
$runID = [guid]::NewGuid().ToString('N')
$fixture = "$env:SystemDrive\remedy-vault-$runID"
$source = Join-Path $fixture 'source'
$output = Join-Path $fixture 'output'
$runtime = Join-Path $fixture 'remedy-runtime.exe'
$archive = Join-Path $fixture 'backup.age'
$probeScript = Join-Path $fixture 'verify.ps1'
$users = @()
try {
    $null = New-Item -ItemType Directory -Path $fixture, $source, $output
    go -C (Join-Path $PSScriptRoot '../../native/go') build -o $runtime ./cmd/remedy-runtime
    Copy-Item -LiteralPath $PSCommandPath -Destination $probeScript
    'public fixture' | Set-Content -LiteralPath (Join-Path $fixture 'sentinel.txt')
    foreach ($relative in @($attachment, $turn)) {
        $null = New-Item -ItemType Directory -Path (Split-Path (Join-Path $source $relative))
    }
    'fixture attachment' | Set-Content -LiteralPath (Join-Path $source $attachment)
    '{"t":"status"}' | Set-Content -LiteralPath (Join-Path $source $turn)
    & $runtime --home $source memory add 'Migration fixture' 'ultramarine cross-account fixture'
    Invoke-FixtureRuntime $runtime $source {
        param($url, $headers)
        $null = Invoke-RestMethod "$url/api/sessions" -Headers $headers -Method Post -ContentType 'application/json' `
            -Body '{"title":"Cross-account session fixture"}'
    }
    $phrase | & $runtime --home $source memory backup-profile $archive

    foreach ($kind in @('owner', 'reader')) {
        $name = "rv-$kind-" + $runID.Substring(0, 7)
        $password = ConvertTo-SecureString ("V7!z" + [guid]::NewGuid().ToString('N')) -AsPlainText -Force
        $account = New-LocalUser -Name $name -Password $password
        $users += $account
        $sid = $account.SID.Value
        $usersGroup = Get-LocalGroup -SID 'S-1-5-32-545'
        if (!(Get-LocalGroupMember -Group $usersGroup | Where-Object { $_.SID.Value -eq $sid })) {
            Add-LocalGroupMember -Group $usersGroup -Member $account
        }
        icacls $fixture /grant ('*{0}:(OI)(CI)RX' -f $sid)
        if ($kind -eq 'owner') {
            icacls $output /grant ('*{0}:(OI)(CI)M' -f $sid)
            icacls $archive /grant ('*{0}:R' -f $sid)
        }
        $credentials = [pscredential]::new("$env:COMPUTERNAME\$name", $password)
        $workerMode = if ($kind -eq 'owner') { 'Restore' } else { 'Probe' }
        Start-Service seclogon
        $child = Start-Process -FilePath (Join-Path $PSHOME 'pwsh.exe') -Credential $credentials -LoadUserProfile `
            -ArgumentList @('-NoProfile', '-NonInteractive', '-File', $probeScript, '-Mode', $workerMode) `
            -WorkingDirectory $fixture -WindowStyle Hidden -Wait -PassThru
        if ($child.ExitCode -ne 0) {
            throw "Fixture $workerMode failed (exit $($child.ExitCode))."
        }
        Write-Output "$workerMode passed under a distinct standard Windows identity."
    }
} finally {
    foreach ($account in $users) {
        Remove-LocalUser -SID $account.SID
    }
    # This whole fixture VM is discarded by GitHub at job completion.
}
