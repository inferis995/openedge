// The routes of building automation (docs/modules/AUTOMATION.md), mounted by App.tsx.
import { Route } from 'react-router-dom';

import SchedulesPage from '@/pages/automation/SchedulesPage';
import ScenesPage from '@/pages/automation/ScenesPage';
import CalendarsPage from '@/pages/automation/CalendarsPage';
import AutomationLogPage from '@/pages/automation/AutomationLogPage';

export const automationRoutes = (
    <>
        <Route path="/automation" element={<SchedulesPage />} />
        <Route path="/automation/schedules/:id" element={<SchedulesPage />} />
        <Route path="/automation/scenes" element={<ScenesPage />} />
        <Route path="/automation/calendars" element={<CalendarsPage />} />
        <Route path="/automation/log" element={<AutomationLogPage />} />
    </>
);
