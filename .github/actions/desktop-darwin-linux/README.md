# macOS RCs on Ubuntu

Only release builds matching `vX.Y.Z-rc.N` with no explicit source ref take this route. An ordinary RC builds arm64. A full RC also builds amd64. Both jobs bypass runner probes and the native worker race. Stable, other prereleases and historical ref rebuilds keep the native workflow. A signing failure stops the release.

## Trust and build order

1. Before loading keys, check the source fingerprint and both download digests in [prepare.sh](prepare.sh). The Linux tools come from the [maintained source](https://github.com/LYJW131/apple-platform-rs/tree/linux-signing-v0.1.0/linux-signing). Only the native share extension and compiled icon resources are extracted from the pinned stable update. The previous main executable, provisioning profile and app signatures are excluded.
2. MyGo compiles the current checkout and embeds the updated extension and profile. Its signing hook applies the main and sandbox entitlements, signs nested code and the app, submits the app to Apple and staples it before MyGo signs the update. The updater key stays in the trusted MyGo build environment. Apple private keys pass through Linux memory descriptors. The build and signing processes share a runner account, so this job requires trusted source and an isolated ephemeral runner.
3. The image writer packages that app with a 144 dpi background. Sign, notarize and staple the DMG separately. Check both code identities, tickets, executable architecture, entitlements, update signatures and archive contents before uploading only the two packages and manifest.
4. Linux metadata checks cannot exercise Gatekeeper. After toolchain or native resource changes, mount each image read-only on a Mac. Check `hdiutil verify`, `codesign --verify --strict` (add `--deep` for apps), `xcrun stapler validate` and `spctl` for the image and both app copies. Check the DMG team, designated requirement, Finder layout and runtime flags, compare the mounted app with the update, and launch with isolated data.

## Refreshing pins

- For a tools upgrade, verify the signed tag in the fork, review the changes and dependency advisories, test the archive, then update its URL and SHA-256 together. The job requires x86-64 Linux with glibc 2.39+, Python 3.11+, OpenSSL 3 and ImageMagick.
- Changes under `apps/desktop/{AppIcon.icon,icon.png,macos/share-extension}` block this job until the new inputs have been compiled with Xcode. Use verified native archives for both architectures from the matching revision. Update the URLs, both archive hashes and the source digest together. From `apps/desktop`, compute the digest with the same pipeline used by prepare.sh.

```sh
find AppIcon.icon macos/share-extension icon.png -type f -print0 |
  LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum
```

The source digest only detects changes. Never update it to waive rebuilding native resources. To revert the RC route, select the native branch in desktop-release-matrix.mjs and update its routing tests.
