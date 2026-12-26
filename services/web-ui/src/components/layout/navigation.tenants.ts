// The menu entries of tenant billing (Energia section), occupancy and the
// special systems (Edifici/BMS section); the module catalog hides them when
// the module is off.
import { BarChart3, FileText, Settings2, ShieldAlert, SlidersHorizontal, Users } from '@/components/icons';

import type { NavItem } from './navigation';

export const tenantBillingNavItems: NavItem[] = [
    { key: 'tb.nav.statements', path: '/tenant-billing', icon: FileText, hint: 'tb.nav.statements_hint' },
    { key: 'tb.nav.setup', path: '/tenant-billing/setup', icon: SlidersHorizontal, hint: 'tb.nav.setup_hint' },
];

export const occupancySpecialNavItems: NavItem[] = [
    { key: 'occ.nav.spaces', path: '/occupancy', icon: Users, hint: 'occ.nav.spaces_hint' },
    { key: 'occ.nav.analytics', path: '/occupancy/analytics', icon: BarChart3, hint: 'occ.nav.analytics_hint' },
    { key: 'ss.nav.dashboard', path: '/special-systems', icon: ShieldAlert, hint: 'ss.nav.dashboard_hint' },
    { key: 'ss.nav.config', path: '/special-systems/config', icon: Settings2, hint: 'ss.nav.config_hint' },
];
