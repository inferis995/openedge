// The places of production scheduling (docs/modules/SCHEDULING.md), kept here so
// the menu's own file changes by one line each: the Gantt in Produzione,
// its configuration in Impostazioni › Moduli. The module catalog hides both
// when the organization switched scheduling off.
import { CalendarRange, GanttChart } from '@/components/icons';
import type { NavItem, SettingsItem } from './navigation';

export const schedulingNavItems: NavItem[] = [
    { key: 'sched.nav', path: '/scheduling', icon: GanttChart, hint: 'sched.nav_hint' },
];

export const schedulingSettingsItems: SettingsItem[] = [
    { key: 'sched.settings.nav', path: '/settings/modules/scheduling', icon: CalendarRange, hint: 'sched.settings.nav_hint', scope: 'all' },
];
