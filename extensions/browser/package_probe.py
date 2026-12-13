"""Offline staging for the development host. Never discovers installed profiles."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import stat
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
MANIFEST = "dev.manifold.probe.json"


def check(condition):
    if not condition:
        raise ValueError("probe package verification failed")


def checksum(data):
    return hashlib.sha256(data).hexdigest()


def build(directory, native):
    directory.mkdir(mode=0o700)
    check(native.is_file() and not native.is_symlink())
    raw = (HERE / "chrome/manifest.json").read_bytes()
    spec = json.loads(raw)
    key = base64.b64decode(spec["key"], validate=True)
    identity = "".join(chr(97 + int(x, 16)) for x in checksum(key)[:32])
    template = json.loads((HERE / "chrome/host.json.in").read_text())
    check(template["allowed_origins"] == ["chrome-extension://" + identity + "/"])
    check(spec["manifest_version"] == 3 and spec["incognito"] == "not_allowed")
    check(sorted(spec["permissions"]) == ["debugger", "nativeMessaging", "tabGroups"])
    check(spec["host_permissions"] == ["http://127.0.0.1/*"])
    check(not any(k in spec for k in ["content_scripts", "externally_connectable", "optional_host_permissions"]))
    with zipfile.ZipFile(directory / "probe.zip", "x") as archive:
        for name in ("manifest.json", "probe.js", "worker.js"):
            entry = zipfile.ZipInfo(name)
            entry.external_attr = 0o100644 << 16
            archive.writestr(entry, (HERE / "chrome" / name).read_bytes())
    host = directory / "manifold-browser-host"
    host.write_bytes(native.read_bytes())
    host.chmod(0o700)
    (directory / "host.json.in").write_text(json.dumps(template, sort_keys=True))
    hashes = {p.name: checksum(p.read_bytes()) for p in sorted(directory.iterdir())}
    (directory / "checksums.json").write_text(json.dumps(hashes, sort_keys=True))
    return hashes


def stage(directory, destination, approved):
    check(not destination.is_symlink() and destination.is_dir())
    for name in ("probe.zip", "host.json.in", "manifold-browser-host"):
        p = directory / name
        check(p.is_file() and not p.is_symlink() and checksum(p.read_bytes()) == approved[name])
    manifest = json.loads((directory / "host.json.in").read_text())
    manifest["path"] = str((directory / "manifold-browser-host").resolve())
    target = destination / MANIFEST
    data = json.dumps(manifest, sort_keys=True).encode()
    with tempfile.NamedTemporaryFile(dir=destination, delete=False) as tmp:
        tmp.write(data)
    try:
        os.replace(tmp.name, target)
    finally:
        Path(tmp.name).unlink(missing_ok=True)
    return checksum(data)


def lifecycle(native):
    # Only this function installs. All targets are inside a new private temp root.
    with tempfile.TemporaryDirectory(prefix="manifold-probe-") as tmp:
        root = Path(tmp)
        target = root / "NativeMessagingHosts"
        target.mkdir(mode=0o700)
        one, two = root / "one", root / "two"
        old, new = build(one, native), build(two, native)
        check(old == new)
        initial = stage(one, target, old)
        current = stage(two, target, new)
        check(initial != current)
        (two / "probe.zip").write_bytes(b"changed")
        try:
            stage(two, target, new)
        except ValueError:
            pass
        else:
            raise ValueError("accepted damaged package")
        registration = target / MANIFEST
        check(checksum(registration.read_bytes()) == current)
        check(stage(one, target, old) == initial)
        check(stat.S_IMODE(registration.stat().st_mode) == 0o600)
        registration.unlink()
        check(not list(target.iterdir()))
        print("PASS reproducible probe archive, staged upgrade, corruption rejection, rollback and unregister")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("native", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    if args.output:
        build(args.output, args.native)
    else:
        lifecycle(args.native)
