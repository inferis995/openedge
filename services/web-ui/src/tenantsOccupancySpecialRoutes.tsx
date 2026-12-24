// The routes of tenant billing, occupancy and the special systems
// (docs/modules/TENANT_BILLING.md, OCCUPANCY.md, SPECIAL_SYSTEMS.md), mounted by App.tsx.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const TenantBillingPage = lazyPage(() => import('@/pages/tenants/TenantBillingPage'));
const TenantSetupPage = lazyPage(() => import('@/pages/tenants/TenantSetupPage'));
const OccupancyPage = lazyPage(() => import('@/pages/occupancy/OccupancyPage'));
const OccupancyAnalyticsPage = lazyPage(() => import('@/pages/occupancy/OccupancyAnalyticsPage'));
const SpecialSystemsPage = lazyPage(() => import('@/pages/special/SpecialSystemsPage'));
const SpecialSystemsConfigPage = lazyPage(() => import('@/pages/special/SpecialSystemsConfigPage'));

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
