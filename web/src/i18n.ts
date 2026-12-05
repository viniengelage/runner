import { effect, signal } from '@preact/signals';

export type Lang = 'pt' | 'en';

const saved = localStorage.getItem('runner.lang');
/** The dashboard's language: English unless Portuguese was chosen in the toggle. */
export const lang = signal<Lang>(saved === 'pt' ? 'pt' : 'en');
effect(() => {
  localStorage.setItem('runner.lang', lang.value);
  document.documentElement.lang = lang.value === 'pt' ? 'pt-BR' : 'en';
});

/** BCP 47 tag for Intl. */
export const locale = () => (lang.value === 'pt' ? 'pt-BR' : 'en-US');

/**
 * Both languages side by side where the text is used. Reading lang.value
 * subscribes the component, so switching re-renders everything.
 */
export const tr = (pt: string, en: string) => (lang.value === 'pt' ? pt : en);
