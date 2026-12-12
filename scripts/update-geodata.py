#!/usr/bin/env python3
"""Refresh bundled geodata from verified official release assets (maintainer only)."""
import concurrent.futures
import gzip
import hashlib
import json
from pathlib import Path
import shutil
import tempfile
import urllib.request

ROOT = Path(__file__).resolve().parents[1] / "internal/core/geodata"
NAMES = {
    "geoip.dat": "GeoIP.dat",
    "geoip.metadb": "geoip.metadb",
    "geosite.dat": "GeoSite.dat",
    "GeoLite2-ASN.mmdb": "ASN.mmdb",
}


def get(url):
    request = urllib.request.Request(url, headers={"User-Agent": "Termihomo-geodata-maintenance"})
    with urllib.request.urlopen(request, timeout=90) as response:
        body = response.read((64 << 20) + 1)
    if len(body) > 64 << 20:
        raise ValueError("Asset exceeds 64 MiB")
    return body


def fetch(asset):
    body = get(asset["browser_download_url"])
    digest = hashlib.sha256(body).hexdigest()
    if asset.get("digest") != "sha256:" + digest or len(body) != asset["size"]:
        raise ValueError("Release asset verification failed: " + asset["name"])
    compressed = gzip.compress(body, compresslevel=9, mtime=0)
    entry = dict(name=NAMES[asset["name"]], source=asset["browser_download_url"],
                 sha256=digest, size=len(body), compressed=len(compressed))
    return entry, compressed


def recover_snapshot():
    backup = ROOT.with_name("geodata.previous")
    if not backup.exists():
        return
    if not ROOT.exists():
        backup.rename(ROOT)
        return
    entries = json.loads((ROOT / "manifest.json").read_bytes())
    if {entry["name"] for entry in entries} != set(NAMES.values()):
        raise ValueError("Incomplete snapshot. Previous snapshot retained.")
    for entry in entries:
        data = gzip.decompress((ROOT / (entry["name"] + ".gz")).read_bytes())
        if hashlib.sha256(data).hexdigest() != entry["sha256"]:
            raise ValueError("Invalid snapshot. Previous snapshot retained.")
    shutil.rmtree(backup)


def main():
    recover_snapshot()
    backup = ROOT.with_name("geodata.previous")
    release = json.loads(get("https://api.github.com/repos/MetaCubeX/meta-rules-dat/releases/latest"))
    assets = {asset["name"]: asset for asset in release["assets"]}
    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
        results = list(pool.map(fetch, [assets[name] for name in NAMES]))
    base = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/master/"
    license_body, readme = get(base + "LICENSE"), get(base + "README.md")
    upstream = "\n".join(line.rstrip() for line in readme.decode().splitlines()).rstrip() + "\n"
    manifest = json.dumps([entry for entry, _ in results], indent=2) + "\n"
    with tempfile.TemporaryDirectory(dir=ROOT.parent) as tmp:
        staged = Path(tmp) / ROOT.name
        shutil.copytree(ROOT, staged)
        for entry, compressed in results:
            (staged / (entry["name"] + ".gz")).write_bytes(compressed)
        (staged / "LICENSE").write_bytes(license_body)
        (staged / "UPSTREAM.md").write_bytes(upstream.encode())
        (staged / "manifest.json").write_bytes(manifest.encode())
        ROOT.rename(backup)
        try:
            staged.rename(ROOT)
        except BaseException:
            backup.rename(ROOT)
            raise
        shutil.rmtree(backup)
    for entry, _ in results:
        print(entry["name"], entry["size"], entry["sha256"])


if __name__ == "__main__":
    main()
