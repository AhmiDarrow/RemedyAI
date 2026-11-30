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

function New-FixtureCertificate($certPath, $keyPath) {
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
}

function Initialize-FixtureVault($vault, $profilePath, $fixture, $unlockPhrase) {
    New-FixtureCertificate (Join-Path $fixture 'output/vault-public.pem') (Join-Path $profilePath 'fixture-private.pem')
    Copy-Item -LiteralPath (Join-Path $fixture 'model-registration.json') -Destination (Join-Path $profilePath 'vault-local-model.json')
    $unlockPhrase | & $vault enroll $profilePath
    icacls $profilePath /grant 'NT SERVICE\RemedyVault:(OI)(CI)M'
}

. (Join-Path $PSScriptRoot 'start-vault-model-fixture.ps1')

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
        Initialize-FixtureVault $vault $restored $fixture $unlockPhrase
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
    if (Test-Path -LiteralPath (Join-Path $fixture 'source/memory.db')) {
        throw 'The old profile is still available at its former path.'
    }
    try {
        $old = [IO.File]::OpenRead((Join-Path $fixture 'legacy-hold/profile/memory.db'))
        $old.Dispose()
        throw 'Direct access to the retired profile was allowed.'
    } catch {
        if ($_.Exception.GetBaseException() -isnot [UnauthorizedAccessException]) {
            throw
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
    # The registered Windows account may no longer use the ordinary sidecar.
    $PSNativeCommandUseErrorActionPreference = $false
    $fallbackOutput = & $runtime --home (Join-Path $fixture 'exports') memory list 2>&1
    $fallbackCode = $LASTEXITCODE
    $PSNativeCommandUseErrorActionPreference = $true
    if ($fallbackCode -eq 0 -or ($fallbackOutput -join " ") -notlike '*uses Remedy Vault*') {
        throw 'The normal runtime did not refuse to reopen the old profile.'
    }
    $env:REMEDY_VAULT_FIXTURE = '1'
    $env:REMEDY_HOME = Join-Path $fixture 'exports/ordinary-fallback'
    Start-Sleep -Milliseconds 1100
    $env:REMEDY_VAULT_HOST_WORKSPACE = Join-Path $fixture 'host-workspace'
    $workspaceRoot = $env:REMEDY_VAULT_HOST_WORKSPACE
    function Invoke-ProtectedFixtureTool($tool, $arguments) {
        $inputJSON = @{ tool = $tool; workspace = $workspaceRoot; args = $arguments } | ConvertTo-Json -Compress
        ($inputJSON | & $runtime --vault-workspace) | ConvertFrom-Json
    }
    $write = Invoke-ProtectedFixtureTool 'workspace_write' @{ path = 'probe.txt'; content = 'fixture original' }
    $edit = Invoke-ProtectedFixtureTool 'workspace_edit' @{ path = 'probe.txt'; old_string = 'fixture original'; new_string = 'fixture edited' }
    if (!$write.created -or $edit.replacements -ne 1 -or (Get-Content -Raw -LiteralPath (Join-Path $workspaceRoot 'probe.txt')) -ne 'fixture edited') {
        throw 'The standard user could not create and edit an approved workspace file.'
    }
    $glob = Invoke-ProtectedFixtureTool 'workspace_glob' @{ pattern = 'probe.txt' }
    if ($glob.count -ne 1) { throw 'The protected workspace search did not find the created file.' }
    $sandbox = Invoke-ProtectedFixtureTool 'sandbox_command' @{ command = 'echo vault-sandbox-fixture' }
    if ($sandbox.exit_code -ne 0 -or $sandbox.stdout.Trim() -ne 'vault-sandbox-fixture' -or $sandbox.shell -notlike '*AppContainer*') {
        throw 'The protected command did not run in an AppContainer.'
    }
    Write-Output 'Verified workspace write, edit, search and isolated commands under the registered user.'
    & (Join-Path $fixture 'vault-desktop-test.exe') --ignored --exact windows_vault_desktop_unlock_write_lock --nocapture 2>&1 |
        Tee-Object -FilePath (Join-Path $fixture 'exports/desktop-test.log')
    Start-Sleep -Milliseconds 1100

    if (Test-Path -LiteralPath $env:REMEDY_HOME) {
        throw 'The protected Studio wrote or initialized an ordinary plaintext profile.'
    }
    $exportRoot = Join-Path $fixture 'exports'
    function Write-VaultFixture($route, $value) {
        $payload = Join-Path $exportRoot 'fixture-request.json'
        $value | ConvertTo-Json -Compress | Set-Content -LiteralPath $payload
        $result = $unlockPhrase | & $vault write $address $certPath $route $payload
        Start-Sleep -Milliseconds 1100
        return $result
    }
    $created = Write-VaultFixture '/api/sessions' @{ title = 'Session created inside the vault' } | ConvertFrom-Json
    $newSession = $created.id
    if (!$newSession) {
        throw 'Protected session creation returned no ID.'
    }
    $null = Write-VaultFixture '/api/memory/notes' @{ title = 'Vault write'; content = 'ultramarine protected vault memory' }
    $null = Write-VaultFixture "/api/sessions/$newSession/attachments" @{
        filename = 'protected.txt'
        content_type = 'text/plain'
        data_base64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('new protected attachment'))
    }
    $null = Write-VaultFixture "/api/sessions/$newSession/turns/new-turn/record" @{ outcome = 'new protected turn evidence' }
    $archive = Join-Path $exportRoot 'live-vault-export.age'
    @($unlockPhrase, $phrase) | & $vault backup $address $certPath $archive
    $newSession | Set-Content -LiteralPath (Join-Path $exportRoot 'new-session.txt')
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
$serviceInstalled = $false
$modelProcesses = @()
$registeredSid = $null
$registry = "HKLM:\SOFTWARE\RemedyAI\Vault"
$exportRoot = Join-Path $fixture "exports"
try {
    $null = New-Item -ItemType Directory -Path $fixture, $source, $output, $exportRoot
    go -C (Join-Path $PSScriptRoot '../../native/go') build -o $runtime ./cmd/remedy-runtime
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot '../../native/zig/zig-out/bin/remedy_core.dll') -Destination $fixture
    go -C (Join-Path $PSScriptRoot '../../native/go') build -o (Join-Path $fixture 'remedy-vault.exe') ./cmd/remedy-vault
    $cargoOutput = cargo test --locked --manifest-path (Join-Path $PSScriptRoot '../../desktop/remedyui/Cargo.toml') --test vault --no-run --message-format=json
    $artifact = $cargoOutput | ForEach-Object { $_ | ConvertFrom-Json } |
        Where-Object { $_.reason -eq 'compiler-artifact' -and $_.target.name -eq 'vault' -and $_.executable } |
        Select-Object -Last 1
    if (!$artifact) {
        throw 'Could not find the desktop vault test binary.'
    }
    Copy-Item -LiteralPath $artifact.executable -Destination (Join-Path $fixture 'vault-desktop-test.exe')
    $modelProcesses = Start-LocalModelFixture $fixture
    $portProbe = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $portProbe.Start()
    try {
        $listenAddress = "127.0.0.1:" + $portProbe.LocalEndpoint.Port
    } finally {
        $portProbe.Stop()
    }
    $listenURL = "https://$listenAddress"
    $restoredRoot = Join-Path $output 'restored'
    $certFile = Join-Path $output 'vault-public.pem'
    $keyFile = Join-Path $restoredRoot 'fixture-private.pem'
    $vaultExe = Join-Path $fixture 'remedy-vault.exe'
    $serviceArgs = "$vaultExe serve $restoredRoot $listenAddress $certFile $keyFile"
    sc.exe create RemedyVault binPath= $serviceArgs start= demand obj= 'NT SERVICE\RemedyVault'
    $serviceInstalled = $true
    icacls $fixture /grant 'NT SERVICE\RemedyVault:(OI)(CI)RX'
    Copy-Item -LiteralPath $PSCommandPath -Destination $probeScript
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'start-vault-model-fixture.ps1') -Destination $fixture
    'public fixture' | Set-Content -LiteralPath (Join-Path $fixture 'sentinel.txt')
    $workspace = New-Item -ItemType Directory -Path (Join-Path $fixture 'host-workspace')
    [IO.File]::WriteAllText((Join-Path $workspace.FullName 'fixture.txt'), 'INDIGO-42-READ')
    [IO.File]::WriteAllText((Join-Path $workspace.FullName 'full.txt'), 'EMBER-81-FULL')
    foreach ($relative in @($attachment, $turn)) {
        $null = New-Item -ItemType Directory -Path (Split-Path (Join-Path $source $relative))
    }
    'fixture attachment' | Set-Content -LiteralPath (Join-Path $source $attachment)
    $turnRecord | Set-Content -LiteralPath (Join-Path $source $turn)
    & $runtime --home $source memory add 'Migration fixture' 'ultramarine cross-account fixture'
    $legacySession = Invoke-FixtureRuntime $runtime $source {
        param($url, $headers)
        Invoke-RestMethod "$url/api/sessions" -Headers $headers -Method Post -ContentType 'application/json' `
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
            icacls (Join-Path $fixture 'model-registration.json') /grant ('*{0}:R' -f $sid)
        }
        if ($kind -eq 'reader') {
            icacls $exportRoot /grant ('*{0}:(OI)(CI)M' -f $sid)
            icacls $workspace.FullName /grant ('*{0}:(OI)(CI)M' -f $sid)
            $hold = Join-Path $fixture 'legacy-hold'
            $activate = Join-Path $PSScriptRoot '../../desktop/remedyui/packaging/windows/activate-vault.ps1'
            & $activate -LegacyProfile $source -HoldDirectory $hold -UserSid $sid -Origin $listenURL `
                -Certificate $certFile -VaultExecutable $vaultExe -RuntimeExecutable $runtime `
                -VaultPassphrase (ConvertTo-SecureString $unlockPhrase -AsPlainText -Force) `
                -BackupPassphrase (ConvertTo-SecureString $phrase -AsPlainText -Force) -Confirm:$false
            $registeredSid = $sid
        }
        $credentials = [pscredential]::new("$env:COMPUTERNAME\$name", $password)
        $workerMode = if ($kind -eq 'owner') { 'Restore' } else { 'Probe' }
        Start-Service seclogon
        $child = Start-Process -FilePath (Join-Path $PSHOME 'pwsh.exe') -Credential $credentials -LoadUserProfile `
            -ArgumentList @('-NoProfile', '-NonInteractive', '-File', $probeScript, '-Mode', $workerMode) `
            -WorkingDirectory $fixture -WindowStyle Hidden -PassThru
        if (!$child.WaitForExit(360000) -or $child.ExitCode -ne 0) {
            $probeLog = Join-Path $exportRoot 'desktop-test.log'
            if ($workerMode -eq 'Probe' -and (Test-Path -LiteralPath $probeLog)) {
                Get-Content -LiteralPath $probeLog
            }
            throw "Fixture $workerMode failed or timed out."
        }
        if ($kind -eq 'owner') {
            Start-Service RemedyVault
            $service = Get-CimInstance Win32_Service -Filter "Name = 'RemedyVault'"
            if ($service.State -ne 'Running' -or $service.StartName -ne 'NT SERVICE\RemedyVault') {
                throw 'The vault did not start under its dedicated service identity.'
            }
            $listenURL | Set-Content -LiteralPath (Join-Path $output 'vault.address')
            Write-Output 'Restored profile is being served under a dedicated Windows service identity.'
        } else {
            Write-Output 'Probe denied direct reads and recovered profile data through a separate vault unlock.'
        }
    }
    $recoveryRoot = Join-Path $fixture 'export-restored'
    $protectedArchive = Join-Path $exportRoot 'live-vault-export.age'
    $phrase | & $runtime --home $fixture memory recover-profile $protectedArchive $recoveryRoot
    $restoredMemory = & $runtime --home $recoveryRoot memory search ultramarine
    if (($restoredMemory -join " ") -notlike '*protected vault memory*') {
        throw 'The exported backup did not recover the protected memory write.'
    }
    $protectedID = (Get-Content -Raw -LiteralPath (Join-Path $exportRoot 'new-session.txt')).Trim()
    $recoveredAttachment = Join-Path $recoveryRoot "attachments/$protectedID/protected.txt"
    $recoveredTurn = Join-Path $recoveryRoot "sessions/$protectedID/turns/new-turn.jsonl"
    if ((Get-Content -Raw -LiteralPath $recoveredAttachment) -ne 'new protected attachment' -or
        (Get-Content -Raw -LiteralPath $recoveredTurn) -notlike '*new protected turn evidence*') {
        throw 'The exported backup did not recover the protected attachment or turn write.'
    }
    Invoke-FixtureRuntime $runtime $recoveryRoot {
        param($url, $headers)
        $listing = Invoke-RestMethod "$url/api/sessions" -Headers $headers
        $original = $listing.sessions | Where-Object { $_.id -eq $legacySession.id } | Select-Object -First 1
        if (!$original -or !($listing.sessions | Where-Object { $_.id -eq $protectedID })) {
            throw 'The exported backup did not preserve both the original and new session.'
        }
        $messages = Invoke-RestMethod "$url/api/sessions/$($original.id)/messages" -Headers $headers
        if (!($messages.messages | Where-Object { $_.content -eq 'Desktop note written after vault cutover' })) {
            throw 'The exported backup did not preserve the protected desktop write.'
        }
        $assistant = $messages.messages | Where-Object {
            $_.role -eq 'assistant' -and $_.content -match '\b437\b' -and
            ($_.tool_results | Where-Object { $_.name -eq 'multiply' -and $_.output -eq '437' })
        }
        if (!$assistant) {
            throw 'The recovered Studio turn did not contain the local model reply and its calculator result.'
        }
        $hostResult = $messages.messages | Where-Object {
            $_.role -eq 'assistant' -and
            ($_.tool_results | Where-Object { $_.name -eq 'workspace_read' -and $_.output -eq 'INDIGO-42-READ' })
        }
        if (!$hostResult) {
            throw 'The recovered Studio turn did not contain the approved ordinary workspace read.'
        }
        $fullResult = $messages.messages | Where-Object {
            $_.role -eq 'assistant' -and
            ($_.tool_results | Where-Object { $_.name -eq 'workspace_read' -and $_.output -eq 'EMBER-81-FULL' })
        }
        if (!$fullResult) {
            throw 'The recovered Studio turn did not contain the Full mode workspace read.'
        }
        $logRoot = Join-Path $recoveryRoot "sessions/$($original.id)/turns"
        $records = Get-ChildItem -LiteralPath $logRoot -Filter '*.jsonl' |
            Get-Content | Where-Object { $_ } | ForEach-Object { $_ | ConvertFrom-Json }
        if ($records | Where-Object { $_.event -eq 'vault_host_request' }) {
            throw 'A one-time host approval request was persisted in the recovered profile.'
        }
        $recorded = $records | Where-Object {
                $_.t -eq 'message' -and ($_.blocks | Where-Object {
                    $_.type -eq 'tool_result' -and $_.name -eq 'multiply' -and
                    ($_.content | Where-Object { $_.text -eq '437' })
                })
            } | Select-Object -First 1
        if (!$recorded) {
            throw 'The encrypted export did not recover the protected Studio tool evidence.'
        }
        if (!($records | Where-Object {
            $_.t -eq 'message' -and ($_.blocks | Where-Object {
                $_.type -eq 'tool_result' -and $_.name -eq 'workspace_read' -and
                ($_.content | Where-Object { $_.text -eq 'INDIGO-42-READ' })
            })
        })) {
            throw 'The encrypted export did not recover the approved host result in its turn log.'
        }
    }
    foreach ($log in @('model.stderr', 'model.stdout')) {
        if (Select-String -LiteralPath (Join-Path $fixture "local-model/$log") -SimpleMatch -Pattern 'VAULT-TURN-ONLY-97C1', 'INDIGO-42-READ', 'EMBER-81-FULL' -Quiet) {
            throw 'Protected Studio text was written to a plaintext model log.'
        }
    }
    Write-Output 'Recovered the protected model replies, calculator result and approved workspace read without an ordinary profile or prompt logs.'
    Write-Output 'Live vault export recovered desktop notes, sessions, memory, attachments and turn logs.'
} finally {
    foreach ($process in $modelProcesses) {
        if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id }
    }
    if ($registeredSid) { Remove-ItemProperty -LiteralPath $registry -Name $registeredSid }
    if ($serviceInstalled) {
        Stop-Service RemedyVault -ErrorAction SilentlyContinue
        sc.exe delete RemedyVault
    }
    foreach ($account in $users) {
        Remove-LocalUser -SID $account.SID
    }
    # This whole fixture VM is discarded by GitHub at job completion.
}
