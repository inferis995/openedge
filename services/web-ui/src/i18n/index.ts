/// <reference types="vite/client" />
// i18n bootstrap.
//
// Strategy:
//  - Detection order: localStorage → navigator language → fallback ('en').
//  - Translations live as plain JSON under ./locales, merged by ./<lang>.ts.
//    Each language is a file of its own in the build, and a browser downloads
//    only the one it shows; main.tsx draws the page when it is there
//    (i18nReady), so there is no flash of untranslated text.
//  - Add a new language by dropping its files into ./locales, writing its
//    <lang>.ts, and adding it to `languages` below.
//
// Usage in a component:
//
//    import { useTranslation } from 'react-i18next';
//    const { t } = useTranslation();
//    return <button>{t('common.save')}</button>;
//
// Outside a component `i18n.t()` works too, but not while a module is being
// loaded: the strings are not there yet.
//
// String keys follow a "namespace.specific" convention; keep them stable —
// when a string ROUTE doesn't change, the key shouldn't either, otherwise
// every locale needs a re-translation.

import i18n, { type BackendModule } from 'i18next';
import { initReactI18next } from 'react-i18next';
import LanguageDetector from 'i18next-browser-languagedetector';
import { loadPart } from '@/lib/lazyPage';
import type { Tree } from './merge';

const languages: Record<string, () => Promise<{ default: Tree }>> = {
    en: () => import('./en'),
    it: () => import('./it'),
};

const files: BackendModule = {
    type: 'backend',
    init: () => { /* nothing to configure */ },
    read: (lang, _ns, done) => {
        // "it-IT" and the languages there is no translation for: nothing of
        // their own, i18next goes on to "it" or to the fallback.
        const load = languages[lang];
        if (!load) {
            done(null, {});
            return;
        }
        loadPart(load).then((m) => done(null, m.default), (err: Error) => done(err, null));
    },
};

/** Resolved when the language of the interface is loaded. */
export const i18nReady = i18n
    .use(files)
    .use(LanguageDetector)
    .use(initReactI18next)
    .init({
        // Italian has every string English has (navigation.test.ts checks
        // it), so it does not need the English file as well.
        fallbackLng: { it: [], default: ['en'] },
        // 'localStorage' first → operator's choice persists across reloads
        // 'navigator' second → first-visit picks the browser language
        detection: {
            order: ['localStorage', 'navigator'],
            caches: ['localStorage'],
            lookupLocalStorage: 'openedge.lang',
        },
        interpolation: {
            // React already escapes; double-escaping mangles the placeholders.
            escapeValue: false,
        },
        // Missing keys log a warning in dev and return the key itself in
        // prod — never display "undefined" in the UI.
        returnNull: false,
    });

export default i18n;
