import { defineI18n } from 'fumadocs-core/i18n';

// The locale stays in every URL (/en/docs, /pt/docs): a static export has no
// proxy to hide it. A page missing in Portuguese falls back to English.
export const i18n = defineI18n({
  defaultLanguage: 'en',
  languages: ['en', 'pt'],
});

export type Lang = (typeof i18n.languages)[number];
