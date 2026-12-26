// The menu entries of the non-conformities and CAPA (module quality_nc) and
// of operator labor time (module labor): kept here so that navigation.ts
// changes by one line each. The module catalog's nav_paths hide them when
// the organization switched a module off.
import { BarChart3, ClipboardCheck, ClipboardX, Smartphone, Timer, Wrench } from '@/components/icons';
import type { NavItem, NavSection, SettingsItem } from './navigation';

/** Operator labor, in Produzione. */
export const laborNavItems: NavItem[] = [
    { key: 'lab.nav.labor', path: '/labor', icon: Timer, hint: 'lab.nav.hint.labor' },
    { key: 'lab.nav.mobile', path: '/m/labor', icon: Smartphone, hint: 'lab.nav.hint.mobile' },
];

/** Qualità: non-conformities, CAPA, the dashboard. */
export const qualitySection: NavSection = {
    key: 'qnc.nav.section', icon: ClipboardX,
    items: [
        { key: 'qnc.nav.nc', path: '/quality/nc', icon: ClipboardX, hint: 'qnc.nav.hint.nc' },
        { key: 'qnc.nav.capa', path: '/quality/capa', icon: Wrench, hint: 'qnc.nav.hint.capa' },
        { key: 'qnc.nav.dashboard', path: '/quality/dashboard', icon: BarChart3, hint: 'qnc.nav.hint.dashboard' },
    ],
};

/** Impostazioni › Moduli: the two modules' configuration. */
export const qualityLaborSettingsItems: SettingsItem[] = [
    { key: 'qnc.nav.settings', path: '/settings/modules/quality', icon: ClipboardX, hint: 'qnc.nav.hint.settings', scope: 'all' },
    { key: 'prod.nav.settings', path: '/settings/modules/production', icon: ClipboardCheck, hint: 'prod.nav.settings_hint', scope: 'all' },
    { key: 'lab.nav.settings', path: '/settings/modules/labor', icon: Timer, hint: 'lab.nav.hint.settings', scope: 'all' },
];
