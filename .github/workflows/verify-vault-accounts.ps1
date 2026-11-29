param(
    [ValidateSet('Run', 'Restore', 'Probe')]
    [string]$Mode = 'Run'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$phrase = 'disposable fixture archive passphrase'
$unlockPhrase = 'distinct fixture vault unlock phrase'
$turnRecord = '{"t":"status","seq":1,"text":"fixture turn evidence"}'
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

function Start-FixtureVault($vault, $profilePath, $fixture, $unlockPhrase) {
    $certPath = Join-Path $fixture 'output/vault-public.pem'
    $keyPath = Join-Path $profilePath 'fixture-private.pem'
    $rsa = [Security.Cryptography.RSA]::Create(2048)
    try {
        $request = [Security.Cryptography.X509Certificates.CertificateRequest]::new(
            'CN=Remedy fixture',
            $rsa,
            [Security.Cryptography.HashAlgorithmName]::SHA256,
            [Security.Cryptography.RSASignaturePadding]::Pkcs1
        )
        $san = [Security.Cryptography.X509Certificates.SubjectAlternativeNameBuilder]::new()
        $san.AddIpAddress([Net.IPAddress]::Loopback)
        $request.CertificateExtensions.Add($san.Build())
        $now = [DateTimeOffset]::UtcNow
        $cert = $request.CreateSelfSigned($now.AddMinutes(-5), $now.AddDays(1))
        $cert.ExportCertificatePem() | Set-Content -LiteralPath $certPath
        $rsa.ExportPkcs8PrivateKeyPem() | Set-Content -LiteralPath $keyPath
    } finally {
        $rsa.Dispose()
    }
    $unlockPhrase | & $vault enroll $profilePath
    $stderr = Join-Path $profilePath 'vault.stderr.log'
    $process = Start-Process -FilePath $vault `
        -ArgumentList @('serve', $profilePath, '127.0.0.1:0', $certPath, $keyPath) `
        -RedirectStandardError $stderr -WindowStyle Hidden -PassThru
    try {
        $deadline = [DateTime]::UtcNow.AddSeconds(30)
        do {
            $bound = Select-String -LiteralPath $stderr -Pattern 'remedy-vault listening on (https://127\.0\.0\.1:\d+)' | Select-Object -First 1
            if ($bound) {
                break
            }
            if ($process.HasExited) {
                throw "Fixture vault exited before binding (exit $($process.ExitCode))."
            }
            Start-Sleep -Milliseconds 100
        } while ([DateTime]::UtcNow -lt $deadline)
        if (!$bound) {
            throw 'Fixture vault did not bind within 30 seconds.'
        }
        $signal = Join-Path $fixture 'output/vault.address'
        $pending = "$signal.partial"
        $bound.Matches[0].Groups[1].Value | Set-Content -LiteralPath $pending
        Move-Item -LiteralPath $pending -Destination $signal
        $stop = Join-Path $fixture 'vault.stop'
        $deadline = [DateTime]::UtcNow.AddMinutes(3)
        while (!(Test-Path -LiteralPath $stop) -and [DateTime]::UtcNow -lt $deadline) {
            if ($process.HasExited) {
                throw "Fixture vault exited during verification (exit $($process.ExitCode))."
            }
            Start-Sleep -Milliseconds 250
        }
        if (!(Test-Path -LiteralPath $stop)) {
            throw 'Timed out waiting for the cross-account vault probe.'
        }
    } finally {
        if (!$process.HasExited) {
            Stop-Process -InputObject $process
            $process.WaitForExit()
        }
    }
}

if ($Mode -ne 'Run') {
    $fixture = $PSScriptRoot
    $runtime = Join-Path $fixture 'remedy-runtime.exe'
    $restored = Join-Path $fixture 'output/restored'
    $vault = Join-Path $fixture 'remedy-vault.exe'
    $paths = @('memory.db', $attachment, $turn)
    if ($Mode -eq 'Restore') {
        $phrase | & $runtime --home (Join-Path $fixture 'output/cli') memory recover-profile (Join-Path $fixture 'backup.age') $restored
        $result = & $runtime --home $restored memory search ultramarine
        if (($result -join " ") -notmatch 'ultramarine cross-account fixture') {
            throw 'Recovered memory is missing from search.'
        }
        if ((Get-Content -Raw -LiteralPath (Join-Path $restored $attachment)).Trim() -ne 'fixture attachment' -or
            (Get-Content -Raw -LiteralPath (Join-Path $restored $turn)).Trim() -ne $turnRecord) {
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
        Start-FixtureVault $vault $restored $fixture $unlockPhrase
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
    $address = (Get-Content -Raw -LiteralPath (Join-Path $fixture 'output/vault.address')).Trim()
    $certPath = Join-Path $fixture 'output/vault-public.pem'
    $routes = @(
        '/api/sessions',
        '/api/memory/search?query=ultramarine',
        "/api/sessions/$fixtureSession/attachments/fixture.txt",
        "/api/sessions/$fixtureSession/stream/attach?request_id=fixture-turn"
    )
    $response = $unlockPhrase | & $vault read $address $certPath @routes
    foreach ($expected in @('Cross-account session fixture', 'ultramarine cross-account fixture', 'fixture attachment', 'fixture turn evidence')) {
        if (($response -join "`n") -notlike "*$expected*") {
            throw "Vault response did not contain $expected."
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
$ownerProcess = $null
try {
    $null = New-Item -ItemType Directory -Path $fixture, $source, $output
    go -C (Join-Path $PSScriptRoot '../../native/go') build -o $runtime ./cmd/remedy-runtime
    go -C (Join-Path $PSScriptRoot '../../native/go') build -o (Join-Path $fixture 'remedy-vault.exe') ./cmd/remedy-vault
    Copy-Item -LiteralPath $PSCommandPath -Destination $probeScript
    'public fixture' | Set-Content -LiteralPath (Join-Path $fixture 'sentinel.txt')
    foreach ($relative in @($attachment, $turn)) {
        $null = New-Item -ItemType Directory -Path (Split-Path (Join-Path $source $relative))
    }
    'fixture attachment' | Set-Content -LiteralPath (Join-Path $source $attachment)
    $turnRecord | Set-Content -LiteralPath (Join-Path $source $turn)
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
            -WorkingDirectory $fixture -WindowStyle Hidden -PassThru
        if ($kind -eq 'owner') {
            $ownerProcess = $child
            $deadline = [DateTime]::UtcNow.AddSeconds(90)
            do {
                if ($child.HasExited) {
                    throw "Fixture owner exited before serving the vault (exit $($child.ExitCode))."
                }
                if (Test-Path -LiteralPath (Join-Path $output 'vault.address')) {
                    break
                }
                Start-Sleep -Milliseconds 200
            } while ([DateTime]::UtcNow -lt $deadline)
            if (!(Test-Path -LiteralPath (Join-Path $output 'vault.address'))) {
                throw 'Fixture owner did not publish the vault address.'
            }
            Write-Output 'Restored profile is being served under a separate Windows identity.'
        } else {
            if (!$child.WaitForExit(60000) -or $child.ExitCode -ne 0) {
                throw "Fixture probe failed or timed out."
            }
            Write-Output 'Probe denied direct reads and recovered profile data through a separate vault unlock.'
        }
    }
} finally {
    if ($ownerProcess -and !$ownerProcess.HasExited) {
        New-Item -ItemType File -Path (Join-Path $fixture 'vault.stop') | Out-Null
        if (!$ownerProcess.WaitForExit(15000)) {
            Stop-Process -InputObject $ownerProcess -ErrorAction SilentlyContinue
        }
    }
    foreach ($account in $users) {
        Remove-LocalUser -SID $account.SID
    }
    # This whole fixture VM is discarded by GitHub at job completion.
}
