// The menu entries of the OT asset inventory and of the zones and conduits
// (Sicurezza OT pack, docs/modules/OT_ASSETS.md), added to the pack's section so
// that navigation.ts changes by one line each. The module catalog's
// nav_paths hide them when the organization switched the modules off.
import { Boxes, Layers, ShieldAlert } from '@/components/icons';
import type { NavSection, SettingsItem } from './navigation';

/** The pack's section with the inventory, the vulnerabilities and the zones. */
export function withOtAssets(section: NavSection): NavSection {
    return {
        ...section,
        items: [
            ...section.items,
            { key: 'ota.nav.assets', path: '/ot/assets', icon: Boxes, hint: 'ota.nav.hint.assets' },
            { key: 'ota.nav.vulnerabilities', path: '/ot/vulnerabilities', icon: ShieldAlert, hint: 'ota.nav.hint.vulnerabilities' },
            { key: 'ota.nav.zones', path: '/ot/zones', icon: Layers, hint: 'ota.nav.hint.zones' },
        ],
    };
}

/** Impostazioni › Moduli: the identify step, the advisory feeds, the imports. */
export const otAssetsSettingsItems: SettingsItem[] = [
    { key: 'ota.nav.settings', path: '/settings/modules/ot-assets', icon: Boxes, hint: 'ota.nav.hint.settings', scope: 'all' },
];
