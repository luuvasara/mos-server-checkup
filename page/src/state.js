// The page's handling of what it sends and receives, apart from the view, so it can be tested.
export const copy = (v) => JSON.parse(JSON.stringify(v));

export const DEFAULTS = {
  enabled: true, interval_minutes: 10, disks: true, pools: true, fill_percent: 90, containers: true, jobs: true, ups: true, space: true, configuration: true, ignore: [],
};

// The fill level is 0 (off) or a whole percent from 50 to 99.
export function fillLevel(v) {
  const n = Math.round(Number(v));
  if (n === 0 && String(v).trim() !== '') return 0;
  return n >= 50 && n <= 99 ? n : 90;
}

// What is saved is what was sent: the form may change while the request runs.
// apply puts it into effect; when that fails, the form stays unsaved and can be saved again.
export async function saveDraft(store, send, apply = async () => {}) {
  store.draft.fill_percent = fillLevel(store.draft.fill_percent);
  const sent = copy(store.draft);
  await send(copy(sent));
  await apply();
  store.saved = sent;
}

// Only the newest question's answer counts: an older one may arrive after it.
export function latest(ask) {
  let newest = 0;
  return async (put) => {
    newest += 1;
    const mine = newest;
    const answer = await ask();
    if (mine === newest) put(answer);
  };
}

// Ignores a problem or takes it back, saved at once; other choices in the form stay unsaved.
export async function setIgnored(store, key, on, send) {
  const change = (list) => (on ? [...new Set([...list, key])] : list.filter((k) => k !== key));
  const sent = copy({ ...store.saved, ignore: change(store.saved.ignore) });
  await send(copy(sent));
  store.saved = sent;
  store.draft.ignore = change(store.draft.ignore);
}

// The saved settings; if MOS cannot give them, the defaults and a sentence that says so.
export async function readSettings(get) {
  try {
    const s = { ...DEFAULTS, ...(await get()) };
    return { settings: { ...s, ignore: s.ignore || [] }, problem: '' };
  } catch (e) {
    return {
      settings: copy(DEFAULTS),
      problem: `The saved settings could not be read (${e.message}). The form shows the defaults: everything is checked. `
        + 'Save writes what the form shows over the old file.',
    };
  }
}

export function when(t) {
  const d = new Date(t);
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
}

// Whether the form differs from what is saved, as it would be saved.
export function changed(draft, saved) {
  const form = (s) => JSON.stringify({ ...s, fill_percent: fillLevel(s.fill_percent) });
  return !!draft && form(draft) !== form(saved);
}

// Findings by level, the worst first. Ignored ones are left out at once.
export function byLevel(status, ignore = []) {
  const items = (status?.items || []).filter((i) => !ignore.includes(i.key));
  const of = (level) => items.filter((i) => i.level === level);
  return { problems: [...of('error'), ...of('warning')], advice: of('advice') };
}

// The sentence at the top: what is known now. A check that could not run is
// never counted as all well.
export function summary(status, ignore = [], now = Date.now()) {
  if (!status) return { text: 'Reading the state.', stale: false };
  if (!status.enabled) return { text: 'Checking is switched off.', stale: false };
  if (!status.checked) return { text: 'Not checked since the server started.', stale: false };
  const { problems, advice } = byLevel(status, ignore);
  // A check that could not run is not a problem found: it is counted apart.
  const failed = problems.filter((i) => i.key.startsWith('check:')).length;
  const n = problems.length - failed;
  const count = (c, one, many) => (c ? `${c} ${c === 1 ? one : many}` : '');
  const partly = failed > 0 || (status.warnings || []).length > 0;
  const parts = [
    count(n, 'problem', 'problems') || (partly ? 'No problem found' : 'Nothing is wrong'),
    count(failed, 'check could not run', 'checks could not run') || (partly ? 'not everything could be checked' : ''),
    count(advice.length, 'piece of advice', 'pieces of advice'),
  ];
  const text = parts.filter(Boolean).join('; ');
  const age = (now - new Date(status.checked).getTime()) / 60000;
  return { text: `${text}. Last checked ${when(status.checked)}.`, stale: age > 2 * (status.interval || 60) + 3 };
}
