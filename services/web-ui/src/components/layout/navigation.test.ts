import { describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import {
    allSettingsItems, breadcrumbsFor, findNavItem, isActivePath, isPlatformPath, navSections, scorePage,
    settingsLanding, settingsSections,
} from './navigation';

type Tree = { [k: string]: string | Tree };

// The merged bundles: locales/<lang>.json plus every locales/<lang>/*.json.
const itLocale = i18n.getResourceBundle('it', 'translation') as Tree;
const en = i18n.getResourceBundle('en', 'translation') as Tree;

function lookup(tree: Tree, key: string): unknown {
    return key.split('.').reduce<unknown>(
        (node, part) => (node && typeof node === 'object' ? (node as Tree)[part] : undefined),
        tree,
    );
}

function keys(tree: Tree, prefix = ''): string[] {
    return Object.entries(tree).flatMap(([k, v]) =>
        typeof v === 'string' ? [prefix + k] : keys(v, prefix + k + '.'));
}

const everyone = [
    { isAdmin: true, isGlobalAdmin: true, isOrgScoped: false },
    { isAdmin: true, isGlobalAdmin: false, isOrgScoped: true },
    { isAdmin: false, isGlobalAdmin: false, isOrgScoped: true },
];

describe('navigation', () => {
    it('has a label, in both languages, for every entry anyone can see', () => {
        for (const access of everyone) {
            for (const s of [...navSections(access), ...settingsSections(access)]) {
                for (const key of [s.key, ...s.items.flatMap((i) => [i.key, i.hint ?? i.key])]) {
                    // A missing key shows the key itself in the menu.
                    expect(typeof lookup(itLocale as Tree, key), `it: ${key}`).toBe('string');
                    expect(typeof lookup(en as Tree, key), `en: ${key}`).toBe('string');
                }
            }
        }
    });

    it('keeps the two languages in step, page files included', () => {
        expect(keys(itLocale as Tree).sort()).toEqual(keys(en as Tree).sort());
    });

    it('shows an assessment-only assessor the assessment pages and nothing that would answer 403', () => {
        const access = { isAdmin: false, isGlobalAdmin: false, isOrgScoped: false, assessmentOnly: true };
        const nav = navSections(access).flatMap((s) => s.items.map((i) => i.path));
        expect(nav).toContain('/assessments');
        expect(nav).toContain('/assessments/actions');
        expect(nav).not.toContain('/');
        expect(nav).not.toContain('/alarms');
        expect(nav).not.toContain('/tags');
        const settings = settingsSections(access).flatMap((s) => s.items.map((i) => i.path));
        expect(settings).toEqual(['/settings/modules/assessment']);
        // The same user in its own organization: the ordinary menu.
        expect(navSections({ ...access, isOrgScoped: true, assessmentOnly: false }).flatMap((s) => s.items.map((i) => i.path)))
            .toContain('/alarms');
    });

    it('shows settings by role: platform entries to global admins, organization entries to admins', () => {
        const paths = (a: (typeof everyone)[number]) =>
            settingsSections(a).flatMap((s) => s.items.map((i) => i.path));
        expect(paths(everyone[0])).toContain('/settings/system/backup');
        expect(paths(everyone[1])).not.toContain('/settings/system/backup');
        expect(paths(everyone[1])).toContain('/settings/users');
        expect(paths(everyone[2])).not.toContain('/settings/users');
        // Everyone has some settings (escalation, i3X), so everyone has the entry.
        for (const a of everyone) {
            expect(navSections(a).flatMap((s) => s.items.map((i) => i.path))).toContain('/settings');
        }
    });

    it('lists every page once, in the menu and the settings together', () => {
        const paths = [
            ...navSections(everyone[0]).flatMap((s) => s.items.map((i) => i.path)),
            ...allSettingsItems().map((i) => i.path),
        ];
        expect(new Set(paths).size).toBe(paths.length);
    });

    it('hides the entries of a switched-off module', () => {
        // Energy off takes tenant billing (which requires it) with it.
        const gate = (p: string) => !p.startsWith('/energy') && !p.startsWith('/tenant-billing') && p !== '/settings/modules/energy';
        const nav = navSections(everyone[1], gate).flatMap((s) => s.items.map((i) => i.path));
        const set = settingsSections(everyone[1], gate).flatMap((s) => s.items.map((i) => i.path));
        expect(nav).not.toContain('/energy');
        expect(set).not.toContain('/settings/modules/energy');
        expect(navSections(everyone[1], gate).map((s) => s.key)).not.toContain('nav.section.energy');
    });

    it('lands a section without a page of its own on its first entry', () => {
        const s = settingsSections(everyone[0]);
        expect(settingsLanding(s, '/settings')).toBe('/settings/organization');
        expect(settingsLanding(s, '/settings/integrations')).toBe('/settings/integrations/mqtt-forwards');
        // A plain user: the first entry they may open.
        expect(settingsLanding(settingsSections(everyone[2]), '/settings')).toBe('/settings/modules/energy');
    });

    it('names the settings in the breadcrumb', () => {
        const a = everyone[0];
        const crumbs = breadcrumbsFor('/settings/system/backup', navSections(a), settingsSections(a)).map((c) => c.key);
        expect(crumbs).toEqual(['nav.home', 'nav.settings', 'settings.section.system', 'settings.item.backup']);
        const tag = breadcrumbsFor('/tags', navSections(a), settingsSections(a)).map((c) => c.key);
        expect(tag).toEqual(['nav.home', 'nav.section.plant', 'nav.tags']);
    });

    it('keeps the product colours on the platform pages only', () => {
        expect(isPlatformPath('/settings/system/backup')).toBe(true);
        expect(isPlatformPath('/settings/organizations')).toBe(true);
        expect(isPlatformPath('/settings/security/api-keys')).toBe(false);
        expect(isPlatformPath('/tags')).toBe(false);
    });

    it('keeps the menu entry lit on a detail page', () => {
        expect(isActivePath('/synoptics', '/synoptics/4/edit')).toBe(true);
        expect(isActivePath('/', '/tags')).toBe(false);
        const item = findNavItem(navSections(everyone[0]), '/tags/7');
        expect(item?.key).toBe('nav.tags');
    });

    it('finds a page by a word, not by letters scattered across other pages', () => {
        const udt = scorePage('Tipi (UDT)', 'turni', ['Modelli riutilizzabili di macchina (motore, pompa…)']);
        const shifts = scorePage('Turni', 'turni', ['Orari di lavoro e turni della produzione']);
        expect(udt).toBe(0);
        expect(shifts).toBeGreaterThan(0);
        expect(scorePage('Allarmi', 'import tag', ['Allarmi attivi'])).toBe(0);
        expect(scorePage('Tag', 'importa', ['Le variabili lette dai PLC; importa ed esporta'])).toBeGreaterThan(0);
        expect(scorePage('Manutenzione', 'attivita', ['attività programmate'])).toBeGreaterThan(0);
        expect(scorePage('Turni', 'tur')).toBeGreaterThan(scorePage('Allarmi', 'tur', ['turni di notte']));
    });
});
