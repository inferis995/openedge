// The menu entries of the NIS2 incidents, of the NIS2 registers and of the
// SIEM export (Sicurezza OT pack, docs/modules/NIS2_INCIDENTS.md,
// docs/modules/NIS2_REGISTERS.md, docs/modules/SIEM.md): kept here so that
// navigation.ts changes by one line each. The module catalog's nav_paths
// hide them when the organization switched a module off.
import { ClipboardCheck, RadioTower, ShieldAlert, SlidersHorizontal } from '@/components/icons';
import type { NavItem, SettingsItem } from './navigation';

/** Sicurezza OT: the incidents and their reporting deadlines; the registers the authority asks for. */
export const nis2NavItems: NavItem[] = [
    { key: 'nis2.nav.incidents', path: '/incidents', icon: ShieldAlert, hint: 'nis2.nav.hint.incidents' },
    { key: 'nis2reg.nav.title', path: '/nis2', icon: ClipboardCheck, hint: 'nis2reg.nav.hint' },
];

/** Impostazioni › Moduli: the incident module's settings and the SIEM destinations. */
export const nis2SettingsItems: SettingsItem[] = [
    { key: 'nis2.nav.settings', path: '/settings/modules/nis2', icon: SlidersHorizontal, hint: 'nis2.nav.hint.settings', scope: 'all' },
    { key: 'siem.nav.settings', path: '/settings/modules/siem', icon: RadioTower, hint: 'siem.nav.hint.settings', scope: 'admin' },
];
