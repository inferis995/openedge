import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';
import { Logo, LogoMark } from '@/components/Logo';
import { ChevronDown, ChevronLeft, ChevronRight, X } from '@/components/icons';
import { findNavItem, type NavItem } from '@/components/layout/navigation';
import { useAuthStore } from '@/stores/useAuthStore';
import { useOrgLogo } from '@/hooks/useOrgLogo';
import { useNavigation, useUnackedAlarmCount } from '@/hooks/useNavigation';

const FOLDED_KEY = 'openedge.nav.folded';
const RAIL_KEY = 'openedge.nav.rail';

function readJSON<T>(key: string, fallback: T): T {
    try {
        const raw = localStorage.getItem(key);
        return raw ? (JSON.parse(raw) as T) : fallback;
    } catch {
        return fallback;
    }
}

function writeJSON(key: string, value: unknown) {
    try {
        localStorage.setItem(key, JSON.stringify(value));
    } catch {
        // Private window or blocked storage: the state holds until reload.
    }
}

interface SidebarProps {
    /** Open state of the mobile drawer. Ignored from md upwards, where the
     *  sidebar is part of the layout rather than laid over it. */
    mobileOpen?: boolean;
    onMobileClose?: () => void;
}

/**
 * The menu: operational pages in groups that fold (remembered on this
 * browser), the settings as one entry at the bottom. On a desktop it can fold
 * to a rail of icons; on a phone it is the drawer behind the bottom bar's
 * "Menu", with the same groups.
 */
const Sidebar = ({ mobileOpen = false, onMobileClose }: SidebarProps) => {
    const location = useLocation();
    const { t } = useTranslation();
    // Folding to a rail is a desktop affordance: on a phone the sidebar is
    // either over the page or out of the way.
    const [collapsed, setCollapsed] = useState<boolean>(() => readJSON(RAIL_KEY, false));
    const toggleRail = () => setCollapsed((c) => { writeJSON(RAIL_KEY, !c); return !c; });

    // Close the drawer when the route changes. Without this, tapping a link
    // navigates underneath a panel that stays open over the page you asked for.
    useEffect(() => {
        onMobileClose?.();
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [location.pathname]);

    // Escape closes the drawer, as it does any dialog.
    useEffect(() => {
        if (!mobileOpen) return;
        const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onMobileClose?.(); };
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [mobileOpen, onMobileClose]);

    const { user } = useAuthStore();
    const { data: orgLogo } = useOrgLogo(user?.org_id);
    const { nav: sections } = useNavigation();
    const unacked = useUnackedAlarmCount();
    // The one entry that owns the page (the longest match): /settings and
    // /settings/users would otherwise both light up.
    const current = findNavItem(sections, location.pathname);

    // Groups the user folded away, remembered on this browser. A group
    // holding the current page is never folded: the user would lose their
    // place in the menu.
    const [folded, setFolded] = useState<Record<string, boolean>>(() => readJSON(FOLDED_KEY, {}));
    const toggleSection = (key: string) => {
        setFolded((prev) => {
            const next = { ...prev, [key]: !prev[key] };
            writeJSON(FOLDED_KEY, next);
            return next;
        });
    };

    const renderItem = (item: NavItem) => {
        const isActive = current?.path === item.path;
        const label = t(item.key);
        const count = item.badge === 'alarms' ? unacked : undefined;
        return (
            <Link
                key={item.path}
                to={item.path}
                title={collapsed ? label : undefined}
                aria-label={collapsed ? (count ? `${label} (${t('shell.unacked', { count })})` : label) : undefined}
                aria-current={isActive ? 'page' : undefined}
                className={cn(
                    "relative flex items-center text-sm transition-colors",
                    collapsed ? "mx-auto h-10 w-full justify-center" : "min-h-9 w-full gap-3 px-4 py-1.5 max-md:min-h-11",
                    // Where you are: a lit edge on the side of the panel, as on a selector.
                    isActive
                        ? "bg-sidebar-accent font-medium text-sidebar-foreground before:absolute before:inset-y-0 before:left-0 before:w-[3px] before:bg-sidebar-primary"
                        : "text-sidebar-muted hover:bg-sidebar-accent/60 hover:text-sidebar-foreground"
                )}
            >
                <item.icon size={collapsed ? 20 : 18} aria-hidden className={cn("shrink-0", isActive && "text-sidebar-primary")} />
                {!collapsed && <span className="truncate">{label}</span>}
                {!!count && (
                    collapsed ? (
                        <span aria-hidden className="absolute right-3.5 top-1.5 size-2.5 rounded-full bg-signal-critical ring-2 ring-sidebar" />
                    ) : (
                        <span className="ml-auto min-w-5 rounded-sm bg-destructive px-1.5 text-center text-xs font-semibold leading-5 text-white">
                            <span aria-hidden>{count > 99 ? '99+' : count}</span>
                            <span className="sr-only">{t('shell.unacked', { count })}</span>
                        </span>
                    )
                )}
            </Link>
        );
    };

    return (
        <>
            {/* Backdrop. Only under md, and only while the drawer is open —
                otherwise it would swallow every tap on the desktop layout. */}
            <div
                aria-hidden
                onClick={onMobileClose}
                className={cn(
                    "fixed inset-0 z-55 bg-[rgb(12_18_21/0.55)] md:hidden transition-opacity duration-200",
                    mobileOpen ? "opacity-100" : "pointer-events-none opacity-0"
                )}
            />
            <aside
                aria-label={t('shell.main_menu')}
                className={cn(
                    "print:hidden! h-screen bg-sidebar text-sidebar-foreground flex flex-col border-r border-sidebar-border transition-transform duration-200 ease-out",
                    // Phone: a panel laid over the page, off-screen until asked for.
                    // z-60: above the cookie banner (z-50).
                    "fixed inset-y-0 left-0 z-60 w-72 max-w-[85vw]",
                    mobileOpen ? "translate-x-0" : "-translate-x-full invisible md:visible",
                    // Desktop: part of the layout again, and it may collapse.
                    "md:static md:z-20 md:translate-x-0 md:max-w-none md:transition-all",
                    collapsed ? "md:w-16" : "md:w-60"
                )}
            >
                {/* Header / Logo */}
                <div className={cn(
                    "relative px-4 flex items-center h-14 shrink-0 border-b border-sidebar-border",
                    collapsed ? "md:justify-center" : "justify-between"
                )}>
                    <Link to="/" aria-label={t('nav.dashboard')} className="flex min-w-0 items-center gap-2 rounded-md">
                        {orgLogo ? (
                            // The organization's own logo, for its users.
                            <img src={orgLogo} alt={t('nav.my_organization')}
                                className={cn("object-contain", collapsed ? "h-8 w-8" : "h-9 max-w-[180px]")} />
                        ) : (
                            collapsed
                                ? <LogoMark className="text-sidebar-primary" />
                                : <Logo markClassName="text-sidebar-primary" />
                        )}
                    </Link>
                    {/* Closing the drawer needs a target on the drawer itself. */}
                    <button
                        type="button"
                        onClick={onMobileClose}
                        aria-label={t('nav.close_menu')}
                        className="md:hidden -mr-2 grid size-11 place-items-center text-sidebar-muted hover:text-sidebar-foreground"
                    >
                        <X size={20} />
                    </button>
                </div>

                {/* Navigation */}
                <nav aria-label={t('shell.main_menu')} className="flex-1 py-2 overflow-y-auto overflow-x-hidden [scrollbar-width:thin] [scrollbar-color:hsl(var(--sidebar-border))_transparent]">
                    {sections.map((section, index) => {
                        const holdsCurrent = section.items.some((i) => i.path === current?.path);
                        const open = collapsed || holdsCurrent || !folded[section.key];
                        // A one-entry group (the overview, the settings) needs no heading.
                        const titled = section.items.length > 1;
                        const listId = `nav-${section.key.replace(/\W/g, '-')}`;
                        const isSettings = section.key === 'nav.section.admin';
                        return (
                            <div key={section.key} className={cn(index > 0 && "mt-2", isSettings && "mt-3 border-t border-sidebar-border pt-2")}>
                                {collapsed && index > 0 && !isSettings && (
                                    <div className="mx-3 mb-2 border-t border-sidebar-border" />
                                )}
                                {!collapsed && titled && (
                                    <button
                                        type="button"
                                        onClick={() => !holdsCurrent && toggleSection(section.key)}
                                        aria-expanded={open}
                                        aria-controls={listId}
                                        className="flex w-full items-center justify-between px-4 pb-1 pt-2 text-xs font-semibold text-sidebar-foreground/90 hover:text-sidebar-foreground max-md:min-h-10"
                                    >
                                        <span>{t(section.key)}</span>
                                        <ChevronDown size={16} aria-hidden className={cn("text-sidebar-muted transition-transform", !open && "-rotate-90", holdsCurrent && "opacity-0")} />
                                    </button>
                                )}
                                {open && <div id={listId} >{section.items.map(renderItem)}</div>}
                            </div>
                        );
                    })}
                </nav>

                {/* Fold to a rail (desktop) */}
                <button
                    type="button"
                    onClick={toggleRail}
                    aria-label={collapsed ? t('shell.expand_menu') : t('shell.collapse_menu')}
                    aria-expanded={!collapsed}
                    title={collapsed ? t('shell.expand_menu') : t('shell.collapse_menu')}
                    className={cn("hidden h-10 shrink-0 items-center gap-3 border-t border-sidebar-border px-4 text-xs text-sidebar-muted transition-colors hover:bg-sidebar-accent/60 hover:text-sidebar-foreground md:flex", collapsed && "justify-center")}
                >
                    {collapsed ? <ChevronRight size={16} aria-hidden /> : <><ChevronLeft size={16} aria-hidden /> {t('shell.collapse_menu')}</>}
                </button>

                {/* Footer: the legal links. The user's own things (profile,
                    language, theme, logout) are in the header's user menu. */}
                {!collapsed && (
                    <div className="border-t border-sidebar-border px-4 py-1.5 flex gap-4 text-xs text-sidebar-muted">
                        <a href="mailto:support@openedge.io" className="hover:underline py-1.5">{t('nav.support')}</a>
                        <Link to="/privacy" className="hover:underline py-1.5">{t('nav.privacy')}</Link>
                        <Link to="/terms" className="hover:underline py-1.5">{t('nav.terms')}</Link>
                    </div>
                )}
            </aside>
        </>
    );
};

export default Sidebar;
