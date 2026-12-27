// A zero exit can mean no matches, a skipped package, or a green parent
// whose critical subtest never ran. Check each package's own JSON events.
export function checkGoTests(output, expected, allowSkip = () => false) {
  const problems = [];
  const results = new Map(Object.entries(expected).map(([pkg, required]) => [
    pkg, { required, passed: new Set(), skipped: new Map(), complete: false },
  ]));
  const reasons = new Map();
  for (const line of output.split('\n')) {
    if (!line.startsWith('{')) continue; // the local runner also captures stderr
    let event;
    try { event = JSON.parse(line); } catch {
      problems.push('invalid test JSON');
      continue;
    }
    const { Package: pkg, Test: name, Action: action, Output: text } = event;
    const result = results.get(pkg);
    if (!result) continue;
    const key = `${pkg}/${name}`;
    if (action === 'output' && name && text?.includes('.go:')) reasons.set(key, text.trim());
    if (action === 'pass') {
      if (name) result.passed.add(name);
      else result.complete = true;
    }
    if (action === 'fail') {
      const detail = reasons.get(key);
      problems.push(`failed ${name ? key : pkg}${detail ? ' (' + detail + ')' : ''}`);
    }
    if (action === 'skip') {
      const reason = reasons.get(key) || 'no reason';
      result.skipped.set(name, reason);
      if (!name || result.required.some((test) => name === test || name.startsWith(test + '/')) ||
          !allowSkip(pkg, name, reason)) {
        problems.push(`skipped ${name ? key : pkg} (${reason})`);
      }
    }
  }
  for (const [pkg, { required, passed, complete }] of results) {
    if (!complete) problems.push(`missing package pass for ${pkg}`);
    if (![...passed].some((name) => name.startsWith('Test') && !name.includes('/'))) {
      problems.push(`no passing tests in ${pkg}`);
    }
    for (const name of required) {
      if (!passed.has(name)) problems.push(`missing pass for ${pkg}/${name}`);
    }
  }
  return { problems, results };
}
