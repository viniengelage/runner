import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';
import { uiTranslations } from 'fumadocs-ui/i18n';
import { BrandMark } from '@/components/brand';
import { i18n } from './i18n';
import { ptBR } from './pt-br';
import { appName, gitConfig } from './shared';

export const translations = i18n
  .translations()
  .extend(uiTranslations())
  .add({ pt: ptBR, en: { displayName: 'English' } });

export function baseOptions(locale: string): BaseLayoutProps {
  return {
    i18n,
    nav: {
      title: (
        <span className="inline-flex items-center gap-2 font-semibold">
          <BrandMark />
          {appName}
        </span>
      ),
      url: `/${locale}`,
    },
    githubUrl: `https://github.com/${gitConfig.user}/${gitConfig.repo}`,
  };
}
