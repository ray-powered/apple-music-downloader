"""Build RCs only. MyGo must archive the *stapled* bundle before signing updates."""
import base64
import json
import os
import plistlib
import re
import shutil
import subprocess
import sys
from pathlib import Path

from verify import EXT, check_bundle, check_update, require

DESKTOP = Path(__file__).resolve().parents[3] / "apps/desktop"
APPLE = ("MACOS_CERTIFICATE", "MACOS_CERTIFICATE_PASSWORD", "MACOS_SIGNING_IDENTITY",
         "APPLE_NOTARY_KEY", "APPLE_NOTARY_KEY_ID", "APPLE_NOTARY_ISSUER_ID")


def required(name):
    value = os.environ.pop(name, "")
    if not value:
        raise SystemExit(f"Missing {name}")
    return value


def sign(work, apple, target, *options):
    subprocess.run([work / "sign-notarize", target, *options], check=True,
                   env={"PATH": "/usr/bin:/bin", **apple})


def sign_app(app):
    # MyGo calls this hook on the staging directory before generating the update.
    work = Path(os.environ["AMDL_DARWIN_RC_DIR"])
    shutil.copyfile(work / "Resources/AppIcon.icns", app / "Contents/Resources/AppIcon.icns")
    apple = json.loads(Path(os.environ["AMDL_SIGNING_FD"]).read_bytes())
    sign(work, apple, app, "--entitlements", DESKTOP / "macos/entitlements.plist",
         "--entitlements", f"Contents/{EXT}:{DESKTOP}/macos/share-extension/entitlements.plist")
    if not (app / "Contents/CodeResources").stat().st_size:
        raise SystemExit("Missing app ticket")


def build():
    arch, version = required("ARCH"), required("VERSION")
    if arch not in ("arm64", "amd64") or not re.fullmatch(r"v\d+\.\d+\.\d+-rc\.\d+", version):
        raise SystemExit("Expected darwin arm64/amd64 and vX.Y.Z-rc.N")
    commit, date = required("COMMIT"), required("BUILD_DATE")
    if not re.fullmatch("[0-9a-f]{7,40}", commit) or not re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ", date):
        raise SystemExit("Invalid build identity")
    work = Path(required("WORK")).resolve(strict=True)
    apple = {name: required(name) for name in APPLE}
    private = required("MYGO_UPDATER_PRIVATE_KEY").strip()
    raw = base64.b64decode(private, validate=True)
    public = os.environ.get("MYGO_UPDATER_PUBLIC_KEY", "").strip()
    require(len(raw) == 64 and (not public or base64.b64decode(public, validate=True) == raw[32:]),
            "MyGo key mismatch")
    team = re.search(r"\(([A-Z0-9]{10})\)$", apple["MACOS_SIGNING_IDENTITY"])
    require(team, "Missing Apple team ID")
    profile = work / "embedded.provisionprofile"
    profile.write_bytes(base64.b64decode("".join(required("MACOS_PROVISIONING_PROFILE").split()), validate=True))
    info = work / EXT / "Contents/Info.plist"
    plist = plistlib.loads(info.read_bytes())
    plist.update(CFBundleVersion=version[1:], CFBundleShortVersionString=version[1:])
    info.write_bytes(plistlib.dumps(plist))

    flags = f"-X amdl/internal/buildinfo.Version={version} -X amdl/internal/buildinfo.Commit={commit} -X amdl/internal/buildinfo.BuildDate={date}"
    # Keep Apple key material out of the environment of the compiler and MyGo.
    with os.fdopen(os.memfd_create("apple"), "wb") as stream:
        stream.write(json.dumps(apple).encode())
        stream.flush()
        env = dict(os.environ, AMDL_DARWIN_RC_DIR=str(work),
                   AMDL_SIGNING_FD=f"/proc/{os.getpid()}/fd/{stream.fileno()}",
                   DESKTOP_VERSION=version[1:], MYGO_LDFLAGS=flags, MYGO_UPDATER_DELTAS="0",
                   MYGO_UPDATER_PRIVATE_KEY=private, MACOS_PROVISIONING_PROFILE=str(profile),
                   MACOS_SHARE_EXTENSION=str(work / EXT))
        subprocess.run(["go", "tool", "mygo", "build", "-platform", f"darwin/{arch}"],
                       cwd=DESKTOP, env=env, check=True)

    stage = DESKTOP / "build" / f"darwin-{arch}"
    app = stage / "AMDL.app"
    dmg = stage / f"amdl-desktop-{version[1:]}-{arch}.dmg"
    background = work / "background.png"
    subprocess.run([shutil.which("magick") or "convert", DESKTOP / "dmg-background.png",
                    "-units", "PixelsPerInch", "-density", "144", background], check=True)
    layout = dict(fileName=dmg, title="AMDL", icon=app / "Contents/Resources/AppIcon.icns",
                  labelSize=14, iconSize=128, windowWidth=660, windowHeight=400,
                  background=background, contents=[
                      dict(type="dir", path=app, x=180, y=190),
                      dict(type="link", path="/Applications", x=480, y=185)])
    subprocess.run([work / "mkdmg"], input=json.dumps(layout, default=str), text=True, check=True)
    sign(work, apple, dmg)

    target = f"darwin-{arch}"
    archive = stage / f"amdl-desktop-{version[1:]}-{target}.tar.gz"
    manifest = stage / f"update-{target}.json"
    check_bundle(work, app, dmg, arch, version[1:], team[1])
    check_update(work, app, archive, manifest, raw[32:], target, version[1:])
    out = DESKTOP / "out"
    for folder, files in (("packages", (dmg, archive)), ("manifests", (manifest,))):
        (out / folder).mkdir(parents=True, exist_ok=True)
        for file in files:
            shutil.copyfile(file, out / folder / file.name)


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "sign":
        sign_app(Path(sys.argv[2]).resolve(strict=True))
    else:
        build()
