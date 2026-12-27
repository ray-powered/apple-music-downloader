// How MyGo's CLI packages the desktop app (`make desktop`, `make desktop-web`).
// The fields are MyGo's: https://github.com/egoist/mygo/blob/main/docs/configuration.md
//
// Signed auto-updates (`mygo.Updater`) activate when MYGO_UPDATER_PUBLIC_KEY
// or MYGO_UPDATER_PRIVATE_KEY is set: the Ed25519 private key holds the 32-byte
// public key in its last 32 bytes, so CI only needs MYGO_UPDATER_PRIVATE_KEY.
//
// Prerelease / RC builds (semver versions with a prerelease suffix like
// 2.5.3-rc.4) set `updates.deltas = 0` by default to skip downloading previous
// release archives and generating bsdiff patches while still shipping signed
// full update archives and update-<os>-<arch>.json manifests. Stable builds
// keep MyGo's default (3 deltas); set MYGO_UPDATER_DELTAS=<n> to override.

export function resolveUpdaterPublicKey(
  env: Record<string, string | undefined> = process.env,
): string {
  const pub = env.MYGO_UPDATER_PUBLIC_KEY?.trim();
  if (pub) return pub;
  const priv = env.MYGO_UPDATER_PRIVATE_KEY?.trim();
  if (!priv) return "";
  const raw = Buffer.from(priv, "base64");
  return raw.length === 64 ? raw.subarray(32).toString("base64") : "";
}

export function isPrereleaseVersion(version: string): boolean {
  const core = version.trim().split("+", 1)[0];
  return core.includes("-");
}

export function resolveUpdaterDeltas(
  version: string,
  env: Record<string, string | undefined> = process.env,
): number | undefined {
  const raw = env.MYGO_UPDATER_DELTAS?.trim();
  if (raw !== undefined && raw !== "") {
    if (!/^\d+$/.test(raw)) {
      throw new Error(
        `MYGO_UPDATER_DELTAS must be a non-negative integer, got ${JSON.stringify(raw)}`,
      );
    }
    return Number.parseInt(raw, 10);
  }
  return isPrereleaseVersion(version) ? 0 : undefined;
}

export function buildConfig(
  env: Record<string, string | undefined> = process.env,
) {
  // The Makefile sets it from VERSION, without the leading v.
  const version = env.DESKTOP_VERSION?.trim() || "0.0.0";
  const updaterPublicKey = resolveUpdaterPublicKey(env);
  const updaterDeltas = updaterPublicKey
    ? resolveUpdaterDeltas(version, env)
    : undefined;

  const macosEntitlements = env.MACOS_ENTITLEMENTS?.trim() || "";
  const macosProvisioningProfile =
    env.MACOS_PROVISIONING_PROFILE?.trim() || "";
  const macosSigningIdentity = env.MACOS_SIGNING_IDENTITY?.trim() || "";
  const macosNotaryProfile = env.MACOS_NOTARY_PROFILE?.trim() || "";
  const macosNotaryKeychain = env.NOTARY_KEYCHAIN?.trim() || "";
  const macosShareExtension = env.MACOS_SHARE_EXTENSION?.trim() || "";
  const linuxSigning = env.AMDL_DARWIN_RC_DIR;
  const macosConfig = {
    icon: linuxSigning ? `${linuxSigning}/Resources/Assets.car` : "AppIcon.icon",
    ...(linuxSigning
      ? { signCommand: "python3 -B ../../.github/actions/desktop-darwin-linux/package.py sign %1" }
      : {}),
    dmgBackground: "dmg-background.png",
    infoPlist: {
      // Required by macOS TCC for CoreMotion CMHeadphoneMotionManager; without
      // it headtrack.Tracker.Start refuses to start (and TCC would SIGABRT).
      NSMotionUsageDescription:
        "AMDL uses headphone motion sensors for Spatial Audio head tracking.",
      // Required by macOS TCC for AudioQueueNewInput microphone capture.
      NSMicrophoneUsageDescription:
        "AMDL uses the microphone to recognize songs playing nearby.",
      // Required by macOS 14.2+ TCC for Core Audio Process Tap system audio capture.
      NSAudioCaptureUsageDescription:
        "AMDL captures system audio to recognize songs playing on your Mac.",
    },
    ...(macosEntitlements ? { entitlements: macosEntitlements } : {}),
    ...(macosProvisioningProfile
      ? { provisioningProfile: macosProvisioningProfile }
      : {}),
    ...(macosSigningIdentity ? { signingIdentity: macosSigningIdentity } : {}),
    ...(macosShareExtension
      ? { extensions: [{ path: macosShareExtension }] }
      : {}),
    ...(macosNotaryProfile
      ? {
          notarize: {
            keychainProfile: macosNotaryProfile,
            ...(macosNotaryKeychain ? { keychain: macosNotaryKeychain } : {}),
          },
        }
      : {}),
  };

  return {
    name: "AMDL",
    // The packages' file names: apart from the amdl command line's release
    // archives, and the Linux executable never shadows the amdl command.
    slug: "amdl-desktop",
    // macOS keys the app's permissions and window state on it: keep it.
    identifier: "me.lyjw.amdl",
    urlSchemes: ["amdl"],
    version,
    icon: "icon.png",
    out: "build",
    i18n: {
      dir: "locales",
      source: "en",
    },
    ...(updaterPublicKey
      ? {
          updates: {
            publicKey: updaterPublicKey,
            github: "AMDL-Web/apple-music-downloader",
            ...(updaterDeltas !== undefined ? { deltas: updaterDeltas } : {}),
          },
        }
      : {}),
    macos: macosConfig,
    linux: {
      comment: "Download music from Apple Music",
      categories: ["AudioVideo", "Audio"],
      // Ship only .deb + update .tar.gz; skip unused .rpm and PKGBUILD generation.
      formats: ["deb"],
      // Native UI only: the package needs GTK, not WebKitGTK.
      webview: false,
    },
    windows: {
      // %LOCALAPPDATA%\Programs\AMDL would be the command line's own
      // Programs\amdl, as Windows ignores case: its installer would replace
      // amdl.exe and its uninstaller remove the folder.
      installDirName: "AMDL Desktop",
      installerInclude: "windows/installer.nsh",
    },
  };
}

export default buildConfig();
