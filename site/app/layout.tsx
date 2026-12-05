import localFont from 'next/font/local';
import { Provider } from '@/components/provider';
import type { Metadata } from 'next';
import './global.css';

const sn = localFont({ src: './fonts/sn-pro.woff2', weight: '400 700', display: 'swap' });

export const metadata: Metadata = {
  title: { template: '%s · Runner', default: 'Runner: jobs em segundo plano com Go e Postgres' },
  description: 'Filas, retries, cron, limites e fluxos duráveis. Um binário em Go e um Postgres.',
};

export default function Layout({ children }: LayoutProps<'/'>) {
  return (
    <html lang="pt-BR" className={sn.className} suppressHydrationWarning>
      <body className="flex flex-col min-h-screen">
        <Provider>{children}</Provider>
      </body>
    </html>
  );
}
