import assert from 'node:assert/strict';
import test from 'node:test';
import { DEFAULTS, lasted, standing, standingOf, copy, fillLevel, latest, listLine, listNotes, readSettings, saveDraft, saveNote, setIgnored, summary, when } from '../src/state.js';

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
});

test('written but not applied: what is saved is known, and Save stays usable', async () => {
  const store = { draft: { ...copy(DEFAULTS), jobs: false }, saved: copy(DEFAULTS) };
  await assert.rejects(saveDraft(store, async () => {}, async () => { throw new Error('no schedule'); }));
  assert.equal(store.saved.jobs, false); // discarding may not bring back what the file no longer holds
  assert.equal(store.pending, true);
  await saveDraft(store, async () => {});
  assert.equal(store.pending, false);
});

test('an ignore list that is none gives an empty one', async () => {
  const r = await readSettings(async () => ({ ignore: {} }));
  assert.deepEqual(r.settings.ignore, []);
});

test('a failure of an older question is not shown over a newer answer', async () => {
  const waiting = [];
  const ask = latest(() => new Promise((done, fail) => waiting.push({ done, fail })));
  let shown;
  const first = ask((a) => { shown = a; });
  const second = ask((a) => { shown = a; });
  waiting[1].done('new');
  waiting[0].fail(new Error('old'));
  await Promise.all([first, second]);
  assert.equal(shown, 'new');
  const third = ask(() => {});
  waiting[2].fail(new Error('now')); // control: the newest one's failure is shown
  await assert.rejects(third);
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

test('a list says how it stands', () => {
  assert.equal(listLine({ state: 'off' }), 'Off.');
  assert.equal(listLine({ state: 'absent', entries: 0 }), 'On. No list is published there yet.');
  assert.equal(listLine({ state: 'ok', updated: '2026-12-30', entries: 1 }), 'On. Dated 2026-12-30, 1 entry.');
  assert.match(listLine({ state: 'gone', updated: '2026-12-30', entries: 2 }), /Not published there any more\. The copy dated 2026-12-30, 2 entries, is used\./);
  assert.match(listLine({ state: 'error', error: 'the answer was 500', entries: 0 }), /Could not be read: the answer was 500\. There is no earlier copy\./);
});

test('no finding about a plugin never reads as checked when it was not', () => {
  const read = { label: 'a list', state: 'ok', updated: '2026-12-30' };
  const absent = { label: 'other list', state: 'absent' };
  assert.deepEqual(listNotes([read, read]), []);
  assert.match(listNotes([{ state: 'off' }, { state: 'off' }])[0], /warnings are off/);
  assert.match(listNotes([absent, { state: 'off' }])[0], /have not been checked/);
  assert.match(listNotes([read, absent])[0], /other list has not been read/);
});

test('after a failed schedule the page does not call written settings unsaved', () => {
  assert.equal(saveNote(false, true, false), 'Saved, but the schedule is not set yet. Press Save and apply to try again.');
  assert.equal(saveNote(false, true, true), 'Changes are not saved yet.');
  assert.equal(saveNote(false, false, true), 'Changes are not saved yet.');
  assert.equal(saveNote(false, false, false), 'Writes the settings to the flash drive and sets the schedule.');
  assert.equal(saveNote(true, false, false), 'Writes the settings to the flash drive and sets the schedule.');
});

test('a message says how it stands', () => {
  const at = '2026-12-30T13:43:00Z';
  assert.equal(lasted(at, '2026-12-30T13:43:10Z'), 'less than a minute');
  assert.equal(lasted(at, '2026-12-30T16:00:00Z'), '2 h 17 min');
  assert.equal(lasted(at, '2027-01-03T13:43:00Z'), '4 days');
  assert.equal(standing({ state: 'open', at }), `Open since ${when(at)}`);
  assert.match(standing({ state: 'solved', at, end: '2026-12-30T14:00:00Z' }), /^Solved .*, after 17 min$/);
  assert.equal(standing({ state: 'ignored', at }), 'Ignored');
  assert.equal(standingOf({ state: 'replaced' }).color, 'grey');
  assert.equal(standingOf({ state: 'open' }).color, 'warning');
});
