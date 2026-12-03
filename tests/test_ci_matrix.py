"""Keep the local CI gate and the release pipeline aligned with what Remedy ships.

The local pre-push gate runs the full matrix. GitHub builds and signs the
packages and verifies the Windows vault. The owner publishes from the local
release script.
"""

from __future__ import annotations

import tomllib
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]


def _workflow_jobs(name: str) -> dict[str, object]:
    payload = yaml.safe_load((ROOT / ".github" / "workflows" / name).read_text("utf-8"))
    assert isinstance(payload, dict)
    jobs = payload.get("jobs")
    assert isinstance(jobs, dict)
    return jobs


def _steps(job: object) -> list[dict[str, object]]:
    assert isinstance(job, dict)
    steps = job.get("steps")
    assert isinstance(steps, list)
    return [step for step in steps if isinstance(step, dict)]


def _run_commands(job: object) -> str:
    return "\n".join(str(step.get("run", "")) for step in _steps(job))


def _step_index(job: object, needle: str) -> int:
    """Index of the first step whose ``run`` contains ``needle``."""
    for index, step in enumerate(_steps(job)):
        if needle in str(step.get("run", "")):
            return index
    raise AssertionError(f"no step runs {needle!r}")


def _uses_step(job: object, action: str) -> dict[str, object]:
    for step in _steps(job):
        if str(step.get("uses", "")).startswith(action + "@"):
            return step
    raise AssertionError(f"no step uses {action}")


ZIG_BUILD = "zig build -Doptimize=ReleaseSafe"


def test_local_gate_covers_every_shipped_runtime_and_artifact() -> None:
    """Every runtime, platform and check Remedy ships runs on every push."""
    prepush = _prepush_module()
    assert {lane.key for lane in prepush.LANES} == {
        "checks", "linux", "desktop", "rust", "remedyui", "connect", "native", "python",
    }
    local = "\n".join(step.command for lane in prepush.LANES for step in lane.steps)
    for command in (
        "check_sanitize.py",
        "ruff check . --no-fix",
        "uv run mypy",
        "check_mypy_exclude.py",
        "check_docs.py",
        "pytest -q --tb=short",
        "npm test",
        "npm run build",
        "cargo check",
        "cargo test --locked",
        "go test -json -count=1 -timeout 30m ./...",
        "go test -json -count=1 -timeout 30m -race ./...",
        "go vet ./...",
        "check-boundaries",
        "benchcheck",
        "zig build test",
        "zig build test -Doptimize=ReleaseSafe",
        "zig build -Doptimize=ReleaseSafe",
        "check_remedy_core_isa.py",
    ):
        assert command in local, f"scripts/prepush.py lost {command!r}"

    for lane in (prepush.REMEDYUI, prepush.CONNECT):
        for step in lane.steps:
            assert step.env["CARGO_BUILD_JOBS"], "cargo lanes cap their build jobs"
    assert [s.command for s in prepush.REMEDYUI.steps] == ["cargo test"]
    assert [s.command for s in prepush.CONNECT.steps] == ["cargo check"]
    assert prepush.REMEDYUI.steps[0].cwd == "desktop/remedyui"
    assert prepush.CONNECT.steps[0].cwd == "connect/app"

    # Only crates that ship: the old Tauri shell is not one of them.
    assert [s.cwd for s in prepush.RUST.steps] == ["connect/core", "native/iroh"]
    for step in prepush.RUST.steps:
        assert step.env["RUSTFLAGS"] == "-D warnings", "Rust warnings are errors"
        config = step.env["TAURI_CONFIG"]
        assert '"active":false' in config
        assert '"externalBin":[]' in config
        assert '"resources":null' in config


def test_release_builds_both_desktop_operating_systems_and_native_cores() -> None:
    jobs = _workflow_jobs("desktop-release.yml")
    assert {"build-runtime", "build-desktop", "build-runtime-linux", "build-desktop-linux"} <= jobs.keys()

    windows = _run_commands(jobs["build-runtime"]) + _run_commands(jobs["build-desktop"])
    assert "remedy-runtime.exe" in windows
    assert "remedy-runtime-x86_64-pc-windows-msvc.exe" in windows
    assert "remedy_core.dll" in windows
    assert "check_remedy_core_isa.py" in windows
    assert "package-windows.ps1" in windows

    linux = _run_commands(jobs["build-runtime-linux"]) + _run_commands(jobs["build-desktop-linux"])
    assert "remedy-runtime" in linux
    assert "remedy-runtime-x86_64-unknown-linux-gnu" in linux
    assert "libremedy_core.so" in linux
    assert "check_remedy_core_isa.py" in linux
    assert "package-linux.sh" in linux


def test_release_ships_no_python_worker() -> None:
    """The runtime starts no Python: no release job builds or bundles a worker."""
    text = (ROOT / ".github" / "workflows" / "desktop-release.yml").read_text(encoding="utf-8")
    assert "rmdy" not in text, "the release workflow still builds or uploads the Python worker"
    for script in ("package-windows.ps1", "package-linux.sh", "package-macos.sh"):
        packaging = (ROOT / "desktop" / "remedyui" / "packaging" / script).read_text(encoding="utf-8")
        assert "rmdy" not in packaging, f"{script} still bundles the Python worker"


def test_zig_build_defaults_to_baseline_cpu() -> None:
    """Shipped remedy_core must not bake the CI host ISA (SHA-NI hang on Comet Lake)."""
    text = (ROOT / "native" / "zig" / "build.zig").read_text(encoding="utf-8")
    assert "cpu_model = .baseline" in text
    assert "SHA-NI" in text or "sha256msg1" in text


def test_linux_release_installs_zig_host_libs_before_building_remedy_core() -> None:
    """GitHub's Ubuntu runners have no X11/AT-SPI; Zig links them
    (native/zig/build.zig). Every Linux release job that builds Zig runs
    scripts/ci_install_linux_zig_host_deps.sh first."""
    script = (ROOT / "scripts" / "ci_install_linux_zig_host_deps.sh").read_text("utf-8")
    for pkg in (
        "libx11-dev",
        "libxtst-dev",
        "libatspi2.0-dev",
        "libdbus-1-dev",
        "libglib2.0-dev",
    ):
        assert pkg in script, f"host-deps script missing {pkg}"

    install = "ci_install_linux_zig_host_deps.sh"
    release = _workflow_jobs("desktop-release.yml")
    for name in ("build-runtime-linux", "build-runtime-linux-arm"):
        runs = _run_commands(release[name])
        assert install in runs, f"{name} must install Linux Zig host libs"
        assert runs.index(install) < runs.index(ZIG_BUILD), f"{name} must install host libs before zig build"


def test_prepush_linux_pytest_matches_headless_ci_env() -> None:
    """WSLg DISPLAY and Windows node_modules bins must not hide CI paths."""
    import sys

    import scripts.prepush as prepush

    source = (ROOT / "scripts" / "prepush.py").read_text(encoding="utf-8")
    assert "unset DISPLAY WAYLAND_DISPLAY" in source
    assert "node_modules/.bin" in source
    if sys.platform.startswith("win"):
        cmd = prepush._wsl_pytest_command()
        assert cmd, "Windows checkout must produce a WSL pytest command"
        assert cmd.startswith('wsl -e bash -lc "') and cmd.endswith('"')
        inner = cmd[len('wsl -e bash -lc "') : -1]
        assert '"' not in inner, (
            "nested quotes inside bash -lc break cmd.exe shell=True "
            "(tr/grep get run as Windows commands)"
        )
        assert "unset DISPLAY WAYLAND_DISPLAY" in inner
        assert "node_modules/.bin" in inner
        assert "for _d in $PATH" in inner


def test_release_builds_runtime_and_core_without_python_sidecar() -> None:
    """Packaged Desktop is remedy-runtime + Zig core; no PyInstaller sidecar."""
    jobs = _workflow_jobs("desktop-release.yml")
    for name, runtime, core in (
        ("build-runtime", "remedy-runtime.exe", "remedy_core.dll"),
        ("build-runtime-linux", "remedy-runtime", "libremedy_core.so"),
    ):
        job = jobs[name]
        runs = _run_commands(job)
        assert "go build" in runs, f"{name}: builds Go remedy-runtime"
        assert ZIG_BUILD in runs, f"{name}: builds Zig core"
        assert runtime in runs, f"{name}: produces {runtime}"
        assert core in runs, f"{name}: ships {core}"
        assert "build_desktop.py" not in runs, f"{name}: must not build remedy-desktop"
        assert "remedy-desktop" not in runs, f"{name}: must not reference remedy-desktop"


def _prepush_module():
    import importlib.util
    import sys

    path = ROOT / "scripts" / "prepush.py"
    spec = importlib.util.spec_from_file_location("remedy_prepush", path)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module  # dataclasses look the module up by name
    spec.loader.exec_module(module)
    return module


def test_prepush_reproduces_linux_from_a_windows_checkout() -> None:
    """The Linux suite, Linux cargo and Linux go test run from this checkout
    under WSL, and pytest never shares the box with cargo."""
    prepush = _prepush_module()
    assert any(step.command == "__wsl_cargo__" for step in prepush.LINUX.steps), (
        "Windows cargo alone misses Linux cfg(not windows) unused vars; WSL cargo is required"
    )
    assert any(step.command == "__wsl_pytest__" for step in prepush.LINUX.steps)
    assert any(step.command == "__wsl_go_test__" for step in prepush.LINUX.steps), (
        "Windows go test alone misses Linux filepath traps; WSL go test is required"
    )
    assert prepush.PYTHON.serial_after_others, "pytest must not share the box with cargo"


def test_prepush_hook_is_wired_and_executable() -> None:
    import subprocess

    hook = ROOT / ".githooks" / "pre-push"
    text = hook.read_text("utf-8")
    assert text.startswith("#!/bin/sh")
    assert "scripts/prepush.py --hook" in text
    listed = subprocess.run(
        ["git", "ls-files", "-s", ".githooks/pre-push"],
        cwd=ROOT,
        capture_output=True,
        text=True,
    ).stdout
    if listed:
        assert listed.startswith("100755"), "pre-push must be tracked executable"


def test_prepush_protects_only_public_branches_and_release_tags() -> None:
    prepush = _prepush_module()
    assert set(prepush.PROTECTED_BRANCHES) == {"master", "main"}
    assert prepush.RELEASE_TAG_RE.match("v0.50.2")
    assert prepush.RELEASE_TAG_RE.match("v1.2.3-rc.1")
    assert not prepush.RELEASE_TAG_RE.match("archive/v0.41.5")
    assert not prepush.RELEASE_TAG_RE.match("0.50.2")


def test_release_builds_nothing_before_the_commit_is_verified() -> None:
    """GitHub builds only from a master commit whose versions read the tag;
    publishing needs this machine's green record for that commit."""
    jobs = _workflow_jobs("desktop-release.yml")
    gate = _run_commands(jobs["verify"])
    assert "sync_version.py check" in gate, "release must check version surfaces"
    assert "merge-base --is-ancestor" in gate, "release must come from master"
    for name, job in jobs.items():
        if name == "verify":
            continue
        assert isinstance(job, dict)
        needs = job.get("needs")
        needs = [needs] if isinstance(needs, str) else needs
        assert needs and "verify" in needs, f"{name} must need verify"

    prepush = _prepush_module()
    source = (ROOT / "scripts" / "prepush.py").read_text("utf-8")
    check = source[source.index("def check_release(") :]
    assert "verified_green(sha)" in check, "a release tag needs the local green record"
    assert "actions/workflows" not in source, "the gate must not depend on GitHub CI"
    assert callable(prepush.verified_green)
    release_local = (ROOT / "scripts" / "release_local.py").read_text("utf-8")
    assert "prepush.check_release(tag)" in release_local, "publishing reruns the release gate"


def test_github_runs_no_ci_and_publishes_nothing() -> None:
    """There is no CI on GitHub, and no workflow there creates or edits a release."""
    workflows = ROOT / ".github" / "workflows"
    names = sorted(p.name for p in workflows.glob("*.yml"))
    assert names == [
        "desktop-release.yml",
        "mac-release.yml",
        "remedyui-desktop-package.yml",
        "vault-windows-verification.yml",
        "verify-release-assets.yml",
    ], names
    for path in workflows.glob("*.yml"):
        text = path.read_text("utf-8")
        for job in yaml.safe_load(text)["jobs"].values():
            for step in _steps(job):
                assert "action-gh-release" not in str(step.get("uses", "")), f"{path.name} must not publish"
                run = str(step.get("run", ""))
                assert "gh release create" not in run and "gh release edit" not in run
                assert "gh release upload" not in run, f"{path.name} must not publish"
        assert "pull_request" not in text, f"{path.name} must not run CI on pull requests"
    release = yaml.safe_load((workflows / "desktop-release.yml").read_text("utf-8"))
    triggers = release.get(True) or release.get("on")
    assert set(triggers) == {"push", "workflow_dispatch"}
    assert triggers["push"] == {"tags": ["v*"]}, "builds only on release tags"
    mac = yaml.safe_load((workflows / "mac-release.yml").read_text("utf-8"))
    mac_triggers = mac.get(True) or mac.get("on")
    assert mac_triggers["push"] == {"tags": ["v*"]}, "the Mac build runs on release tags too, on its own run"
    assert not any("macos" in str(j.get("runs-on", "")) for j in release["jobs"].values()), (
        "no Mac job holds up the release run"
    )
    package = yaml.safe_load((workflows / "remedyui-desktop-package.yml").read_text("utf-8"))
    package_triggers = package.get(True) or package.get("on")
    assert set(package_triggers) == {"workflow_dispatch"}, "the RemedyUI package runs only by hand"
    assert package.get("permissions") == {"contents": "read"}, "the RemedyUI package is read-only"
    vault = yaml.safe_load((workflows / "vault-windows-verification.yml").read_text("utf-8"))
    assert (vault.get(True) or vault.get("on")) == {
        "push": {"branches": ["vault-windows-verification"], "tags": ["v[0-9]*"]},
        "workflow_dispatch": None,
    }
    assert vault.get("permissions") == {"contents": "read"}


def test_both_supported_python_versions_run_every_push() -> None:
    """Windows runs the suite on 3.12 (.python-version), Linux on 3.13."""
    prepush = _prepush_module()
    assert (ROOT / ".python-version").read_text("utf-8").strip() == "3.12"
    assert 'requires-python = ">=3.12"' in (ROOT / "pyproject.toml").read_text("utf-8")
    source = (ROOT / "scripts" / "prepush.py").read_text("utf-8")
    assert "uv run --python 3.13 pytest" in source
    if prepush.IS_WINDOWS and prepush.shutil.which("wsl"):
        assert "--python 3.13" in (prepush._wsl_pytest_command() or "")


def test_public_changelog_never_carries_unreleased_notes() -> None:
    """The public repo never mentions unreleased work: [Unreleased] stays empty."""
    prepush = _prepush_module()
    assert prepush.unreleased_section("## [Unreleased]\n\n## [0.1.0] - 2026-01-01\n- x\n") == ""
    assert prepush.unreleased_section("## [Unreleased]\n\n### New thing\n- y\n\n## [0.1.0]\n") == "### New thing\n- y"
    assert prepush.unreleased_section("# Changelog\n\n## [0.1.0]\n- x\n") == ""
    assert prepush.unreleased_section("## [Unreleased]\n\n- only entry at the end\n") != ""

    committed = (ROOT / "CHANGELOG.md").read_text("utf-8")
    assert prepush.unreleased_section(committed) == "", "keep pending notes in docs/UNRELEASED.md"


def test_experimental_versions_publish_as_prereleases() -> None:
    """A version whose CHANGELOG section says Experimental never becomes GitHub's
    "latest" release, so installed apps do not auto-update to it."""
    rl = _release_local_module()
    log = "## [1.2.0] - x\n- Experimental voice\n\n## [1.1.0] - y\n- stable\n"
    assert rl.is_prerelease(log, "1.2.0") is True
    assert rl.is_prerelease(log, "1.1.0") is False
    assert rl.is_prerelease(log, "9.9.9") is False
    source = (ROOT / "scripts" / "release_local.py").read_text("utf-8")
    main = source[source.index('f"v{version}", "-R", repo') :]
    assert 'if prerelease:\n        cmd += ["--prerelease", "--latest=false"]' in main


def _release_local_module():
    import importlib.util
    import sys

    path = ROOT / "scripts" / "release_local.py"
    spec = importlib.util.spec_from_file_location("remedy_release_local", path)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def _good_sets(rl, ver: str = "1.2.0"):
    main = [
        f"Remedy.Desktop_{ver}_x64-setup.exe",
        "latest.json",
        f"Remedy.Desktop_{ver}_amd64.AppImage",
        f"Remedy.Desktop_{ver}_amd64.deb",
        f"Remedy.Desktop_{ver}_x64.dmg",
        f"RemedyConnect_{ver}_arm64-v8a.apk",
    ]
    runtime = [
        "remedy-native-SHA256SUMS.txt",
        "remedy-voice-female.wav",
        "remedy-voice-male.wav",
        "remedy-runtime-x86_64-apple-darwin",
        f"Remedy.Desktop_{ver}_x64.app.tar.gz",
        f"Remedy.Desktop_{ver}_x64.app.tar.gz.sig",
    ]
    sums = "aa  remedy-voice-female.wav\nbb  remedy-runtime-x86_64-apple-darwin\n"
    # Intel-only Mac builds (free runners): Apple Silicon is served the Intel app.
    darwin = {
        "darwin-x86_64": {"url_name": f"Remedy.Desktop_{ver}_x64.app.tar.gz", "signature": "s"},
    }
    manifest = rl.build_latest_json(
        version=ver,
        installer_asset=main[0],
        windows_sig="w",
        appimage=main[2],
        linux_sig="l",
        darwin=darwin,
        pub_date="2026-01-01T00:00:00Z",
    )
    return main, runtime, sums, manifest


def test_runtime_assets_publish_on_a_companion_prerelease() -> None:
    """The main release lists only installers + latest.json; install-script runtime files,
    macOS updater tarballs and signatures go to runtime-v<ver>, which never
    takes over Latest and is published first. A dry run publishes nothing."""
    rl = _release_local_module()
    main, runtime, sums, manifest = _good_sets(rl)
    assert rl.check_release_sets("1.2.0", main, runtime, sums, manifest) == []

    # macOS updater links point at the companion release; Windows/Linux at the main one.
    platforms = manifest["platforms"]
    assert "/download/runtime-v1.2.0/" in platforms["darwin-aarch64"]["url"]
    assert platforms["darwin-aarch64"] == platforms["darwin-x86_64"], "Apple Silicon gets the Intel app"
    assert "/download/v1.2.0/" in platforms["windows-x86_64"]["url"]

    # The family of broken release sets each fails with a reason.
    assert rl.check_release_sets("1.2.0", main + ["x.sig"], runtime, sums, manifest)
    assert rl.check_release_sets("1.2.0", main[:-1], runtime, sums, manifest)
    assert rl.check_release_sets("1.2.0", main[:-1] + ["RemedyConnect_1.1.0_arm64-v8a.apk"], runtime, sums, manifest)
    assert rl.check_release_sets("1.2.0", main, runtime[1:], sums, manifest)
    assert rl.check_release_sets("1.2.0", main, runtime, sums + "cc  not-staged\n", manifest)
    unsigned = {**manifest, "platforms": {**platforms, "windows-x86_64": {**platforms["windows-x86_64"], "signature": ""}}}
    assert rl.check_release_sets("1.2.0", main, runtime, sums, unsigned)
    import pytest

    with pytest.raises(rl.ReleaseError):
        rl.build_latest_json(
            version="1.2.0", installer_asset="a.exe", windows_sig="w", appimage="",
            linux_sig="", darwin={}, pub_date="x",
        )

    source = (ROOT / "scripts" / "release_local.py").read_text("utf-8")
    publish = source[source.index("def publish_releases(") : source.index("def main(")]
    assert publish.index('f"runtime-v{version}"') < publish.index('f"v{version}", "-R", repo'), (
        "companion release exists before Latest moves"
    )
    assert '"--prerelease", "--latest=false"' in publish[: publish.index('f"v{version}", "-R", repo')]
    notes = rl.main_notes("1.2.0", False)
    assert "Which file do I need?" in notes and "right-click" in notes and "scripts/install.sh" in notes and "pip install" not in notes
    assert "Experimental pre-release" in rl.main_notes("1.2.0", True)
    version = tomllib.loads((ROOT / "pyproject.toml").read_text("utf-8"))["project"]["version"]
    highlights = rl.release_highlights(version)
    assert highlights
    assert highlights in rl.main_notes(version, False)
    manifest = rl.build_latest_json(
        version=version, installer_asset="a.exe", windows_sig="w", appimage="a.AppImage",
        linux_sig="l", darwin={
            "darwin-aarch64": {"url_name": "arm.tar.gz", "signature": "m"},
            "darwin-x86_64": {"url_name": "intel.tar.gz", "signature": "m"},
        }, pub_date="x",
    )
    assert manifest["notes"] == highlights
    run_main = source[source.index("def main(") :]
    assert "if not args.dry_run:\n            publish_releases(" in run_main

    # Published companion releases are re-checked on native macOS / ARM runners.
    verify = yaml.safe_load((ROOT / ".github" / "workflows" / "verify-release-assets.yml").read_text("utf-8"))
    triggers = verify.get(True) or verify.get("on")
    assert triggers["release"] == {"types": ["published"]}
    assert "tag" in triggers["workflow_dispatch"]["inputs"], "--add-mac reruns the check after the Mac upload"
    job = verify["jobs"]["verify-native-assets"]
    assert "runtime-v" in str(job.get("if", ""))
    assert "release.tag_name" in str(job["steps"][1]["env"]["TAG"])


def test_android_release_uses_the_pinned_signer_and_requires_the_apk(tmp_path, monkeypatch) -> None:
    from zipfile import ZipFile

    import pytest

    jobs = _workflow_jobs("desktop-release.yml")
    build = _run_commands(jobs["build-connect-android"])
    desktop = tomllib.loads((ROOT / "desktop" / "remedyui" / "Cargo.toml").read_text("utf-8"))
    connect = tomllib.loads((ROOT / "connect" / "app" / "Cargo.toml").read_text("utf-8"))
    pin = connect["dependencies"]["remedy-ui"]["rev"]
    assert len(pin) == 40 and all(ch in "0123456789abcdef" for ch in pin)
    assert desktop["dependencies"]["remedy-ui"]["rev"] == pin
    signing = jobs["sign-connect-android"]
    sign = _run_commands(signing)
    workflow_path = ROOT / ".github" / "workflows" / "desktop-release.yml"
    workflow = yaml.safe_load(workflow_path.read_text("utf-8"))
    assert workflow[True]["workflow_dispatch"]["inputs"]["dry_run"]["default"] is True
    assert "if" not in jobs["build-connect-android"] and "if" not in signing
    assert "gh release" not in build + sign
    assert "secrets." not in str(jobs["build-connect-android"])
    assert '${{ vars.REMEDY_CONNECT_SIGNING_CERT_SHA256 }}' in str(signing)
    assert 'cargo install --locked --git https://github.com/AhmiDarrow/RemedyUI --rev "$ui_rev"' in build
    assert 'apksigner" verify --print-certs' in sign
    assert '[[ "$actual" != "$expected" ]]' in sign
    assert "com.remedy.groveconnect" in sign

    rl = _release_local_module()
    assert rl.ARTIFACT_DIRS["remedy-connect-android"] == "dist-connect"
    apk = tmp_path / rl.connect_apk_name("2.1.17")
    with ZipFile(apk, "w") as archive:
        for name in ("AndroidManifest.xml", "classes.dex", "lib/arm64-v8a/libremedy_connect.so"):
            archive.writestr(name, "fixture")
    fingerprint = "a" * 64
    monkeypatch.setattr(rl, "_run", lambda *a, **k: f"Signer #1 certificate SHA-256 digest: {fingerprint}")
    rl.verify_connect_apk(apk, fingerprint, "apksigner")
    with pytest.raises(rl.ReleaseError, match="pinned RemedyConnect signing certificate"):
        rl.verify_connect_apk(apk, "b" * 64, "apksigner")
    debug = "Signer #1 certificate DN: CN=RemedyUI debug"
    monkeypatch.setattr(rl, "_run", lambda *a, **k: f"{debug}\nSigner #1 certificate SHA-256 digest: {fingerprint}")
    with pytest.raises(rl.ReleaseError, match="Android development certificate"):
        rl.verify_connect_apk(apk, fingerprint, "apksigner")


def test_android_packaging_strips_development_signature_entries(tmp_path) -> None:
    from zipfile import ZipFile

    from scripts.prepare_connect_unsigned_apk import write_unsigned_payload

    packaged = tmp_path / "development.apk"
    with ZipFile(packaged, "w") as archive:
        archive.writestr("AndroidManifest.xml", "manifest")
        archive.writestr("META-INF/DEBUG.SF", "signature metadata")
        archive.writestr("META-INF/DEBUG.RSA", "signature payload")
        archive.writestr("META-INF/application.properties", "app metadata")
    unsigned = tmp_path / "unsigned.apk"
    write_unsigned_payload(packaged, unsigned)
    with ZipFile(unsigned) as archive:
        assert archive.namelist() == ["AndroidManifest.xml", "META-INF/application.properties"]
        assert archive.read("AndroidManifest.xml") == b"manifest"


def test_updater_signatures_stay_raw_minisign() -> None:
    """latest.json carries raw minisign text, whether Tauri wrapped it in base64 or not."""
    import base64

    rl = _release_local_module()
    raw = "untrusted comment: signature from tauri secret key\nRWQ...\ntrusted comment: t\nAAA\n"
    assert rl.unwrap_sig(base64.b64encode(raw.encode()).decode()) == raw
    assert rl.unwrap_sig(raw) == raw.strip()
    assert rl.unwrap_sig("") == ""
    assert rl.safe_asset_name("Remedy Desktop_1.2.0_x64-setup.exe") == "Remedy.Desktop_1.2.0_x64-setup.exe"


def test_reduced_gate_runs_only_the_lanes_docs_and_tests_need() -> None:
    """Docs- and test-only changes on top of a green tree run the checks lane
    plus the lanes that execute them; anything that can change what ships
    needs the full matrix."""
    prepush = _prepush_module()
    lanes = prepush.lanes_for_paths
    assert lanes(["README.md", "docs/manual/22-grove.md"]) == {"checks"}
    assert lanes(["desktop/src/help/articles/22-grove.md"]) == {"checks", "desktop"}
    assert lanes(["native/go/bundledskills/skills/x/SKILL.md"]) == {"checks", "native", "linux"}
    assert lanes(["tests/test_ci_matrix.py"]) == {"checks", "linux", "python"}
    assert lanes(["desktop/src/grove/head.test.ts"]) == {"checks", "desktop"}
    assert lanes(["desktop/src/components/X.test.tsx"]) == {"checks", "desktop"}
    assert lanes(["native/go/httpapi/partner_head_test.go"]) == {"checks", "native", "linux"}
    assert lanes(["desktop/remedyui/help/articles/22-grove.md"]) == {"checks", "remedyui"}
    assert lanes(["tests\\test_x.py"]) == {"checks", "linux", "python"}  # Windows separators

    # Anything that ships, builds, or is read by another stack: full matrix.
    for path in (
        "scripts/prepush.py",
        "native/zig/src/core.zig",
        "desktop/src/grove/GroveApp.tsx",
        "desktop/src/grove/head.test.ts.snap",
        "native/go/httpapi/partner_head.go",
        "connect/app/src/lib.rs",
        ".github/workflows/desktop-release.yml",
        "pyproject.toml",
        "tests/fixtures/connect/noise_ik_snow.json",
        "desktop/package.json",
    ):
        assert lanes([path]) is None, path
    assert lanes(["tests/test_x.py", "native/zig/src/core.zig"]) is None, "one shipping file widens to full"
    assert lanes([]) is None, "no diff means nothing to reduce from"
    assert set(prepush.ALL_LANE_KEYS) == {lane.key for lane in prepush.LANES}

    source = (ROOT / "scripts" / "prepush.py").read_text("utf-8")
    verify = source[source.index("def verify_tree(") :]
    assert "if only is None and not force:" in verify, "--force always runs the full matrix"
    assert 'record["reduced_from"] = reduced_from' in verify, "reduced runs say so in the record"
    assert "if only is None or reduced_from is not None:" in verify, "hand-picked --only never stamps"


def test_changelog_since_takes_every_unreleased_version() -> None:
    from scripts import release_local as rl

    log = """# Changelog

## [Unreleased]

## [2.3.0] - 2026-12-02

### Added

- Clean view.

## [2.2.0] - 2026-12-02

### Fixed

- Tool scripts.

## [2.1.22] - 2026-11-29

- Old.
"""
    out = rl.changelog_since(log, "2.3.0", "2.1.22")
    assert "#### 2.3.0 - 2026-12-02" in out and "#### 2.2.0 - 2026-12-02" in out
    assert "**Added**" in out and "- Tool scripts." in out
    assert "Old." not in out and "Unreleased" not in out
    notes = rl.main_notes("2.3.0", False, changes=out)
    assert "### Full changelog" in notes and "- Clean view." in notes


def test_skip_mac_ships_everything_but_the_mac_build() -> None:
    """--skip-mac publishes without the Mac files and leaves Macs out of
    latest.json (their updater stays put); --add-mac adds them later."""
    rl = _release_local_module()
    main, runtime, sums, _ = _good_sets(rl)
    main = [n for n in main if not n.endswith("_x64.dmg")]
    runtime = [n for n in runtime if ".app.tar.gz" not in n]
    manifest = rl.build_latest_json(
        version="1.2.0", installer_asset=main[0], windows_sig="w", appimage=main[2],
        linux_sig="l", darwin={}, pub_date="x", skip_mac=True,
    )
    assert not any(k.startswith("darwin") for k in manifest["platforms"])
    assert rl.check_release_sets("1.2.0", main, runtime, sums, manifest, skip_mac=True) == []
    assert rl.check_release_sets("1.2.0", main, runtime, sums, manifest), "a full release still needs the Mac files"
    assert "still building" in rl.main_notes("1.2.0", False, changes="", mac_later=True)
    assert rl._is_mac_job("build-desktop-macos (x64, macos-15-intel)") and not rl._is_mac_job("build-desktop")


def test_release_waits_for_the_run_of_the_tagged_commit() -> None:
    """A tag deleted and pushed again keeps its old runs under the same name:
    the release takes the run built from the tag's commit, never a stale one."""
    rl = _release_local_module()
    runs = [
        {"databaseId": 3, "headBranch": "v2.3.0", "headSha": "new", "status": "in_progress"},
        {"databaseId": 2, "headBranch": "v2.3.0", "headSha": "old", "status": "completed", "conclusion": "cancelled"},
        {"databaseId": 1, "headBranch": "v2.2.0", "headSha": "new", "status": "completed"},
    ]
    assert rl.pick_run(runs, "v2.3.0", "new")["databaseId"] == 3
    assert rl.pick_run(runs, "v2.3.0", "old")["databaseId"] == 2
    assert rl.pick_run(runs, "v2.3.0", "other") is None, "no run of this commit yet: keep waiting"
