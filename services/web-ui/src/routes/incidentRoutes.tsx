// The pages of the NIS2 incidents and of the SIEM export (Sicurezza OT
// pack, docs/modules/NIS2_INCIDENTS.md, docs/modules/SIEM.md), mounted by App.tsx with one
// line each. Called as functions, not rendered as components: the router
// reads <Route> elements (fragments included) among its children.
import { Route } from 'react-router-dom';
import { lazyPage } from '@/lib/lazyPage';

const IncidentsPage = lazyPage(() => import('@/pages/incidents/IncidentsPage'));
const IncidentDetailPage = lazyPage(() => import('@/pages/incidents/IncidentDetailPage'));
const IncidentSettingsPage = lazyPage(() => import('@/pages/incidents/IncidentSettingsPage'));
const SiemSettingsPage = lazyPage(() => import('@/pages/incidents/SiemSettingsPage'));

/** The operational pages, inside the main layout. */
export function incidentRoutes() {
    return (
        <>
            <Route path="/incidents" element={<IncidentsPage />} />
            <Route path="/incidents/:id" element={<IncidentDetailPage />} />
        </>
    );
}

/** The settings pages, children of /settings. */
export function incidentSettingsRoutes() {
    return (
        <>
            <Route path="modules/nis2" element={<IncidentSettingsPage />} />
            <Route path="modules/siem" element={<SiemSettingsPage />} />
        </>
    );
}
