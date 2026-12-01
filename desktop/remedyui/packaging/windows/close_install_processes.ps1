$ErrorActionPreference = 'Stop'

# Resolve directory aliases, including junctions and 8.3 names, by opening
# the directory and asking Windows for its final path.
Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text;
using Microsoft.Win32.SafeHandles;

public static class RemedyInstallPaths {
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, ExactSpelling = true, SetLastError = true)]
    private static extern SafeFileHandle CreateFileW(string name, uint access, uint share,
        IntPtr security, uint disposition, uint flags, IntPtr template);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, ExactSpelling = true, SetLastError = true)]
    private static extern uint GetFinalPathNameByHandleW(SafeFileHandle file, StringBuilder path,
        uint length, uint flags);

    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern SafeWaitHandle OpenProcess(uint access, bool inherit, int id);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, ExactSpelling = true, SetLastError = true)]
    private static extern bool QueryFullProcessImageNameW(SafeWaitHandle process, uint flags,
        StringBuilder image, ref uint length);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool TerminateProcess(SafeWaitHandle process, uint code);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern uint WaitForSingleObject(SafeWaitHandle process, uint timeout);

    public static string ImagePath(SafeWaitHandle process) {
        // Works for a 32-bit NSIS helper inspecting a 64-bit product.
        var image = new StringBuilder(32768);
        uint length = (uint)image.Capacity;
        return QueryFullProcessImageNameW(process, 0, image, ref length) ? image.ToString() : null;
    }

    public static void Stop(SafeWaitHandle process) {
        if (WaitForSingleObject(process, 0) == 0) return;
        if (!TerminateProcess(process, 1)) {
            var error = new Win32Exception(Marshal.GetLastWin32Error());
            if (WaitForSingleObject(process, 0) != 0) throw error;
        }
        if (WaitForSingleObject(process, 5000) != 0)
            throw new InvalidOperationException("Process in this installation failed to exit.");
    }

    public static string DirectoryPath(string directory) {
        const uint shareReadWriteDelete = 7, openExisting = 3, backupSemantics = 0x02000000;
        using (var handle = CreateFileW(directory, 0, shareReadWriteDelete, IntPtr.Zero,
                                        openExisting, backupSemantics, IntPtr.Zero)) {
            if (handle.IsInvalid) return null;
            var path = new StringBuilder(32768);
            // Volume GUID paths compare equally across aliases on local disks.
            uint size = GetFinalPathNameByHandleW(handle, path, (uint)path.Capacity, 1);
            return size > 0 && size < path.Capacity ? path.ToString() : null;
        }
    }
}
'@

$installPath = $env:REMEDY_INSTALL_ROOT
if ([string]::IsNullOrWhiteSpace($installPath)) {
    throw 'No installation directory was supplied.'
}
$installRoot = [RemedyInstallPaths]::DirectoryPath($installPath)
if (-not $installRoot) {
    throw 'Cannot resolve the installation directory.'
}
$allowedImages = @(
    'Remedy Desktop.exe', 'app.exe', 'remedy-desktop.exe',
    'remedy-desktop-x86_64-pc-windows-msvc.exe', 'remedy-desktop-amd64-pc-windows-msvc.exe',
    'remedy-runtime.exe', 'remedy-runtime-x86_64-pc-windows-msvc.exe',
    'remedy-iroh.exe', 'remedy-voice.exe', 'remedy-vault.exe'
)
$installPrefix = $installRoot.TrimEnd('\') + '\'
$names = $allowedImages | ForEach-Object { [IO.Path]::GetFileNameWithoutExtension($_) }
foreach ($process in (Get-Process -Name $names -ErrorAction SilentlyContinue)) {
    # SYNCHRONIZE | PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_TERMINATE.
    # Use one handle for both the path check and termination, even if a PID is reused.
    $handle = [RemedyInstallPaths]::OpenProcess(0x101001, $false, $process.Id)
    try {
        if ($handle.IsInvalid) { continue }
        $image = [RemedyInstallPaths]::ImagePath($handle)
        if (-not $image -or [IO.Path]::GetFileName($image) -notin $allowedImages) { continue }
        $directory = [RemedyInstallPaths]::DirectoryPath([IO.Path]::GetDirectoryName($image))
        # The install root and its subfolders (vault-tools ships remedy-vault.exe there).
        if ($directory -and ([string]::Equals($directory, $installRoot, [StringComparison]::OrdinalIgnoreCase) -or
            $directory.StartsWith($installPrefix, [StringComparison]::OrdinalIgnoreCase))) {
            [RemedyInstallPaths]::Stop($handle)
        }
    } finally {
        $handle.Dispose()
        $process.Dispose()
    }
}
