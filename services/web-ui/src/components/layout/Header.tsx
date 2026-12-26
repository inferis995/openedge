import { Link, useNavigate, useLocation } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { isAxiosError } from 'axios';
import {
    Bell, Building2, ChevronRight, Factory, Globe, LogOut, MapPin, Menu, Monitor, Moon, Search, Settings, Sun, User, X,
} from '@/components/icons';
import { cn } from '@/lib/utils';
import { useMqttStore } from '@/stores/useMqttStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { useThemeStore, type ThemeMode } from '@/stores/useThemeStore';
import { organizationsApi } from '@/api/organizations';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { breadcrumbsFor, openQuickSearch } from '@/components/layout/navigation';
import { useNavigation, useUnackedAlarmCount } from '@/hooks/useNavigation';
import { signOut } from '@/lib/signOut';
import {
    DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup,
    DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { NativeSelect } from '@/components/ui/native-select';

interface HeaderProps {
    /** Opens the navigation drawer. Only rendered under md, where the sidebar
     *  is not on screen and there would otherwise be no way to navigate. */
    onMenuClick?: () => void;
}

/** The record is not there any more, or is not this person's to see. */
const isGone = (e: unknown) => isAxiosError(e) && [403, 404].includes(e.response?.status ?? 0);

const retryUnlessGone = (failures: number, e: unknown) => failures < 3 && !isGone(e);

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);

/**
 * The bar over every page: where you are (breadcrumb), which organization
 * (switcher, for a global admin), search (Ctrl/Cmd+K), the live connection,
 * the alarms waiting for someone, and the user's own menu.
 */
const Header = ({ onMenuClick }: HeaderProps) => {
    const navigate = useNavigate();
    const location = useLocation();
    const { t } = useTranslation();

    const { isMqttConnected, isMqttConnecting, noMqttForAccount, connectMqtt } = useMqttStore();
    const { isOrgScoped, isGlobalAdmin } = useAuthStore();
    const { nav, settings } = useNavigation();
    const unacked = useUnackedAlarmCount();

    const { selectedOrgId, selectedSiteId, selectedAreaId, setSelectedOrgId, setSelectedSiteId, setSelectedAreaId } = useNavigationStore();

    // Organizations for the switcher: a global admin can hop between tenants.
    const { data: orgsData } = useQuery({
        queryKey: ['organizations'],
        queryFn: () => organizationsApi.getAll(),
        enabled: isGlobalAdmin(),
        staleTime: 5 * 60 * 1000,
    });
    const orgs = orgsData ?? [];

    const { data: org } = useQuery({
        queryKey: ['org', selectedOrgId],
        queryFn: () => organizationsApi.get(selectedOrgId ?? -1),
        enabled: !!selectedOrgId && isOrgScoped(),
    });
    const { data: site, error: siteError } = useQuery({
        queryKey: ['site', selectedSiteId],
        queryFn: () => sitesApi.get(selectedSiteId ?? -1),
        enabled: !!selectedSiteId,
        retry: retryUnlessGone,
    });
    const { data: area, error: areaError } = useQuery({
        queryKey: ['area', selectedAreaId],
        queryFn: () => areasApi.get(selectedAreaId ?? -1),
        enabled: !!selectedAreaId,
        retry: retryUnlessGone,
    });

    // The selection is remembered and may outlive the record: without this, the
    // pages under it show an error that no control on them can clear.
    const siteGone = !!selectedSiteId && isGone(siteError);
    const areaGone = !!selectedAreaId && isGone(areaError);
    useEffect(() => {
        if (siteGone) setSelectedSiteId(null);
        else if (areaGone) setSelectedAreaId(null);
    }, [siteGone, areaGone, setSelectedSiteId, setSelectedAreaId]);

    useEffect(() => {
        connectMqtt();
    }, [connectMqtt]);

    // Connecting is not a fault: the red box is only for a link that is lost.
    const live = isMqttConnected
        ? { label: t('nav.mqtt_connected'), hint: t('nav.mqtt_connected_hint'), lamp: 'bg-signal-good', lost: false }
        : isMqttConnecting
            ? { label: t('nav.mqtt_connecting'), hint: t('nav.mqtt_connecting'), lamp: 'bg-signal-neutral', lost: false }
            : { label: t('nav.mqtt_disconnected'), hint: t('nav.mqtt_disconnected_hint'), lamp: 'bg-signal-critical', lost: true };

    // A section and its first page can have the same name: it is said once.
    const breadcrumbs = breadcrumbsFor(location.pathname, nav, settings)
        .filter((crumb, i, all) => i === 0 || t(crumb.key) !== t(all[i - 1].key));

    return (
        <header className="print:hidden h-14 shrink-0 border-b bg-card px-3 md:px-5 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2 md:gap-4 min-w-0">
                <button
                    type="button"
                    onClick={onMenuClick}
                    aria-label={t('nav.open_menu')}
                    className="md:hidden -ml-2 grid size-11 place-items-center rounded-md text-muted-foreground hover:text-foreground shrink-0"
                >
                    <Menu size={20} />
                </button>

                {/* Breadcrumbs. On a phone only the last one — where you are — fits. */}
                <nav aria-label={t('shell.breadcrumb')} className="min-w-0">
                    <ol className="flex items-center gap-1.5 text-sm text-muted-foreground min-w-0">
                        {breadcrumbs.map((crumb, index) => {
                            const last = index === breadcrumbs.length - 1;
                            return (
                                <li key={`${index}-${crumb.path}`} className={cn("items-center gap-1.5 min-w-0", last ? "flex" : "hidden shrink-[4] lg:flex")}>
                                    {index > 0 && <ChevronRight size={16} aria-hidden className="hidden shrink-0 lg:block" />}
                                    {last ? (
                                        <span aria-current="page" className="truncate font-semibold text-foreground">{t(crumb.key)}</span>
                                    ) : (
                                        <Link to={crumb.path} className="truncate rounded hover:text-foreground">{t(crumb.key)}</Link>
                                    )}
                                </li>
                            );
                        })}
                    </ol>
                </nav>

                {/* Site / area context, when a page narrowed to one. It gives
                    way to the breadcrumb: long names are cut here first. */}
                {(site || area || (isOrgScoped() && org)) && (
                    <div className="hidden min-w-0 shrink-[999] xl:flex h-8 items-center border-l pl-4 text-sm text-muted-foreground"
                        title={[isOrgScoped() ? org?.name : '', site?.name, area?.name].filter(Boolean).join(' / ')}>
                        {isOrgScoped() && org && (
                            <span className="flex min-w-0 shrink-[4] items-center gap-1.5"><Building2 size={16} className="shrink-0" aria-hidden /><span className="truncate">{org.name}</span></span>
                        )}
                        {site && (
                            <span className="flex min-w-0 items-center gap-1.5">
                                {isOrgScoped() && org && <span className="mx-1 text-muted-foreground/50">/</span>}
                                <Factory size={16} className="shrink-0" aria-hidden /><span className="truncate">{site.name}</span>
                            </span>
                        )}
                        {area && (
                            <span className="flex min-w-0 items-center gap-1.5">
                                <span className="mx-1 text-muted-foreground/50">/</span>
                                <MapPin size={16} className="shrink-0" aria-hidden /><span className="truncate">{area.name}</span>
                            </span>
                        )}
                        {(site || area) && (
                            <button
                                type="button"
                                onClick={() => { setSelectedSiteId(null); setSelectedAreaId(null); }}
                                className="ml-2 grid size-7 shrink-0 place-items-center rounded-md hover:bg-accent text-muted-foreground hover:text-foreground"
                                aria-label={t('nav.clear_context')}
                                title={t('nav.clear_context')}
                            >
                                <X size={16} />
                            </button>
                        )}
                    </div>
                )}
            </div>

            <div className="flex items-center gap-1.5 md:gap-2 shrink-0">
                {/* Search: pages, tags, machines, gateways, alarms. */}
                <button
                    type="button"
                    onClick={openQuickSearch}
                    aria-label={t('shell.search.open')}
                    aria-keyshortcuts={isMac ? 'Meta+K' : 'Control+K'}
                    className="flex h-9 items-center gap-2 rounded-md border border-input/60 bg-muted px-2.5 text-sm text-muted-foreground hover:border-input hover:text-foreground max-md:size-11 max-md:justify-center max-md:border-transparent max-md:bg-transparent md:w-52 lg:w-60"
                >
                    <Search size={16} aria-hidden className="shrink-0" />
                    <span className="hidden md:inline truncate">{t('shell.search.button')}</span>
                    <kbd className="ml-auto hidden font-sans text-xs md:inline">{isMac ? '⌘K' : 'Ctrl K'}</kbd>
                </button>

                {/* Org switcher (global admin only): the selected org scopes every page. */}
                {isGlobalAdmin() && orgs.length > 0 && (
                    <label className="relative hidden sm:flex items-center">
                        <span className="sr-only">{t('nav.select_org')}</span>
                        <Globe size={16} aria-hidden className="pointer-events-none absolute left-2.5 text-muted-foreground" />
                        <NativeSelect
                            className="max-w-[200px] border-input/60 pl-8"
                            value={selectedOrgId ?? ''}
                            onChange={(e) => {
                                const v = e.target.value ? parseInt(e.target.value) : null;
                                setSelectedOrgId(v);
                                setSelectedSiteId(null);
                                setSelectedAreaId(null);
                                navigate('/');
                            }}
                        >
                            <option value="">{t('nav.all_orgs')}</option>
                            {orgs.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
                        </NativeSelect>
                    </label>
                )}

                {/* Live connection. Connected is the normal state: quiet. */}
                {!noMqttForAccount && <div
                    role="status"
                    title={live.hint}
                    className={cn(
                        "flex h-9 items-center gap-2 rounded-md px-2.5 text-xs font-medium",
                        live.lost ? "border border-status-critical/40 bg-status-critical/10 text-status-critical" : "text-muted-foreground"
                    )}>
                    <span aria-hidden className={cn("size-2 shrink-0 rounded-full", live.lamp)} />
                    <span className="hidden xl:inline">{live.label}</span>
                    <span className="sr-only xl:hidden">{live.label}</span>
                </div>}

                {/* Alarms waiting for someone. */}
                <Link
                    to="/alarms"
                    aria-label={unacked ? `${t('nav.alarms')}: ${t('shell.unacked', { count: unacked })}` : t('nav.alarms')}
                    title={unacked ? t('shell.unacked', { count: unacked }) : t('shell.no_unacked')}
                    className="relative grid size-9 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground max-md:size-11"
                >
                    <Bell size={20} aria-hidden />
                    {!!unacked && (
                        <span aria-hidden className="absolute -right-1 -top-1 min-w-5 rounded-sm bg-destructive px-1 text-center text-xs font-semibold leading-[1.125rem] text-white max-md:right-0 max-md:top-0">
                            {unacked > 99 ? '99+' : unacked}
                        </span>
                    )}
                </Link>

                <UserMenu />
            </div>
        </header>
    );
};

/** Profile, language, theme, settings, logout. */
function UserMenu() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const { user, isAdmin, isGlobalAdmin } = useAuthStore();
    const { mode, setMode } = useThemeStore();
    const { settings } = useNavigation();
    const initial = (user?.full_name || user?.username || '?').trim().charAt(0).toUpperCase();
    const role = isGlobalAdmin() ? t('shell.role_global_admin') : isAdmin() ? t('nav.admin_role') : t('nav.user_role');
    const lang = (i18n.resolvedLanguage ?? 'it').startsWith('it') ? 'it' : 'en';

    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <button
                    type="button"
                    data-testid="user-menu"
                    aria-label={t('shell.user_menu', { name: user?.username ?? '' })}
                    className="grid size-9 place-items-center rounded-full border border-input bg-muted text-sm font-semibold text-foreground hover:bg-accent"
                >
                    {initial}
                </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-60">
                <DropdownMenuLabel className="font-normal">
                    <p className="truncate text-sm font-semibold text-foreground">{user?.full_name || user?.username}</p>
                    <p className="truncate text-xs text-muted-foreground">{user?.username}, {role}</p>
                </DropdownMenuLabel>
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={() => navigate('/profile')}>
                    <User aria-hidden /> {t('nav.profile')}
                </DropdownMenuItem>
                {settings.length > 0 && (
                    <DropdownMenuItem onSelect={() => navigate('/settings')}>
                        <Settings aria-hidden /> {t('nav.settings')}
                    </DropdownMenuItem>
                )}
                <DropdownMenuSeparator />
                <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                        <Globe aria-hidden /> {t('language.label')}
                        <span className="ml-auto text-xs text-muted-foreground">{lang === 'it' ? 'Italiano' : 'English'}</span>
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent>
                        <DropdownMenuRadioGroup value={lang} onValueChange={(v) => void i18n.changeLanguage(v)}>
                            <DropdownMenuRadioItem value="it">Italiano</DropdownMenuRadioItem>
                            <DropdownMenuRadioItem value="en">English</DropdownMenuRadioItem>
                        </DropdownMenuRadioGroup>
                    </DropdownMenuSubContent>
                </DropdownMenuSub>
                <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                        {mode === 'dark' ? <Moon aria-hidden /> : mode === 'light' ? <Sun aria-hidden /> : <Monitor aria-hidden />}
                        {t('shell.theme.label')}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent>
                        <DropdownMenuRadioGroup value={mode} onValueChange={(v) => setMode(v as ThemeMode)}>
                            <DropdownMenuRadioItem value="light"><Sun aria-hidden /> {t('shell.theme.light')}</DropdownMenuRadioItem>
                            <DropdownMenuRadioItem value="dark"><Moon aria-hidden /> {t('shell.theme.dark')}</DropdownMenuRadioItem>
                            <DropdownMenuRadioItem value="system"><Monitor aria-hidden /> {t('shell.theme.system')}</DropdownMenuRadioItem>
                        </DropdownMenuRadioGroup>
                    </DropdownMenuSubContent>
                </DropdownMenuSub>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                    className="text-status-critical focus:text-status-critical"
                    onSelect={() => { void signOut().then(() => navigate('/login')); }}
                >
                    <LogOut aria-hidden /> {t('nav.logout')}
                </DropdownMenuItem>
            </DropdownMenuContent>
        </DropdownMenu>
    );
}

export default Header;
