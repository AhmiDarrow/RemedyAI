[CmdletBinding(SupportsShouldProcess, ConfirmImpact = 'High')]
param(
    [Parameter(Mandatory)][string]$LegacyProfile,
    [Parameter(Mandatory)][string]$HoldDirectory,
    [Parameter(Mandatory)][string]$UserSid,
    [Parameter(Mandatory)][uri]$Origin,
    [Parameter(Mandatory)][string]$Certificate,
    [Parameter(Mandatory)][string]$VaultExecutable,
    [Parameter(Mandatory)][string]$RuntimeExecutable,
    [Parameter(Mandatory)][securestring]$VaultPassphrase,
    [Parameter(Mandatory)][securestring]$BackupPassphrase
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Vault activation requires an elevated Windows operator.'
}

$target = [Security.Principal.SecurityIdentifier]::new($UserSid)
if ($target.Value -notmatch '^S-1-5-21-[0-9-]+$') {
    throw 'Vault activation requires the SID of a Windows user account.'
}
$source = (Get-Item -LiteralPath $LegacyProfile).FullName
$hold = [IO.Path]::GetFullPath($HoldDirectory)
if (!(Test-Path -LiteralPath (Join-Path $source 'memory.db') -PathType Leaf) -or
    (Split-Path -Parent $source) -ne (Split-Path -Parent $hold) -or
    (Test-Path -LiteralPath $hold)) {
    throw 'Choose a fresh hold directory beside the stopped legacy profile.'
}
foreach ($entry in @(Get-Item -LiteralPath $source) + @(Get-ChildItem -LiteralPath $source -Recurse -Force)) {
    if ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'Remove junctions and other reparse points from the legacy profile before cutover.'
    }
}
if ($Origin.Scheme -ne 'https' -or !$Origin.IsLoopback -or $Origin.IsDefaultPort -or
    $Origin.AbsolutePath -ne '/' -or $Origin.Query -or $Origin.Fragment -or $Origin.UserInfo) {
    throw 'Vault activation requires the registered loopback HTTPS endpoint.'
}
$service = Get-CimInstance Win32_Service -Filter "Name = 'RemedyVault'"
if ($service.State -ne 'Running' -or $service.StartName -ne 'NT SERVICE\RemedyVault') {
    throw 'Start the dedicated RemedyVault service before activation.'
}

$machine = [Microsoft.Win32.RegistryKey]::OpenBaseKey(
    [Microsoft.Win32.RegistryHive]::LocalMachine, [Microsoft.Win32.RegistryView]::Registry64)
$key = $machine.CreateSubKey('SOFTWARE\RemedyAI\Vault')
$pending = $false
$moved = $false
$proof = $null
try {
    if ($null -ne $key.GetValue($target.Value)) {
        throw 'This Windows account already has a vault registration or a pending cutover.'
    }
    if (!$PSCmdlet.ShouldProcess($source, 'Verify the encrypted vault copy, protect the old profile and activate the vault')) {
        return
    }
    $certificateText = Get-Content -Raw -LiteralPath $Certificate
    $registration = @{ origin = $Origin.GetLeftPart([UriPartial]::Authority); certificate = $certificateText } | ConvertTo-Json -Compress

    # This directory and its retained encrypted archive are owned by the elevated
    # operator group. End-user processes cannot read a partially published copy.
    $heldAcl = [Security.AccessControl.DirectorySecurity]::new()
    $heldAcl.SetSecurityDescriptorSddlForm('O:BAG:BAD:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
    $null = [IO.FileSystemAclExtensions]::CreateDirectory($heldAcl, $hold)
    if (!(Test-Path -LiteralPath $hold -PathType Container)) {
        throw 'Could not create the private cutover directory.'
    }
    $actualHold = Get-Item -LiteralPath $hold
    $acl = Get-Acl -LiteralPath $hold
    $rules = @($acl.GetAccessRules($true, $false, [Security.Principal.SecurityIdentifier]))
    if (($actualHold.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
        !$acl.AreAccessRulesProtected -or
        $acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -ne 'S-1-5-32-544' -or
        $rules.Count -ne 2 -or
        ($rules | Where-Object { $_.IdentityReference.Value -notin @('S-1-5-32-544', 'S-1-5-18') })) {
        throw 'The cutover directory is not private to Administrators and SYSTEM.'
    }
    $archive = Join-Path $hold 'rollback.age'
    $proof = Join-Path $hold 'verify'
    $pin = $Origin.GetLeftPart([UriPartial]::Authority)
    $unlock = [Net.NetworkCredential]::new('', $VaultPassphrase).Password
    $backup = [Net.NetworkCredential]::new('', $BackupPassphrase).Password
    try {
        @($unlock, $backup) | & $VaultExecutable backup $pin $Certificate $archive
        $backup | & $RuntimeExecutable --home $hold memory recover-profile $archive $proof
    } finally {
        $unlock = $null
        $backup = $null
    }

    # Reserve the account before verifying the source. Both the desktop and
    # ordinary runtime fail closed while this pending value is present.
    $key.SetValue($target.Value, '{"state":"cutover-pending"}')
    $pending = $true
    & $VaultExecutable verify-migration $source $proof

    # Move only after comparison passes. Reset all explicit legacy file ACLs
    # and ownership before showing the user an active vault registration.
    $originalHold = Join-Path $hold 'profile'
    Move-Item -LiteralPath $source -Destination $originalHold
    $moved = $true
    $icacls = Join-Path ([Environment]::SystemDirectory) 'icacls.exe'
    & $icacls $originalHold /reset /T /Q
    & $icacls $originalHold /setowner '*S-1-5-32-544' /T /Q
    $key.SetValue($target.Value, $registration)
    $pending = $false
} finally {
    if ($proof -and (Test-Path -LiteralPath $proof -PathType Container)) {
        # The path was created under the independently verified hold directory.
        Remove-Item -LiteralPath $proof -Recurse -Force
    }
    if ($pending -and !$moved) {
        $key.DeleteValue($target.Value, $false)
    }
    # If retirement fails after the move, keep the cutover pending and leave
    # the encrypted archive and retained source available to the administrator.
    $key.Dispose()
    $machine.Dispose()
}
