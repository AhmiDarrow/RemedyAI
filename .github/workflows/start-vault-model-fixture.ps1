function New-FixturePort {
    $socket = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $socket.Start()
    try {
        return $socket.LocalEndpoint.Port
    } finally {
        $socket.Stop()
    }
}

function Start-LocalModelFixture($root) {
    $modelRoot = Join-Path $root 'local-model'
    $null = New-Item -ItemType Directory -Path $modelRoot
    icacls $modelRoot /inheritance:r /grant:r '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-18:(OI)(CI)F' | Out-Null
    $llama = (Get-Item -LiteralPath $env:REMEDY_VAULT_FIXTURE_LLAMA).FullName
    $weights = (Get-Item -LiteralPath $env:REMEDY_VAULT_FIXTURE_WEIGHTS).FullName
    $apiKey = [Guid]::NewGuid().ToString('N')
    $keyFile = Join-Path $modelRoot 'loopback-key'
    $apiKey | Set-Content -LiteralPath $keyFile
    $certPath = Join-Path $modelRoot 'model.pem'
    $privateKey = Join-Path $modelRoot 'model-private.pem'
    New-FixtureCertificate $certPath $privateKey
    $modelPort = New-FixturePort
    $modelAddress = "https://127.0.0.1:$modelPort"
    $modelError = Join-Path $modelRoot 'model.stderr'
    $modelOutput = Join-Path $modelRoot 'model.stdout'
    $model = Start-Process -FilePath $llama -WorkingDirectory (Split-Path -Parent $llama) `
        -ArgumentList @('-m', $weights, '--alias', 'vault-local-fixture', '--host', '127.0.0.1', '--port', $modelPort,
            '--api-key-file', $keyFile, '--ssl-cert-file', $certPath, '--ssl-key-file', $privateKey,
            '--jinja', '--ctx-size', '4096', '--parallel', '1', '--threads', '4',
            '--reasoning', 'off', '--no-webui', '--log-disable') `
        -WindowStyle Hidden -RedirectStandardError $modelError -RedirectStandardOutput $modelOutput -PassThru
    try {
        $deadline = [DateTime]::UtcNow.AddSeconds(75)
        $ready = $false
        $PSNativeCommandUseErrorActionPreference = $false
        do {
            if ($model.HasExited) { throw "The CPU model stopped during startup ($($model.ExitCode))." }
            $null = curl.exe --silent --fail --cacert $certPath --max-time 3 "$modelAddress/health"
            $ready = $LASTEXITCODE -eq 0
            if (!$ready) { Start-Sleep -Milliseconds 250 }
        } while (!$ready -and [DateTime]::UtcNow -lt $deadline)
        $PSNativeCommandUseErrorActionPreference = $true
        if (!$ready) { throw 'The CPU model did not become healthy over pinned TLS.' }

        $registration = Join-Path $root 'model-registration.json'
        @{
            origin = $modelAddress
            certificate = Get-Content -Raw -LiteralPath $certPath
            model = 'vault-local-fixture'
            api_key = $apiKey
        } | ConvertTo-Json -Compress | Set-Content -LiteralPath $registration
        icacls $registration /inheritance:r /grant:r '*S-1-5-32-544:F' '*S-1-5-18:F' | Out-Null
        return $model
    } catch {
        if (!$model.HasExited) { Stop-Process -Id $model.Id }
        throw
    }
}
