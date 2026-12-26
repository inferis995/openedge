// The menu entries of the interlocks and the sequences (docs/modules/SEQUENCES.md),
// in the Edifici/BMS section; the module catalog hides them when the module is off.
import { ListOrdered, ShieldCheck } from '@/components/icons';

import type { NavItem } from './navigation';

export const sequencesNavItems: NavItem[] = [
    { key: 'sequences.nav.interlocks', path: '/interlocks', icon: ShieldCheck, hint: 'sequences.nav.interlocks_hint' },
    { key: 'sequences.nav.sequences', path: '/sequences', icon: ListOrdered, hint: 'sequences.nav.sequences_hint' },
];
