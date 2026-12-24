import { Routes, Route, Outlet, Navigate, useLocation } from 'react-router-dom';
import { usePageGate } from '@/hooks/useOrgModules';
import MainLayout from '@/components/layout/MainLayout';
import LoginPage from '@/pages/LoginPage';
import RequireAuth from '@/components/RequireAuth';
import RequireAdmin from '@/components/RequireAdmin';

import OrganizationsPage from '@/pages/OrganizationsPage';
import ForecastsPage from '@/pages/ForecastsPage';
import RemoteSitesPage from '@/pages/RemoteSitesPage';
import WaterPage from '@/pages/WaterPage';
import PvPage from '@/pages/PvPage';
import UNSExplorerPage from '@/pages/UNSExplorerPage';
import DashboardPage from '@/pages/DashboardPage';
import SetupWizardPage from '@/pages/SetupWizardPage';
import SitesPage from '@/pages/SitesPage';
import AreasPage from '@/pages/AreasPage';
import GatewaysPage from '@/pages/GatewaysPage';
import MapPage from '@/pages/MapPage';
import InventoryPage from '@/pages/InventoryPage';
import TagsPage from '@/pages/TagsPage';
import TrendPage from '@/pages/TrendPage';
import HistoryPage from '@/pages/HistoryPage';
import MqttMonitorPage from '@/pages/MqttMonitorPage';
import AlarmsPage from '@/pages/AlarmsPage';
import AlarmKpiPage from '@/pages/AlarmKpiPage';
import AlarmEscalationPage from '@/pages/AlarmEscalationPage';
import UsersPage from '@/pages/UsersPage';
import RecipesPage from '@/pages/RecipesPage';
import { batchRoutes } from '@/batchRoutes';
import { sequencesRoutes } from '@/sequencesRoutes';
import { engineeringRoutes } from '@/engineeringRoutes';
import { shiftLogSoeRoutes } from '@/shiftLogSoeRoutes';
import { automationRoutes } from '@/automationRoutes';
import { tenantsOccupancySpecialRoutes } from '@/tenantsOccupancySpecialRoutes';
import DiagnosticsPage from '@/pages/DiagnosticsPage';
import ReportsPage from '@/pages/ReportsPage';
import ShiftsPage from '@/pages/ShiftsPage';
import MaintenancePage from '@/pages/MaintenancePage';
import CustomKPIsPage from '@/pages/CustomKPIsPage';
import CalculatedTagsPage from '@/pages/CalculatedTagsPage';
import RulesPage from '@/pages/RulesPage';
import OEEProfilesPage from '@/pages/OEEProfilesPage';
import ProductionOrdersPage from '@/pages/ProductionOrdersPage';
import ArticlesPage from '@/pages/ArticlesPage';
import SchedulingPage from '@/pages/SchedulingPage';
import SchedulingSettingsPage from '@/pages/settings/SchedulingSettingsPage';
import CustomFieldsPage from '@/pages/settings/CustomFieldsPage';
import FddPage from '@/pages/FddPage';
import FddEquipmentPage from '@/pages/FddEquipmentPage';
import AirportPage from '@/pages/AirportPage';
import AirportGatesPage from '@/pages/AirportGatesPage';
import AirportChargebackPage from '@/pages/AirportChargebackPage';
import CmmsPage from '@/pages/CmmsPage';
import CmmsAssetsPage from '@/pages/CmmsAssetsPage';
import CmmsPartsPage from '@/pages/CmmsPartsPage';
import MobileWorkOrdersPage from '@/pages/MobileWorkOrdersPage';
import DowntimePage from '@/pages/DowntimePage';
import SPCPage from '@/pages/SPCPage';
import TraceabilityPage from '@/pages/TraceabilityPage';
import { qualityLaborRoutes, qualityLaborSettingsRoutes } from '@/routes/qualityLaborRoutes';
import { assessmentRoutes, assessmentSettingsRoutes } from '@/routes/assessmentRoutes';
import { incidentRoutes, incidentSettingsRoutes } from '@/routes/incidentRoutes';
import { otAssetsRoutes, otAssetsSettingsRoutes } from '@/routes/otAssetsRoutes';
import { otIdsRiskRoutes, otIdsRiskSettingsRoutes } from '@/routes/otIdsRiskRoutes';
import ErpConnectorsPage from '@/pages/ErpConnectorsPage';
import AuditTrailPage from '@/pages/AuditTrailPage';
import SignaturesPage from '@/pages/SignaturesPage';
import RetentionPage from '@/pages/RetentionPage';
import ValidationPackPage from '@/pages/ValidationPackPage';
import HaccpPage from '@/pages/HaccpPage';
import HaccpReadingPage from '@/pages/HaccpReadingPage';
import OperatorPanelPage from '@/pages/OperatorPanelPage';
import OEEKioskPage from '@/pages/OEEKioskPage';
import TvSynopticsPage from '@/pages/TvSynopticsPage';
import I3XPage, { I3XSettingsPage } from '@/pages/I3XPage';
import ProtocolServersPage from '@/pages/ProtocolServersPage';
import SynopticsPage from '@/pages/SynopticsPage';
import SynopticEditorPage from '@/pages/SynopticEditorPage';
import AcceptInvitePage from '@/pages/AcceptInvitePage';
import AuditPage from '@/pages/AuditPage';
import ForgotPasswordPage from '@/pages/ForgotPasswordPage';
import ResetPasswordPage from '@/pages/ResetPasswordPage';
import ProfilePage from '@/pages/ProfilePage';
import ConnectedAppsPage from '@/pages/ConnectedAppsPage';
import FleetPage from '@/pages/FleetPage';
import SecurityPage from '@/pages/SecurityPage';
import InfrastructurePage from '@/pages/InfrastructurePage';
import ReleasesPage from '@/pages/ReleasesPage';
import NotFoundPage from '@/pages/NotFoundPage';
import PrivacyPage from '@/pages/PrivacyPage';
import TermsPage from '@/pages/TermsPage';
import { CookieBanner } from '@/components/CookieBanner';
import PwaChrome from '@/components/pwa/PwaChrome';
import MobileHomePage from '@/pages/MobileHomePage';
import FavoritesPage from '@/pages/FavoritesPage';
import AlarmDetailPage from '@/pages/AlarmDetailPage';
import EnergyDashboardPage from '@/pages/EnergyDashboardPage';
import EnergyMetersPage from '@/pages/EnergyMetersPage';
import EnergySettingsPage from '@/pages/EnergySettingsPage';
import SettingsLayout from '@/pages/settings/SettingsLayout';
import { LEGACY_SETTINGS_REDIRECTS } from '@/pages/settings/redirects';
import {
    AccessSettings, LegacyOrgSettingsRedirect, LegacySystemRedirect, ModulesSettings, MqttForwardsSettings,
    MqttLoginsSettings, OrganizationSettings, OrgSection, SystemSection,
} from '@/pages/settings/sections';

import { PageErrorBoundary } from '@/components/ErrorBoundary';
import { useEffect, useState, useRef } from 'react';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useTrendStore } from '@/stores/useTrendStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { useAsmOrgStore } from '@/hooks/useAssessmentOrg';
import { isAssessmentOnly } from '@/hooks/useNavigation';
import { organizationsApi } from '@/api/organizations';
import { useSparkplugListener } from '@/hooks/useSparkplugListener';
import { useOrgTheme } from '@/hooks/useOrgTheme';
import { Loader2 } from 'lucide-react';
import i18n from '@/i18n';

/** The home page: the dashboard, or the assessments for an assessor whose
 *  menu holds only those (the dashboard's data would answer 403). */
const HomePage = () => {
    const user = useAuthStore((s) => s.user);
    const asmOrg = useAsmOrgStore((s) => s.orgId);
    if (isAssessmentOnly(user?.role, user?.org_id, asmOrg)) return <Navigate to="/assessments" replace />;
    return <DashboardPage />;
};

const LayoutWrapper = () => {
    const location = useLocation();
    const { user } = useAuthStore();
    const pageGate = usePageGate(user?.org_id);
    if (pageGate && !pageGate(location.pathname)) {
        // Guessed URL of a page this organization disabled: back to the
        // dashboard. The backend answers 403 on the data either way.
        return (
            <MainLayout>
                <Navigate to="/" replace />
            </MainLayout>
        );
    }
    return (
        <MainLayout>
            <PageErrorBoundary resetKey={location.pathname}>
                <Outlet />
            </PageErrorBoundary>
        </MainLayout>
    );
};

/** The wall displays: nobody is there to press a button. */
const KioskWrapper = () => (
    <PageErrorBoundary resetKey={useLocation().pathname} retryEvery={30_000}>
        <Outlet />
    </PageErrorBoundary>
);

function App() {
    const { selectedOrgId, setSelectedOrgId } = useNavigationStore();
    const { resetStore: resetTrendStore } = useTrendStore();
    const { user } = useAuthStore();
    const [isInitializing, setIsInitializing] = useState(true);
    const prevOrgIdRef = useRef<number | null>(null);

    // Global Sparkplug B listener - tracks device online/offline status across all pages
    useSparkplugListener();

    // Per-organization accent color (yellow default, B/W auto-inverts).
    useOrgTheme();

    // Reset trend store when organization changes
    useEffect(() => {
        if (prevOrgIdRef.current !== null && prevOrgIdRef.current !== selectedOrgId) {
            resetTrendStore();
        }
        prevOrgIdRef.current = selectedOrgId;
    }, [selectedOrgId, resetTrendStore]);

    useEffect(() => {
        const initOrganization = async () => {
            if (!selectedOrgId) {
                // Org-scoped users have org_id in their JWT — use it directly,
                // no network round-trip needed.
                if (user?.org_id) {
                    setSelectedOrgId(user.org_id);
                    setIsInitializing(false);
                    return;
                }
                // Global admins: pick first org from the list.
                try {
                    const orgs = await organizationsApi.getAll();
                    if (orgs && orgs.length > 0) {
                        setSelectedOrgId(orgs[0].id);
                    }
                } catch (error) {
                    console.error('Failed to fetch organizations for auto-selection', error);
                }
            }
            setIsInitializing(false);
        };

        initOrganization();
    }, [selectedOrgId, setSelectedOrgId, user?.org_id]);

    if (isInitializing) {
        return (
            <div className="flex h-screen w-full items-center justify-center">
                <Loader2 className="h-8 w-8 animate-spin text-primary" />
                <span className="ml-2 text-lg">{i18n.t('shell.initializing')}</span>
            </div>
        );
    }

    return (
        <>
        <Routes>
            <Route path="/login" element={<LoginPage />} />
            {/* Public routes — no auth required */}
            <Route path="/accept-invite" element={<AcceptInvitePage />} />
            <Route path="/forgot-password" element={<ForgotPasswordPage />} />
            <Route path="/reset-password" element={<ResetPasswordPage />} />
            <Route path="/privacy" element={<PrivacyPage />} />
            <Route path="/terms" element={<TermsPage />} />

            {/* TV/Kiosk mode — full-screen senza sidebar/header. Resta
                sotto RequireAuth ma fuori dal LayoutWrapper. */}
            <Route element={<RequireAuth />}>
                <Route element={<KioskWrapper />}>
                    <Route path="/tv/oee" element={<OEEKioskPage />} />
                    <Route path="/tv/synoptics" element={<TvSynopticsPage />} />
                </Route>
            </Route>

            <Route element={<RequireAuth />}>
                <Route element={<LayoutWrapper />}>
                    <Route path="/" element={<HomePage />} />
                    <Route path="/setup" element={<SetupWizardPage />} />
                    <Route path="/sites" element={<SitesPage />} />
                    <Route path="/areas" element={<AreasPage />} />
                    <Route path="/gateways" element={<GatewaysPage />} />
                    <Route path="/map" element={<MapPage />} />
                    <Route path="/inventory" element={<InventoryPage />} />
                    <Route path="/tags" element={<TagsPage />} />
                    <Route path="/calculated-tags" element={<CalculatedTagsPage />} />
                    <Route path="/rules" element={<RulesPage />} />
                    <Route path="/uns" element={<UNSExplorerPage />} />
                    <Route path="/trend" element={<TrendPage />} />
                    <Route path="/forecasts" element={<ForecastsPage />} />
                    <Route path="/remote-sites" element={<RemoteSitesPage />} />
                    <Route path="/water" element={<WaterPage />} />
                    <Route path="/pv" element={<PvPage />} />
                    <Route path="/energy" element={<EnergyDashboardPage />} />
                    <Route path="/energy/meters" element={<EnergyMetersPage />} />
                    <Route path="/history" element={<HistoryPage />} />
                    <Route path="/alarms" element={<AlarmsPage />} />
                    <Route path="/alarm-kpis" element={<AlarmKpiPage />} />
                    <Route path="/alarms/:id" element={<AlarmDetailPage />} />
                    <Route path="/m" element={<MobileHomePage />} />
                    <Route path="/m/work-orders" element={<MobileWorkOrdersPage />} />
                    <Route path="/m/work-orders/:id" element={<MobileWorkOrdersPage />} />
                    <Route path="/favorites" element={<FavoritesPage />} />
                    <Route path="/recipes" element={<RecipesPage />} />
                    <Route path="/reports" element={<ReportsPage />} />
                    <Route path="/shifts" element={<ShiftsPage />} />
                    <Route path="/maintenance" element={<MaintenancePage />} />
                    <Route path="/cmms" element={<CmmsPage />} />
                    <Route path="/cmms/assets" element={<CmmsAssetsPage />} />
                    <Route path="/cmms/parts" element={<CmmsPartsPage />} />
                    <Route path="/fdd" element={<FddPage />} />
                    <Route path="/fdd/equipment" element={<FddEquipmentPage />} />
                    <Route path="/airport" element={<AirportPage />} />
                    <Route path="/airport/gates" element={<AirportGatesPage />} />
                    <Route path="/airport/chargeback" element={<AirportChargebackPage />} />
                    <Route path="/kpis" element={<CustomKPIsPage />} />
                    <Route path="/production-orders" element={<ProductionOrdersPage />} />
                    <Route path="/production-orders/:id" element={<ProductionOrdersPage />} />
                    <Route path="/articles" element={<ArticlesPage />} />
                    <Route path="/scheduling" element={<SchedulingPage />} />
                    <Route path="/operator-panel" element={<OperatorPanelPage />} />
                    <Route path="/downtime" element={<DowntimePage />} />
                    <Route path="/spc" element={<SPCPage />} />
                    <Route path="/traceability" element={<TraceabilityPage />} />
                    {qualityLaborRoutes()}
                    {assessmentRoutes()}
                    {incidentRoutes()}
                    {otAssetsRoutes()}
                    {otIdsRiskRoutes()}
                    {batchRoutes}
                    {sequencesRoutes}
                    {engineeringRoutes}
                    {shiftLogSoeRoutes}
                    {automationRoutes}
                    {tenantsOccupancySpecialRoutes}
                    <Route path="/compliance/audit" element={<AuditTrailPage />} />
                    <Route path="/compliance/signatures" element={<SignaturesPage />} />
                    <Route path="/haccp" element={<HaccpPage />} />
                    <Route path="/haccp/reading" element={<HaccpReadingPage />} />
                    <Route path="/synoptics" element={<SynopticsPage />} />
                    <Route path="/synoptics/:id" element={<SynopticEditorPage mode="view" />} />
                    <Route path="/synoptics/:id/edit" element={<SynopticEditorPage mode="edit" />} />
                    <Route path="/profile" element={<ProfilePage />} />

                    {/* Impostazioni: every setting in one area with its own
                        menu. The layout checks role and modules per entry. */}
                    <Route path="/settings" element={<SettingsLayout />}>
                        <Route index element={null} />
                        <Route path="organization" element={<OrganizationSettings />} />
                        <Route path="organization/edge" element={<OrgSection section="edge" />} />
                        <Route path="organizations" element={<OrganizationsPage />} />
                        <Route path="users" element={<UsersPage />} />
                        <Route path="users/invites" element={<OrgSection section="invites" />} />
                        <Route path="users/access" element={<AccessSettings />} />
                        <Route path="modules" element={<ModulesSettings />} />
                        <Route path="modules/energy" element={<EnergySettingsPage />} />
                        <Route path="modules/retention" element={<RetentionPage />} />
                        <Route path="modules/oee-profiles" element={<OEEProfilesPage />} />
                        <Route path="modules/custom-fields" element={<CustomFieldsPage />} />
                        {qualityLaborSettingsRoutes()}
                        {assessmentSettingsRoutes()}
                        {incidentSettingsRoutes()}
                        {otAssetsSettingsRoutes()}
                        {otIdsRiskSettingsRoutes()}
                        <Route path="modules/scheduling" element={<SchedulingSettingsPage />} />
                        <Route path="notifications" element={<SystemSection section="notifications" />} />
                        <Route path="notifications/escalation" element={<AlarmEscalationPage />} />
                        <Route path="security" element={<SecurityPage />} />
                        <Route path="security/api-keys" element={<OrgSection section="apikeys" />} />
                        <Route path="security/mqtt" element={<MqttLoginsSettings />} />
                        <Route path="security/audit" element={<AuditPage />} />
                        <Route path="integrations/mqtt-forwards" element={<MqttForwardsSettings />} />
                        <Route path="integrations/webhooks" element={<OrgSection section="webhooks" />} />
                        <Route path="integrations/influxdb" element={<SystemSection section="integrations" />} />
                        <Route path="integrations/i3x" element={<I3XSettingsPage />} />
                        <Route path="integrations/protocol-servers" element={<ProtocolServersPage />} />
                        <Route path="integrations/apps" element={<ConnectedAppsPage />} />
                        <Route path="integrations/erp" element={<ErpConnectorsPage />} />
                        <Route path="system" element={<SystemSection section="mqtt" />} />
                        <Route path="system/backup" element={<SystemSection section="backup" />} />
                        <Route path="system/database" element={<SystemSection section="database" />} />
                        <Route path="system/kpi" element={<SystemSection section="kpi" />} />
                        <Route path="system/infrastructure" element={<InfrastructurePage />} />
                        <Route path="system/fleet" element={<FleetPage />} />
                        <Route path="system/releases" element={<ReleasesPage />} />
                        <Route path="system/diagnostics" element={<DiagnosticsPage />} />
                        <Route path="system/mqtt-monitor" element={<MqttMonitorPage />} />
                        <Route path="system/developer" element={<I3XPage />} />
                        <Route path="*" element={null} />
                    </Route>

                    {/* The addresses the settings had before: kept as redirects,
                        so bookmarks, e-mailed links and the docs keep working. */}
                    <Route path="/system" element={<LegacySystemRedirect />} />
                    {Object.entries(LEGACY_SETTINGS_REDIRECTS).map(([from, to]) => (
                        <Route key={from} path={from} element={<Navigate to={to} replace />} />
                    ))}
                    <Route path="/organizations/:id/settings" element={<LegacyOrgSettingsRedirect />} />
                </Route>
            </Route>

            <Route element={<RequireAdmin />}>
                <Route element={<LayoutWrapper />}>
                    <Route path="/compliance/validation" element={<ValidationPackPage />} />
                </Route>
            </Route>

            <Route path="*" element={<NotFoundPage />} />
        </Routes>
        <CookieBanner />
        <PwaChrome />
        </>
    );
}

export default App;
