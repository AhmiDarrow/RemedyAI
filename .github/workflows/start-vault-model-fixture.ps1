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
    $llama = (Get-Item -LiteralPath $env:REMEDY_VAULT_FIXTURE_LLAMA).FullName
    $weights = (Get-Item -LiteralPath $env:REMEDY_VAULT_FIXTURE_WEIGHTS).FullName
    $keyFile = Join-Path $modelRoot 'loopback-key'
    [Guid]::NewGuid().ToString('N') | Set-Content -LiteralPath $keyFile
    $modelPort = New-FixturePort
    $modelAddress = "http://127.0.0.1:$modelPort"
    $modelError = Join-Path $modelRoot 'model.stderr'
    $modelOutput = Join-Path $modelRoot 'model.stdout'
    $model = Start-Process -FilePath $llama -WorkingDirectory (Split-Path -Parent $llama) `
        -ArgumentList @('-m', $weights, '--alias', 'vault-local-fixture', '--host', '127.0.0.1', '--port', $modelPort,
            '--api-key-file', $keyFile, '--jinja', '--ctx-size', '4096', '--parallel', '1', '--threads', '4',
            '--reasoning', 'off', '--no-webui', '--log-disable') `
        -WindowStyle Hidden -RedirectStandardError $modelError -RedirectStandardOutput $modelOutput -PassThru
    $gateway = $null
    try {
        $deadline = [DateTime]::UtcNow.AddSeconds(75)
        $ready = $false
        do {
            if ($model.HasExited) { throw "The CPU model stopped during startup ($($model.ExitCode))." }
            try {
                $ready = ((Invoke-WebRequest "$modelAddress/health" -TimeoutSec 3).StatusCode -eq 200)
            } catch {}
            if (!$ready) { Start-Sleep -Milliseconds 250 }
        } while (!$ready -and [DateTime]::UtcNow -lt $deadline)
        if (!$ready) { throw 'The CPU model did not become healthy.' }

        $certPath = Join-Path $modelRoot 'model.pem'
        $privateKey = Join-Path $modelRoot 'model-private.pem'
        New-FixtureCertificate $certPath $privateKey
        $port = New-FixturePort
        $proxy = Join-Path $modelRoot 'model-tls.exe'
        go -C (Join-Path $PSScriptRoot '../../native/go') build -o $proxy (Join-Path $PSScriptRoot 'vault-model-tls.go')
        $gateway = Start-Process -FilePath $proxy `
            -ArgumentList @("127.0.0.1:$port", $modelAddress, $certPath, $privateKey, $keyFile) `
            -WindowStyle Hidden -PassThru
        @{
            origin = "https://127.0.0.1:$port"
            certificate = Get-Content -Raw -LiteralPath $certPath
            model = 'vault-local-fixture'
        } | ConvertTo-Json -Compress | Set-Content -LiteralPath (Join-Path $root 'model-registration.json')
        return @($gateway, $model)
    } catch {
        if ($gateway -and !$gateway.HasExited) { Stop-Process -Id $gateway.Id }
        if (!$model.HasExited) { Stop-Process -Id $model.Id }
        throw
    }
}
