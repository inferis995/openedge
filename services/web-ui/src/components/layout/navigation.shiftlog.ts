// The menu entries of the shift logbook (Produzione) and the sequence of
// events (Utility); the module catalog hides them when the module is off.
import { BookOpenText, ListOrdered } from '@/components/icons';

import type { NavItem } from './navigation';

export const shiftLogNavItem: NavItem = { key: 'shiftlog.nav', path: '/shift-log', icon: BookOpenText, hint: 'shiftlog.nav_hint' };
export const soeNavItem: NavItem = { key: 'soe.nav', path: '/soe', icon: ListOrdered, hint: 'soe.nav_hint' };
