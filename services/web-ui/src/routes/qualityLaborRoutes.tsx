// The pages of the non-conformities and CAPA (module quality_nc) and of
// operator labor time (module labor), mounted by App.tsx with one line
// each. Called as functions, not rendered as components: the router reads
// <Route> elements (fragments included) among its children.
import { Route } from 'react-router-dom';
import NonConformitiesPage from '@/pages/quality/NonConformitiesPage';
import CapaPage from '@/pages/quality/CapaPage';
import QualityDashboardPage from '@/pages/quality/QualityDashboardPage';
import QualitySettingsPage from '@/pages/quality/QualitySettingsPage';
import LaborPage from '@/pages/labor/LaborPage';
import MobileLaborPage from '@/pages/labor/MobileLaborPage';
import LaborSettingsPage from '@/pages/labor/LaborSettingsPage';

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
            <Route path="modules/labor" element={<LaborSettingsPage />} />
        </>
    );
}
