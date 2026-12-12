// The routes of the shift logbook and the sequence of events
// (docs/modules/SHIFT_LOG.md, docs/modules/SOE.md), mounted by App.tsx.
import { Route } from 'react-router-dom';

import ShiftLogPage from '@/pages/ShiftLogPage';
import SoePage from '@/pages/SoePage';

export const shiftLogSoeRoutes = (
    <>
        <Route path="/shift-log" element={<ShiftLogPage />} />
        <Route path="/soe" element={<SoePage />} />
    </>
);
