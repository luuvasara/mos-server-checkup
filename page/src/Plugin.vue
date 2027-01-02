<template>
  <v-container class="pa-0">
    <v-alert v-if="error" type="error" class="mb-4" closable @click:close="error = ''">{{ error }}</v-alert>
    <v-alert v-if="message" type="info" class="mb-4" closable @click:close="message = ''">{{ message }}</v-alert>
    <v-alert v-if="unreadable" type="error" class="mb-4">{{ unreadable }}</v-alert>
    <v-alert v-for="w in status?.warnings || []" :key="w" type="warning" class="mb-4 long">{{ w }}</v-alert>

    <v-card class="mb-4">
      <v-card-title>Now</v-card-title>
      <v-card-text>
        <p class="mb-3">{{ top.text }}</p>
        <p v-for="n in listNotes(status?.lists)" :key="n" class="mb-3 long">{{ n }}</p>
        <v-alert v-if="top.stale" type="error" variant="tonal" class="mb-3">No check has come for longer than it should have. See that the cron service runs.</v-alert>
        <div v-if="found.problems.length || found.advice.length" class="d-flex flex-column ga-1 mb-3 text-body-2 legend">
          <span v-for="(l, key) in levels" :key="key" class="d-inline-flex align-center ga-1">
            <v-icon :icon="l.icon" :color="key" size="18" />{{ l.means }}
          </span>
        </div>
        <v-alert v-for="i in found.problems" :key="i.key" :type="i.level === 'error' ? 'error' : 'warning'" variant="tonal" density="compact" class="mb-2 long">
          <template #prepend><Help :text="levels[i.level === 'error' ? 'error' : 'warning'].means" :icon="levels[i.level === 'error' ? 'error' : 'warning'].icon" :color="i.level === 'error' ? 'error' : 'warning'" size="24" /></template>
          <Finding :item="i" :busy="busy || !settings || !!unreadable" @ignore="ignore(i.key, true)" />
        </v-alert>
        <template v-if="found.advice.length">
          <p class="mt-2 mb-1">Advice: nothing is broken. No message is sent for these, except one for an outdated plugin.</p>
          <v-alert v-for="i in found.advice" :key="i.key" type="info" variant="tonal" density="compact" class="mb-2 long">
            <template #prepend><Help :text="levels.info.means" :icon="levels.info.icon" color="info" size="24" /></template>
            <Finding :item="i" :busy="busy || !settings || !!unreadable" @ignore="ignore(i.key, true)" />
          </v-alert>
        </template>
        <div class="d-flex flex-wrap align-center ga-2 mt-3">
          <v-btn color="primary" :loading="busy" @click="checkNow">Check now</v-btn>
          <v-btn variant="tonal" :disabled="busy" @click="test">Send a test message</v-btn>
          <Help text="Messages go through MOS notifications, so they reach whatever you set up there, ex. email or Telegram." />
        </div>
        <template v-if="saved.ignore.length">
          <p class="mt-4 mb-1">Ignored. Press one to have it checked again.</p>
          <v-chip v-for="k in saved.ignore" :key="k" class="mr-2 mb-2 long" closable :disabled="busy" :aria-label="`Stop ignoring ${name(k)}`" :close-label="`Stop ignoring ${name(k)}`" @click="ignore(k, false)" @click:close="ignore(k, false)">{{ name(k) }}</v-chip>
        </template>
      </v-card-text>
    </v-card>

    <v-card v-if="status" class="mb-4 messages">
      <v-card-title>Messages</v-card-title>
      <v-card-text>
        <p class="mb-3">What was sent, newest first, and how each stands. The list is kept on the flash drive in this plugin's folder and holds the last 200.</p>
        <p class="mb-3">MOS's own Notifications page does not say whether a problem is solved, and it is empty after a restart unless "Persist Notifications" is switched on under <a href="/mosSettings/system">MOS settings, System</a>.</p>
        <v-alert v-if="status.messages_note" type="warning" variant="tonal" density="compact" class="mb-3 long">{{ status.messages_note }}</v-alert>
        <p v-if="!status.messages?.length">No message has been sent.</p>
        <template v-else>
          <div class="d-flex flex-column ga-1 mb-3 text-body-2 legend">
            <span v-for="(s, key) in STANDINGS" :key="key" class="d-inline-flex align-center ga-1">
              <v-icon :icon="s.icon" :color="s.color" size="18" />{{ s.means }}
            </span>
          </div>
          <div v-for="(m, n) in status.messages.slice(0, all ? undefined : first)" :key="n" class="d-flex ga-2 mb-3 message">
            <Help :text="standingOf(m).means" :icon="standingOf(m).icon" :color="standingOf(m).color" size="24" />
            <div class="long">
              <div class="font-weight-medium">{{ m.title }}</div>
              <div class="text-body-2">{{ LEVELS[m.level] || m.level }}, sent {{ when(m.at) }}. {{ standing(m) }}.</div>
              <div v-if="m.text" class="text-body-2 text-medium-emphasis">{{ m.text }}</div>
            </div>
          </div>
          <v-btn v-if="status.messages.length > first" variant="text" @click="all = !all">{{ all ? `Show the newest ${first}` : `Show all ${status.messages.length}` }}</v-btn>
        </template>
      </v-card-text>
    </v-card>

    <template v-if="settings">
      <v-card class="mb-4">
        <v-card-title>Settings</v-card-title>
        <v-card-text>
          <Field v-slot="{ note }" id="f-enabled" label="Check this server" note="On, the default: MOS's cron runs the checks below. Off removes the job, and nothing is looked at or sent.">
            <v-switch id="f-enabled" v-model="settings.enabled" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-interval" label="How often" note="Default every 10 minutes, ex. 60 on a server where nobody would act sooner. No check wakes a sleeping disk, so a short time costs little.">
            <v-select id="f-interval" v-model="settings.interval_minutes" :items="intervals" variant="outlined" density="compact" hide-details :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-disks" label="Disk health" note="Alerts when a drive's own health test (SMART, which every hard disk and SSD keeps about itself) fails, or an NVMe drive (an SSD on the PCIe bus) reports a warning or media errors. MOS itself alerts for temperature and for rising SMART counts; those are not repeated here.">
            <v-switch id="f-disks" v-model="settings.disks" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-pools" label="Pools" note="Alerts for a ZFS pool that is degraded, has errors or is gone, a Btrfs pool with device errors or a missing drive, and a pool that should be mounted and is not.">
            <v-switch id="f-pools" v-model="settings.pools" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-fill" label="Warn when a ZFS pool is this full (%)" note="Default 90, from 50 to 99; 0 is off, ex. for a pool that a program keeps full on purpose. Only for ZFS pools that are not in MOS's pool list: for its own pools MOS warns already.">
            <v-text-field id="f-fill" v-model="settings.fill_percent" type="number" min="0" max="99" :disabled="!settings.pools" variant="outlined" density="compact" hide-details :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-containers" label="Containers" note="Alerts when a container that is meant to run (autostart, restart policy always or unless-stopped, or on-failure after ending with an error) stays stopped for two checks, or is unhealthy.">
            <v-switch id="f-containers" v-model="settings.containers" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-jobs" label="Cron jobs" note="Alerts when a job on MOS's cron page, one of MOS's own or one a plugin added ends with an error. The message names the job, never its command line.">
            <v-switch id="f-jobs" v-model="settings.jobs" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-ups" label="UPS monitoring" note="Alerts when monitoring of the UPS (the battery backup) is switched on and its program is not running. A UPS that stops answering is already reported by MOS.">
            <v-switch id="f-ups" v-model="settings.ups" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-space" label="Boot stick and memory" note="Alerts when less than a tenth is free on the boot stick (at most 1 GB counts), on / or /tmp, which are in memory, or less than a twentieth of the memory (at most 1 GB) can still be used for half an hour. The ZFS cache counts as free, as ZFS gives it back.">
            <v-switch id="f-space" v-model="settings.space" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-configuration" label="Settings that cause trouble later" note="Looks at settings, ex. container logs without a size limit, SSH with a password only, no scheduled settings backup, a certificate about to end. It changes nothing. Advice stays on this page; only warnings are sent.">
            <v-switch id="f-configuration" v-model="settings.configuration" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-notices-mos" label="Plugin warnings: MOS Hub list" :note="noticeNote('the keeper of the MOS Hub\'s list (ich777/mos-templates)', addresses.mos)">
            <v-switch id="f-notices-mos" v-model="settings.notices_mos" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <Field v-slot="{ note }" id="f-notices-luuvasara" label="Plugin warnings: luuvasara list" :note="noticeNote('the maker of this plugin (luuvasara/mos-templates)', addresses.luuvasara)">
            <v-switch id="f-notices-luuvasara" v-model="settings.notices_luuvasara" color="primary" hide-details density="compact" :aria-describedby="note" />
          </Field>
          <p v-for="l in status?.lists || []" :key="l.id" class="text-medium-emphasis mt-2 long">{{ l.label }}: {{ listLine(l) }}</p>
        </v-card-text>
      </v-card>
      <div class="d-flex flex-wrap align-center ga-3 mb-4">
        <v-btn color="primary" :loading="busy" :disabled="busy || !edited" @click="save">Save and apply</v-btn>
        <v-btn v-if="differs && !unreadable" variant="text" :disabled="busy" @click="discard">Discard changes</v-btn>
        <span class="text-medium-emphasis">{{ saveNote(unreadable, pending, differs) }}</span>
      </div>
    </template>
  </v-container>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue';
import { getSettings, program, saveSettings } from './api.js';
import { LEVELS, STANDINGS, byLevel, changed, copy, latest, listLine, listNotes, readSettings, saveDraft, saveNote, setIgnored, standing, standingOf, summary, when } from './state.js';
import Field from './Field.vue';
import Finding from './Finding.vue';
import Help from './Help.vue';

// The addresses are fixed in the program; these are only what the page says.
const addresses = {
  mos: 'https://raw.githubusercontent.com/ich777/mos-templates/master/plugin-notices.json',
  luuvasara: 'https://raw.githubusercontent.com/luuvasara/mos-templates/main/plugin-notices.json',
};
const noticeNote = (keeper, address) => `On, the default: warns when an installed plugin is on this list of outdated, vulnerable or rogue plugins, kept by ${keeper}. Read once a day and on Check now, from ${address}. Nothing about this server or its plugins is sent: it is an ordinary download, so GitHub sees the server's address. It only warns; nothing is removed, blocked or updated. Off removes its findings and the stored copy.`;
// The levels of findings: the icon, and in words what it and its colour mean.
const levels = {
  error: { icon: 'mdi-close-circle', means: 'Error: something is broken or unsafe now; a message is sent.' },
  warning: { icon: 'mdi-alert', means: 'Warning: it will cause trouble, or a check could not run; a message is sent.' },
  info: { icon: 'mdi-information', means: 'Advice: nothing is broken; it could be set up better.' },
};
const intervals = [5, 10, 15, 30, 60].map((value) => ({ value, title: `Every ${value} minutes` }));
const status = ref(null);
const first = 20;
const all = ref(false);
const settings = ref(null);
const saved = ref({ ignore: [] });
const unreadable = ref('');
const pending = ref(false); // saved, and the schedule not yet set
const busy = ref(false);
const error = ref('');
const message = ref('');
let timer;
let left = false;

const top = computed(() => summary(status.value, saved.value.ignore));
const found = computed(() => byLevel(status.value, saved.value.ignore));
// An unreadable file may always be written over.
const differs = computed(() => changed(settings.value, saved.value));
const edited = computed(() => !!unreadable.value || pending.value || differs.value);
const discard = () => { settings.value = copy(saved.value); };
const name = (key) => status.value?.ignored?.[key] || key;
// The two fields the page's changes work on.
const store = {
  get draft() { return settings.value; },
  get saved() { return saved.value; },
  set saved(v) { saved.value = v; },
  get pending() { return pending.value; },
  set pending(v) { pending.value = v; },
};

const attempt = async (fn) => {
  error.value = '';
  message.value = '';
  busy.value = true;
  try {
    await fn();
  } catch (e) {
    error.value = e.message;
  } finally {
    busy.value = false;
  }
};
const ask = latest(() => program('status'));
const refresh = () => ask((answer) => { status.value = answer; });
const checkNow = () => attempt(async () => {
  try {
    const answer = await program('check', '--report');
    if (answer.skipped) message.value = answer.skipped;
  } finally {
    await refresh();
  }
});
const test = () => attempt(async () => {
  await program('test');
  message.value = 'Sent. It should show in MOS notifications now.';
});
const ignore = (key, on) => attempt(() => setIgnored(store, key, on, saveSettings));
const save = () => attempt(async () => {
  const lists = (s) => `${s.notices_mos} ${s.notices_luuvasara}`;
  // after a save whose schedule failed, the switches can no longer be compared
  const switched = pending.value || lists(saved.value) !== lists(settings.value);
  await saveDraft(store, saveSettings, () => program('schedule'));
  unreadable.value = '';
  message.value = 'Saved.';
  // A list switched off takes its findings with it at once; one switched on is read.
  if (switched) await program('check', '--report');
  await refresh();
});

const follow = async () => {
  if (left) return;
  if (!busy.value && !document.hidden) {
    try {
      await refresh();
    } catch (e) {
      error.value = e.message;
    }
  }
  if (!left) timer = setTimeout(follow, 30000);
};

onMounted(async () => {
  await attempt(async () => {
    const read = await readSettings(getSettings);
    settings.value = read.settings;
    saved.value = JSON.parse(JSON.stringify(read.settings));
    unreadable.value = read.problem;
    await refresh();
  });
  if (!left) timer = setTimeout(follow, 30000);
});
onUnmounted(() => {
  left = true;
  clearTimeout(timer);
});
</script>

<style scoped>
/* Text in a tinted box: the tint, border and icon carry the colour, the words are read like any other. */
:deep(.v-alert--variant-tonal .v-alert__content) { color: rgb(var(--v-theme-on-surface)); }
.long { overflow-wrap: anywhere; }
</style>
