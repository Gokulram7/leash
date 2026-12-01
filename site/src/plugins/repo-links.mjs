// The docs live in the repo's docs/ folder and are written for GitHub, so they
// link to each other as relative .md files and to the rest of the repo by
// relative path. This Sätteri plugin rewrites those links for the website:
//   vault.md#kill-switch        -> /docs/vault/#kill-switch
//   ../charts/leash/values.yaml -> https://github.com/simplyzee/leash/blob/main/charts/leash/values.yaml
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const repoRoot = fileURLToPath(new URL('../../../', import.meta.url));
const docsRoot = path.join(repoRoot, 'docs');
const blobBase = 'https://github.com/simplyzee/leash/blob/main/';

export function rewriteRepoLink(url, fromFile) {
  if (!url || /^[a-z][a-z0-9+.-]*:/i.test(url) || url.startsWith('/') || url.startsWith('#')) return url;
  const [target, hash] = url.split('#');
  const abs = path.resolve(path.dirname(fromFile), target);
  const rel = path.relative(docsRoot, abs);
  const anchor = hash ? '#' + hash : '';
  if (!rel.startsWith('..') && /\.mdx?$/.test(rel)) {
    const slug = rel.split(path.sep).join('/').replace(/\.mdx?$/, '').replace(/(^|\/)index$/, '');
    return '/docs/' + (slug ? slug + '/' : '') + anchor;
  }
  return blobBase + path.relative(repoRoot, abs).split(path.sep).join('/') + anchor;
}

// A plugin factory: only documents under docs/ get the plugin.
export function repoLinks({ fileURL }) {
  if (!fileURL || fileURL.protocol !== 'file:') return null;
  const from = fileURLToPath(fileURL);
  if (!from.startsWith(docsRoot + path.sep)) return null;
  const fix = (node, ctx) => {
    const url = rewriteRepoLink(node.url, from);
    if (url !== node.url) ctx.setProperty(node, 'url', url);
  };
  return { name: 'leash-repo-links', link: fix, definition: fix };
}
