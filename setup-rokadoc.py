"""Install the rokadoc CLI if needed and register its plugin with one client."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import zipfile


REPOSITORY = "github.com/yuma-shin/rokadoc-cli"
ROOT = Path(__file__).resolve().parent
CLIENTS = {"copilot": "install", "claude": "install", "codex": "add"}
MARKETPLACE = "rokadoc-tools"


def on_path(name, windows):
    filenames = (name + ".exe", name + ".cmd", name + ".bat") if windows else (name,)
    for directory in map(Path, os.get_exec_path()):
        if not directory.is_absolute():
            continue
        for filename in filenames:
            path = directory / filename
            if path.is_file() and os.access(path, os.X_OK):
                return path
    return None


def package_name(system, machine):
    systems = {"Windows": "windows", "Darwin": "darwin", "Linux": "linux"}
    architectures = {"amd64": "amd64", "x86_64": "amd64", "arm64": "arm64", "aarch64": "arm64"}
    target = systems.get(system)
    arch = architectures.get(machine.lower())
    if target is None or arch is None:
        raise ValueError(f"No rokadoc-cli package for {system} {machine}")
    suffix = ".zip" if target == "windows" else ".tar.gz"
    return f"rokadoc-cli-{target}-{arch}{suffix}"


def verify_package(archive, data):
    manifest = archive.with_name("SHA256SUMS").read_text(encoding="utf-8")
    hashes = []
    for line in manifest.splitlines():
        fields = line.split()
        if len(fields) == 2 and fields[1] == archive.name:
            hashes.append(fields[0])
    if len(hashes) != 1 or not re.fullmatch(r"[a-fA-F0-9]{64}", hashes[0]):
        raise ValueError(f"No unique SHA-256 checksum for {archive.name}")
    digest = hashlib.sha256()
    for block in iter(lambda: data.read(1024 * 1024), b""):
        digest.update(block)
    if digest.hexdigest() != hashes[0].lower():
        raise ValueError(f"SHA-256 checksum mismatch for {archive.name}")


def write_binary(data, is_zip, binary, output):
    # Copy only the expected regular file to a destination selected by the installer.
    if is_zip:
        with zipfile.ZipFile(data) as package:
            member = package.getinfo(binary)
            if member.is_dir() or stat.S_ISLNK(member.external_attr >> 16):
                raise ValueError("The ZIP does not contain a regular CLI binary")
            with package.open(member) as data:
                shutil.copyfileobj(data, output)
    else:
        with tarfile.open(fileobj=data, mode="r:gz") as package:
            member = package.getmember(binary)
            if not member.isfile():
                raise ValueError("The tar archive does not contain a regular CLI binary")
            with package.extractfile(member) as data:
                shutil.copyfileobj(data, output)


def install_binary(archive, destination):
    destination.parent.mkdir(parents=True, exist_ok=True)
    with archive.open("rb") as data, tempfile.TemporaryDirectory(prefix=".rokadoc-", dir=destination.parent) as temp:
        verify_package(archive, data)
        data.seek(0)
        staged = Path(temp) / destination.name
        with staged.open("xb") as output:
            write_binary(data, archive.suffix == ".zip", destination.name, output)
        staged.chmod(0o755)
        try:
            if sys.platform == "win32":
                # os.rename on Windows refuses to overwrite an existing file.
                staged.rename(destination)
            else:
                os.link(staged, destination)
        except FileExistsError:
            if not destination.is_file() or not os.access(destination, os.X_OK):
                raise


def get_archive(package, windows, download_dir):
    github = on_path("gh", windows)
    if github is None:
        raise ValueError("Install and authenticate GitHub CLI (gh), or use --package-dir")
    manifest = json.loads((ROOT / "plugins/rokadoc/plugin.json").read_text(encoding="utf-8"))
    tag = "v" + manifest["version"]
    subprocess.run([
        github, "release", "download", tag, "--repo", REPOSITORY,
        "--pattern", package, "--pattern", "SHA256SUMS", "--dir", download_dir,
    ], check=True)
    return download_dir / package


def marketplace_registered(client, frontend):
    output = subprocess.check_output(
        [frontend, "plugin", "marketplace", "list", "--json"], cwd=ROOT, encoding="utf-8",
    )
    result = json.loads(output)
    entries = result["marketplaces"] if client == "codex" else result
    registered = False
    for entry in entries:
        if entry["name"] != MARKETPLACE:
            continue
        if client == "copilot":
            source = entry["source"]
            local = source.startswith("Local: ")
            path = source.removeprefix("Local: ")
        elif client == "claude":
            local, path = entry["source"] == "directory", entry["path"]
        else:
            source = entry.get("marketplaceSource")
            local, path = source is None or source.get("sourceType") == "local", entry["root"]
        if not local or Path(path).resolve() != ROOT:
            raise ValueError(f"{MARKETPLACE} is already registered from a different source")
        registered |= client != "codex" or entry.get("marketplaceSource") is not None
    return registered


def setup(client, package_dir):
    system = platform.system()
    windows = system == "Windows"
    frontend = on_path(client, windows)
    if frontend is None:
        raise ValueError(f"Install {client} before running this setup")
    registered = marketplace_registered(client, frontend)

    if windows:
        folder = Path(os.environ["LOCALAPPDATA"]) / "rokadoc-cli" / "bin"
        destination = folder / "rokadoc-cli.exe"
    else:
        destination = Path.home() / ".local" / "bin" / "rokadoc-cli"
    executable = on_path("rokadoc-cli", windows)
    if executable is None and destination.is_file() and os.access(destination, os.X_OK):
        executable = destination
    if executable is None:
        package = package_name(system, platform.machine())
        if package_dir is not None:
            install_binary(package_dir / package, destination)
        else:
            with tempfile.TemporaryDirectory(prefix="rokadoc-download-") as temp:
                archive = get_archive(package, windows, Path(temp))
                install_binary(archive, destination)
        executable = destination
        print(f"Installed rokadoc-cli at {executable}", flush=True)
    else:
        print(f"Using existing rokadoc-cli at {executable}", flush=True)

    if not registered:
        subprocess.run([frontend, "plugin", "marketplace", "add", "./"], cwd=ROOT, check=True)
    subprocess.run([frontend, "plugin", CLIENTS[client], f"rokadoc@{MARKETPLACE}"], cwd=ROOT, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client", choices=CLIENTS)
    parser.add_argument("--package-dir", type=Path, help="use locally built packages and SHA256SUMS")
    args = parser.parse_args()
    try:
        setup(args.client, args.package_dir)
    except (OSError, ValueError, KeyError, subprocess.CalledProcessError, tarfile.TarError, zipfile.BadZipFile) as error:
        parser.exit(1, f"rokadoc setup: {error}\n")


if __name__ == "__main__":
    main()
