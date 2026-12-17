<script setup lang="ts">
// Adapted from the sibling projects' sites (go-playhead, go-spaceman; Apache-2.0, same author).
import { withBase } from 'vitepress';

// A screenshot from public/screenshots: captures of the real web interface with sample calendars on a throwaway
// CalDAV server (scripts/take-shots.mjs). Chronicle has a dark and a light theme, so every shot has a -dark and a
// -light capture, and the one that matches the site's theme is shown.
defineProps<{ name: string; alt: string; caption?: string }>();
</script>

<template>
  <figure class="chronicle-shot">
    <img class="chronicle-light" :src="withBase(`/screenshots/${name}-light.png`)" :alt="alt" loading="lazy" width="1440" height="900" />
    <img class="chronicle-dark" :src="withBase(`/screenshots/${name}-dark.png`)" :alt="alt" loading="lazy" width="1440" height="900" />
    <figcaption v-if="caption">{{ caption }}</figcaption>
  </figure>
</template>
