// The pages of the non-conformities and CAPA (module quality_nc) and of
// operator labor time (module labor), mounted by App.tsx with one line
// each. Called as functions, not rendered as components: the router reads
// <Route> elements (fragments included) among its children.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const NonConformitiesPage = lazyPage(() => import('@/pages/quality/NonConformitiesPage'));
const CapaPage = lazyPage(() => import('@/pages/quality/CapaPage'));
const QualityDashboardPage = lazyPage(() => import('@/pages/quality/QualityDashboardPage'));
const QualitySettingsPage = lazyPage(() => import('@/pages/quality/QualitySettingsPage'));
const LaborPage = lazyPage(() => import('@/pages/labor/LaborPage'));
const MobileLaborPage = lazyPage(() => import('@/pages/labor/MobileLaborPage'));
const ProductionSettingsPage = lazyPage(() => import('@/pages/ProductionSettingsPage'));
const LaborSettingsPage = lazyPage(() => import('@/pages/labor/LaborSettingsPage'));

/** The operational pages, inside the main layout. */
export function qualityLaborRoutes() {
    return (
        <>
            <Route path="/quality/nc" element={<NonConformitiesPage />} />
            <Route path="/quality/capa" element={<CapaPage />} />
            <Route path="/quality/dashboard" element={<QualityDashboardPage />} />
            <Route path="/labor" element={<LaborPage />} />
            <Route path="/m/labor" element={<MobileLaborPage />} />
        </>
    );
}

/** The settings pages, children of /settings. */
export function qualityLaborSettingsRoutes() {
    return (
        <>
            <Route path="modules/quality" element={<QualitySettingsPage />} />
            <Route path="modules/production" element={<ProductionSettingsPage />} />
            <Route path="modules/labor" element={<LaborSettingsPage />} />
        </>
    );
}
