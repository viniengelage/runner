import localFont from 'next/font/local';
import { RootProvider } from 'fumadocs-ui/provider/next';
import { i18nProvider } from 'fumadocs-ui/i18n';
import type { Metadata } from 'next';
import SearchDialog from '@/components/search';
import { i18n } from '@/lib/i18n';
import { translations } from '@/lib/layout.shared';
import '../global.css';

const sn = localFont({ src: './fonts/sn-pro.woff2', weight: '400 700', display: 'swap' });

export async function generateMetadata({ params }: LayoutProps<'/[lang]'>): Promise<Metadata> {
  const { lang } = await params;
  return lang === 'en'
    ? {
        title: { template: '%s · Runner', default: 'Runner: background jobs with Go and Postgres' },
        description: 'Queues, retries, cron, limits and durable workflows. One Go binary and a Postgres.',
      }
    : {
        title: { template: '%s · Runner', default: 'Runner: jobs em segundo plano com Go e Postgres' },
        description: 'Filas, retries, cron, limites e fluxos duráveis. Um binário em Go e um Postgres.',
      };
}

export function generateStaticParams() {
  return i18n.languages.map((lang) => ({ lang }));
}

export default async function Layout({ params, children }: LayoutProps<'/[lang]'>) {
  const { lang } = await params;
  return (
    <html lang={lang === 'pt' ? 'pt-BR' : 'en'} className={sn.className} suppressHydrationWarning>
      <body className="flex flex-col min-h-screen">
        <RootProvider search={{ SearchDialog }} i18n={i18nProvider(translations, lang)}>
          {children}
        </RootProvider>
      </body>
    </html>
  );
}
