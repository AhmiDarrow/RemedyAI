"""Exercise the shipped Windows installer on a disposable GitHub-hosted runner."""

from __future__ import annotations

import argparse
import contextlib
import hashlib
import json
import os
import re
import shutil
import socket
import subprocess
import tempfile
import time
import urllib.request
import uuid
import winreg
from collections.abc import Iterator
from pathlib import Path

LEGACY_VERSION = "0.70.5"
LEGACY_NAME = f"Remedy.Desktop_{LEGACY_VERSION}_x64-setup.exe"
LEGACY_DOWNLOAD = (
    f"https://github.com/AhmiDarrow/RemedyAI/releases/download/v{LEGACY_VERSION}/{LEGACY_NAME}"
)
LEGACY_SHA256 = "b593d089980148ffdb68e79b102e052e923e7c2b5ddeba0688773559aed22823"
UNINSTALL_KEY = r"Software\Microsoft\Windows\CurrentVersion\Uninstall\Remedy Desktop"
PRODUCT_KEY = r"Software\Remedy\Remedy Desktop"
DESKTOP = "Remedy Desktop.exe"
CREATE_NO_WINDOW = subprocess.CREATE_NO_WINDOW  # type: ignore[attr-defined]  # Windows only.


def require_disposable_runner() -> Path:
    if os.name != "nt" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise RuntimeError("The upgrade smoke test runs only on a disposable Windows Actions runner.")
    if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted":
        raise RuntimeError("The old installer must not run on a self-hosted runner.")
    runner_temp = Path(os.environ["RUNNER_TEMP"]).resolve(strict=True)
    for key in (UNINSTALL_KEY, PRODUCT_KEY):
        try:
            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, key):  # type: ignore[attr-defined]
                raise RuntimeError("The runner already has a registered Remedy install.")
        except FileNotFoundError:
            pass
    with socket.socket() as probe:
        # The old installer could stop anything listening on the default API port.
        probe.bind(("127.0.0.1", 7400))
    image_probe = (
        "Get-Process -Name 'app','Remedy Desktop','remedy-desktop*','remedy-runtime*'"
        " -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Id; exit 0"
    )
    if subprocess.check_output(
        ["powershell", "-NoProfile", "-NonInteractive", "-Command", image_probe],
        creationflags=CREATE_NO_WINDOW,
    ).strip():
        raise RuntimeError("The runner already has a Remedy or generic app process.")
    return runner_temp


def sha256(path: Path) -> str:
    with path.open("rb") as content:
        return hashlib.file_digest(content, "sha256").hexdigest()


def extract_legacy_desktop_hash(archive: Path, dest: Path) -> str:
    subprocess.run(
        ["7z", "x", "-y", f"-o{dest}", str(archive), DESKTOP],
        check=True, capture_output=True, timeout=60,
        creationflags=CREATE_NO_WINDOW,
    )
    desktop = dest / DESKTOP
    if not desktop.is_file():
        raise RuntimeError(f"The published legacy installer is missing {DESKTOP}.")
    return sha256(desktop)


def nsis(executable: Path, flags: list[str], final_argument: str) -> None:
    # NSIS reads /D= and _?= from the raw trailing command line, unquoted.
    line = subprocess.list2cmdline([str(executable), *flags]) + f" {final_argument}"
    subprocess.run(
        line, executable=str(executable), check=True, timeout=420,
        creationflags=CREATE_NO_WINDOW,
    )


@contextlib.contextmanager
def fixture_runtime(install: Path, home: Path, token: str, phase: str) -> Iterator[str]:
    binary = install / "remedy-runtime.exe"
    env = {
        key: os.environ[key]
        for key in ("SystemRoot", "WINDIR", "COMSPEC", "PATH", "TEMP", "TMP")
        if key in os.environ
    }
    env.update(REMEDY_HOME=str(home), REMEDY_API_KEY=token)
    log = home / f"{phase}.log"
    with log.open("wb") as stderr, subprocess.Popen(
        [str(binary), "-serve", "-smoke-fixture", "-listen", "127.0.0.1:0"],
        cwd=install, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
        stderr=stderr, creationflags=CREATE_NO_WINDOW,
    ) as fixture:
        try:
            deadline = time.monotonic() + 30
            while fixture.poll() is None and time.monotonic() < deadline:
                output = log.read_text(encoding="utf-8", errors="replace")
                match = re.search(r"listening on (http://127\.0\.0\.1:\d+)", output)
                if match:
                    yield match[1]
                    return
                time.sleep(0.1)
            raise RuntimeError(f"{phase} fixture runtime never bound to loopback.")
        finally:
            if fixture.poll() is None:
                fixture.terminate()


def api(base: str, path: str, token: str, data: dict[str, str] | None = None) -> object:
    request = urllib.request.Request(
        base + "/api/" + path, None if data is None else json.dumps(data).encode(),
        {"Authorization": "Bearer " + token, "Content-Type": "application/json"},
    )
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.load(response)


def api_object(
    base: str, path: str, token: str, data: dict[str, str] | None = None,
) -> dict[str, object]:
    result = api(base, path, token, data)
    if not isinstance(result, dict):
        raise RuntimeError(f"{path} returned an unexpected JSON response.")
    return result


def smoke(installer: Path, version: str, expected_desktop: str, root: Path) -> None:
    legacy = root / LEGACY_NAME
    with urllib.request.urlopen(LEGACY_DOWNLOAD, timeout=60) as source, legacy.open("wb") as dest:
        shutil.copyfileobj(source, dest)
    if sha256(legacy) != LEGACY_SHA256:
        raise RuntimeError("Published legacy installer digest did not match the pinned fixture.")

    install = root / "Selected Remedy install"
    profile = root / "fixture-profile"
    profile.mkdir()
    token = uuid.uuid4().hex
    title = "Legacy upgrade fixture session"
    message = "This fixture message should survive the Windows upgrade."
    original_desktop = extract_legacy_desktop_hash(legacy, root / "old-extracted")
    if original_desktop == expected_desktop:
        raise RuntimeError("Staged desktop unexpectedly matches the old installer.")

    upgraded = False
    try:
        print(f"Installing published v{LEGACY_VERSION} in a runner fixture.", flush=True)
        nsis(legacy, ["/S", "/NOAUTOLAUNCH"], f"/D={install}")
        if original_desktop != sha256(install / DESKTOP):
            raise RuntimeError("The legacy installed desktop differs from its published payload.")
        with fixture_runtime(install, profile, token, "legacy") as base:
            if api_object(base, "ping", token)["version"] != LEGACY_VERSION:
                raise RuntimeError("The first installed runtime is not the expected legacy version.")
            session = api_object(base, "sessions", token, {"title": title})
            endpoint = f"sessions/{session['id']}"
            api(base, endpoint + "/messages", token, {"message": message})
            if message not in json.dumps(api(base, endpoint + "/messages", token)):
                raise RuntimeError("The legacy runtime could not persist the fixture message.")

        # Exact flags, order and install-directory encoding used by v0.70.5.
        print(f"Upgrading the fixture to v{version} using the legacy updater flags.", flush=True)
        nsis(installer, ["/S", "/NCRC", "/UPDATE", "/NOAUTOLAUNCH"], f"/D={install}")
        upgraded = True
        if expected_desktop != sha256(install / DESKTOP):
            raise RuntimeError("Upgrade did not install the exact staged desktop in the old location.")
        with fixture_runtime(install, profile, token, "updated") as base:
            if api_object(base, "ping", token)["version"] != version:
                raise RuntimeError("The upgraded installed runtime reports the wrong version.")
            if api_object(base, endpoint, token)["title"] != title:
                raise RuntimeError("The upgraded runtime could not recover the legacy session.")
            if message not in json.dumps(api(base, endpoint + "/messages", token)):
                raise RuntimeError("The upgraded runtime could not recover the legacy message.")
    finally:
        if upgraded and (install / "uninstall.exe").is_file():
            nsis(install / "uninstall.exe", ["/S", "/UPDATE"], f"_?={install}")
    print(f"Verified Windows upgrade {LEGACY_VERSION} -> {version} and legacy session recovery.")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--installer", type=Path, required=True)
    parser.add_argument("--expected-version", required=True)
    parser.add_argument("--expected-desktop-sha256", required=True)
    args = parser.parse_args()
    runner_temp = require_disposable_runner()
    version = args.expected_version.removeprefix("v")
    if not re.fullmatch(r"\d+\.\d+\.\d+(?:[-+][a-zA-Z0-9.-]+)?", version):
        parser.error("expected a release version")
    expected_desktop = args.expected_desktop_sha256.lower()
    if not re.fullmatch(r"[0-9a-f]{64}", expected_desktop):
        parser.error("expected the SHA-256 of the desktop binary passed to the packager")
    installer = args.installer.resolve(strict=True)
    print(f"Expected desktop SHA-256 from packaging input is {expected_desktop}.", flush=True)
    with tempfile.TemporaryDirectory(prefix="remedy-legacy-upgrade-", dir=runner_temp) as temp:
        smoke(installer, version, expected_desktop, Path(temp))


if __name__ == "__main__":
    main()
