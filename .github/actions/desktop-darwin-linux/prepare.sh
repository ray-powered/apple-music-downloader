#!/usr/bin/env bash
set -euo pipefail

# Apple-only resources must be rebuilt on macOS whenever their sources change.
case "$ARCH" in
  arm64) seed=414e17f9563abfa683e3d5c93a0153046315ac097b6d4bf5509584ced9e25fcf ;;
  amd64) seed=ace54b2f05b02e4e1c1226773d4d5c575630b5150c0c7f0bdda67aed4e4f967c ;;
  *) echo 'Unsupported macOS architecture' >&2; exit 1 ;;
esac
sources=$(cd apps/desktop && find AppIcon.icon macos/share-extension icon.png -type f -print0 |
  LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum)
if [[ ${sources%% *} != f8a3fc56d7f8391974202581b16324460f028cfb8a2997d0f53ac2c62fee9304 ]]; then
  echo 'Share extension or icons changed. Refresh both native archives and the source digest.' >&2
  exit 1
fi

mkdir -m700 "$WORK"
cd "$WORK"
fetch() {
  curl --fail --silent --show-error --location --retry 3 --proto '=https' "$1" -o "$2"
  echo "$3  $2" | sha256sum -c -
}
fetch https://github.com/LYJW131/apple-platform-rs/releases/download/linux-signing-v0.1.0/linux-signing-x86_64.tar.gz \
  tools.tar.gz 310fd25edb844d30321f1857c421fa59c2080db19697ea94a6674724ae98f3c8
tar xzf tools.tar.gz rcodesign mkdmg sign-notarize
./rcodesign --version

fetch "https://github.com/AMDL-Web/apple-music-downloader/releases/download/v2.8.0/amdl-desktop-2.8.0-darwin-$ARCH.tar.gz" \
  seed.tar.gz "$seed"
tar xzf seed.tar.gz --strip-components=2 AMDL.app/Contents/PlugIns/AMDLShareExtension.appex \
  AMDL.app/Contents/Resources/{Assets.car,AppIcon.icns}
rm -r PlugIns/AMDLShareExtension.appex/Contents/_CodeSignature
