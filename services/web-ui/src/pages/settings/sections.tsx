import { useEffect, type ReactNode } from 'react';
import { Link, Navigate, useLocation, useParams, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ArrowRight, Building2, LayoutGrid } from 'lucide-react';
import { PageHeader } from '@/components/ui/page-header';
import { PageSkeleton } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { OrgGeneralSection, OrgMark, SavedNote } from '@/components/settings/OrgGeneralSettings';
import { OrgModulesField } from '@/components/OrgModulesField';
import { OrgMFAField } from '@/components/OrgMFAField';
import OrgSettingsSections, { type OrgIntegrationSection } from '@/components/OrgSettingsSections';
import MqttClientsPanel from '@/components/MqttClientsPanel';
import MqttForwardsPanel from '@/components/MqttForwardsPanel';
import SystemPage from '@/pages/SystemPage';
import { findSettingsItem, navSections } from '@/components/layout/navigation';
import { useNavigation } from '@/hooks/useNavigation';
import { useOrganizations } from '@/hooks/useOrganizations';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { Organization } from '@/types';

/** The header of a settings entry: its name, its one line, where it sits. */
function SettingsHeader({ actions, children }: { actions?: ReactNode; children?: ReactNode }) {
    const { t } = useTranslation();
    const { pathname } = useLocation();
    const { settings } = useNavigation();
    const hit = findSettingsItem(settings, pathname);
    if (!hit) return null;
    return (
        <PageHeader
            title={t(hit.item.key)}
            description={hit.item.hint ? t(hit.item.hint) : undefined}
            breadcrumbs={[{ label: t('nav.settings'), to: '/settings' }, { label: t(hit.section.key) }]}
            actions={actions}
        >
            {children}
        </PageHeader>
    );
}

/**
 * The organization the settings are about: the user's own, or the one a
 * global admin selected in the header.
 */
function useSettingsOrg(): { org?: Organization; isLoading: boolean } {
    const { user } = useAuthStore();
    const { selectedOrgId } = useNavigationStore();
    const { organizations, isLoading } = useOrganizations();
    const id = user?.org_id ?? selectedOrgId;
    return { org: organizations.find((o) => o.id === id), isLoading };
}

/** Renders the children with the organization, or says to pick one first. */
function WithOrg({ children }: { children: (org: Organization) => ReactNode }) {
    const { t } = useTranslation();
    const { org, isLoading } = useSettingsOrg();
    if (isLoading) return <PageSkeleton variant="form" rows={3} />;
    if (!org) {
        return (
            <EmptyState icon={Building2} title={t('shell.settings.no_org_title')}
                description={t('shell.settings.no_org_desc')} className="rounded-lg border bg-card" />
        );
    }
    return <>{children(org)}</>;
}

/** Organizzazione › Generale: name, colour, logo. */
export function OrganizationSettings() {
    return (
        <>
            <SettingsHeader />
            <WithOrg>{(org) => (
                <div className="space-y-6">
                    <div className="flex items-center gap-3">
                        <OrgMark org={org} />
                        <p className="text-sm font-medium">{org.name}</p>
                    </div>
                    <OrgGeneralSection key={org.id} org={org} />
                </div>
            )}</WithOrg>
        </>
    );
}

/** One section of the organization settings components (invites, API keys, edge, webhooks). */
export function OrgSection({ section }: { section: OrgIntegrationSection }) {
    return (
        <>
            <SettingsHeader />
            <WithOrg>{(org) => <OrgSettingsSections key={`${org.id}-${section}`} org={org} section={section} />}</WithOrg>
        </>
    );
}

/** Utenti e permessi › Accesso: MFA policy and single sign-on. */
export function AccessSettings() {
    const { t } = useTranslation();
    return (
        <>
            <SettingsHeader />
            <WithOrg>{(org) => (
                <div className="space-y-6">
                    <SettingsCard title={t('orgSettings.mfa_title')} description={t('orgSettings.desc_security')} footer={<SavedNote />}>
                        <OrgMFAField key={org.id} orgId={org.id} initial={!!org.mfa_required} />
                    </SettingsCard>
                    <section className="space-y-3">
                        <div>
                            <h2 className="text-base font-semibold">{t('orgSettings.sso')}</h2>
                            <p className="text-sm text-muted-foreground">{t('orgSettings.desc_sso')}</p>
                        </div>
                        <OrgSettingsSections key={`${org.id}-sso`} org={org} section="sso" />
                    </section>
                </div>
            )}</WithOrg>
        </>
    );
}

export function MqttLoginsSettings() {
    return (
        <>
            <SettingsHeader />
            <WithOrg>{(org) => <MqttClientsPanel key={org.id} orgId={org.id} />}</WithOrg>
        </>
    );
}

export function MqttForwardsSettings() {
    return (
        <>
            <SettingsHeader />
            <WithOrg>{(org) => <MqttForwardsPanel key={org.id} orgId={org.id} />}</WithOrg>
        </>
    );
}

/**
 * Moduli: what the organization uses, and the settings of each module.
 * The configuration of a vertical lives with it: this lists where.
 */
export function ModulesSettings() {
    const { t } = useTranslation();
    const { access, pageGate, settings } = useNavigation();
    // Module pages that configure rather than show: they stay in their
    // module's group of the menu, and are listed here too.
    const configPages = ['/oee-profiles', '/shifts', '/recipes', '/fdd/equipment', '/compliance/validation'];
    const nav = navSections(access, pageGate).flatMap((s) => s.items).filter((i) => configPages.includes(i.path));
    const moduleSettings = settings.flatMap((s) => s.items).filter((i) => i.path.startsWith('/settings/modules/') || i.path === '/settings/integrations/erp');
    const links = [...moduleSettings, ...nav];
    return (
        <>
            <SettingsHeader />
            <WithOrg>{(org) => (
                <SettingsCard title={t('orgSettings.modules_card_title')} description={t('orgSettings.modules_card')} footer={<SavedNote />}>
                    <OrgModulesField orgId={org.id} />
                </SettingsCard>
            )}</WithOrg>
            {links.length > 0 && (
                <section className="space-y-3">
                    <div>
                        <h2 className="text-base font-semibold">{t('shell.settings.module_config_title')}</h2>
                        <p className="text-sm text-muted-foreground">{t('shell.settings.module_config_desc')}</p>
                    </div>
                    <ul className="grid gap-3 sm:grid-cols-2">
                        {links.map((item) => (
                            <li key={item.path}>
                                <Link to={item.path}
                                    className="group flex h-full items-start gap-3 rounded-lg border bg-card p-4 transition-colors hover:border-foreground/30 hover:bg-muted/40">
                                    <item.icon className="mt-0.5 size-5 shrink-0 text-muted-foreground" aria-hidden />
                                    <span className="min-w-0 flex-1">
                                        <span className="block font-medium">{t(item.key)}</span>
                                        {item.hint && <span className="block text-sm text-muted-foreground">{t(item.hint)}</span>}
                                    </span>
                                    <ArrowRight className="size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5" aria-hidden />
                                </Link>
                            </li>
                        ))}
                    </ul>
                </section>
            )}
            {links.length === 0 && (
                <EmptyState icon={LayoutGrid} title={t('shell.settings.no_module_config')} />
            )}
        </>
    );
}

/** One section of the platform settings (global admin). */
export function SystemSection({ section }: { section: string }) {
    return (
        <>
            <SettingsHeader />
            <SystemPage section={section} />
        </>
    );
}

// ── Old addresses ───────────────────────────────────────────────────────────
// Every page that moved into the settings area keeps its old URL as a
// redirect: bookmarks, links in e-mails and the docs keep working.

const SYSTEM_TABS: Record<string, string> = {
    mqtt: '/settings/system',
    notifications: '/settings/notifications',
    backup: '/settings/system/backup',
    database: '/settings/system/database',
    kpi: '/settings/system/kpi',
    integrations: '/settings/integrations/influxdb',
    sso: '/settings/users/access',
};

/** /system?tab=x → its settings entry. */
export function LegacySystemRedirect() {
    const [params] = useSearchParams();
    return <Navigate to={SYSTEM_TABS[params.get('tab') ?? 'mqtt'] ?? '/settings/system'} replace />;
}

const ORG_TABS: Record<string, string> = {
    general: '/settings/organization',
    modules: '/settings/modules',
    security: '/settings/users/access',
    sso: '/settings/users/access',
    invites: '/settings/users/invites',
    apikeys: '/settings/security/api-keys',
    edge: '/settings/organization/edge',
    mqtt: '/settings/security/mqtt',
    webhooks: '/settings/integrations/webhooks',
};

/**
 * /organizations/:id/settings?tab=x → the settings entry, with that
 * organization selected (a global admin's settings follow the header's choice).
 */
export function LegacyOrgSettingsRedirect() {
    const { id } = useParams();
    const [params] = useSearchParams();
    const { isGlobalAdmin } = useAuthStore();
    const { selectedOrgId, setSelectedOrgId } = useNavigationStore();
    const orgId = Number(id);
    const target = ORG_TABS[params.get('tab') ?? 'general'] ?? '/settings/organization';
    const mustSelect = isGlobalAdmin() && !!orgId && orgId !== selectedOrgId;
    // Selected first, then redirected on the next render.
    useEffect(() => {
        if (mustSelect) setSelectedOrgId(orgId);
    }, [mustSelect, orgId, setSelectedOrgId]);
    if (mustSelect) return <PageSkeleton variant="form" rows={2} />;
    return <Navigate to={target} replace />;
}
