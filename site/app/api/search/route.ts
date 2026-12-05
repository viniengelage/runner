import { source } from '@/lib/source';
import { createFromSource } from 'fumadocs-core/search/server';

export const revalidate = false;

// One index per locale; the dialog searches the current one.
export const { staticGET: GET } = createFromSource(source);
