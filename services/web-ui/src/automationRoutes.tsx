// The routes of building automation (docs/modules/AUTOMATION.md), mounted by App.tsx.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const SchedulesPage = lazyPage(() => import('@/pages/automation/SchedulesPage'));
const ScenesPage = lazyPage(() => import('@/pages/automation/ScenesPage'));
const CalendarsPage = lazyPage(() => import('@/pages/automation/CalendarsPage'));
const AutomationLogPage = lazyPage(() => import('@/pages/automation/AutomationLogPage'));

export const automationRoutes = (
    <>
        <Route path="/automation" element={<SchedulesPage />} />
        <Route path="/automation/schedules/:id" element={<SchedulesPage />} />
        <Route path="/automation/scenes" element={<ScenesPage />} />
        <Route path="/automation/calendars" element={<CalendarsPage />} />
        <Route path="/automation/log" element={<AutomationLogPage />} />
    </>
);
