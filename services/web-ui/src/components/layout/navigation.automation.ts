// The menu entries of building automation (docs/modules/AUTOMATION.md), in the
// Edifici/BMS section; the module catalog hides them when the module is off.
import { CalendarClock, CalendarDays, Clapperboard, ScrollText } from '@/components/icons';

import type { NavItem } from './navigation';

export const automationNavItems: NavItem[] = [
    { key: 'auto.nav.schedules', path: '/automation', icon: CalendarClock, hint: 'auto.nav.schedules_hint' },
    { key: 'auto.nav.scenes', path: '/automation/scenes', icon: Clapperboard, hint: 'auto.nav.scenes_hint' },
    { key: 'auto.nav.calendars', path: '/automation/calendars', icon: CalendarDays, hint: 'auto.nav.calendars_hint' },
    { key: 'auto.nav.log', path: '/automation/log', icon: ScrollText, hint: 'auto.nav.log_hint' },
];
