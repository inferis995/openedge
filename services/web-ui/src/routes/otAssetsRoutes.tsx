// The pages of the OT asset inventory and of the zones and conduits
// (Sicurezza OT pack, docs/modules/OT_ASSETS.md), mounted by App.tsx with one line
// each. Called as functions, not rendered as components: the router reads
// <Route> elements (fragments included) among its children.
import { Route } from 'react-router-dom';
import OtAssetsPage from '@/pages/ot/OtAssetsPage';
import OtAssetDetailPage from '@/pages/ot/OtAssetDetailPage';
import OtVulnerabilitiesPage from '@/pages/ot/OtVulnerabilitiesPage';
import OtZonesPage from '@/pages/ot/OtZonesPage';
import OtSettingsPage from '@/pages/ot/OtSettingsPage';

/** The operational pages, inside the main layout. */
export function otAssetsRoutes() {
    return (
        <>
            <Route path="/ot/assets" element={<OtAssetsPage />} />
            <Route path="/ot/assets/:id" element={<OtAssetDetailPage />} />
            <Route path="/ot/vulnerabilities" element={<OtVulnerabilitiesPage />} />
            <Route path="/ot/zones" element={<OtZonesPage />} />
        </>
    );
}

/** The settings page, a child of /settings. */
export function otAssetsSettingsRoutes() {
    return <Route path="modules/ot-assets" element={<OtSettingsPage />} />;
}
