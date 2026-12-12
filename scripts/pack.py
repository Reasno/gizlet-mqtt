#!/usr/bin/env python3
"""Build a deterministic Gizlet service archive and verify its install contract."""
import hashlib
import ipaddress
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import stat
import struct
import subprocess
import sys
import tempfile
import tomllib
import zipfile

ROOT = Path(__file__).resolve().parents[1]
ENTRIES = {"entry": "bin/ha-mqtt", "settings": "bin/ha-mqtt-settings"}
REQUIRED_FILES = {"manifest.json", "CHECKSUMS", *ENTRIES.values()}
ICON_FILE = "icon.png"
PNG_512_HEADER = b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x02\x00\x00\x00\x02\x00"
STATIC_LICENSES = {
    "licenses/Go-BSD-3-Clause.txt",
    "licenses/project-MIT.txt",
    "licenses/tailscale-BSD-3-Clause.txt",
    "licenses/components.json",
}
LICENSE_MARKER = re.compile(r"LICEN[CS]E|NOTICE|COPYING|COPYRIGHT|^OFL|-OFL\.txt$", re.IGNORECASE)
LICENSE_SUFFIXES = {"", ".txt", ".md", ".html", ".c", ".def"}
LOCAL_PATH = re.compile(
    rb"(?:/(?:Users|home|root|(?:private/)?tmp|(?:private/)?var/folders)/[^\s/\x00]"
    rb"|[A-Za-z]:\\Users\\[^\s\\\x00])"
)
PRIVATE_HOST = re.compile(rb"(?:[A-Za-z0-9-]+\.)+ts\.net\b|homeassistant\.local\b", re.IGNORECASE)
BROKER_URL = re.compile(
    rb"(?:tcp|ssl|tls|mqtts?)://([^\s/\x00@]+@)?([A-Za-z0-9._-]+|\[[A-Fa-f0-9:]+\]):[0-9]+"
)
IPV4 = re.compile(rb"(?<![0-9.])(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?![0-9.])")
PRIVATE_NETWORKS = tuple(
    ipaddress.IPv4Network(cidr) for cidr in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10")
)
CREDENTIAL = re.compile(
    rb"-----BEGIN (?:[A-Z]+ )*PRIVATE KEY-----"
    rb"|eyJ[A-Za-z0-9_-]{5,}\.eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{20,}"
    rb"|tskey-[a-z]+-[A-Za-z0-9_-]{12,}"
)


def hash_bytes(data):
    return hashlib.sha256(data).hexdigest()


def package_output(spec):
    package, = spec["packages"]
    return ROOT / "dist" / f'{spec["id"]}-{spec["version"]}-{package["target"]}-{package["tier"]}.gzl'


def is_license(name):
    path = PurePosixPath(name)
    if name in STATIC_LICENSES:
        return True
    if len(path.parts) < 2 or path.parts[0] != "licenses":
        return False
    if path.parent == PurePosixPath("licenses/Rust-licenses"):
        return re.fullmatch(r"[A-Z][A-Za-z0-9.-]*\.txt", path.name) is not None
    return path.suffix.lower() in LICENSE_SUFFIXES and LICENSE_MARKER.search(path.name) is not None


def audit_content(name, data):
    # Report the member, without echoing potentially private values.
    if CREDENTIAL.search(data):
        raise ValueError(f"credential signature in {name}")
    if is_license(name):
        if b"\x00" in data:
            raise ValueError(f"expected license text in {name}")
        try:
            data.decode("utf-8")
        except UnicodeDecodeError:
            raise ValueError(f"expected UTF-8 license text in {name}") from None
        return
    if LOCAL_PATH.search(data):
        raise ValueError(f"local machine path in {name}")
    if PRIVATE_HOST.search(data):
        raise ValueError(f"private hostname in {name}")
    for match in BROKER_URL.finditer(data):
        if match[1]:
            raise ValueError(f"credentials in broker URL in {name}")
        host = match[2].lower()
        example = (b"example.invalid", b"example.com", b"example.net", b"example.org")
        if host not in {b"host", b"localhost", b"127.0.0.1", b"[::1]", *example} and not any(
            host.endswith(b"." + domain) for domain in example
        ):
            raise ValueError(f"non-example broker URL in {name}")
    for match in IPV4.finditer(data):
        try:
            addr = ipaddress.IPv4Address(match[0].decode("ascii"))
        except ipaddress.AddressValueError:
            continue
        if any(addr in network for network in PRIVATE_NETWORKS):
            raise ValueError(f"private IP address in {name}")


def objects(text):
    decoder = json.JSONDecoder()
    while text.strip():
        value, consumed = decoder.raw_decode(text.lstrip())
        text = text.lstrip()[consumed:]
        yield value


def elf(data):
    if data[:4] != b"\x7fELF" or data[4:6] != b"\x02\x01" or struct.unpack_from("<H", data, 18)[0] != 183:
        raise ValueError("expected a little-endian ELF64 ARM64 executable")


def licenses(stage, go_file, cargo_file):
    dest = stage / "licenses"
    shutil.copytree(ROOT / "licenses", dest, dirs_exist_ok=True)
    shutil.copy2(ROOT / "LICENSE", dest / "project-MIT.txt")
    components = []

    def collect(name, version, directory, declared):
        directory = Path(directory)
        slug = hash_bytes(f"{name}@{version}".encode())[:12]
        found = []
        # Source distributions put notices at their root or in license/font folders.
        for file in directory.rglob("*"):
            if not file.is_file() or file.is_symlink():
                continue
            rel = file.relative_to(directory)
            if any(part in (".git", "target", ".cache", "node_modules") for part in rel.parts):
                continue
            upper = file.name.upper()
            if not (upper.startswith(("LICENSE", "LICENCE", "COPYING", "NOTICE", "OFL", "COPYRIGHT")) or
                    "LICENSE" in upper or upper.endswith("-OFL.TXT")):
                continue
            out = dest / slug / rel
            out.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(file, out)
            found.append(str(out.relative_to(stage)))
        if not found:
            raise ValueError(f"no license text found for {name} ({directory})")
        components.append({"name": name, "version": version, "license": declared, "files": sorted(found)})

    build_info = subprocess.check_output(["go", "version", "-m", str(stage / "bin/ha-mqtt")], text=True)
    linked = {parts[1] for line in build_info.splitlines() if (parts := line.split()) and parts[0] == "dep"}
    collected = set()
    for module in objects(Path(go_file).read_text()):
        if module.get("Main") or module["Path"] not in linked:
            continue
        actual = module.get("Replace", module)
        collect(module["Path"], module.get("Version", ""), actual["Dir"], "see license text")
        collected.add(module["Path"])
    if linked != collected:
        raise ValueError("missing metadata for linked Go modules")
    goroot = Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip())
    go_license = goroot / "LICENSE"
    if not go_license.is_file() and goroot.name == "libexec":
        go_license = goroot.parent / "LICENSE"  # Homebrew keeps it outside GOROOT.
    shutil.copyfile(go_license, dest / "Go-BSD-3-Clause.txt")
    for package in json.loads(Path(cargo_file).read_text())["packages"]:
        if package["name"] == "ha-mqtt-settings":
            continue
        collect(package["name"], package["version"], Path(package["manifest_path"]).parent, package.get("license", ""))
    # Rust standard library and the cross linker's compiler runtime notices.
    sysroot = Path(subprocess.check_output(["rustc", "--print", "sysroot"], text=True).strip())
    rust_licenses = list((sysroot / "share/doc/rust").glob("LICENSE*")) + list((sysroot / "share/doc/rust").glob("COPYRIGHT*"))
    if not rust_licenses:
        raise ValueError("Rust toolchain license texts are missing")
    for file in rust_licenses:
        shutil.copyfile(file, dest / ("Rust-" + file.name))
    if (sysroot / "share/doc/rust/licenses").is_dir():
        shutil.copytree(sysroot / "share/doc/rust/licenses", dest / "Rust-licenses")
    zig = os.environ.get("ZIG", "zig")
    zig_env = json.loads(subprocess.check_output([zig, "env"], text=True))
    zigroot = Path(zig_env["lib_dir"]).parent
    collect("zig", subprocess.check_output([zig, "version"], text=True).strip(), zigroot, "MIT; compiler-rt and libunwind notices")
    (dest / "components.json").write_text(json.dumps(components, indent=2, ensure_ascii=False) + "\n")


def pack(stage, go_file, cargo_file):
    spec = tomllib.loads((ROOT / "gizlet.toml").read_text())
    package, = spec["packages"]
    manifest = {key: spec[key] for key in ("id", "name", "version", "kind", "description", "color", "runtime", "names", "descriptions")}
    manifest.update(package, schema=2)
    if spec.get("icon"):
        shutil.copyfile(ROOT / spec["icon"], stage / ICON_FILE)
        manifest["icon"] = ICON_FILE
    (stage / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
    licenses(stage, go_file, cargo_file)
    for key in ("entry", "settings"):
        elf((stage / package[key]).read_bytes())
    files = sorted(p for p in stage.rglob("*") if p.is_file())
    checksums = "".join(f"{hash_bytes(p.read_bytes())}  {p.relative_to(stage).as_posix()}\n" for p in files)
    (stage / "CHECKSUMS").write_text(checksums)
    files.append(stage / "CHECKSUMS")
    out = package_output(spec)
    out.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".pack-", dir=out.parent) as tmp:
        candidate = Path(tmp) / out.name
        with zipfile.ZipFile(candidate, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
            for file in sorted(files):
                name = file.relative_to(stage).as_posix()
                info = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
                info.create_system = 3
                mode = 0o755 if name in ENTRIES.values() else 0o644
                info.external_attr = (stat.S_IFREG | mode) << 16
                info.compress_type = zipfile.ZIP_DEFLATED
                archive.writestr(info, file.read_bytes())
        verify(candidate)
        candidate.replace(out)
    print(f"Verified {out}")
    print(out)


def verify(path):
    with zipfile.ZipFile(path) as archive:
        names = archive.namelist()
        if len(names) != len(set(names)) or any(
            n.startswith("/") or "\\" in n or ".." in PurePosixPath(n).parts or PurePosixPath(n).as_posix() != n
            for n in names
        ):
            raise ValueError("invalid archive paths")
        if not REQUIRED_FILES.issubset(names):
            raise ValueError("missing service package files")
        manifest = json.loads(archive.read("manifest.json"))
        allowed = REQUIRED_FILES
        if "icon" in manifest:
            if manifest["icon"] != ICON_FILE or ICON_FILE not in names:
                raise ValueError("invalid package icon")
            allowed = allowed | {ICON_FILE}
        for name in names:
            if name not in allowed and not is_license(name):
                raise ValueError(f"unexpected archive entry: {name}")
            if stat.S_IFMT(archive.getinfo(name).external_attr >> 16) != stat.S_IFREG:
                raise ValueError(f"nonregular archive entry: {name}")
        expected = {}
        for line in archive.read("CHECKSUMS").decode().splitlines():
            digest, name = line.split("  ", 1)
            expected[name] = digest
        if set(expected) != set(names) - {"CHECKSUMS"}:
            raise ValueError("incomplete checksum coverage")
        for name, digest in expected.items():
            data = archive.read(name)
            if hash_bytes(data) != digest:
                raise ValueError(f"checksum mismatch: {name}")
            if name == ICON_FILE:
                if not data.startswith(PNG_512_HEADER):
                    raise ValueError("expected a 512x512 PNG icon")
            else:
                audit_content(name, data)
        m = manifest
        if m["schema"] != 2 or m["kind"] != "service" or m["target"] != "aarch64-unknown-linux-gnu" or m["tier"] != "lite":
            raise ValueError("invalid service manifest")
        for key, name in ENTRIES.items():
            if m[key] != name:
                raise ValueError(f"unexpected {key} in service manifest")
            elf(archive.read(name))
            if not (archive.getinfo(name).external_attr >> 16) & 0o111:
                raise ValueError("entry is not executable")


if __name__ == "__main__":
    try:
        if len(sys.argv) == 3 and sys.argv[1] == "verify":
            verify(Path(sys.argv[2]))
            print(f"Verified {sys.argv[2]}")
        elif len(sys.argv) == 2 and sys.argv[1] == "verify-current":
            out = package_output(tomllib.loads((ROOT / "gizlet.toml").read_text()))
            if out.is_file():
                verify(out)
                print(f"Verified {out}")
        elif len(sys.argv) == 5 and sys.argv[1] == "pack":
            pack(Path(sys.argv[2]), sys.argv[3], sys.argv[4])
        else:
            raise SystemExit("usage: pack.py pack STAGE GO_METADATA CARGO_METADATA | verify FILE.gzl | verify-current")
    except ValueError as err:
        raise SystemExit(f"Package check failed: {err}") from None
