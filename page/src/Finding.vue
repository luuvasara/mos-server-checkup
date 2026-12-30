<template>
  <!-- the level colours the icon and the title; the text stays readable in both themes -->
  <p class="font-weight-bold">{{ item.title }}</p>
  <p class="text">{{ item.happened }} {{ item.why }}</p>
  <p class="text">What to do: {{ item.do }}</p>
  <div class="d-flex flex-wrap align-center column-gap-3">
    <span class="text text-caption">
      Since {{ when(item.since) }}<template v-if="item.source"> · <a :href="item.source" target="_blank" rel="noopener noreferrer" class="source">Why we say this</a></template>
      <template v-for="r in item.sources || []" :key="r.name + r.url"> · <a :href="r.url" target="_blank" rel="noopener noreferrer" class="source">Source, {{ r.name }}</a></template>
      <template v-if="(item.level !== 'advice' || item.announce) && !item.told && !item.pending"> · The notification is not sent yet; it is tried again.</template>
    </span>
    <span class="d-flex align-center ga-1">
      <v-btn v-if="item.link" variant="text" size="small" :href="item.link">Open the page</v-btn>
      <v-btn variant="text" size="small" :disabled="busy" @click="$emit('ignore')">Ignore</v-btn>
      <Help text="Ignore hides this one finding and stops its messages, ex. a container you stopped on purpose. It can be taken back below." />
    </span>
  </div>
</template>

<script setup>
import { when } from './state.js';
import Help from './Help.vue';

defineProps({ item: { type: Object, required: true }, busy: Boolean });
defineEmits(['ignore']);
</script>

<style scoped>
p { line-height: 1.4; margin: 0 0 2px; }
.text { color: rgb(var(--v-theme-on-surface)); }
.source { color: inherit; }
</style>
