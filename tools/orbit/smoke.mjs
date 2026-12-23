// Node 20+, no dependencies. Starts a private child on the loopback port,
// verifies the archive on a fresh process and cleans up only its own test data.
import { spawn } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { resolve, join } from 'node:path';
import { tmpdir } from 'node:os';
import { setTimeout as wait } from 'node:timers/promises';
import assert from 'node:assert/strict';
import { once } from 'node:events';
const exe = resolve(process.argv[2] || 'Orbit.exe'),
  base = 'http://127.0.0.1:7979';
const dir = await mkdtemp(join(tmpdir(), 'orbit-test-'));
let child;
const api = async (Action, Code = '', Key = '', opts = {}, expected = 200) => {
  const r = await fetch(base + '/api', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-Seat-Key': Key },
    body: JSON.stringify({ Action, Code, ...opts }),
  });
  assert.equal(r.status, expected, Action);
  return r.json();
};
async function boot() {
  if (
    await fetch(base + '/cases', { signal: AbortSignal.timeout(700) }).then(
      () => true,
      () => false,
    )
  )
    throw Error('Port 7979 is already in use. Stop the other copy before testing.');
  child = spawn(exe, ['serve', dir], { windowsHide: true, stdio: ['ignore', 'pipe', 'inherit'] });
  await Promise.race([
    once(child.stdout, 'data'),
    once(child, 'exit').then(() => {
      throw Error('server failed to start');
    }),
  ]);
  await wait(300);
  assert.equal(child.exitCode, null);
  assert.equal((await fetch(base + '/cases')).status, 200);
}
async function stop() {
  if (child && child.exitCode === null && !child.killed) {
    const exit = once(child, 'exit');
    child.kill();
    await exit;
  }
}
try {
  await boot();
  const a = await api('create'),
    b = await api('join', a.Code);
  assert.equal(b.Seat, 2);
  await api('join', a.Code, '', {}, 409);
  await api('sync', a.Code, '', {}, 403);
  await api('sync', a.Code, a.Key, { Score: 12 }, 400);
  let seq = 0;
  const sync = async (p, n, x) => api('sync', a.Code, p.Key, { Seq: n, X: x, Y: 0 });
  for (let n = 0; n < 79; n++) {
    seq++;
    const now = Date.now();
    const actions = [sync(b, seq, -0.3)];
    if (n < 32 || n >= 56) actions.push(sync(a, seq, 0.6));
    if (n === 45) actions.push(sync(a, 8, 1));
    await Promise.all(actions);
    await wait(Math.max(1, 49 - (Date.now() - now)));
  }
  await api('leave', a.Code, b.Key);
  for (let i = 0; i < 40; i++) {
    if ((await api('status', a.Code, a.Key)).Save === 'saved') break;
    await wait(40);
  }
  const rec = await api('record', a.Code, a.Key),
    last = rec.Frames.at(-1);
  assert.equal(last.Winner, 1);
  assert.equal(last.End, 'leave');
  assert(!JSON.stringify(rec).includes(a.Key) && !JSON.stringify(rec).includes(b.Key));
  assert.deepEqual(JSON.parse(await readFile(join(dir, 'duel-' + a.Code + '.json'), 'utf8')), rec);
  await stop();
  await boot();
  const p = await (await fetch(base + '/cases?id=' + a.Code)).json();
  assert.equal(p.Duel.Stops, 1);
  assert.equal(p.Duel.Resumes, 1);
  assert.equal(p.Duel.Stale, 1);
  assert.deepEqual(p.Duel.Record, rec);
  const altered = structuredClone(rec);
  altered.Frames[40].Target[0] -= 0.05;
  const post = (path, r) =>
    fetch(base + path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(r),
    });
  const bad = await post('/analyze', altered);
  assert.equal(bad.status, 422);
  assert.match(await bad.text(), /T41 Target/);
  const html = await (await post('/download', rec)).text();
  assert(html.includes('const local=false') && !html.includes(a.Key) && !html.includes(b.Key));
  console.log(
    JSON.stringify({
      Match: a.Code,
      Ticks: last.Tick,
      Stop: p.Duel.Stops,
      Resume: p.Duel.Resumes,
      Stale: p.Duel.Stale,
      Winner: last.Winner,
      RecoveredAfterRestart: true,
      InvalidTargetRejected: 41,
      OfflineBytes: Buffer.byteLength(html),
    }),
  );
} finally {
  await stop();
  await rm(dir, { recursive: true, force: true });
}
