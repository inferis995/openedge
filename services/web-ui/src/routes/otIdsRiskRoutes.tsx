// The pages of the passive IDS and of the risk assessment (Sicurezza OT
// pack, docs/modules/OT_IDS.md, docs/modules/OT_RISK.md), mounted by App.tsx with one line
// each. Called as functions: the router reads <Route> elements among its
// children.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const OtIdsPage = lazyPage(() => import('@/pages/ot/OtIdsPage'));
const OtIdsSettingsPage = lazyPage(() => import('@/pages/ot/OtIdsSettingsPage'));
const OtRiskPage = lazyPage(() => import('@/pages/ot/OtRiskPage'));
const OtRiskSettingsPage = lazyPage(() => import('@/pages/ot/OtRiskSettingsPage'));

/** The operational pages, inside the main layout. */
export function otIdsRiskRoutes() {
    return (
        <>
            <Route path="/ot/ids" element={<OtIdsPage />} />
            <Route path="/ot/risk" element={<OtRiskPage />} />
        </>
    );
}

/** The settings pages, children of /settings. */
export function otIdsRiskSettingsRoutes() {
    return (
        <>
            <Route path="modules/ot-ids" element={<OtIdsSettingsPage />} />
            <Route path="modules/ot-risk" element={<OtRiskSettingsPage />} />
        </>
    );
}
