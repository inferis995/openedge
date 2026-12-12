// The routes of tenant billing, occupancy and the special systems
// (docs/modules/TENANT_BILLING.md, OCCUPANCY.md, SPECIAL_SYSTEMS.md), mounted by App.tsx.
import { Route } from 'react-router-dom';

import TenantBillingPage from '@/pages/tenants/TenantBillingPage';
import TenantSetupPage from '@/pages/tenants/TenantSetupPage';
import OccupancyPage from '@/pages/occupancy/OccupancyPage';
import OccupancyAnalyticsPage from '@/pages/occupancy/OccupancyAnalyticsPage';
import SpecialSystemsPage from '@/pages/special/SpecialSystemsPage';
import SpecialSystemsConfigPage from '@/pages/special/SpecialSystemsConfigPage';

export const tenantsOccupancySpecialRoutes = (
    <>
        <Route path="/tenant-billing" element={<TenantBillingPage />} />
        <Route path="/tenant-billing/setup" element={<TenantSetupPage />} />
        <Route path="/occupancy" element={<OccupancyPage />} />
        <Route path="/occupancy/analytics" element={<OccupancyAnalyticsPage />} />
        <Route path="/special-systems" element={<SpecialSystemsPage />} />
        <Route path="/special-systems/config" element={<SpecialSystemsConfigPage />} />
    </>
);
