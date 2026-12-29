import assert from 'node:assert/strict';
import test from 'node:test';
import { DEFAULTS, copy, fillLevel, latest, readSettings, saveDraft, setIgnored, summary } from '../src/state.js';

test('fill level', () => {
  assert.equal(fillLevel(0), 0);
  assert.equal(fillLevel('85'), 85);
  assert.equal(fillLevel(''), 90);
  assert.equal(fillLevel(20), 90);
  assert.equal(fillLevel(100), 90);
});

test('ignoring saves only the ignored list', async () => {
  const store = { draft: { ...copy(DEFAULTS), jobs: false }, saved: copy(DEFAULTS) };
  let sent;
  await setIgnored(store, 'disk:S1', true, async (s) => { sent = s; });
  assert.deepEqual(sent.ignore, ['disk:S1']);
  assert.equal(sent.jobs, true);
  assert.deepEqual(store.draft.ignore, ['disk:S1']);
  assert.equal(store.draft.jobs, false);
  await setIgnored(store, 'disk:S1', false, async () => {});
  assert.deepEqual(store.saved.ignore, []);
});

test('a failed save changes nothing', async () => {
  const store = { draft: { ...copy(DEFAULTS), jobs: false }, saved: copy(DEFAULTS) };
  await assert.rejects(saveDraft(store, async () => { throw new Error('no'); }));
  assert.equal(store.saved.jobs, true);
  // nor when it was written and the schedule could not be set: the button stays usable
  await assert.rejects(saveDraft(store, async () => {}, async () => { throw new Error('no schedule'); }));
  assert.equal(store.saved.jobs, true);
});

test('unreadable settings give the defaults and say so', async () => {
  const r = await readSettings(async () => { throw new Error('gone'); });
  assert.equal(r.settings.disks, true);
  assert.match(r.problem, /gone/);
});

test('summary', () => {
  const now = Date.parse('2026-12-29T12:00:00Z');
  const items = [{ key: 'a', level: 'error' }, { key: 'b', level: 'warning' }, { key: 'c', level: 'advice' }];
  const base = { enabled: true, interval: 10, items, warnings: [], checked: '2026-12-29T11:55:00Z' };
  assert.match(summary(base, [], now).text, /^2 problems; 1 piece of advice\./);
  assert.match(summary(base, ['a'], now).text, /^1 problem;/);
  assert.match(summary({ ...base, items: [] }, [], now).text, /^Nothing is wrong\./);
  assert.match(summary({ ...base, items: [], warnings: ['x'] }, [], now).text, /^No problem found; not everything could be checked\./);
  const failed = [...items, { key: 'check:zfs', level: 'warning' }];
  assert.match(summary({ ...base, items: failed }, [], now).text, /^2 problems; 1 check could not run; 1 piece of advice\./);
  assert.match(summary({ ...base, items: [failed.at(-1)] }, [], now).text, /^No problem found; 1 check could not run\./);
  assert.equal(summary(base, [], now).stale, false);
  assert.equal(summary({ ...base, checked: '2026-12-29T11:00:00Z' }, [], now).stale, true);
  assert.match(summary({ enabled: false }).text, /off/);
});

test('an answer to an older question does not replace a newer one', async () => {
  const waiting = [];
  const ask = latest(() => new Promise((done) => waiting.push(done)));
  let shown;
  const first = ask((a) => { shown = a; });
  const second = ask((a) => { shown = a; });
  waiting[1]('new');
  waiting[0]('old');
  await Promise.all([first, second]);
  assert.equal(shown, 'new');
});

test('a page instead of data is an error, not an answer', async () => {
  globalThis.localStorage = { getItem: () => 'x' };
  globalThis.fetch = async () => new Response('<html>502</html>', { status: 502, statusText: 'Bad Gateway' });
  const { program } = await import('../src/api.js');
  await assert.rejects(program('status'), /502 Bad Gateway/);
});
