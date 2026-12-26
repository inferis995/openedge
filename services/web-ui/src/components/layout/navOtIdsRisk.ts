// The menu entries of the passive IDS and of the risk assessment
// (Sicurezza OT pack, docs/modules/OT_IDS.md, docs/modules/OT_RISK.md), added to the
// pack's section so that navigation.ts changes by one line each. The
// module catalog's nav_paths hide them when the modules are off.
import { Flame, Radar } from '@/components/icons';
import type { NavSection, SettingsItem } from './navigation';

/** The pack's section with the IDS and the risk assessment. */
export function withOtIdsRisk(section: NavSection): NavSection {
    return {
        ...section,
        items: [
            ...section.items,
            { key: 'otids.nav.ids', path: '/ot/ids', icon: Radar, hint: 'otids.nav.hint' },
            { key: 'otrisk.nav.risk', path: '/ot/risk', icon: Flame, hint: 'otrisk.nav.hint' },
        ],
    };
}

/** Impostazioni › Moduli: the sensors and the IDS's settings; the risk scales and threats. */
export const otIdsRiskSettingsItems: SettingsItem[] = [
    { key: 'otids.nav.settings', path: '/settings/modules/ot-ids', icon: Radar, hint: 'otids.nav.settings_hint', scope: 'all' },
    { key: 'otrisk.nav.settings', path: '/settings/modules/ot-risk', icon: Flame, hint: 'otrisk.nav.settings_hint', scope: 'all' },
];
