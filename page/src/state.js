// The page's handling of what it sends and receives, apart from the view, so it can be tested.
export const copy = (v) => JSON.parse(JSON.stringify(v));

export const DEFAULTS = {
  enabled: true, interval_minutes: 10, disks: true, pools: true, fill_percent: 90, containers: true, jobs: true, ups: true, space: true, configuration: true, notices_mos: true, notices_luuvasara: true, ignore: [],
};

// The fill level is 0 (off) or a whole percent from 50 to 99.
export function fillLevel(v) {
  const n = Math.round(Number(v));
  if (n === 0 && String(v).trim() !== '') return 0;
  return n >= 50 && n <= 99 ? n : 90;
}

// What is saved is what was sent: the form may change while the request runs.
// apply puts it into effect; when that fails, store.pending stays set so that Save can be
// pressed again, and Discard goes back to what the file now holds.
export async function saveDraft(store, send, apply = async () => {}) {
  store.draft.fill_percent = fillLevel(store.draft.fill_percent);
  const sent = copy(store.draft);
  await send(copy(sent));
  store.saved = sent;
  store.pending = true;
  await apply();
  store.pending = false;
}

// The line beside the Save button. After a schedule that could not be set, the
// settings are written: only changes made since are unsaved.
export function saveNote(unreadable, pending, differs) {
  if (!unreadable && differs) return 'Changes are not saved yet.';
  if (!unreadable && pending) return 'Saved, but the schedule is not set yet. Press Save and apply to try again.';
  return 'Writes the settings to the flash drive and sets the schedule.';
}

// Only the newest question's answer counts: an older one may arrive after it.
export function latest(ask) {
  let newest = 0;
  return async (put) => {
    newest += 1;
    const mine = newest;
    let answer;
    try {
      answer = await ask();
    } catch (e) {
      if (mine === newest) throw e;
      return;
    }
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
    return { settings: { ...s, ignore: Array.isArray(s.ignore) ? s.ignore : [] }, problem: '' };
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

// What the page says about one list of plugin problems.
export function listLine(list) {
  const entries = `${list.entries} ${list.entries === 1 ? 'entry' : 'entries'}`;
  const copy = list.updated ? `The copy dated ${list.updated}, ${entries}, is used.` : 'There is no earlier copy.';
  const read = list.read ? ` Last read ${when(list.read)}.` : '';
  switch (list.state) {
    case 'off': return 'Off.';
    case 'new': return 'On, not read yet.';
    case 'ok': return `On. Dated ${list.updated}, ${entries}.${read}`;
    case 'absent': return 'On. No list is published there yet.';
    case 'gone': return `On. Not published there any more. ${copy}${read}`;
    default: return `On. Could not be read: ${list.error}. ${copy}${read}`;
  }
}

// What the card of findings has to say about the lists, so that no finding about a
// plugin never reads as "checked and fine" when it was not.
export function listNotes(lists) {
  if (!lists?.length) return [];
  const on = lists.filter((l) => l.state !== 'off');
  if (!on.length) return ['Plugin warnings are off: installed plugins are not checked against any list.'];
  if (on.every((l) => !l.updated)) return ['No list of plugin problems has been read, so installed plugins have not been checked against one.'];
  return on.filter((l) => !l.updated).map((l) => `The ${l.label} has not been read, so its warnings are not known.`);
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

// How long something lasted, to the nearest sensible unit.
export function lasted(from, to) {
  const min = Math.round((new Date(to) - new Date(from)) / 60000);
  if (!(min >= 1)) return 'less than a minute';
  if (min < 60) return `${min} min`;
  if (min < 48 * 60) return `${Math.floor(min / 60)} h ${min % 60} min`;
  return `${Math.floor(min / 1440)} days`;
}

// How a message stands, in words.
export function standing(m) {
  switch (m.state) {
    case 'open': return `Open since ${when(m.at)}`;
    case 'solved': return `Solved ${when(m.end)}, after ${lasted(m.at, m.end)}`;
    case 'gone': return `No longer there, ${when(m.end)}`;
    case 'ignored': return 'Ignored';
    case 'off': return 'Closed: switched off';
    case 'replaced': return `Closed ${when(m.end)}: a newer version has no such check`;
    case 'updated': return `Replaced by a later message, ${when(m.end)}`;
    default: return 'Closed: the record of what was told was lost';
  }
}

// The three colours of the list, and what each means.
export const STANDINGS = {
  open: { icon: 'mdi-alert-circle', color: 'warning', means: 'Open: still so at the last check.' },
  solved: { icon: 'mdi-check-circle', color: 'success', means: 'Solved: a later check found it well again.' },
  closed: { icon: 'mdi-minus-circle', color: 'grey', means: 'Closed without being solved: ignored, switched off, removed or replaced.' },
};
export const standingOf = (m) => STANDINGS[m.state] || STANDINGS.closed;
export const LEVELS = { error: 'Error', warning: 'Warning', advice: 'Advice' };
