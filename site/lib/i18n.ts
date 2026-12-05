import { defineI18n } from 'fumadocs-core/i18n';

// The locale stays in every URL (/pt/docs, /en/docs): a static export has no
// proxy to hide it. A page missing in English falls back to Portuguese.
export const i18n = defineI18n({
  defaultLanguage: 'pt',
  languages: ['pt', 'en'],
});

export type Lang = (typeof i18n.languages)[number];
