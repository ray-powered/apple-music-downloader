"""Release invariants that can be checked without mounting the image on macOS."""
import base64
import hashlib
import json
import plistlib
import subprocess
import tarfile

EXT = "PlugIns/AMDLShareExtension.appex"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def check_signature(work, path, identifier, flags, team, *markers):
    info = subprocess.check_output(
        [work / "rcodesign", "-C", "/dev/null", "print-signature-info", path], text=True)
    for marker in (f"identifier: {identifier}\n", f"team_name: {team}\n",
                   f"flags: CodeSignatureFlags({flags})", "slot: CMS Signature",
                   f'designated(3): 0: (identifier "{identifier}")', "anchor apple generic", *markers):
        require(marker in info, f"{path.name} missing {marker}")
    require("get-task-allow" not in info, f"Debug entitlement in {path.name}")


def check_bundle(work, app, dmg, arch, version, team):
    contents = app / "Contents"
    main = contents / "MacOS/AMDL"
    extension = contents / EXT / "Contents"
    share = extension / "MacOS/AMDLShareExtension"
    for directory, binary, identifier in ((contents, main, "me.lyjw.amdl"),
                                          (extension, share, "me.lyjw.amdl.share")):
        info = plistlib.loads((directory / "Info.plist").read_bytes())
        require(info["CFBundleIdentifier"] == identifier and
                info["CFBundleShortVersionString"] == info["CFBundleVersion"] == version,
                f"Wrong bundle identity or version for {identifier}")
        if binary == main:
            require(info["NSMotionUsageDescription"].strip(), "Missing motion usage description")
        else:
            require(info["NSExtension"]["NSExtensionPointIdentifier"] == "com.apple.share-services",
                    "Invalid Share Extension")
        # The release matrix emits a thin Mach-O per architecture.
        with binary.open("rb") as stream:
            cpu = {"arm64": "0c000001", "amd64": "07000001"}[arch]
            require(stream.read(8).hex() == "cffaedfe" + cpu, f"Wrong slice in {binary.name}")

    modules = subprocess.check_output(["go", "version", "-m", main])
    require(b"github.com/tetratelabs/wazero" not in modules, "Unexpected Wasm runtime")
    require(not (contents / "Resources/bin/ffmpeg").exists(), "Unexpected ffmpeg")
    require((contents / "CodeResources").stat().st_size, "Missing stapled ticket")
    require((contents / "embedded.provisionprofile").read_bytes() ==
            (work / "embedded.provisionprofile").read_bytes(), "Provisioning profile mismatch")
    check_signature(work, main, "me.lyjw.amdl", "RUNTIME", team, "keychain-access-groups",
                    f"<string>{team}.me.lyjw.amdl</string>")
    check_signature(work, share, "me.lyjw.amdl.share", "RUNTIME", team, "com.apple.security.app-sandbox")
    check_signature(work, dmg, dmg.stem, "0x0", team, "slot: Ticket (65538)")


def check_update(work, app, archive, manifest, public_key, target, version):
    metadata = json.loads(manifest.read_bytes())
    url = f"https://github.com/AMDL-Web/apple-music-downloader/releases/download/v{version}/{archive.name}"
    require(metadata["version"] == version and metadata["url"] == url and
            metadata["size"] == archive.stat().st_size, "Wrong update metadata")

    # MyGo verifies the digest and the signed, target-bound update.File statement.
    with archive.open("rb") as stream:
        digest = hashlib.file_digest(stream, "sha256")
    statement = (f"mygo-update-file-2\napp me.lyjw.amdl\nkind archive\ntarget {target}\n"
                 f"version {version}\nfrom \nsha256 {digest.hexdigest()}\n").encode()
    key = work / "update.der"
    key.write_bytes(bytes.fromhex("302a300506032b6570032100") + public_key)
    for field, message in (("signature", digest.digest()), ("signature2", statement)):
        sig, data = work / field, work / "message"
        sig.write_bytes(base64.b64decode(metadata[field], validate=True))
        data.write_bytes(message)
        subprocess.run(["openssl", "pkeyutl", "-verify", "-pubin", "-keyform", "DER",
                        "-inkey", key, "-rawin", "-in", data, "-sigfile", sig], check=True)

    expected = {str(path.relative_to(app.parent)): path for path in app.rglob("*") if path.is_file()}
    with tarfile.open(archive, "r:gz") as tar:
        for entry in tar:
            if entry.isdir():
                continue
            require(entry.isfile() and entry.name in expected, f"Unexpected archive entry {entry.name}")
            with expected.pop(entry.name).open("rb") as a, tar.extractfile(entry) as b:
                require(hashlib.file_digest(a, "sha256").digest() == hashlib.file_digest(b, "sha256").digest(),
                        f"Update differs from stapled app at {entry.name}")
    require(not expected, f"Missing files in update: {list(expected)}")
