// The menu entry of bulk engineering (docs/modules/ENGINEERING.md), in the
// Edifici/BMS section; the module catalog hides it when the module is off.
import { Layers } from '@/components/icons';

import type { NavItem } from './navigation';

export const engineeringNavItems: NavItem[] = [
    { key: 'engineering.nav.engineering', path: '/engineering', icon: Layers, hint: 'engineering.nav.engineering_hint' },
];
