// Adapted from the sibling projects go-playhead's and go-orbit's site/.vitepress/config.mts (Apache-2.0, same author).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vitepress';
import { withMermaid } from 'vitepress-plugin-mermaid';

const repo = 'https://github.com/aurimasniekis/go-chronicle';
const siteDir = fileURLToPath(new URL('..', import.meta.url));
const root = path.resolve(siteDir, '..');

export function githubSlug(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s_-]/gu, '')
    .replace(/\s/g, '-');
}

// ---------------------------------------------------------------------------------------------------------------------
// Where every heading of the repository's Markdown lives on the site.
//
// Almost no page is written in site/: a page includes files of the repository (docs/*.md, README.md, CONTRIBUTING.md,
// SECURITY.md), whole or by region (<!--@include: ../../docs/mcp.md#tools-->, between <!-- #region tools --> and
// <!-- #endregion tools --> in the file). Those files link to each other as they do on GitHub (mcp.md#restrictions,
// ../SECURITY.md, docs/terraform.md). The tables below are built from the pages themselves when the configuration
// loads, so a link is rewritten to the page and anchor that show its target, wherever a region was put. A link to a
// heading that no page shows fails the build, like a dead link.

interface Heading {
  line: number;
  slug: string;
}
interface Segment {
  file: string; // repository-relative, e.g. docs/mcp.md
  start: number; // first line, 0-based
  end: number; // after the last line
  whole: boolean;
}
interface Page {
  route: string;
  segments: Segment[];
  anchors: Set<string>;
}

const includeRE = /<!--\s*@include:\s*(.*?)\s*-->/g;
const plain = (s: string) =>
  s
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/`([^`]*)`/g, '$1')
    .replace(/\*\*?|__/g, '')
    .trim();

// headingsOf lists the ATX headings outside fenced code with their GitHub slugs (made unique over the lines given).
function headingsOf(lines: string[], seen = new Map<string, number>()): Heading[] {
  const out: Heading[] = [];
  let fence = '';
  lines.forEach((line, i) => {
    const f = line.match(/^\s{0,3}(`{3,}|~{3,})/);
    if (f) {
      if (!fence) fence = f[1];
      else if (f[1][0] === fence[0] && f[1].length >= fence.length) fence = '';
      return;
    }
    if (fence) return;
    const m = line.match(/^ {0,3}(#{1,6})\s+(.+?)\s*#*\s*$/);
    if (!m) return;
    out.push({ line: i, slug: unique(seen, githubSlug(plain(m[2]))) });
  });
  return out;
}

function unique(seen: Map<string, number>, slug: string): string {
  if (!seen.has(slug)) {
    seen.set(slug, 1);
    return slug;
  }
  let n = seen.get(slug)!;
  while (seen.has(`${slug}-${n}`)) n++;
  seen.set(slug, n + 1);
  seen.set(`${slug}-${n}`, 1);
  return `${slug}-${n}`;
}

function regionOf(lines: string[], name: string, file: string): [number, number] {
  const start = lines.findIndex((l) => l.trim() === `<!-- #region ${name} -->`);
  const end = lines.findIndex((l) => l.trim() === `<!-- #endregion ${name} -->`);
  if (start < 0 || end < start) throw new Error(`${file}: region "${name}" not found`);
  return [start + 1, end];
}

const fileLines = new Map<string, string[]>();
const linesOf = (file: string) => {
  if (!fileLines.has(file)) fileLines.set(file, fs.readFileSync(path.join(root, file), 'utf8').split(/\r?\n/));
  return fileLines.get(file)!;
};

const pages = new Map<string, Page>(); // by path relative to site/, e.g. guide/mcp.md
(function scan(dir: string) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    if (e.name.startsWith('.') || e.name === 'node_modules' || e.name === 'public' || e.name === 'scripts') continue;
    const p = path.join(dir, e.name);
    if (e.isDirectory()) scan(p);
    else if (e.name.endsWith('.md')) {
      const rel = path.relative(siteDir, p);
      const route = '/' + rel.replace(/(^|\/)index\.md$/, '$1').replace(/\.md$/, '');
      pages.set(rel, { route, segments: [], anchors: new Set() });
    }
  }
})(siteDir);

// target maps "docs/mcp.md#restrictions" to "/guide/approvals#restrictions", and "docs/mcp.md" to its main page.
const target = new Map<string, string>();
const fileHeadings = new Map<string, Heading[]>();
const headingsOfFile = (file: string) => {
  if (!fileHeadings.has(file)) fileHeadings.set(file, headingsOf(linesOf(file)));
  return fileHeadings.get(file)!;
};
const mainPage = new Map<string, { route: string; start: number; whole: boolean }>();

for (const [rel, page] of pages) {
  const src = fs.readFileSync(path.join(siteDir, rel), 'utf8');
  const seen = new Map<string, number>();
  let last = 0;
  const written = (text: string) => {
    for (const h of headingsOf(text.split('\n'), seen)) page.anchors.add(h.slug);
  };
  for (const m of src.matchAll(includeRE)) {
    written(src.slice(last, m.index));
    last = m.index! + m[0].length;
    const [, spec, region] = m[1].match(/^(.*?)(?:#([\w-]+))?$/)!;
    const file = path.relative(root, path.resolve(path.dirname(path.join(siteDir, rel)), spec));
    const lines = linesOf(file);
    const [start, end] = region ? regionOf(lines, region, file) : [0, lines.length];
    page.segments.push({ file, start, end, whole: !region });
    // Headings of the included lines take the page's slugs, numbered as the page numbers them.
    for (const h of headingsOfFile(file)) {
      if (h.line < start || h.line >= end) continue;
      const m2 = lines[h.line].match(/^ {0,3}#{1,6}\s+(.+?)\s*#*\s*$/)!;
      const slug = unique(seen, githubSlug(plain(m2[1])));
      page.anchors.add(slug);
      target.set(`${file}#${h.slug}`, `${page.route}#${slug}`);
    }
    // A heading just above a region (the page has its own title instead) leads to the top of the page.
    if (region) {
      let i = start - 2;
      while (i >= 0 && (lines[i].trim() === '' || /^<!-- #(end)?region [\w-]+ -->$/.test(lines[i].trim()))) i--;
      const h = headingsOfFile(file).find((x) => x.line === i);
      if (h && !target.has(`${file}#${h.slug}`)) target.set(`${file}#${h.slug}`, page.route);
    }
    const cur = mainPage.get(file);
    if (!cur || (!cur.whole && (!region || start < cur.start))) mainPage.set(file, { route: page.route, start, whole: !region });
  }
  written(src.slice(last));
}
for (const [file, p] of mainPage) target.set(file, p.route);

// rewriteDocLink maps a relative link of an included file to its place on the site, or returns undefined to leave the
// link alone. Site pages themselves link with absolute paths (/guide/mcp), which never match.
export function rewriteDocLink(href: string, pageRel: string): string | undefined {
  if (/^([a-z][a-z0-9+.-]*:|\/)/i.test(href)) return undefined;
  const page = pages.get(pageRel);
  if (!page) return undefined;
  const [, rawPath, rawHash = ''] = href.match(/^([^#]*)(?:#(.*))?$/)!;
  const hash = decodeURIComponent(rawHash);
  if (!rawPath) {
    if (!hash || page.anchors.has(hash)) return undefined;
    for (const s of page.segments) {
      const t = target.get(`${s.file}#${hash}`);
      if (t) return t;
    }
    throw new Error(`${pageRel}: the link #${hash} leads to no heading`);
  }
  // The link is relative to the file it was written in: the first included file it resolves from.
  let file: string | undefined;
  for (const s of page.segments) {
    const f = path.relative(root, path.resolve(root, path.dirname(s.file), rawPath));
    if (!f.startsWith('..') && fs.existsSync(path.join(root, f))) {
      file = f;
      break;
    }
  }
  if (file === undefined) return undefined; // VitePress reports it as a dead link
  if (target.has(file)) {
    if (!hash) return target.get(file);
    const t = target.get(`${file}#${hash}`);
    if (!t) throw new Error(`${pageRel}: the link ${href} leads to a heading that no page shows`);
    return t;
  }
  if (file === 'api/openapi.yaml') return '/reference/api';
  // A page written in site/ (site/development/publishing.md).
  const own = file.startsWith('site/') ? pages.get(file.slice('site/'.length)) : undefined;
  if (own) {
    if (hash && !own.anchors.has(hash)) throw new Error(`${pageRel}: the link ${href} leads to no heading`);
    return own.route + (rawHash ? '#' + rawHash : '');
  }
  const kind = fs.statSync(path.join(root, file)).isDirectory() ? 'tree' : 'blob';
  return `${repo}/${kind}/main/${file}${rawHash ? '#' + rawHash : ''}`;
}

// The repository's Markdown shows screenshots as plain images, so that they also render on GitHub:
//   ![alt](site/public/screenshots/approvals-dark.png "caption")
// On the site they become the <Shot> component (theme/Shot.vue), which shows the light or dark capture with the theme.
const attr = (s: string) => s.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;');
export function shotsFromImages(src: string): string {
  return src.replace(
    /!\[([^\]]*)\]\((?:\.\.\/)*site\/public\/screenshots\/([a-z0-9-]+?)-(?:light|dark)\.png(?:\s+"([^"]*)")?\)/g,
    (_, alt, name, caption) =>
      '<Shot name="' + name + '" alt="' + attr(alt) + '"' + (caption ? ' caption="' + attr(caption) + '"' : '') + ' />',
  );
}

const inlineTags = new Set([
  'a', 'abbr', 'b', 'badge', 'br', 'code', 'del', 'em', 'i', 'img', 'ins', 'kbd', 'mark', 's', 'shot', 'small',
  'span', 'strong', 'sub', 'sup', 'u', 'wbr',
]);

export default withMermaid(
  defineConfig({
    title: 'Chronicle',
    description:
      'Self-hosted calendar aggregation: Google and CalDAV calendars in one place, with per-calendar MCP policies, an approval queue for AI agents, and events for Pulse and webhooks.',
    lang: 'en-US',
    // GitHub Pages project site: https://aurimasniekis.github.io/go-chronicle/
    base: '/go-chronicle/',
    cleanUrls: true,
    lastUpdated: false,
    srcExclude: ['README.md'],
    // The quick start links to the server it starts on this machine (http://localhost:8090); every other dead link fails
    // the build.
    ignoreDeadLinks: 'localhostLinks',
    head: [
      ['link', { rel: 'icon', type: 'image/svg+xml', href: '/go-chronicle/logo.svg' }],
      ['link', { rel: 'icon', type: 'image/png', sizes: '32x32', href: '/go-chronicle/icons/favicon-32.png' }],
      ['link', { rel: 'apple-touch-icon', href: '/go-chronicle/icons/apple-touch-icon.png' }],
      ['meta', { name: 'theme-color', content: '#0C0E12' }],
    ],
    // Chronicle's web interface is dark by default with a light theme; so is the site.
    appearance: 'dark',
    markdown: {
      theme: { light: 'github-light', dark: 'github-dark-default' },
      // Heading anchors as GitHub makes them, so a link such as mcp.md#restrictions in ../docs resolves both in the
      // repository and here.
      anchor: { slugify: githubSlug },
      toc: { slugify: githubSlug },
      config: (md) => {
        md.core.ruler.before('normalize', 'chronicle-shots', (state) => {
          state.src = shotsFromImages(state.src);
        });
        // Placeholders such as <calendar> outside code are not HTML: show them as text instead of handing Vue an
        // unknown, unclosed element.
        md.renderer.rules.html_inline = (tokens, idx) => {
          const content = tokens[idx].content;
          const tag = content.match(/^<\/?([A-Za-z][\w-]*)/)?.[1].toLowerCase();
          return tag && !inlineTags.has(tag) ? md.utils.escapeHtml(content) : content;
        };
        // Inline code may wrap after _ . / and : so a long key, variable or path does not force a table wider than
        // the page. <wbr> adds no character, so copying the text is unchanged.
        const codeInline = md.renderer.rules.code_inline!;
        md.renderer.rules.code_inline = (tokens, idx, options, env, self) =>
          codeInline(tokens, idx, options, env, self).replace(
            /(<code[^>]*>)([\s\S]*?)(<\/code>)/,
            (_m, open, body, close) => open + body.replace(/([_./:])(?=[A-Za-z0-9{<&])/g, '$1<wbr>') + close,
          );
        const original = md.renderer.rules.link_open!;
        md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
          const href = tokens[idx].attrGet('href');
          const t = href ? rewriteDocLink(href, env.relativePath) : undefined;
          if (t) tokens[idx].attrSet('href', t);
          return original(tokens, idx, options, env, self);
        };
      },
    },
    // Mermaid is one large chunk, loaded only by the pages that draw a diagram.
    vite: { build: { chunkSizeWarningLimit: 4000 } },
    mermaid: {
      // A system font: Mermaid measures labels before a web font has loaded, which cuts them off.
      fontFamily: 'system-ui, -apple-system, "Segoe UI", Roboto, sans-serif',
    },
    themeConfig: {
      logo: { src: '/logo.svg', alt: '' },
      nav: [
        { text: 'Guide', link: '/guide/introduction' },
        { text: 'Operators', link: '/operators/install' },
        { text: 'Reference', link: '/reference/mcp-tools' },
        { text: 'Development', link: '/development/architecture' },
      ],
      sidebar: [
        {
          text: 'Guide',
          items: [
            { text: 'What is Chronicle?', link: '/guide/introduction' },
            { text: 'Quick start', link: '/guide/quick-start' },
            { text: 'Connecting calendars', link: '/guide/accounts' },
            { text: 'Policies and approvals', link: '/guide/approvals' },
            { text: 'MCP for agents', link: '/guide/mcp' },
            { text: 'Pulse and webhooks', link: '/guide/publishing' },
            { text: 'Terraform', link: '/guide/terraform' },
          ],
        },
        {
          text: 'Operators',
          items: [
            { text: 'Installation', link: '/operators/install' },
            { text: 'Configuration', link: '/operators/configuration' },
            { text: 'Single sign-on', link: '/operators/single-sign-on' },
            { text: 'Security', link: '/operators/security' },
            { text: 'Health and metrics', link: '/operators/metrics' },
            { text: 'Backup and retention', link: '/operators/backup' },
          ],
        },
        {
          text: 'Reference',
          items: [
            { text: 'MCP tools', link: '/reference/mcp-tools' },
            { text: 'Events catalogue', link: '/reference/events' },
            { text: 'HTTP API', link: '/reference/api' },
            { text: 'Terraform resources', link: '/reference/terraform' },
            { text: 'Configuration keys', link: '/operators/configuration#bootstrap-configuration' },
          ],
        },
        {
          text: 'Development',
          items: [
            { text: 'Architecture', link: '/development/architecture' },
            { text: 'Calendar model', link: '/development/calendar-model' },
            { text: 'Building and testing', link: '/development/building' },
            { text: 'Implementation status', link: '/development/status' },
            { text: 'Contributing', link: '/development/contributing' },
            { text: 'Security policy', link: '/development/security-policy' },
            { text: 'Publishing the site', link: '/development/publishing' },
          ],
        },
      ],
      outline: { level: [2, 3] },
      socialLinks: [{ icon: 'github', link: repo }],
      search: { provider: 'local' },
      footer: { message: 'Apache-2.0', copyright: '© 2026 Aurimas Niekis' },
    },
  }),
);
