import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash, generateKeyPairSync, sign } from 'node:crypto';
import { mkdtempSync, mkdirSync, rmSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const action = fileURLToPath(new URL('../actions/desktop-darwin-linux/', import.meta.url));
const options = { skip: process.platform !== 'linux' };

test('stale native inputs fail before download or signing', options, (t) => {
  const cwd = mkdtempSync(join(tmpdir(), 'darwin-stale-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  mkdirSync(join(cwd, 'apps/desktop/macos/share-extension'), { recursive: true });
  mkdirSync(join(cwd, 'apps/desktop/AppIcon.icon'));
  writeFileSync(join(cwd, 'apps/desktop/icon.png'), 'updated');
  const result = spawnSync('bash', [join(action, 'prepare.sh')], {
    cwd, encoding: 'utf8', env: { PATH: process.env.PATH, ARCH: 'arm64' },
  });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /Share extension or icons changed/);
});

test('reject updates for a different CPU or with a different stapled ticket', options, (t) => {
  const cwd = mkdtempSync(join(tmpdir(), 'darwin-update-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  mkdirSync(join(cwd, 'AMDL.app/Contents'), { recursive: true });
  const ticket = join(cwd, 'AMDL.app/Contents/CodeResources');
  writeFileSync(ticket, 'first ticket');
  const archive = join(cwd, 'test.tar.gz');
  const tar = spawnSync('tar', ['czf', archive, 'AMDL.app'], { cwd });
  assert.equal(tar.status, 0, tar.stderr.toString());
  const { privateKey, publicKey } = generateKeyPairSync('ed25519');
  const key = publicKey.export({ type: 'spki', format: 'der' }).subarray(-32);
  writeFileSync(join(cwd, 'public'), key);
  const bytes = readFileSync(archive);
  const digest = createHash('sha256').update(bytes).digest();
  const statement = [
    'mygo-update-file-2', 'app me.lyjw.amdl', 'kind archive', 'target darwin-arm64',
    'version 2.8.1-rc.1', 'from ', 'sha256 ' + digest.toString('hex'), '',
  ].join('\n');
  writeFileSync(join(cwd, 'update.json'), JSON.stringify({
    version: '2.8.1-rc.1', size: bytes.length,
    url: 'https://github.com/AMDL-Web/apple-music-downloader/releases/download/v2.8.1-rc.1/test.tar.gz',
    signature: sign(null, digest, privateKey).toString('base64'),
    signature2: sign(null, Buffer.from(statement), privateKey).toString('base64'),
  }));
  const check = (target) => spawnSync('python3', ['-B', '-c', `
from verify import check_update
from pathlib import Path
import sys
check_update(Path.cwd(), Path('AMDL.app'), Path('test.tar.gz'), Path('update.json'),
             Path('public').read_bytes(), sys.argv[1], '2.8.1-rc.1')
`, target], { cwd, encoding: 'utf8', env: { PATH: process.env.PATH, PYTHONPATH: action } });
  const valid = check('darwin-arm64');
  assert.equal(valid.status, 0, valid.stderr);
  assert.notEqual(check('darwin-amd64').status, 0);
  writeFileSync(ticket, 'replacement ticket');
  assert.match(check('darwin-arm64').stderr, /Update differs from stapled app/);
});
