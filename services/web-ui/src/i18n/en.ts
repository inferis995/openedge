// Every string of the English interface, in one file of the build (index.ts).
import base from './locales/en.json';
import { mergePages, type PageFiles } from './merge';

export default mergePages(base, import.meta.glob('./locales/en/*.json', { eager: true }) as PageFiles);
