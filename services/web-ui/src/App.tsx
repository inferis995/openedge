import { Routes, Route, Outlet, Navigate, useLocation } from 'react-router-dom';
import { usePageGate } from '@/hooks/useOrgModules';
import MainLayout from '@/components/layout/MainLayout';
import LoginPage from '@/pages/LoginPage';
import RequireAuth from '@/components/RequireAuth';
import RequireAdmin from '@/components/RequireAdmin';

import OrganizationsPage from '@/pages/OrganizationsPage';
import OrgSettingsPage from '@/pages/OrgSettingsPage';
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
import SystemPage from '@/pages/SystemPage';
import TrendPage from '@/pages/TrendPage';
import HistoryPage from '@/pages/HistoryPage';
import MqttMonitorPage from '@/pages/MqttMonitorPage';
import AlarmsPage from '@/pages/AlarmsPage';
import AlarmKpiPage from '@/pages/AlarmKpiPage';
import AlarmEscalationPage from '@/pages/AlarmEscalationPage';
import UsersPage from '@/pages/UsersPage';
import RecipesPage from '@/pages/RecipesPage';
import DiagnosticsPage from '@/pages/DiagnosticsPage';
import ReportsPage from '@/pages/ReportsPage';
import ShiftsPage from '@/pages/ShiftsPage';
import MaintenancePage from '@/pages/MaintenancePage';
import CustomKPIsPage from '@/pages/CustomKPIsPage';
import CalculatedTagsPage from '@/pages/CalculatedTagsPage';
import RulesPage from '@/pages/RulesPage';
import OEEProfilesPage from '@/pages/OEEProfilesPage';
import ProductionOrdersPage from '@/pages/ProductionOrdersPage';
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
import I3XPage from '@/pages/I3XPage';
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

import { useEffect, useState, useRef } from 'react';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useTrendStore } from '@/stores/useTrendStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { organizationsApi } from '@/api/organizations';
import { useSparkplugListener } from '@/hooks/useSparkplugListener';
import { useOrgTheme } from '@/hooks/useOrgTheme';
import { Loader2 } from 'lucide-react';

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
            <Outlet />
        </MainLayout>
    );
};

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
                <span className="ml-2 text-lg">Initializing...</span>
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
                <Route path="/tv/oee" element={<OEEKioskPage />} />
                <Route path="/tv/synoptics" element={<TvSynopticsPage />} />
            </Route>

            <Route element={<RequireAuth />}>
                <Route element={<LayoutWrapper />}>
                    <Route path="/" element={<DashboardPage />} />
                    <Route path="/setup" element={<SetupWizardPage />} />
                    <Route path="/organizations" element={<OrganizationsPage />} />
                    <Route path="/organizations/:id/settings" element={<OrgSettingsPage />} />
                    <Route path="/sites" element={<SitesPage />} />
                    <Route path="/areas" element={<AreasPage />} />
                    <Route path="/gateways" element={<GatewaysPage />} />
                    <Route path="/map" element={<MapPage />} />
                    <Route path="/inventory" element={<InventoryPage />} />
                    <Route path="/tags" element={<TagsPage />} />
                    <Route path="/calculated-tags" element={<CalculatedTagsPage />} />
                    <Route path="/rules" element={<RulesPage />} />
                    <Route path="/uns" element={<UNSExplorerPage />} />
                    <Route path="/system" element={<SystemPage />} />
                    <Route path="/trend" element={<TrendPage />} />
                    <Route path="/forecasts" element={<ForecastsPage />} />
                    <Route path="/remote-sites" element={<RemoteSitesPage />} />
                    <Route path="/water" element={<WaterPage />} />
                    <Route path="/pv" element={<PvPage />} />
                    <Route path="/energy" element={<EnergyDashboardPage />} />
                    <Route path="/energy/meters" element={<EnergyMetersPage />} />
                    <Route path="/energy/settings" element={<EnergySettingsPage />} />
                    <Route path="/history" element={<HistoryPage />} />
                    <Route path="/alarms" element={<AlarmsPage />} />
                    <Route path="/alarm-kpis" element={<AlarmKpiPage />} />
                    <Route path="/alarm-escalation" element={<AlarmEscalationPage />} />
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
                    <Route path="/oee-profiles" element={<OEEProfilesPage />} />
                    <Route path="/production-orders" element={<ProductionOrdersPage />} />
                    <Route path="/production-orders/:id" element={<ProductionOrdersPage />} />
                    <Route path="/operator-panel" element={<OperatorPanelPage />} />
                    <Route path="/downtime" element={<DowntimePage />} />
                    <Route path="/spc" element={<SPCPage />} />
                    <Route path="/traceability" element={<TraceabilityPage />} />
                    <Route path="/erp-connectors" element={<ErpConnectorsPage />} />
                    <Route path="/compliance/audit" element={<AuditTrailPage />} />
                    <Route path="/compliance/signatures" element={<SignaturesPage />} />
                    <Route path="/haccp" element={<HaccpPage />} />
                    <Route path="/haccp/reading" element={<HaccpReadingPage />} />
                    <Route path="/i3x" element={<I3XPage />} />
                    <Route path="/synoptics" element={<SynopticsPage />} />
                    <Route path="/synoptics/:id" element={<SynopticEditorPage mode="view" />} />
                    <Route path="/synoptics/:id/edit" element={<SynopticEditorPage mode="edit" />} />
                    <Route path="/users" element={<UsersPage />} />
                    <Route path="/profile" element={<ProfilePage />} />
                    <Route path="/connected-apps" element={<ConnectedAppsPage />} />
                </Route>
            </Route>

            <Route element={<RequireAdmin />}>
                <Route element={<LayoutWrapper />}>
                    <Route path="/diagnostics" element={<DiagnosticsPage />} />
                    <Route path="/mqtt-monitor" element={<MqttMonitorPage />} />
                    <Route path="/audit" element={<AuditPage />} />
                    <Route path="/fleet" element={<FleetPage />} />
                    <Route path="/releases" element={<ReleasesPage />} />
                    <Route path="/security" element={<SecurityPage />} />
                    <Route path="/infrastructure" element={<InfrastructurePage />} />
                    <Route path="/compliance/retention" element={<RetentionPage />} />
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
