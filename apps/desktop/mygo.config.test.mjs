import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {
  buildConfig,
  isPrereleaseVersion,
  resolveUpdaterDeltas,
} from './mygo.config.ts';

const DUMMY_PUB_KEY = Buffer.alloc(32, 7).toString('base64');

test('isPrereleaseVersion distinguishes prerelease suffixes from stable and build metadata', () => {
  assert.equal(isPrereleaseVersion('2.5.3'), false);
  assert.equal(isPrereleaseVersion('2.5.3+build.42'), false);
  assert.equal(isPrereleaseVersion('0.0.0'), false);
  assert.equal(isPrereleaseVersion('2.5.3-rc.4'), true);
  assert.equal(isPrereleaseVersion('2.5.3-beta.1+meta.1'), true);
  assert.equal(isPrereleaseVersion('2.5.3-rc.4 '), true);
});

test('buildConfig skips updater deltas for prerelease/RC versions and keeps MyGo default for stable', () => {
  const rc = buildConfig({
    DESKTOP_VERSION: '2.5.3-rc.4',
    MYGO_UPDATER_PUBLIC_KEY: DUMMY_PUB_KEY,
  });
  assert.equal(rc.version, '2.5.3-rc.4');
  assert.deepEqual(rc.updates, {
    publicKey: DUMMY_PUB_KEY,
    github: 'AMDL-Web/apple-music-downloader',
    deltas: 0,
  });

  const stable = buildConfig({
    DESKTOP_VERSION: '2.5.3',
    MYGO_UPDATER_PUBLIC_KEY: DUMMY_PUB_KEY,
  });
  assert.equal(stable.version, '2.5.3');
  assert.deepEqual(stable.updates, {
    publicKey: DUMMY_PUB_KEY,
    github: 'AMDL-Web/apple-music-downloader',
  });
  assert.equal('deltas' in stable.updates, false);
});

test('MYGO_UPDATER_DELTAS overrides default delta count and rejects invalid values', () => {
  assert.equal(resolveUpdaterDeltas('2.5.3-rc.4', { MYGO_UPDATER_DELTAS: '2' }), 2);
  assert.equal(resolveUpdaterDeltas('2.5.3', { MYGO_UPDATER_DELTAS: '0' }), 0);

  const overriddenRC = buildConfig({
    DESKTOP_VERSION: '2.5.3-rc.4',
    MYGO_UPDATER_PUBLIC_KEY: DUMMY_PUB_KEY,
    MYGO_UPDATER_DELTAS: '3',
  });
  assert.equal(overriddenRC.updates.deltas, 3);

  for (const bad of ['-1', 'abc', '1.5', '3x']) {
    assert.throws(
      () => resolveUpdaterDeltas('2.5.3-rc.4', { MYGO_UPDATER_DELTAS: bad }),
      /MYGO_UPDATER_DELTAS/,
    );
  }
});

test('buildConfig omits updates block when no updater key is configured and restricts Linux formats to deb', () => {
  const cfg = buildConfig({ DESKTOP_VERSION: '2.5.3-rc.4' });
  assert.equal('updates' in cfg, false);
  assert.deepEqual(cfg.urlSchemes, ['amdl']);
  assert.deepEqual(cfg.linux.formats, ['deb']);
  assert.equal(cfg.windows.installerInclude, 'windows/installer.nsh');
  assert.equal(cfg.macos.icon, 'AppIcon.icon');
  assert.equal(cfg.macos.dmgBackground, 'dmg-background.png');
  assert.equal(
    typeof cfg.macos?.infoPlist?.NSMotionUsageDescription,
    'string',
  );
  assert.ok(cfg.macos.infoPlist.NSMotionUsageDescription.trim().length > 0);
  assert.equal('entitlements' in cfg.macos, false);
  assert.equal('provisioningProfile' in cfg.macos, false);
});

test('buildConfig wires optional MACOS_ENTITLEMENTS, MACOS_PROVISIONING_PROFILE, and MACOS_SHARE_EXTENSION', () => {
  const cfg = buildConfig({
    DESKTOP_VERSION: '2.8.0',
    MACOS_ENTITLEMENTS: 'macos/entitlements.plist',
    MACOS_PROVISIONING_PROFILE: '/tmp/amdl.provisionprofile',
    MACOS_SHARE_EXTENSION: 'build/extensions/AMDLShareExtension.appex',
  });
  assert.equal(cfg.macos.entitlements, 'macos/entitlements.plist');
  assert.equal(cfg.macos.provisioningProfile, '/tmp/amdl.provisionprofile');
  assert.deepEqual(cfg.macos.extensions, [
    { path: 'build/extensions/AMDLShareExtension.appex' },
  ]);

  const plain = buildConfig({ DESKTOP_VERSION: '2.8.0' });
  assert.equal('extensions' in plain.macos, false);
});

test('macos/entitlements.plist is valid XML 1.0 without forbidden double-hyphen in comments', () => {
  const raw = fs.readFileSync(
    new URL('./macos/entitlements.plist', import.meta.url),
    'utf8',
  );
  for (const match of raw.matchAll(/<!--([\s\S]*?)-->/g)) {
    assert.equal(
      match[1].includes('--'),
      false,
      `XML comment in macos/entitlements.plist must not contain "--": ${match[0]}`,
    );
  }
  assert.match(raw, /<key>keychain-access-groups<\/key>/);
  assert.match(raw, /<string>2VTXNMR2GL\.me\.lyjw\.amdl<\/string>/);
});

test('macos/share-extension plists declare sandboxed com.apple.share-services extension', () => {
  const ent = fs.readFileSync(
    new URL('./macos/share-extension/entitlements.plist', import.meta.url),
    'utf8',
  );
  for (const match of ent.matchAll(/<!--([\s\S]*?)-->/g)) {
    assert.equal(
      match[1].includes('--'),
      false,
      `XML comment in share-extension entitlements must not contain "--": ${match[0]}`,
    );
  }
  assert.match(ent, /<key>com\.apple\.security\.app-sandbox<\/key>/);
  assert.doesNotMatch(ent, /get-task-allow/);

  const info = fs.readFileSync(
    new URL('./macos/share-extension/Info.plist.in', import.meta.url),
    'utf8',
  );
  assert.match(info, /<string>me\.lyjw\.amdl\.share<\/string>/);
  assert.match(info, /<string>com\.apple\.share-services<\/string>/);
  assert.match(info, /<string>ShareViewController<\/string>/);
  assert.match(info, /<key>NSExtensionActivationSupportsWebURLWithMaxCount<\/key>/);
});

test('AppIcon.icon/icon.json uses actool-valid specializations without invalid srgb color space', () => {
  const icon = JSON.parse(
    fs.readFileSync(new URL('./AppIcon.icon/icon.json', import.meta.url), 'utf8'),
  );
  // IconComposerFoundation's AssumedSVGColorSpace only accepts "display-p3";
  // omitting the key defaults to sRGB without crashing actool.
  assert.equal('color-space-for-untagged-svg-colors' in icon, false);
  // Base keys must not coexist with *-specializations or actool ignores dark variants.
  assert.equal('fill' in icon, false);
  assert.ok(Array.isArray(icon['fill-specializations']));
  assert.equal(icon['fill-specializations'].length, 2);
  assert.equal('appearance' in icon['fill-specializations'][0], false);
  assert.equal(icon['fill-specializations'][1].appearance, 'dark');

  const layers = icon.groups?.[0]?.layers ?? [];
  assert.equal(layers.length, 1);
  assert.equal('image-name' in layers[0], false);
  assert.equal('hidden' in layers[0], false);
  assert.equal('hidden-specializations' in layers[0], false);
  assert.deepEqual(layers[0]['image-name-specializations'], [
    { value: 'marks-light.svg' },
    { appearance: 'dark', value: 'marks-dark.svg' },
  ]);
});

test('the Linux RC hook signs before archiving and leaves native packaging alone', () => {
  const env = { DESKTOP_VERSION: '2.8.1-rc.1', MYGO_UPDATER_PUBLIC_KEY: DUMMY_PUB_KEY };
  const native = buildConfig(env);
  const linux = buildConfig({ ...env, AMDL_DARWIN_RC_DIR: '/runner/temp/rc' });
  assert.equal(native.macos.signCommand, undefined);
  assert.equal(linux.macos.icon, '/runner/temp/rc/Resources/Assets.car');
  assert.match(linux.macos.signCommand, /package\.py sign %1$/);
  assert.deepEqual(linux.updates, native.updates);
});
