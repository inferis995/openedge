// The pages of the OT asset inventory and of the zones and conduits
// (Sicurezza OT pack, docs/modules/OT_ASSETS.md), mounted by App.tsx with one line
// each. Called as functions, not rendered as components: the router reads
// <Route> elements (fragments included) among its children.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const OtAssetsPage = lazyPage(() => import('@/pages/ot/OtAssetsPage'));
const OtAssetDetailPage = lazyPage(() => import('@/pages/ot/OtAssetDetailPage'));
const OtVulnerabilitiesPage = lazyPage(() => import('@/pages/ot/OtVulnerabilitiesPage'));
const OtZonesPage = lazyPage(() => import('@/pages/ot/OtZonesPage'));
const OtSettingsPage = lazyPage(() => import('@/pages/ot/OtSettingsPage'));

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
