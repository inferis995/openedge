// The one list of places in the application.
//
// The sidebar, the breadcrumb in the header, the settings area's own menu and
// the command palette (Ctrl+K) all read it. They used to keep their own: the
// sidebar had 29 items in one flat list with labels half in Italian and half
// in English, and the breadcrumb spelled a page by capitalising its URL
// ("Oee-profiles").
//
// Two trees:
//  - navSections: the sidebar, grouped by what the person does — look at the
//    plant (Monitoraggio), describe it (Impianto), run a vertical (Produzione,
//    Energia, …), look back (Report). Configuration is not in it.
//  - settingsSections: everything that configures the product, in one
//    Impostazioni area with its own menu (/settings/…).
import type { IconType } from '@/components/icons';
import { laborNavItems, qualityLaborSettingsItems, qualitySection } from './navQualityLabor';
import { batchNavItems } from './navigation.batch';
import { sequencesNavItems } from './navigation.sequences';
import { shiftLogNavItem, soeNavItem } from './navigation.shiftlog';
import { assessmentSettingsItems, otSecuritySection } from './navAssessment';
import { nis2NavItems, nis2SettingsItems } from './navNis2';
import { otAssetsSettingsItems, withOtAssets } from './navOtAssets';
import { otIdsRiskSettingsItems, withOtIdsRisk } from './navOtIdsRisk';
import { schedulingNavItems, schedulingSettingsItems } from './navigation.scheduling';
import { automationNavItems } from './navigation.automation';
import { occupancySpecialNavItems, tenantBillingNavItems } from './navigation.tenants';
import { engineeringNavItems } from './navigation.engineering';
import {
    Activity, BarChart3, Bell, Building2, Calculator, ChefHat, ClipboardList, Clock, Cpu, Factory,
    FileText, FolderTree, Gauge, History, LayoutDashboard, LayoutTemplate, Map, MapPin,
    Network, PackageOpen, Plug, Radio, Rocket, Server, Settings, Shield, Tags, Target,
    TrendingUp, Users, Wrench, Workflow, Sparkles, Siren, Smartphone, Star, RadioTower, Droplets, Sun, Zap, GitFork,
    ArrowLeftRight, GitBranch, MonitorSmartphone, PauseCircle, ClipboardCheck,
    Thermometer, AirVent, DoorOpen, CalendarCheck, Receipt, Hammer, Boxes, Package,
    ClipboardPen, Link2, PenLine, Archive, FileCheck, KeyRound, UserPlus, LayoutGrid,
    HardDrive, Database, Key, ScrollText, Webhook, Share2, Lock, Stethoscope, Settings2, Code2, ListPlus, PackageSearch,
} from '@/components/icons';

export interface NavItem {
    /** i18n key of the label. */
    key: string;
    path: string;
    icon: IconType;
    /** i18n key of a one-line explanation, shown in the quick search and as the page's description. */
    hint?: string;
    /** Shows the count of unacknowledged alarms next to the entry. */
    badge?: 'alarms';
}

export interface NavSection {
    /** i18n key of the heading, under nav.section.* */
    key: string;
    /** The section's icon, shown when the sidebar is folded to a rail. */
    icon?: IconType;
    items: NavItem[];
}

export interface NavAccess {
    isAdmin: boolean;
    isGlobalAdmin: boolean;
    isOrgScoped: boolean;
    /** An assessor with no organization of its own, or working in one it
     *  is assigned to: the core pages would answer 403, so the menu holds
     *  the assessment pages only (docs/modules/ASSESSMENT.md). */
    assessmentOnly?: boolean;
}

/** The paths an assessment-only user sees (assessmentOnly). */
const ASSESSMENT_PATHS = new Set([
    ...otSecuritySection.items.map((i) => i.path),
    ...assessmentSettingsItems.map((i) => i.path),
]);

/** Who may open a settings entry. */
export type SettingsScope = 'all' | 'admin' | 'global';

export interface SettingsItem extends NavItem {
    scope: SettingsScope;
}

export interface SettingsSection extends NavSection {
    icon: IconType;
    items: SettingsItem[];
}

export const SETTINGS_ROOT = '/settings';

/**
 * Everything that configures the product, in the order of the settings menu.
 * The scope says who may see an entry; the module catalog (pageAllowed) hides
 * the entries of modules the organization switched off.
 */
const SETTINGS: SettingsSection[] = [
    {
        key: 'settings.section.organization', icon: Building2, items: [
            { key: 'settings.item.org_general', path: '/settings/organization', icon: Settings2, hint: 'settings.hint.org_general', scope: 'admin' },
            { key: 'settings.item.edge', path: '/settings/organization/edge', icon: Server, hint: 'settings.hint.edge', scope: 'admin' },
            { key: 'nav.organizations', path: '/settings/organizations', icon: Building2, hint: 'nav.hint.organizations', scope: 'global' },
        ],
    },
    {
        key: 'settings.section.users', icon: Users, items: [
            { key: 'nav.users', path: '/settings/users', icon: Users, hint: 'nav.hint.users', scope: 'admin' },
            { key: 'settings.item.invites', path: '/settings/users/invites', icon: UserPlus, hint: 'settings.hint.invites', scope: 'admin' },
            { key: 'settings.item.access', path: '/settings/users/access', icon: KeyRound, hint: 'settings.hint.access', scope: 'admin' },
        ],
    },
    {
        key: 'settings.section.modules', icon: LayoutGrid, items: [
            { key: 'settings.item.modules', path: '/settings/modules', icon: LayoutGrid, hint: 'settings.hint.modules', scope: 'admin' },
            { key: 'nav.energy_settings', path: '/settings/modules/energy', icon: Zap, hint: 'nav.hint.energy_settings', scope: 'all' },
            { key: 'nav.retention', path: '/settings/modules/retention', icon: Archive, hint: 'nav.hint.retention', scope: 'admin' },
            // Configuration only: how OEE is computed per machine. Shifts and
            // recipes are operational data and stay in Produzione
            // (docs/reference/MODULES.md, "Where a module's pages live").
            { key: 'nav.oee_profiles', path: '/settings/modules/oee-profiles', icon: Gauge, hint: 'nav.hint.oee_profiles', scope: 'all' },
            // The organization's own fields on orders, lots, machines,
            // articles, work orders… (docs/modules/CUSTOM_FIELDS.md).
            { key: 'nav.custom_fields', path: '/settings/modules/custom-fields', icon: ListPlus, hint: 'nav.hint.custom_fields', scope: 'admin' },
            ...qualityLaborSettingsItems,
            ...schedulingSettingsItems,
            ...assessmentSettingsItems,
            ...nis2SettingsItems,
            ...otAssetsSettingsItems,
            ...otIdsRiskSettingsItems,
        ],
    },
    {
        key: 'settings.section.notifications', icon: Bell, items: [
            { key: 'settings.item.channels', path: '/settings/notifications', icon: Bell, hint: 'settings.hint.channels', scope: 'global' },
            { key: 'nav.alarm_escalation', path: '/settings/notifications/escalation', icon: Siren, hint: 'nav.hint.alarm_escalation', scope: 'all' },
        ],
    },
    {
        key: 'settings.section.security', icon: Shield, items: [
            { key: 'nav.security', path: '/settings/security', icon: Lock, hint: 'nav.hint.security', scope: 'global' },
            { key: 'settings.item.api_keys', path: '/settings/security/api-keys', icon: Key, hint: 'settings.hint.api_keys', scope: 'admin' },
            { key: 'settings.item.mqtt_logins', path: '/settings/security/mqtt', icon: Network, hint: 'settings.hint.mqtt_logins', scope: 'admin' },
            { key: 'nav.audit_log', path: '/settings/security/audit', icon: ScrollText, hint: 'nav.hint.audit_log', scope: 'global' },
        ],
    },
    {
        key: 'settings.section.integrations', icon: Plug, items: [
            { key: 'settings.item.mqtt_forwards', path: '/settings/integrations/mqtt-forwards', icon: Share2, hint: 'settings.hint.mqtt_forwards', scope: 'admin' },
            { key: 'settings.item.webhooks', path: '/settings/integrations/webhooks', icon: Webhook, hint: 'settings.hint.webhooks', scope: 'admin' },
            { key: 'settings.item.influxdb', path: '/settings/integrations/influxdb', icon: Database, hint: 'settings.hint.influxdb', scope: 'global' },
            { key: 'nav.i3x', path: '/settings/integrations/i3x', icon: Network, hint: 'settingsUx.hint.i3x_config', scope: 'all' },
            { key: 'protocolServers.nav', path: '/settings/integrations/protocol-servers', icon: Server, hint: 'protocolServers.hint', scope: 'all' },
            { key: 'nav.connected_apps', path: '/settings/integrations/apps', icon: Plug, hint: 'nav.hint.connected_apps', scope: 'all' },
            { key: 'nav.erp_connectors', path: '/settings/integrations/erp', icon: ArrowLeftRight, hint: 'nav.hint.erp_connectors', scope: 'all' },
        ],
    },
    {
        key: 'settings.section.system', icon: Server, items: [
            { key: 'settings.item.broker', path: '/settings/system', icon: Radio, hint: 'settings.hint.broker', scope: 'global' },
            { key: 'settings.item.backup', path: '/settings/system/backup', icon: HardDrive, hint: 'settings.hint.backup', scope: 'global' },
            { key: 'settings.item.database', path: '/settings/system/database', icon: Database, hint: 'settings.hint.database', scope: 'global' },
            { key: 'settings.item.kpi_targets', path: '/settings/system/kpi', icon: Target, hint: 'settings.hint.kpi_targets', scope: 'global' },
            { key: 'nav.infrastructure', path: '/settings/system/infrastructure', icon: Server, hint: 'nav.hint.infrastructure', scope: 'global' },
            { key: 'nav.fleet', path: '/settings/system/fleet', icon: Network, hint: 'nav.hint.fleet', scope: 'global' },
            { key: 'nav.releases', path: '/settings/system/releases', icon: PackageOpen, hint: 'nav.hint.releases', scope: 'global' },
            { key: 'nav.diagnostics', path: '/settings/system/diagnostics', icon: Stethoscope, hint: 'nav.hint.diagnostics', scope: 'global' },
            { key: 'nav.mqtt_monitor', path: '/settings/system/mqtt-monitor', icon: Activity, hint: 'nav.hint.mqtt_monitor', scope: 'global' },
            // The i3X explorer: browse and write through the API by hand.
            { key: 'settingsUx.item.developer_tools', path: '/settings/system/developer', icon: Code2, hint: 'settingsUx.hint.developer_tools', scope: 'admin' },
        ],
    },
];

export function scopeAllows(scope: SettingsScope, access: NavAccess): boolean {
    if (scope === 'global') return access.isGlobalAdmin;
    if (scope === 'admin') return access.isAdmin;
    return true;
}

/** The settings menu a user sees: entries out of their role or module left out. */
export function settingsSections(access: NavAccess, pageAllowed?: ((path: string) => boolean) | null): SettingsSection[] {
    return SETTINGS
        .map((s) => ({
            ...s,
            items: s.items.filter((i) => scopeAllows(i.scope, access) && (!pageAllowed || pageAllowed(i.path))
                && (!access.assessmentOnly || ASSESSMENT_PATHS.has(i.path))),
        }))
        .filter((s) => s.items.length > 0);
}

/** Every settings entry, whoever may see it: the router mounts them all. */
export function allSettingsItems(): SettingsItem[] {
    return SETTINGS.flatMap((s) => s.items);
}

/** The settings entry that is exactly this path, if any. */
export function findSettingsItem(sections: SettingsSection[], pathname: string): { section: SettingsSection; item: SettingsItem } | undefined {
    const clean = pathname.replace(/\/+$/, '') || '/';
    for (const section of sections) {
        const item = section.items.find((i) => i.path === clean);
        if (item) return { section, item };
    }
    return undefined;
}

/**
 * Where /settings, or a section without a page of its own
 * (/settings/integrations), takes the user: the first entry they may open.
 */
export function settingsLanding(sections: SettingsSection[], pathname: string): string | null {
    const all = sections.flatMap((s) => s.items);
    if (all.length === 0) return null;
    const clean = pathname.replace(/\/+$/, '');
    if (clean === SETTINGS_ROOT) return all[0].path;
    const inSection = all.find((i) => i.path.startsWith(clean + '/'));
    return (inSection ?? all[0]).path;
}

/**
 * The platform's own pages: what a global admin runs the whole installation
 * from. They keep the product's colours whatever organization is selected —
 * an organization's colour says "you are inside this tenant", and these pages
 * are not inside any.
 */
export function isPlatformPath(path: string): boolean {
    const clean = path.replace(/\/+$/, '');
    return clean === '/settings/system' || clean.startsWith('/settings/system/')
        || allSettingsItems().some((i) => i.scope === 'global' && i.path === clean);
}

/**
 * The sections of the sidebar, in order.
 *
 * Operational pages only: configuration lives under Impostazioni, a single
 * entry at the bottom.
 */
export function navSections(access: NavAccess, pageAllowed?: ((path: string) => boolean) | null): NavSection[] {
    const sections: NavSection[] = [
        {
            key: 'nav.section.overview', icon: LayoutDashboard,
            items: [
                { key: 'nav.dashboard', path: '/', icon: LayoutDashboard, hint: 'nav.hint.dashboard' },
                { key: 'nav.mobile_home', path: '/m', icon: Smartphone, hint: 'nav.hint.mobile_home' },
                { key: 'nav.favorites', path: '/favorites', icon: Star, hint: 'nav.hint.favorites' },
            ],
        },
        {
            key: 'nav.section.monitoring', icon: LayoutTemplate,
            items: [
                { key: 'nav.synoptics', path: '/synoptics', icon: LayoutTemplate, hint: 'nav.hint.synoptics' },
                { key: 'nav.alarms', path: '/alarms', icon: Bell, hint: 'nav.hint.alarms', badge: 'alarms' },
                { key: 'nav.trend', path: '/trend', icon: TrendingUp, hint: 'nav.hint.trend' },
                { key: 'nav.historian', path: '/history', icon: History, hint: 'nav.hint.historian' },
                { key: 'historyStorage.nav', path: '/history-storage', icon: Database, hint: 'historyStorage.nav_hint' },
                { key: 'nav.uns', path: '/uns', icon: FolderTree, hint: 'nav.hint.uns' },
                { key: 'nav.map', path: '/map', icon: Map, hint: 'nav.hint.map' },
            ],
        },
        {
            key: 'nav.section.plant', icon: Factory,
            items: [
                // The guided path through the pages below: site, area, gateway, tags, synoptic.
                ...(access.isAdmin
                    ? [{ key: 'plantWizard.nav', path: '/setup', icon: Rocket, hint: 'plantWizard.nav_hint' }]
                    : []),
                { key: 'nav.sites', path: '/sites', icon: Factory, hint: 'nav.hint.sites' },
                { key: 'nav.areas', path: '/areas', icon: MapPin, hint: 'nav.hint.areas' },
                { key: 'nav.gateways', path: '/gateways', icon: Cpu, hint: 'nav.hint.gateways' },
                { key: 'nav.tags', path: '/tags', icon: Tags, hint: 'nav.hint.tags' },
                { key: 'nav.calculated_tags', path: '/calculated-tags', icon: Calculator, hint: 'nav.hint.calculated_tags' },
                { key: 'nav.rules', path: '/rules', icon: Workflow, hint: 'nav.hint.rules' },
                { key: 'nav.inventory', path: '/inventory', icon: ClipboardList, hint: 'nav.hint.inventory' },
            ],
        },
        {
            key: 'nav.section.production', icon: ClipboardCheck,
            items: [
                // What the floor does every day first, then what it is set up with.
                { key: 'nav.operator_panel', path: '/operator-panel', icon: MonitorSmartphone, hint: 'nav.hint.operator_panel' },
                { key: 'nav.production_orders', path: '/production-orders', icon: ClipboardCheck, hint: 'nav.hint.production_orders' },
                ...schedulingNavItems,
                { key: 'prod.nav.report', path: '/production-report', icon: BarChart3, hint: 'prod.nav.report_hint' },
                { key: 'nav.downtime', path: '/downtime', icon: PauseCircle, hint: 'nav.hint.downtime' },
                ...laborNavItems,
                shiftLogNavItem,
                ...batchNavItems,
                { key: 'nav.articles', path: '/articles', icon: PackageSearch, hint: 'nav.hint.articles' },
                { key: 'nav.shifts', path: '/shifts', icon: Clock, hint: 'nav.hint.shifts' },
                { key: 'nav.recipes', path: '/recipes', icon: ChefHat, hint: 'nav.hint.recipes' },
            ],
        },
        // Qualità: the SPC and the lots with the non-conformities and the
        // CAPA, as the modules' Qualità pack groups them.
        {
            ...qualitySection,
            items: [
                ...qualitySection.items.slice(0, 2),
                { key: 'nav.spc', path: '/spc', icon: Activity, hint: 'nav.hint.spc' },
                { key: 'nav.traceability', path: '/traceability', icon: GitBranch, hint: 'nav.hint.traceability' },
                ...qualitySection.items.slice(2),
            ],
        },
        {
            // The Energia pack: its pages leave the menu when the module is
            // off (the catalog's nav_paths).
            key: 'nav.section.energy', icon: Zap,
            items: [
                { key: 'nav.energy', path: '/energy', icon: Zap, hint: 'nav.hint.energy' },
                { key: 'nav.energy_meters', path: '/energy/meters', icon: GitFork, hint: 'nav.hint.energy_meters' },
                ...tenantBillingNavItems,
            ],
        },
        {
            // The Edifici/BMS pack: fault detection, automation, spaces, booked resources.
            key: 'nav.section.buildings', icon: Building2,
            items: [
                { key: 'nav.fdd', path: '/fdd', icon: Thermometer, hint: 'nav.hint.fdd' },
                { key: 'nav.fdd_equipment', path: '/fdd/equipment', icon: AirVent, hint: 'nav.hint.fdd_equipment' },
                ...sequencesNavItems,
                ...automationNavItems,
                ...engineeringNavItems,
                ...occupancySpecialNavItems,
                { key: 'nav.resources', path: '/resources', icon: DoorOpen, hint: 'nav.hint.resources' },
                { key: 'nav.resource_bookings', path: '/resources/bookings', icon: CalendarCheck, hint: 'nav.hint.resource_bookings' },
                { key: 'nav.resource_charges', path: '/resources/charges', icon: Receipt, hint: 'nav.hint.resource_charges' },
            ],
        },
        {
            key: 'nav.section.utility', icon: Droplets,
            items: [
                { key: 'nav.remote_sites', path: '/remote-sites', icon: RadioTower, hint: 'nav.hint.remote_sites' },
                { key: 'nav.water', path: '/water', icon: Droplets, hint: 'nav.hint.water' },
                { key: 'nav.pv', path: '/pv', icon: Sun, hint: 'nav.hint.pv' },
                soeNavItem,
            ],
        },
        {
            // Maintenance windows (module maintenance) and the CMMS.
            key: 'nav.section.cmms', icon: Wrench,
            items: [
                { key: 'nav.maintenance', path: '/maintenance', icon: Wrench, hint: 'nav.hint.maintenance' },
                { key: 'nav.cmms', path: '/cmms', icon: Hammer, hint: 'nav.hint.cmms' },
                { key: 'nav.cmms_assets', path: '/cmms/assets', icon: Boxes, hint: 'nav.hint.cmms_assets' },
                { key: 'nav.cmms_parts', path: '/cmms/parts', icon: Package, hint: 'nav.hint.cmms_parts' },
                { key: 'nav.cmms_mobile', path: '/m/work-orders', icon: Smartphone, hint: 'nav.hint.cmms_mobile' },
            ],
        },
        {
            // The Compliance pack (docs/modules/COMPLIANCE.md). Retention is a
            // setting (Impostazioni › Moduli); the validation pack is the
            // administrators'.
            key: 'nav.section.compliance', icon: FileCheck,
            items: [
                { key: 'nav.haccp', path: '/haccp', icon: Thermometer, hint: 'nav.hint.haccp' },
                { key: 'nav.haccp_reading', path: '/haccp/reading', icon: ClipboardPen, hint: 'nav.hint.haccp_reading' },
                { key: 'nav.audit_trail', path: '/compliance/audit', icon: Link2, hint: 'nav.hint.audit_trail' },
                { key: 'nav.signatures', path: '/compliance/signatures', icon: PenLine, hint: 'nav.hint.signatures' },
                ...(access.isAdmin
                    ? [{ key: 'nav.validation_pack', path: '/compliance/validation', icon: FileCheck, hint: 'nav.hint.validation_pack' }]
                    : []),
            ],
        },
        (() => { const s = withOtIdsRisk(withOtAssets(otSecuritySection)); return { ...s, items: [...s.items, ...nis2NavItems] }; })(),
        {
            key: 'nav.section.reports', icon: FileText,
            items: [
                { key: 'nav.reports', path: '/reports', icon: FileText, hint: 'nav.hint.reports' },
                { key: 'nav.kpis', path: '/kpis', icon: Target, hint: 'nav.hint.kpis' },
                { key: 'nav.alarm_kpis', path: '/alarm-kpis', icon: BarChart3, hint: 'nav.hint.alarm_kpis' },
                { key: 'nav.forecasts', path: '/forecasts', icon: Sparkles, hint: 'nav.hint.forecasts' },
            ],
        },
    ];

    // Pages of modules the organization switched off (the server's module
    // catalog says which module owns which page: usePageGate).
    const filtered = (access.assessmentOnly ? [otSecuritySection] : sections)
        .map((s) => ({ ...s, items: s.items.filter((item) => !pageAllowed || pageAllowed(item.path)) }))
        .filter((s) => s.items.length > 0);

    // Impostazioni: one entry, last, for whoever has at least one setting.
    if (settingsSections(access, pageAllowed).length > 0) {
        filtered.push({
            key: 'nav.section.admin', icon: Settings,
            items: [{ key: 'nav.settings', path: SETTINGS_ROOT, icon: Settings, hint: 'nav.hint.settings' }],
        });
    }
    return filtered;
}

/**
 * Whether a menu entry is where the user is.
 *
 * An exact match left the menu blank on every detail page — /synoptics/4,
 * were in. The dashboard is the exception: every path starts with "/".
 */
export function isActivePath(itemPath: string, pathname: string): boolean {
    if (itemPath === '/') return pathname === '/';
    return pathname === itemPath || pathname.startsWith(itemPath + '/');
}

/** The entry that owns a path, for the breadcrumb and the page title. */
export function findNavItem(sections: NavSection[], pathname: string): NavItem | undefined {
    let best: NavItem | undefined;
    for (const s of sections) {
        for (const item of s.items) {
            if (isActivePath(item.path, pathname) && (!best || item.path.length > best.path.length)) {
                best = item;
            }
        }
    }
    return best;
}

export interface Crumb {
    /** i18n key */
    key: string;
    path: string;
}

/**
 * Home › section › page › detail, as i18n keys. Settings pages read
 * Home › Impostazioni › section › entry.
 */
export function breadcrumbsFor(pathname: string, nav: NavSection[], settings: SettingsSection[]): Crumb[] {
    const crumbs: Crumb[] = [{ key: 'nav.home', path: '/' }];
    if (pathname === '/') return crumbs;

    if (pathname === SETTINGS_ROOT || pathname.startsWith(SETTINGS_ROOT + '/')) {
        crumbs.push({ key: 'nav.settings', path: SETTINGS_ROOT });
        const hit = findSettingsItem(settings, pathname);
        if (hit) {
            crumbs.push({ key: hit.section.key, path: hit.section.items[0].path });
            crumbs.push({ key: hit.item.key, path: hit.item.path });
        }
        return crumbs;
    }

    const item = findNavItem(nav, pathname);
    if (!item) {
        const own: Record<string, string> = { '/profile': 'nav.profile' };
        crumbs.push({ key: own[pathname] ?? 'nav.page', path: pathname });
        return crumbs;
    }
    const section = nav.find((s) => s.items.includes(item));
    if (section && section.items.length > 1) {
        crumbs.push({ key: section.key, path: section.items[0].path });
    }
    crumbs.push({ key: item.key, path: item.path });
    if (pathname !== item.path) {
        const rest = pathname.slice(item.path.length + 1).split('/');
        // A detail page named by its last segment (/synoptics/4/edit), "Detail" otherwise.
        const named: Record<string, string> = { edit: 'nav.editing' };
        crumbs.push({ key: named[rest[rest.length - 1]] ?? 'nav.detail', path: pathname });
    }
    return crumbs;
}

export const QUICK_SEARCH_EVENT = 'openedge:quick-search';

/** Opens the quick search (Ctrl+K) from anywhere — the header button, a help text. */
export function openQuickSearch() {
    window.dispatchEvent(new Event(QUICK_SEARCH_EVENT));
}

const fold = (s: string) => s.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase();

/**
 * Ranks a page against what the user typed in the quick search.
 *
 * cmdk's own score accepts letters scattered anywhere, so "turni" put
 * has to appear whole in the label or its explanation, and a hit in the label
 * outranks one in the explanation. Accents are ignored: "attivita" finds
 * "attività".
 */
export function scorePage(label: string, search: string, keywords: string[] = []): number {
    const words = fold(search).split(/\s+/).filter(Boolean);
    if (words.length === 0) return 1;
    const l = fold(label);
    const rest = fold(keywords.join(' '));
    let score = 0;
    for (const w of words) {
        if (l.startsWith(w)) score += 1;
        else if (l.split(/[\s()_\-./]+/).some((part) => part.startsWith(w))) score += 0.9;
        else if (l.includes(w)) score += 0.7;
        else if (rest.includes(w)) score += 0.4;
        else return 0;
    }
    return score / words.length;
}

/** Whether a word typed in the palette matches a record's text (accents ignored). */
export function matchesQuery(text: string, search: string): boolean {
    const words = fold(search).split(/\s+/).filter(Boolean);
    if (words.length === 0) return false;
    const f = fold(text);
    return words.every((w) => f.includes(w));
}
