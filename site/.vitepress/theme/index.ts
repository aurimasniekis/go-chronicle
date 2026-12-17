// Adapted from the sibling projects go-playhead's and go-orbit's sites (Apache-2.0, same author).
import DefaultTheme from 'vitepress/theme';
import type { Theme } from 'vitepress';

// The fonts of the Chronicle web interface (web/src/styles/index.css), self-hosted.
import '@fontsource-variable/inter';
import '@fontsource-variable/jetbrains-mono';

import Shot from './Shot.vue';
import './custom.css';

export default {
  extends: DefaultTheme,
  enhanceApp({ app }) {
    app.component('Shot', Shot);
  },
} satisfies Theme;
