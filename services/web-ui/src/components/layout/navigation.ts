// The one list of places in the application.
//
// The sidebar, the breadcrumb in the header and the quick search (Ctrl+K) all
// read it. They used to keep their own: the sidebar had 29 items in one flat
// list with labels half in Italian and half in English, and the breadcrumb
// spelled a page by capitalising its URL ("Oee-profiles").
import type { LucideIcon } from 'lucide-react';
import {
    Activity, BarChart3, Bell, Building2, Calculator, ChefHat, ClipboardList, Clock, Cpu, Factory,
    FileText, FolderTree, Gauge, History, LayoutDashboard, LayoutTemplate, Lock, Map, MapPin,
    Network, PackageOpen, Plug, Radio, Rocket, Server, Settings, Shield, Tags, Target,
    TrendingUp, Users, Wrench, Workflow, Sparkles, Siren, Smartphone, Star, RadioTower, Droplets, Sun, Zap, GitFork, SlidersHorizontal,
    ArrowLeftRight, GitBranch, MonitorSmartphone, PauseCircle, ClipboardCheck,
    Thermometer, AirVent, Plane, PlaneTakeoff, Receipt, Hammer, Boxes, Package,
    ClipboardPen, Link2, PenLine, Archive, FileCheck,
} from 'lucide-react';

export interface NavItem {
    /** i18n key of the label, under nav.* */
    key: string;
    path: string;
    icon: LucideIcon;
    /** i18n key of a one-line explanation, shown in the quick search. */
    hint?: string;
}

export interface NavSection {
    /** i18n key of the heading, under nav.section.* */
    key: string;
    items: NavItem[];
}

export interface NavAccess {
    isAdmin: boolean;
    isGlobalAdmin: boolean;
    isOrgScoped: boolean;
}

/**
 * The platform's own pages: what a global admin runs the whole installation
 * from. They keep the product's colours whatever organization is selected —
 * an organization's colour says "you are inside this tenant", and these pages
 * are not inside any.
 */
const PLATFORM_PATHS = [
    '/organizations', '/system', '/infrastructure', '/mqtt-monitor', '/diagnostics',
    '/security', '/audit', '/fleet', '/releases', '/users',
];

export function isPlatformPath(path: string): boolean {
    return PLATFORM_PATHS.some((p) => path === p || path.startsWith(p + '/'));
}

/**
 * The sections a user sees, in order.
 *
 * Grouped by what the person is doing rather than by how the backend is laid
 * out: first the plant is described (Impianto), then it is run (Operatività),
 * then looked back on (Analisi). Administration comes last and only for admins.
 */
export function navSections(access: NavAccess, pageAllowed?: ((path: string) => boolean) | null): NavSection[] {
    const organization: NavItem[] = access.isGlobalAdmin
        ? [{ key: 'nav.organizations', path: '/organizations', icon: Building2, hint: 'nav.hint.organizations' }]
        : access.isOrgScoped && access.isAdmin
            ? [{ key: 'nav.my_organization', path: '/organizations', icon: Building2, hint: 'nav.hint.organizations' }]
            : [];

    const sections: NavSection[] = [
        {
            key: 'nav.section.overview',
            items: [
                { key: 'nav.dashboard', path: '/', icon: LayoutDashboard, hint: 'nav.hint.dashboard' },
                { key: 'nav.mobile_home', path: '/m', icon: Smartphone, hint: 'nav.hint.mobile_home' },
                ...(access.isAdmin
                    ? [{ key: 'nav.setup', path: '/setup', icon: Rocket, hint: 'nav.hint.setup' }]
                    : []),
            ],
        },
        {
            key: 'nav.section.plant',
            items: [
                ...organization,
                { key: 'nav.sites', path: '/sites', icon: Factory, hint: 'nav.hint.sites' },
                { key: 'nav.areas', path: '/areas', icon: MapPin, hint: 'nav.hint.areas' },
                { key: 'nav.gateways', path: '/gateways', icon: Cpu, hint: 'nav.hint.gateways' },
                { key: 'nav.map', path: '/map', icon: Map, hint: 'nav.hint.map' },
                { key: 'nav.tags', path: '/tags', icon: Tags, hint: 'nav.hint.tags' },
                { key: 'nav.calculated_tags', path: '/calculated-tags', icon: Calculator, hint: 'nav.hint.calculated_tags' },
                { key: 'nav.uns', path: '/uns', icon: FolderTree, hint: 'nav.hint.uns' },
                { key: 'nav.inventory', path: '/inventory', icon: ClipboardList, hint: 'nav.hint.inventory' },
            ],
        },
        {
            key: 'nav.section.operations',
            items: [
                { key: 'nav.synoptics', path: '/synoptics', icon: LayoutTemplate, hint: 'nav.hint.synoptics' },
                { key: 'nav.alarms', path: '/alarms', icon: Bell, hint: 'nav.hint.alarms' },
                { key: 'nav.alarm_escalation', path: '/alarm-escalation', icon: Siren, hint: 'nav.hint.alarm_escalation' },
                { key: 'nav.favorites', path: '/favorites', icon: Star, hint: 'nav.hint.favorites' },
                { key: 'nav.rules', path: '/rules', icon: Workflow, hint: 'nav.hint.rules' },
                { key: 'nav.recipes', path: '/recipes', icon: ChefHat, hint: 'nav.hint.recipes' },
                { key: 'nav.shifts', path: '/shifts', icon: Clock, hint: 'nav.hint.shifts' },
                { key: 'nav.maintenance', path: '/maintenance', icon: Wrench, hint: 'nav.hint.maintenance' },
            ],
        },
        {
            // The CMMS (module cmms): work orders, assets, spare parts.
            key: 'nav.section.cmms',
            items: [
                { key: 'nav.cmms', path: '/cmms', icon: Hammer, hint: 'nav.hint.cmms' },
                { key: 'nav.cmms_assets', path: '/cmms/assets', icon: Boxes, hint: 'nav.hint.cmms_assets' },
                { key: 'nav.cmms_parts', path: '/cmms/parts', icon: Package, hint: 'nav.hint.cmms_parts' },
                { key: 'nav.cmms_mobile', path: '/m/work-orders', icon: Smartphone, hint: 'nav.hint.cmms_mobile' },
            ],
        },
        {
            // Edifici/BMS: HVAC fault detection (module fdd).
            key: 'nav.section.buildings',
            items: [
                { key: 'nav.fdd', path: '/fdd', icon: Thermometer, hint: 'nav.hint.fdd' },
                { key: 'nav.fdd_equipment', path: '/fdd/equipment', icon: AirVent, hint: 'nav.hint.fdd_equipment' },
            ],
        },
        {
            // The Aeroporti pack (module airport).
            key: 'nav.section.airport',
            items: [
                { key: 'nav.airport', path: '/airport', icon: Plane, hint: 'nav.hint.airport' },
                { key: 'nav.airport_gates', path: '/airport/gates', icon: PlaneTakeoff, hint: 'nav.hint.airport_gates' },
                { key: 'nav.airport_chargeback', path: '/airport/chargeback', icon: Receipt, hint: 'nav.hint.airport_chargeback' },
            ],
        },
        {
            key: 'nav.section.production',
            items: [
                { key: 'nav.operator_panel', path: '/operator-panel', icon: MonitorSmartphone, hint: 'nav.hint.operator_panel' },
                { key: 'nav.production_orders', path: '/production-orders', icon: ClipboardCheck, hint: 'nav.hint.production_orders' },
                { key: 'nav.downtime', path: '/downtime', icon: PauseCircle, hint: 'nav.hint.downtime' },
                { key: 'nav.spc', path: '/spc', icon: Activity, hint: 'nav.hint.spc' },
                { key: 'nav.traceability', path: '/traceability', icon: GitBranch, hint: 'nav.hint.traceability' },
                { key: 'nav.erp_connectors', path: '/erp-connectors', icon: ArrowLeftRight, hint: 'nav.hint.erp_connectors' },
            ],
        },
        {
            key: 'nav.section.analysis',
            items: [
                { key: 'nav.trend', path: '/trend', icon: TrendingUp, hint: 'nav.hint.trend' },
                { key: 'nav.forecasts', path: '/forecasts', icon: Sparkles, hint: 'nav.hint.forecasts' },
                { key: 'nav.historian', path: '/history', icon: History, hint: 'nav.hint.historian' },
                { key: 'nav.reports', path: '/reports', icon: FileText, hint: 'nav.hint.reports' },
                { key: 'nav.kpis', path: '/kpis', icon: Target, hint: 'nav.hint.kpis' },
                { key: 'nav.alarm_kpis', path: '/alarm-kpis', icon: BarChart3, hint: 'nav.hint.alarm_kpis' },
                { key: 'nav.oee_profiles', path: '/oee-profiles', icon: Gauge, hint: 'nav.hint.oee_profiles' },
            ],
        },
        {
            key: 'nav.section.utility',
            items: [
                { key: 'nav.remote_sites', path: '/remote-sites', icon: RadioTower, hint: 'nav.hint.remote_sites' },
                { key: 'nav.water', path: '/water', icon: Droplets, hint: 'nav.hint.water' },
                { key: 'nav.pv', path: '/pv', icon: Sun, hint: 'nav.hint.pv' },
            ],
        },
        {
            // The Energia pack: its pages leave the menu when the module is
            // off (the catalog's nav_paths).
            key: 'nav.section.energy',
            items: [
                { key: 'nav.energy', path: '/energy', icon: Zap, hint: 'nav.hint.energy' },
                { key: 'nav.energy_meters', path: '/energy/meters', icon: GitFork, hint: 'nav.hint.energy_meters' },
                { key: 'nav.energy_settings', path: '/energy/settings', icon: SlidersHorizontal, hint: 'nav.hint.energy_settings' },
            ],
        },
        {
            // The Compliance pack: audit trail, signatures, retention, HACCP,
            // validation pack (docs/COMPLIANCE.md). Retention and the
            // validation pack are the administrators'.
            key: 'nav.section.compliance',
            items: [
                { key: 'nav.haccp', path: '/haccp', icon: Thermometer, hint: 'nav.hint.haccp' },
                { key: 'nav.haccp_reading', path: '/haccp/reading', icon: ClipboardPen, hint: 'nav.hint.haccp_reading' },
                { key: 'nav.audit_trail', path: '/compliance/audit', icon: Link2, hint: 'nav.hint.audit_trail' },
                { key: 'nav.signatures', path: '/compliance/signatures', icon: PenLine, hint: 'nav.hint.signatures' },
                ...(access.isAdmin
                    ? [
                        { key: 'nav.retention', path: '/compliance/retention', icon: Archive, hint: 'nav.hint.retention' },
                        { key: 'nav.validation_pack', path: '/compliance/validation', icon: FileCheck, hint: 'nav.hint.validation_pack' },
                    ]
                    : []),
            ],
        },
        {
            key: 'nav.section.integrations',
            items: [
                { key: 'nav.i3x', path: '/i3x', icon: Network, hint: 'nav.hint.i3x' },
                { key: 'nav.connected_apps', path: '/connected-apps', icon: Plug, hint: 'nav.hint.connected_apps' },
            ],
        },
    ];

    if (access.isAdmin) {
        sections.push({
            key: 'nav.section.admin',
            items: [
                ...(access.isGlobalAdmin
                    ? [
                        { key: 'nav.system', path: '/system', icon: Settings, hint: 'nav.hint.system' },
                        { key: 'nav.infrastructure', path: '/infrastructure', icon: Server, hint: 'nav.hint.infrastructure' },
                        { key: 'nav.mqtt_monitor', path: '/mqtt-monitor', icon: Radio, hint: 'nav.hint.mqtt_monitor' },
                        { key: 'nav.diagnostics', path: '/diagnostics', icon: Activity, hint: 'nav.hint.diagnostics' },
                        { key: 'nav.security', path: '/security', icon: Lock, hint: 'nav.hint.security' },
                        { key: 'nav.audit_log', path: '/audit', icon: Shield, hint: 'nav.hint.audit_log' },
                        { key: 'nav.fleet', path: '/fleet', icon: Network, hint: 'nav.hint.fleet' },
                        { key: 'nav.releases', path: '/releases', icon: PackageOpen, hint: 'nav.hint.releases' },
                    ]
                    : []),
                { key: 'nav.users', path: '/users', icon: Users, hint: 'nav.hint.users' },
            ],
        });
    }

    // Pages of modules the organization switched off (the server's module
    // catalog says which module owns which page: usePageGate).
    const filtered = sections.map((s) => ({
        ...s,
        items: s.items.filter((item) => !pageAllowed || pageAllowed(item.path)),
    }));
    return filtered.filter((s) => s.items.length > 0);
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

export const QUICK_SEARCH_EVENT = 'openedge:quick-search';

/** Opens the quick search (Ctrl+K) from anywhere — the sidebar button, a help text. */
export function openQuickSearch() {
    window.dispatchEvent(new Event(QUICK_SEARCH_EVENT));
}

const fold = (s: string) => s.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();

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
        else if (l.split(/[\s()]+/).some((part) => part.startsWith(w))) score += 0.9;
        else if (l.includes(w)) score += 0.7;
        else if (rest.includes(w)) score += 0.4;
        else return 0;
    }
    return score / words.length;
}
