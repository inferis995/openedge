import { Routes, Route, Outlet, Navigate, useLocation } from 'react-router-dom';
import { usePageGate } from '@/hooks/useOrgModules';
import MainLayout from '@/components/layout/MainLayout';
import LoginPage from '@/pages/LoginPage';
import RequireAuth from '@/components/RequireAuth';
import RequireAdmin from '@/components/RequireAdmin';

import { batchRoutes } from '@/batchRoutes';
import { sequencesRoutes } from '@/sequencesRoutes';
import { engineeringRoutes } from '@/engineeringRoutes';
import { shiftLogSoeRoutes } from '@/shiftLogSoeRoutes';
import { automationRoutes } from '@/automationRoutes';
import { tenantsOccupancySpecialRoutes } from '@/tenantsOccupancySpecialRoutes';
import { qualityLaborRoutes, qualityLaborSettingsRoutes } from '@/routes/qualityLaborRoutes';
import { assessmentRoutes, assessmentSettingsRoutes } from '@/routes/assessmentRoutes';
import { incidentRoutes, incidentSettingsRoutes } from '@/routes/incidentRoutes';
import { otAssetsRoutes, otAssetsSettingsRoutes } from '@/routes/otAssetsRoutes';
import { otIdsRiskRoutes, otIdsRiskSettingsRoutes } from '@/routes/otIdsRiskRoutes';
import NotFoundPage from '@/pages/NotFoundPage';
import { CookieBanner } from '@/components/CookieBanner';
import PwaChrome from '@/components/pwa/PwaChrome';
import SettingsLayout from '@/pages/settings/SettingsLayout';
import { LEGACY_SETTINGS_REDIRECTS } from '@/pages/settings/redirects';

import { useQueryClient } from '@tanstack/react-query';
import { PageErrorBoundary } from '@/components/ErrorBoundary';
import PageLoading from '@/components/PageLoading';
import { Suspense, useEffect, useState, useRef } from 'react';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { useAsmOrgStore } from '@/hooks/useAssessmentOrg';
import { isAssessmentOnly } from '@/hooks/useNavigation';
import { organizationsApi } from '@/api/organizations';
import { useSparkplugListener } from '@/hooks/useSparkplugListener';
import { useOrgTheme } from '@/hooks/useOrgTheme';
import { Loader2 } from '@/components/icons';
import i18n from '@/i18n';
import { lazyPage } from '@/lib/lazyPage';

const OrganizationsPage = lazyPage(() => import('@/pages/OrganizationsPage'));
const ForecastsPage = lazyPage(() => import('@/pages/ForecastsPage'));
const RemoteSitesPage = lazyPage(() => import('@/pages/RemoteSitesPage'));
const WaterPage = lazyPage(() => import('@/pages/WaterPage'));
const PvPage = lazyPage(() => import('@/pages/PvPage'));
const UNSExplorerPage = lazyPage(() => import('@/pages/UNSExplorerPage'));
const DashboardPage = lazyPage(() => import('@/pages/DashboardPage'));
const SetupWizardPage = lazyPage(() => import('@/pages/SetupWizardPage'));
const SitesPage = lazyPage(() => import('@/pages/SitesPage'));
const AreasPage = lazyPage(() => import('@/pages/AreasPage'));
const GatewaysPage = lazyPage(() => import('@/pages/GatewaysPage'));
const GatewayDetailPage = lazyPage(() => import('@/pages/GatewayDetailPage'));
const MapPage = lazyPage(() => import('@/pages/MapPage'));
const InventoryPage = lazyPage(() => import('@/pages/InventoryPage'));
const TagsPage = lazyPage(() => import('@/pages/TagsPage'));
const TrendPage = lazyPage(() => import('@/pages/TrendPage'));
const HistoryPage = lazyPage(() => import('@/pages/HistoryPage'));
const HistoryStoragePage = lazyPage(() => import('@/pages/HistoryStoragePage'));
const MqttMonitorPage = lazyPage(() => import('@/pages/MqttMonitorPage'));
const AlarmsPage = lazyPage(() => import('@/pages/AlarmsPage'));
const AlarmKpiPage = lazyPage(() => import('@/pages/AlarmKpiPage'));
const AlarmEscalationPage = lazyPage(() => import('@/pages/AlarmEscalationPage'));
const UsersPage = lazyPage(() => import('@/pages/UsersPage'));
const RecipesPage = lazyPage(() => import('@/pages/RecipesPage'));
const DiagnosticsPage = lazyPage(() => import('@/pages/DiagnosticsPage'));
const ReportsPage = lazyPage(() => import('@/pages/ReportsPage'));
const ShiftsPage = lazyPage(() => import('@/pages/ShiftsPage'));
const MaintenancePage = lazyPage(() => import('@/pages/MaintenancePage'));
const CustomKPIsPage = lazyPage(() => import('@/pages/CustomKPIsPage'));
const CalculatedTagsPage = lazyPage(() => import('@/pages/CalculatedTagsPage'));
const RulesPage = lazyPage(() => import('@/pages/RulesPage'));
const OEEProfilesPage = lazyPage(() => import('@/pages/OEEProfilesPage'));
const ProductionOrdersPage = lazyPage(() => import('@/pages/ProductionOrdersPage'));
const ArticlesPage = lazyPage(() => import('@/pages/ArticlesPage'));
const SchedulingPage = lazyPage(() => import('@/pages/SchedulingPage'));
const SchedulingSettingsPage = lazyPage(() => import('@/pages/settings/SchedulingSettingsPage'));
const CustomFieldsPage = lazyPage(() => import('@/pages/settings/CustomFieldsPage'));
const FddPage = lazyPage(() => import('@/pages/FddPage'));
const FddEquipmentPage = lazyPage(() => import('@/pages/FddEquipmentPage'));
const ResourcesPage = lazyPage(() => import('@/pages/ResourcesPage'));
const ResourceBookingsPage = lazyPage(() => import('@/pages/ResourceBookingsPage'));
const ResourceChargesPage = lazyPage(() => import('@/pages/ResourceChargesPage'));
const CmmsPage = lazyPage(() => import('@/pages/CmmsPage'));
const CmmsAssetsPage = lazyPage(() => import('@/pages/CmmsAssetsPage'));
const CmmsPartsPage = lazyPage(() => import('@/pages/CmmsPartsPage'));
const MobileWorkOrdersPage = lazyPage(() => import('@/pages/MobileWorkOrdersPage'));
const ProductionReportPage = lazyPage(() => import('@/pages/ProductionReportPage'));
const DowntimePage = lazyPage(() => import('@/pages/DowntimePage'));
const SPCPage = lazyPage(() => import('@/pages/SPCPage'));
const TraceabilityPage = lazyPage(() => import('@/pages/TraceabilityPage'));
const ErpConnectorsPage = lazyPage(() => import('@/pages/ErpConnectorsPage'));
const AuditTrailPage = lazyPage(() => import('@/pages/AuditTrailPage'));
const SignaturesPage = lazyPage(() => import('@/pages/SignaturesPage'));
const RetentionPage = lazyPage(() => import('@/pages/RetentionPage'));
const ValidationPackPage = lazyPage(() => import('@/pages/ValidationPackPage'));
const HaccpPage = lazyPage(() => import('@/pages/HaccpPage'));
const HaccpReadingPage = lazyPage(() => import('@/pages/HaccpReadingPage'));
const OperatorPanelPage = lazyPage(() => import('@/pages/OperatorPanelPage'));
const OEEKioskPage = lazyPage(() => import('@/pages/OEEKioskPage'));
const TvSynopticsPage = lazyPage(() => import('@/pages/TvSynopticsPage'));
const I3XPage = lazyPage(() => import('@/pages/I3XPage'));
const I3XSettingsPage = lazyPage(() => import('@/pages/I3XPage'), 'I3XSettingsPage');
const ProtocolServersPage = lazyPage(() => import('@/pages/ProtocolServersPage'));
const SynopticsPage = lazyPage(() => import('@/pages/SynopticsPage'));
const SynopticEditorPage = lazyPage(() => import('@/pages/SynopticEditorPage'));
const AcceptInvitePage = lazyPage(() => import('@/pages/AcceptInvitePage'));
const AuditPage = lazyPage(() => import('@/pages/AuditPage'));
const ForgotPasswordPage = lazyPage(() => import('@/pages/ForgotPasswordPage'));
const ResetPasswordPage = lazyPage(() => import('@/pages/ResetPasswordPage'));
const ProfilePage = lazyPage(() => import('@/pages/ProfilePage'));
const ConnectedAppsPage = lazyPage(() => import('@/pages/ConnectedAppsPage'));
const FleetPage = lazyPage(() => import('@/pages/FleetPage'));
const SecurityPage = lazyPage(() => import('@/pages/SecurityPage'));
const InfrastructurePage = lazyPage(() => import('@/pages/InfrastructurePage'));
const ReleasesPage = lazyPage(() => import('@/pages/ReleasesPage'));
const PrivacyPage = lazyPage(() => import('@/pages/PrivacyPage'));
const TermsPage = lazyPage(() => import('@/pages/TermsPage'));
const MobileHomePage = lazyPage(() => import('@/pages/MobileHomePage'));
const FavoritesPage = lazyPage(() => import('@/pages/FavoritesPage'));
const AlarmDetailPage = lazyPage(() => import('@/pages/AlarmDetailPage'));
const EnergyDashboardPage = lazyPage(() => import('@/pages/EnergyDashboardPage'));
const EnergyMetersPage = lazyPage(() => import('@/pages/EnergyMetersPage'));
const EnergySettingsPage = lazyPage(() => import('@/pages/EnergySettingsPage'));
const AccessSettings = lazyPage(() => import('@/pages/settings/sections'), 'AccessSettings');
const LegacyOrgSettingsRedirect = lazyPage(() => import('@/pages/settings/sections'), 'LegacyOrgSettingsRedirect');
const LegacySystemRedirect = lazyPage(() => import('@/pages/settings/sections'), 'LegacySystemRedirect');
const ModulesSettings = lazyPage(() => import('@/pages/settings/sections'), 'ModulesSettings');
const MqttForwardsSettings = lazyPage(() => import('@/pages/settings/sections'), 'MqttForwardsSettings');
const MqttLoginsSettings = lazyPage(() => import('@/pages/settings/sections'), 'MqttLoginsSettings');
const OrganizationSettings = lazyPage(() => import('@/pages/settings/sections'), 'OrganizationSettings');
const OrgSection = lazyPage(() => import('@/pages/settings/sections'), 'OrgSection');
const SystemSection = lazyPage(() => import('@/pages/settings/sections'), 'SystemSection');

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
                <Suspense fallback={<PageLoading />}>
                    <Outlet />
                </Suspense>
            </PageErrorBoundary>
        </MainLayout>
    );
};

/** The wall displays: nobody is there to press a button. */
const KioskWrapper = () => (
    <PageErrorBoundary resetKey={useLocation().pathname} retryEvery={30_000}>
        <Suspense fallback={<PageLoading />}>
            <Outlet />
        </Suspense>
    </PageErrorBoundary>
);

/** The pages without the menu: login, invitation, password, privacy. */
const PublicWrapper = () => (
    <PageErrorBoundary resetKey={useLocation().pathname}>
        <Suspense fallback={<PageLoading />}>
            <Outlet />
        </Suspense>
    </PageErrorBoundary>
);

function App() {
    const { selectedOrgId, setSelectedOrgId } = useNavigationStore();
    const queryClient = useQueryClient();
    const { user } = useAuthStore();
    const [isInitializing, setIsInitializing] = useState(true);
    const seenBy = useRef<{ org: number | null; user: number | undefined }>({ org: null, user: undefined });

    // Global Sparkplug B listener - tracks device online/offline status across all pages
    useSparkplugListener();

    // Per-organization accent color (yellow default, B/W auto-inverts).
    useOrgTheme();

    // What was read of an organization, or by a user, is not shown to another:
    // most answers are kept under a key that does not say whose they are.
    const userId = user?.id;
    useEffect(() => {
        const { org, user: before } = seenBy.current;
        if ((org !== null && org !== selectedOrgId) || (before !== undefined && before !== userId)) {
            queryClient.removeQueries({ type: 'inactive' });
            void queryClient.resetQueries();
        }
        seenBy.current = { org: selectedOrgId, user: userId };
    }, [selectedOrgId, userId, queryClient]);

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
            <Route element={<PublicWrapper />}>
                <Route path="/accept-invite" element={<AcceptInvitePage />} />
                <Route path="/forgot-password" element={<ForgotPasswordPage />} />
                <Route path="/reset-password" element={<ResetPasswordPage />} />
                <Route path="/privacy" element={<PrivacyPage />} />
                <Route path="/terms" element={<TermsPage />} />
            </Route>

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
                    <Route path="/gateways/:id" element={<GatewayDetailPage />} />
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
                    <Route path="/history-storage" element={<HistoryStoragePage />} />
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
                    <Route path="/resources" element={<ResourcesPage />} />
                    <Route path="/resources/bookings" element={<ResourceBookingsPage />} />
                    <Route path="/resources/charges" element={<ResourceChargesPage />} />
                    <Route path="/kpis" element={<CustomKPIsPage />} />
                    <Route path="/production-orders" element={<ProductionOrdersPage />} />
                    <Route path="/production-orders/:id" element={<ProductionOrdersPage />} />
                    <Route path="/articles" element={<ArticlesPage />} />
                    <Route path="/scheduling" element={<SchedulingPage />} />
                    <Route path="/operator-panel" element={<OperatorPanelPage />} />
                    <Route path="/production-report" element={<ProductionReportPage />} />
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
