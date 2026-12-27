import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

function keys(family, week, hash = 'sum', save = true) {
  const script = fileURLToPath(new URL('../actions/go/build-keys.sh', import.meta.url));
  const [key, , ...prefixes] = execFileSync('bash', [script, 'go1', hash, 'day', week, String(save)], {
    encoding: 'utf8',
    env: { ...process.env, RUNNER_OS: 'Linux', RUNNER_ARCH: 'X64', BUILD_FAMILY: family, BUILD_SCOPE: family },
  }).trim().split(/\r?\n/);
  return {
    key: key.slice('build_key='.length),
    accepts: cached => prefixes.slice(0, -1).some(prefix => cached.startsWith(prefix)),
  };
}

test('a writer cannot carry old Go objects across generations; PRs stay warm', {
  skip: process.platform === 'win32',
}, () => {
  for (const family of ['plain', 'cover', 'race', 'race-ui', 'dist', 'lint']) {
    const previous = keys(family, '2026-W53').key;
    const writer = keys(family, '2027-W01');
    const reader = keys(family, '2027-W01', 'sum', false);
    assert.equal(writer.key, reader.key);
    assert.ok(!writer.accepts(previous));
    assert.ok(reader.accepts(previous));
    assert.ok(writer.accepts(keys(family, '2027-W01', 'other-sum').key));
    assert.ok(!reader.accepts(keys('desktop', '2027-W01').key));
  }
  for (const family of ['desktop']) {
    assert.equal(keys(family, '2026-W53').key, keys(family, '2027-W01').key);
  }
});
