import { defineCollection } from 'astro:content';
import { glob } from 'astro/loaders';
import { docsSchema } from '@astrojs/starlight/schema';

// The docs are the repo's top-level docs/ folder, so they read well on GitHub
// too. docs/install.md is served at /docs/install/, docs/index.mdx at /docs/.
export const collections = {
  docs: defineCollection({
    loader: glob({
      pattern: '**/[^_]*.{md,mdx}',
      base: '../docs',
      generateId: ({ entry }) => ('docs/' + entry.replace(/\.mdx?$/, '')).replace(/\/index$/, ''),
    }),
    schema: docsSchema(),
  }),
};
