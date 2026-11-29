"""Extract the unsigned Android payload from the packager's development APK."""

from __future__ import annotations

import argparse
import shutil
from copy import copy
from pathlib import Path
from zipfile import ZipFile


def is_signature_metadata(name: str) -> bool:
    parent, _, filename = name.upper().partition("/")
    return parent == "META-INF" and "/" not in filename and (
        filename == "MANIFEST.MF"
        or filename.startswith("SIG-")
        or filename.endswith((".SF", ".RSA", ".DSA", ".EC"))
    )


def write_unsigned_payload(source: Path, destination: Path) -> None:
    # A fresh ZIP excludes the APK signing block, which is outside its entries.
    # Exclude v1 signature entries explicitly and re-align before release signing.
    with ZipFile(source) as packaged, ZipFile(destination, "x") as unsigned:
        entries = packaged.infolist()
        if len({entry.filename for entry in entries}) != len(entries):
            raise ValueError(f"{source.name} contains duplicate APK entries")
        for entry in entries:
            if not is_signature_metadata(entry.filename):
                with packaged.open(entry) as payload, unsigned.open(copy(entry), "w") as output:
                    shutil.copyfileobj(payload, output)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    write_unsigned_payload(args.source, args.destination)


if __name__ == "__main__":
    main()
