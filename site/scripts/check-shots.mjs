// Adapted from the sibling projects go-playhead's and go-orbit's sites (Apache-2.0, same author).
// Fails when a page shows a screenshot that does not exist (both its -light and its -dark capture), when a <Shot> has
// no descriptive alt text, when the repository's Markdown points at a missing screenshot, or when public/screenshots
// holds a file that nothing shows.
import fs from 'node:fs';
import path from 'node:path';

const site = path.resolve(import.meta.dirname, '..');
const root = path.resolve(site, '..');
const shots = path.join(site, 'public', 'screenshots');
const bad = [];
const used = new Set();
const exists = (name) => ['light', 'dark'].every((v) => fs.existsSync(path.join(shots, `${name}-${v}.png`)));

const scan = (file) => {
  const rel = path.relative(root, file);
  const text = fs.readFileSync(file, 'utf8');
  for (const m of text.matchAll(/<Shot\b[^>]*>/g)) {
    const name = m[0].match(/\bname="([^"]+)"/)?.[1];
    if (!name) {
      bad.push(`${rel}: <Shot> without a name`);
      continue;
    }
    used.add(name);
    if (!/\balt="[^"]{10,}"/.test(m[0])) bad.push(`${rel}: <Shot name="${name}"> needs descriptive alt text`);
    if (!exists(name)) bad.push(`${rel}: screenshot ${name} is missing from site/public/screenshots (-light and -dark)`);
  }
  // Plain image references (the repository's Markdown shows screenshots without the component).
  for (const m of text.matchAll(/site\/public\/screenshots\/([a-z0-9-]+?)-(?:light|dark)\.png/g)) {
    used.add(m[1]);
    if (!exists(m[1])) bad.push(`${rel}: screenshot ${m[1]} is missing from site/public/screenshots (-light and -dark)`);
  }
};
const walk = (d) => {
  for (const e of fs.readdirSync(d, { withFileTypes: true })) {
    if (e.name === 'node_modules' || e.name.startsWith('.') || e.name === 'public') continue;
    const p = path.join(d, e.name);
    if (e.isDirectory()) walk(p);
    else if (p.endsWith('.md')) scan(p);
  }
};
walk(site);
walk(path.join(root, 'docs'));
for (const f of ['README.md', 'CONTRIBUTING.md', 'SECURITY.md']) scan(path.join(root, f));

const files = fs.existsSync(shots) ? fs.readdirSync(shots).filter((f) => f.endsWith('.png')) : [];
for (const f of files) {
  const m = f.match(/^([a-z0-9-]+?)-(light|dark)\.png$/);
  if (!m) bad.push(`site/public/screenshots/${f} is not named <name>-light.png or <name>-dark.png`);
  else if (!used.has(m[1])) bad.push(`site/public/screenshots/${f} is not shown on any page`);
}
if (bad.length) {
  console.error(bad.join('\n'));
  process.exit(1);
}
console.log(`screenshots ok (${files.length} files, ${used.size} shown)`);
