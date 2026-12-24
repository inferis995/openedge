// Every string of the Italian interface, in one file of the build (index.ts).
import base from './locales/it.json';
import { mergePages, type PageFiles } from './merge';

export default mergePages(base, import.meta.glob('./locales/it/*.json', { eager: true }) as PageFiles);
