// The menu entries of ISA-88 batch control (docs/modules/BATCH.md), in the
// Produzione section; the module catalog hides them when the module is off.
import { BookOpenCheck, FlaskConical, Wrench } from '@/components/icons';

import type { NavItem } from './navigation';

export const batchNavItems: NavItem[] = [
    { key: 'batch.nav.batches', path: '/batches', icon: FlaskConical, hint: 'batch.nav.batches_hint' },
    { key: 'batch.nav.recipes', path: '/batch-recipes', icon: BookOpenCheck, hint: 'batch.nav.recipes_hint' },
    { key: 'batch.nav.equipment', path: '/batch-equipment', icon: Wrench, hint: 'batch.nav.equipment_hint' },
];
