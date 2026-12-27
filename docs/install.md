# Installing amdl without Docker

> Type: runbook

`amdl` is one binary: the command line, the MCP server, the terminal interface and
the backend with its web console. This page installs it on macOS, Linux or Windows and
runs the backend on the same machine. To run the backend in Docker instead, see
[deployment.md](deployment.md); `amdl` installed here can still talk to it.

Downloading needs only one thing on the machine that runs the backend:

- **The `amdl` binary (or the desktop app).** Releases build `amdl` for macOS, Linux, and
  Windows on both `amd64` and `arm64` (`DIST_TARGETS` in the `Makefile`). Apple Music
  device provisioning, Apple ID + 2FA sign-in, Hi-Res manifest resolution, and
  hardware-accelerated FairPlay AES-128-CBC decryption all run natively in-process via
  [amcore-hiro-go](https://github.com/SyngUp/amcore-hiro-go) (`CGO_ENABLED=0`).

No external wrapper daemon, `native-lite` runtime, QEMU, Docker, Linux user namespaces,
or `ffmpeg` are required.

## Install the binary

### macOS and Linux

```bash
curl -fsSL https://raw.githubusercontent.com/AMDL-Web/apple-music-downloader/main/deploy/install/install.sh | sh
```

The script (`deploy/install/install.sh`) downloads the latest release's archive for
the machine, checks it against the release's `SHA256SUMS`, and installs `amdl` into
`~/.local/bin`. It prints the line to add to `PATH` when that directory is not on it.
Options go after
`sh -s --`:

| Option | Effect |
| --- | --- |
| `--version v2.0.0` | Install that release instead of the latest; `2.0.0` works too |
| `--system` | Install into `/usr/local/bin`; the script says so before it runs `sudo` |
| `--bin-dir DIR` | Install into `DIR` |
| `--service` | Run `amdl service install` afterwards ([Run the backend](#run-the-backend)) |
| `--force` | Reinstall even when that version is already installed |
| `--dry-run` | Print the plan and change nothing |

```bash
curl -fsSL https://raw.githubusercontent.com/AMDL-Web/apple-music-downloader/main/deploy/install/install.sh | sh -s -- --service
```

### Windows

In PowerShell. The first statement turns on TLS 1.2, which Windows PowerShell 5.1 may
not offer by default and GitHub requires:

```powershell
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm https://raw.githubusercontent.com/AMDL-Web/apple-music-downloader/main/deploy/install/install.ps1 | iex
```

The script (`deploy/install/install.ps1`) does the same as the shell script, installs
`amdl.exe` into `%LOCALAPPDATA%\Programs\amdl` and adds that directory to the user's
`PATH`; terminals opened afterwards find it. To pass options, run it as a script block:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/AMDL-Web/apple-music-downloader/main/deploy/install/install.ps1))) -Service
```

Its options are `-Version`, `-InstallDir`, `-Service`, `-Force` and `-DryRun`. Releases
include both `windows_amd64` and `windows_arm64` archives (the script installs `amd64`,
which Windows on ARM also runs, or grab `windows_arm64` from Releases).

### Homebrew and Scoop

Stable releases publish a Homebrew formula to
[AMDL-Web/homebrew-tap](https://github.com/AMDL-Web/homebrew-tap) and a Scoop manifest to
[AMDL-Web/scoop-bucket](https://github.com/AMDL-Web/scoop-bucket) (`deploy/packaging/`)
that install the standalone `amdl` binary:

```bash
brew install amdl-web/tap/amdl
```

```powershell
scoop bucket add amdl https://github.com/AMDL-Web/scoop-bucket
scoop install amdl/amdl
```

`amdl.rb` and `amdl.json` are also attached directly to every GitHub release.

### By hand

Download `amdl_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows) and `SHA256SUMS` from
the [releases](https://github.com/AMDL-Web/apple-music-downloader/releases), check the
archive with `sha256sum -c SHA256SUMS --ignore-missing` (`shasum -a 256` on macOS,
`Get-FileHash` on Windows), and put `amdl` from it on your `PATH`.

## The desktop app

Each release also attaches the desktop app (`apps/desktop`), named after the release's
version. Stable releases ship all six desktop targets below; prerelease / RC
builds narrow desktop packages to macOS Apple Silicon (`darwin/arm64`), Windows
x64 (`windows/amd64`), and Linux x64 (`linux/amd64`). A prerelease's Debian
package is versioned with its suffix after a `~`, as
`2.0.0~rc.4`, and GitHub shows that `~` as a `.` in the file's name,
`amdl-desktop_2.0.0.rc.4_amd64.deb`; install the file by the name you downloaded:

| System | File | Install |
| --- | --- | --- |
| macOS, Apple silicon or Intel | `amdl-desktop-<version>-arm64.dmg` or `-amd64.dmg` | Open the disk image and drag AMDL to Applications |
| Windows, x64 or ARM64 | `amdl-desktop-setup-<version>-amd64.exe` or `-arm64.exe` (portable `.tar.gz` also attached) | Run the installer: it installs for the current user in `%LOCALAPPDATA%\Programs\AMDL Desktop`, apart from the command line's `Programs\amdl` |
| Debian, Ubuntu | `amdl-desktop_<version>_amd64.deb` or `_arm64.deb` | `sudo apt install ./amdl-desktop_<version>_<arch>.deb`, which brings GTK 4 (`libgtk-4-1 >= 4.14`) |
| Other Linux | `amdl-desktop-<version>-linux-amd64.tar.gz` or `-arm64.tar.gz` | Unpack it and run `amdl-desktop`; it needs GTK 4.14 or later |

- **macOS** packages are signed with an Apple Developer ID certificate and notarized,
  so they open directly without clearing quarantine attributes.
- **Windows** installers are not signed yet; SmartScreen says it protected the PC —
  choose More info, then Run anyway.
- **Linux** AAC and music video playback need GStreamer with its HTTP/HLS and
  decoder plugins. Install `gstreamer1.0-plugins-base`, `gstreamer1.0-plugins-good`,
  `gstreamer1.0-plugins-bad`, and `gstreamer1.0-libav` on Debian/Ubuntu, or
  `gst-plugins-base`, `gst-plugins-good`, `gst-plugins-bad`, and `gst-libav` on Arch.
- **Browser** Data Saver playback needs a secure context (HTTPS or localhost)
  and a browser with AAC support in WebCodecs.

On its first launch the app asks where downloads run: a remote AMDL server on your
network, or this computer (standalone mode). In standalone mode the app runs the full
pure-Go backend and `amcore-hiro-go` Apple Music engine directly in-process — sign in
with your Apple ID and 2FA right in the app, with no external wrapper, QEMU, Docker, or
runtime download. Afterwards Settings › Connection switches between standalone and a
remote server. No external runtime tools are required or bundled. The app keeps its
settings beside the backend's files ([Where files go](#where-files-go)), which
uninstalling the app leaves in place.

The desktop binary also includes the full `amdl` command-line tool, so installing
the desktop app does not require downloading a second CLI binary. Open
**Settings › General › Command-line tool** (or **AMDL › Install Command-Line Tool…**
in the macOS menu bar) to wire `amdl` into `PATH` without overwriting existing
installations:

- **macOS**: links `/usr/local/bin/amdl` (or `~/.local/bin/amdl` when running from
  `~/Applications`) to `AMDL.app/Contents/MacOS/AMDL`, prompting for macOS
  administrator authorization only when `/usr/local/bin` is not writable.
- **Windows**: adds `<installDir>\bin` (a thin console-subsystem `amdl.exe`
  launcher forwarding to `AMDL.exe`) to the current user's `PATH` and removes it
  automatically when uninstalling the desktop app.
- **Linux**: links `~/.local/bin/amdl` to `amdl-desktop` without root privileges.

Because `amdl` dispatches directly into the desktop binary, in-place desktop updates
keep the CLI on the same version automatically.

The desktop app checks for updates under Settings › Updates, with options to check
automatically, download updates in the background, and include prereleases. Releases
built with an Ed25519 update signing key (`MYGO_UPDATER_PRIVATE_KEY` from
`go tool mygo keygen`) attach signed update archives, delta patches (on stable releases), and per-platform
`update-<os>-<arch>.json` manifests so writable installs (the Windows installer, Linux
`.tar.gz` unpacked to a user folder, and writable macOS `.app` bundles) update in place
and restart. Upgrading across minor releases (or from a prerelease to stable) opens
directly onto the frame-1 post-update welcome guide (priority-ordered migration steps
followed by release highlights, with a top-right **Skip guide** option). System-wide installs such as the `.deb` package still check GitHub Releases
and open the release page to upgrade through the package manager.

`make desktop` builds the packages from a clone, for this machine or the
`DESKTOP_PLATFORMS` given, into `apps/desktop/build/`. It needs Node.js, which MyGo's
CLI reads `apps/desktop/mygo.config.ts` with; disk images are made on macOS only, and the
Windows installer where NSIS is installed.

### Built-in playback

The player ships and updates with the desktop app in both **This computer** and
**Remote server** modes. The [WebAssembly web console](deployment.md) at
`/wasm/` uses the same playback engine in your browser.

Select the artwork on a song search result to play it. On an album,
playlist or download job, select **Play all** to start with the first
playable track. To start further down the list, hover a track number and
select **Play**. The controls sit at the bottom of the sidebar, or in
the title bar when the sidebar is hidden. In the sidebar, select the speaker
to adjust the volume or **Play Queue** to jump to another song without
leaving the current page.

Select the current song to expand the player. Move the pointer inside the
window to reveal the corner controls. They fade when the pointer leaves
the window or stays still for three seconds.
Select **Lyrics** or **Play Queue** to show a panel, then select it again
to center the cover and controls. With lyrics open, use the language button
in the lower right to choose **Off**, **Pronunciation** or **Translation**.
The player remembers your choice and dims unavailable options for each song.
Translations follow the app language when the lyrics include that language.

Select the artist or album below the song title to open its page while the
music continues. Links use Apple Music catalog IDs in the song’s storefront.
When an ID is unavailable, the name stays plain text. Use **Space** or the
system media keys to control playback and **Esc** to return to browsing.
The badge below the timeline shows the playing file’s bit depth and sample
rate for ALAC and FLAC, or the encoded bitrate for AAC when available. Select
the badge to switch between available streams or a downloaded copy for this
song without changing your streaming defaults. Use **More codecs** to choose
which options appear in the menu and in what order.

**Settings › Playback** separates playback preferences from download settings.

- Streaming defaults to Hi-Res Lossless. Quality, fallback policy and the
  Dolby Atmos headphone or speaker mix apply from the next song. Atmos
  mixes use stereo AAC when available.
- **Use Listening History** is off by default. Turn it on to share new plays,
  including downloads, with the active Apple Music account for recommendations
  and Replay. With no eligible account, playback stays private. Turning it off
  stops new reports. AMDL never backfills plays made while it was off.
- Sound Check is on by default. The output list refreshes whenever you
  open it. On macOS, matching the device sample rate to the song can
  briefly interrupt other audio.
- New queues use gapless playback or a 3, 6 or 9 second crossfade.
- The streaming cache defaults to 512 MiB in the native desktop player. Clearing
  it leaves downloaded songs intact. If a song is playing, AMDL removes the
  active session’s lookup files when that queue closes.

The player follows the global animated artwork setting.

For troubleshooting, the desktop diagnostics export includes playback
state changes, media commands and failure categories in `desktop.log`.
Player events omit track titles, catalog IDs, file paths and stream URLs.

In **This computer** mode, completed ALAC, FLAC, and AAC downloads play without
signing in. If no playable copy is available (such as Atmos-only downloads),
playback uses an eligible Apple Music subscription and a separate cache for each account.
AMDL reuses the audio information that browsing already returned. It
starts a streaming session only when playback needs it and follows the
same media CDN selection as downloads. Changing the active account,
signing out or restarting the backend closes the session.
Linux requires a GStreamer AAC decoder such as the libav plugin for AAC playback.
Lyrics prefer adjacent `.ttml` or `.lrc` files, then the catalog.

In **Remote server** mode and the WebAssembly web console, the client uses
[POST `/api/v1/rpc/player`](api.md#player) to request stream information and
lyrics from `amdl serve`. Audio streams directly from Apple’s CDN to the client,
not from the server’s download folder. Keep the server, desktop app and hosted
Wasm bundle on matching versions. Playback is not available in the Preact
`/console/`, CLI, or demo.

<a id="try-it-without-a-wrapper"></a>

## Try it without signing in (simulate mode)

Simulate mode reads the real catalog and selects real media, then fakes the transfer,
decryption and file writes, so it needs no signed-in Apple Music account
([configuration.md](configuration.md#simulate-mode)). In an empty directory:

```bash
amdl serve
```

The first start creates `data/db/amdl.db` in the current directory and
serves the API and web console on `http://127.0.0.1:18080`. In a second terminal,
run the following commands and confirm the configuration change when prompted.
For unattended use, review the change with `--dry-run` before adding `--yes` to `amdl config set`.

```bash
export AMDL_URL=http://127.0.0.1:18080
amdl config set simulate.enabled=true
amdl download <album or song link> --wait
```

For another port, pass `amdl serve --listen 127.0.0.1:18081` (or set `AMDL_SERVER_LISTEN`)
and set `AMDL_URL` to match. In PowerShell, set each variable on a line of its own, such as
`$env:AMDL_URL = 'http://127.0.0.1:18080'`.
Stop the server with Ctrl-C and delete the directory when done.

<a id="the-wrapper"></a>
<a id="a-wrapper-amdl-runs"></a>

## Native Apple Music engine (in-process)

```bash
amdl service install          # runs the backend with native in-process Apple Music support
amdl wrapper login            # asks for the Apple ID, password and any two-step code
```

AMDL embeds [amcore-hiro-go](https://github.com/SyngUp/amcore-hiro-go) directly inside
the backend process (`CGO_ENABLED=0`) on **every** platform: Apple Music device
provisioning, Apple ID + 2FA sign-in, `media-user-token` exchange, Hi-Res manifest
resolution (`subPlaybackDispatch`), and hardware-accelerated FairPlay AES-128-CBC
decryption all run natively in pure Go over standard Go TLS with full system certificate
verification. There is no external wrapper daemon, no `native-lite` runtime download, no
QEMU guest, and no Linux user-namespace requirement.

| Host | Runtime |
| --- | --- |
| macOS arm64 (Apple Silicon) | native pure-Go in-process (`CGO_ENABLED=0`) |
| macOS amd64 (Intel Mac) | native pure-Go in-process (`CGO_ENABLED=0`) |
| Linux x86_64 | native pure-Go in-process (`CGO_ENABLED=0`) |
| Linux arm64 | native pure-Go in-process (`CGO_ENABLED=0`) |
| Windows x64 | native pure-Go in-process (`CGO_ENABLED=0`) |
| Windows arm64 | native pure-Go in-process (`CGO_ENABLED=0`) |

### Multi-account manager

Account state (device provisioning credentials and cached `session.json` AMP tokens) is
stored with `0600`/`0700` permissions in the backend's local account state directory
([Where files go](#where-files-go)). The in-process manager (`internal/wrapper#Open`)
supports up to 10 signed-in accounts across different storefronts, subscription status
checks, and remote device slot management directly in Go. You can sign in from the
command line (`amdl wrapper login`), the web console's **Account** page, or the desktop
app.

## Run the backend

As a background service that starts at login, the usual choice on a desktop:

```bash
amdl service install
amdl service status
amdl wrapper login
```

`service install --dry-run` prints what it would register and writes nothing. Pass
`--listen 0.0.0.0:18080` (or another `host:port`) when you want the service on a fixed
or LAN-reachable address instead of the default loopback port.
`status` prints the URL of the web console and API; the command line, the MCP server and
the terminal interface find the service without `--server`. The service, how it restarts
and how to stop it: [cli.md](cli.md#background-service).

Or in the foreground, in a directory of its own, which holds its config, database,
account state and downloads as in [Try it without signing in](#try-it-without-a-wrapper):

```bash
amdl serve
```

Or for one command at a time, without a service: `amdl --server embedded <command>`
([cli.md](cli.md#running-the-backend-in-amdl)).

Then check everything at once:

```bash
amdl doctor
```

It checks the server, its signed-in account readiness, storage layout, and the local
service, and prints a hint for each failure.

> **Cloud / VPS hosts**: if Apple's catalog API (`amp-api.music.apple.com`) returns `503`
> or rate-limits your server's datacenter IP, route control-plane requests through a local
> Cloudflare WARP SOCKS5 proxy via `catalog.proxy` — see
> [Catalog proxy (Cloudflare WARP)](deployment.md#catalog-proxy-cloudflare-warp) (Option 2
> covers bare-metal Linux servers).

## Where files go

| | macOS | Linux | Windows |
| --- | --- | --- | --- |
| Config, database, key cache, log | `~/Library/Application Support/AMDL/server` | `~/.config/AMDL/server` | `%AppData%\AMDL\server` |
| Native Apple Music accounts | `~/Library/Application Support/AMDL/accounts` | `~/.config/AMDL/accounts` | `%AppData%\AMDL\accounts` |
| Scratch files | `~/Library/Caches/AMDL` | `~/.cache/AMDL` | `%LocalAppData%\AMDL` |
| Downloads | `~/Music/AMDL` | `~/Music/AMDL` | `%UserProfile%\Music\AMDL` |
| Saved servers (`amdl context`) | `~/Library/Application Support/amdl/cli.yaml` | `~/.config/amdl/cli.yaml` | `%AppData%\amdl\cli.yaml` |

These follow `internal/local#DefaultDirs`; Linux honours `XDG_CONFIG_HOME` and
`XDG_CACHE_HOME`. The desktop app uses the same files. `download.downloads_dir` in the
config moves the downloads. `accounts/` stores each signed-in account's provisioning state
and cached `session.json` tokens (mode `0600`/`0700`); FairPlay keys are cached under
`server/db/keys/`.

## Upgrade

Run the install script again. It replaces the binary only when the version differs (or
with `--force` / `-Force`). A service that was running is stopped for the swap and
started on the new binary; if that fails, the script puts the previous binary back,
starts the service on it and exits with an error. A service you stopped stays stopped.
The service runs the stable path, `opt/amdl` for Homebrew and `current` for Scoop, so
package-manager upgrades keep it valid. With Homebrew
or Scoop, `brew upgrade amdl` or `scoop update amdl`, then
`amdl service stop` and `amdl service start`.

## Uninstall

```bash
amdl service uninstall
```

This stops the background service and removes its OS registration while leaving your
config, database, account state, and downloads in place. To remove an account before
uninstalling, run `amdl accounts delete <account_id>` (or delete the `accounts` directory
under [Where files go](#where-files-go)).

Then delete the binary: `~/.local/bin/amdl` (or `/usr/local/bin/amdl`), or
`%LOCALAPPDATA%\Programs\amdl` on Windows, where you also remove that directory from the
user `PATH`. With Homebrew or Scoop, `brew uninstall amdl` or `scoop uninstall amdl`.
The rest of [Where files go](#where-files-go) stays until you delete those directories to
remove the download history, account state, and settings.
