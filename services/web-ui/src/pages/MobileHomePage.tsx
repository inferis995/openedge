import { useMemo } from 'react';
import { Link } from 'react-router-dom';
import { useQueries, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Bell, ChevronRight, Cog, Cpu, Settings2, Star, Wrench } from 'lucide-react';
import { alarmsApi, type AlarmEvent } from '@/api/alarms';
import { gatewaysApi } from '@/api/gateways';
import { tagsApi } from '@/api/tags';
import { unsApi } from '@/api/uns';
import type { Favorite, FavoriteMachine, FavoriteTag } from '@/api/favorites';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { SeverityBadge } from '@/components/alarms/SeverityBadge';
import { useFavorites } from '@/hooks/useFavorites';
import { useRealtime } from '@/hooks/useRealtime';
import { formatLiveValue } from '@/lib/format';
import { timeAgo } from '@/lib/relativeTime';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { PageHeader } from '@/components/ui/page-header';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { ConnectionBanner } from '@/components/verticals/kit';
import { useQueryHealth } from '@/hooks/useQueryHealth';
import MyHoursLink from '@/components/labor/MyHoursLink';

const SEVERITY_ORDER: Record<string, number> = { critical: 0, high: 1, warning: 2, medium: 2, info: 3, low: 3 };

/** The technician's work orders (module cmms), when the module is on. */
function MyWorkOrdersLink() {
    const { t } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const mods = useOrgModules(orgId);
    if (mods && !mods.has('cmms')) return null;
    return (
        <Link to="/m/work-orders" className="flex min-h-14 items-center gap-3 rounded-lg border bg-card px-3 py-2 hover:bg-muted/40">
            <Wrench className="size-5 text-muted-foreground" aria-hidden />
            <span className="flex-1 text-sm font-medium">{t('bld.cmms.my_work_orders')}</span>
            <ChevronRight className="size-4 text-muted-foreground" aria-hidden />
        </Link>
    );
}

/**
 * The installed app's home (/m, the manifest's start_url): what needs
 * attention, the favorite values live, the favorite machines and the
 * gateways — in one column a thumb can scroll.
 */
export default function MobileHomePage() {
    const { t } = useTranslation();
    const { favorites, isLoading } = useFavorites();
    const health = useQueryHealth(['alarms-active']);
    const tags = favorites.flatMap((f) => (f.kind === 'tag' && f.tag ? [{ id: f.id, tag: f.tag }] : []));
    const machines = favorites.flatMap((f) => (f.kind === 'machine' && f.machine ? [{ fav: f, machine: f.machine }] : []));

    return (
        <div className="mx-auto max-w-3xl space-y-4">
            <PageHeader
                title={t('mobile.home.title')}
                description={t('vx.mhome.help')}
            />
            <ConnectionBanner errors={health.errors} lastUpdate={health.lastUpdate || undefined} />
            <AlarmSummary />
            <MyWorkOrdersLink />
            <MyHoursLink />
            <section aria-labelledby="fav-values" className="space-y-2">
                <div className="flex items-center justify-between">
                    <h2 id="fav-values" className="text-base font-semibold">{t('mobile.home.favorite_values')}</h2>
                    <Link to="/favorites" className="inline-flex min-h-11 items-center gap-1 px-1 text-sm text-muted-foreground hover:text-foreground">
                        <Settings2 className="size-4" aria-hidden /> {t('mobile.home.manage')}
                    </Link>
                </div>
                {!isLoading && tags.length === 0 && machines.length === 0 ? (
                    <Card><CardContent className="py-6">
                        <EmptyState icon={Star} title={t('mobile.home.no_favorites')} description={t('mobile.home.no_favorites_desc')}
                            action={<Button asChild variant="outline" className="min-h-11"><Link to="/favorites">{t('vx.mhome.add_favorites')}</Link></Button>} />
                    </CardContent></Card>
                ) : (
                    <FavoriteValues favorites={tags} />
                )}
            </section>
            {machines.length > 0 && (
                <section aria-labelledby="fav-machines" className="space-y-2">
                    <h2 id="fav-machines" className="text-base font-semibold">{t('mobile.home.machines')}</h2>
                    <div className="grid gap-2 sm:grid-cols-2">
                        {machines.map((m) => <MachineCard key={m.fav.id} fav={m.fav} m={m.machine} />)}
                    </div>
                </section>
            )}
            <GatewayStatus />
        </div>
    );
}

function AlarmSummary() {
    const { t, i18n } = useTranslation();
    const { data, isLoading } = useQuery({
        queryKey: ['alarms-active'],
        queryFn: alarmsApi.getActiveAlarms,
        refetchInterval: 30_000,
    });
    const open = useMemo(() => [...(data ?? [])].sort((a, b) =>
        (SEVERITY_ORDER[a.severity] ?? 9) - (SEVERITY_ORDER[b.severity] ?? 9)
        || Date.parse(b.trigger_time) - Date.parse(a.trigger_time)), [data]);
    const unacked = open.filter((a) => a.status === 'ACTIVE');
    const critical = unacked.filter((a) => a.severity === 'critical').length;
    return (
        <Card className={cn(critical > 0 && 'border-status-critical/60')}>
            <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-2">
                <CardTitle className="flex items-center gap-2 text-base">
                    <Bell className="size-5" aria-hidden /> {t('mobile.home.alarms')}
                </CardTitle>
                <Link to="/alarms" className="inline-flex min-h-11 items-center gap-1 px-1 text-sm text-muted-foreground hover:text-foreground">
                    {t('mobile.home.all_alarms')} <ChevronRight className="size-4" aria-hidden />
                </Link>
            </CardHeader>
            <CardContent className="space-y-3">
                {isLoading ? <Skeleton className="h-5 w-48" /> : (
                <p className={cn('text-sm', critical > 0 && 'font-semibold text-status-critical')} aria-live="polite">
                    {unacked.length === 0
                        ? t('mobile.home.no_unacked')
                        : t('mobile.home.unacked', { count: unacked.length, critical })}
                </p>
                )}
                {open.length > 0 && (
                    <ul className="divide-y rounded-md border">
                        {open.slice(0, 5).map((a: AlarmEvent) => (
                            <li key={a.id}>
                                <Link to={`/alarms/${a.id}`} className="flex min-h-14 items-center gap-3 px-3 py-2 hover:bg-muted/50">
                                    <SeverityBadge severity={a.severity} />
                                    <span className="min-w-0 flex-1">
                                        <span className="block truncate text-sm font-medium">{a.message || a.alarm_type}</span>
                                        <span className="block text-xs text-muted-foreground">
                                            {timeAgo(Date.parse(a.trigger_time), i18n.language)}
                                            {a.status === 'ACKNOWLEDGED' && ` · ${t('mobile.home.acked')}`}
                                        </span>
                                    </span>
                                    <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                                </Link>
                            </li>
                        ))}
                    </ul>
                )}
            </CardContent>
        </Card>
    );
}

function FavoriteValues({ favorites }: { favorites: { id: number; tag: FavoriteTag }[] }) {
    const { t, i18n } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId) ?? undefined;
    const ids = useMemo(() => new Set(favorites.map((f) => f.tag.id)), [favorites]);
    const { values: live, connected } = useRealtime(ids.size > 0 ? orgId : undefined, ids);
    // The value at hand while the live feed has not sent one yet.
    const initial = useQueries({
        queries: favorites.map((f) => ({
            queryKey: ['tag-current', f.tag.id],
            queryFn: () => tagsApi.getCurrentValue(f.tag.id),
            staleTime: 15_000,
            retry: false,
        })),
    });
    if (favorites.length === 0) return null;
    return (
        <>
            <p className="text-xs text-muted-foreground">
                <span className={cn('mr-1.5 inline-block size-2 rounded-full align-middle', connected ? 'bg-status-good' : 'bg-muted-foreground/50')} aria-hidden />
                {connected ? t('mobile.home.live') : t('mobile.home.not_live')}
            </p>
            <ul className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                {favorites.map((f, i) => {
                    const tag = f.tag;
                    const v = live.get(tag.id) ?? initial[i]?.data;
                    const quality = v?.quality;
                    return (
                        <li key={f.id}>
                            <Link to={`/trend?pens=${tag.id}:3b82f6&range=1h`}
                                className="flex min-h-24 flex-col justify-between rounded-lg border bg-card p-3 hover:bg-muted/40">
                                <span className="line-clamp-2 text-sm font-medium">{tag.name}</span>
                                <span className="mt-1 flex items-baseline gap-1">
                                    <span className="font-mono text-2xl font-semibold tabular-nums">
                                        {v ? formatLiveValue(v.value, tag.decimals) : '—'}
                                    </span>
                                    {tag.unit && <span className="text-xs text-muted-foreground">{tag.unit}</span>}
                                </span>
                                <span className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
                                    <span className={cn('size-2 rounded-full', quality === 0 ? 'bg-status-good' : quality === undefined ? 'bg-muted-foreground/40' : 'bg-status-critical')} aria-hidden />
                                    {quality !== undefined && quality !== 0 && <span>{t('mobile.home.bad_quality')}</span>}
                                    {v?.timestamp ? timeAgo(v.timestamp, i18n.language) : ''}
                                </span>
                            </Link>
                        </li>
                    );
                })}
            </ul>
        </>
    );
}

const STATE_STYLE: Record<string, string> = {
    running: 'bg-emerald-600 text-white', stopped: 'bg-slate-500 text-white', fault: 'bg-red-700 text-white',
    alarm: 'bg-red-700 text-white', setup: 'bg-amber-600 text-white', idle: 'bg-amber-600 text-white',
};

function MachineCard({ fav, m }: { fav: Favorite; m: FavoriteMachine }) {
    const { t, i18n } = useTranslation();
    const { data } = useQuery({
        queryKey: ['uns-node', m.path],
        queryFn: () => unsApi.node(m.path),
        enabled: !fav.missing,
        refetchInterval: 30_000,
        retry: false,
    });
    const state = data?.state?.state;
    const openAlarms = (data?.alarms ?? []).filter((a) => !a.cleared_at).length;
    return (
        <Link to={`/uns?path=${encodeURIComponent(m.path)}`} className="flex min-h-16 items-center gap-3 rounded-lg border bg-card p-3 hover:bg-muted/40">
            <Cog className="size-5 shrink-0 text-muted-foreground" aria-hidden />
            <span className="min-w-0 flex-1">
                <span className="block truncate font-medium">{m.name}</span>
                <span className="block truncate text-xs text-muted-foreground">
                    {fav.missing ? t('mobile.home.machine_missing') : m.path}
                </span>
            </span>
            <span className="flex shrink-0 flex-col items-end gap-1">
                {state && (
                    <span className={cn('rounded px-2 py-0.5 text-xs font-medium', STATE_STYLE[state] ?? 'bg-muted text-foreground')}>
                        {t(`uns.state.${state}`, state)}
                    </span>
                )}
                {openAlarms > 0 && <Badge variant="destructive">{t('mobile.home.machine_alarms', { count: openAlarms })}</Badge>}
                {data?.state?.since && <span className="text-[11px] text-muted-foreground">{timeAgo(data.state.since, i18n.language)}</span>}
            </span>
        </Link>
    );
}

function GatewayStatus() {
    const { t, i18n } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data, isLoading } = useQuery({
        queryKey: ['gateways-status', orgId],
        queryFn: () => gatewaysApi.getAll(),
        enabled: !!orgId,
        refetchInterval: 30_000,
    });
    const gws = useMemo(() => [...(data ?? [])].sort((a, b) =>
        Number(a.connection_status === 'online') - Number(b.connection_status === 'online') || a.name.localeCompare(b.name)), [data]);
    const offline = gws.filter((g) => g.enabled && g.connection_status !== 'online').length;
    return (
        <section aria-labelledby="gw-status" className="space-y-2">
            <div className="flex items-center justify-between">
                <h2 id="gw-status" className="text-base font-semibold">{t('mobile.home.gateways')}</h2>
                {!isLoading && <span className={cn('text-sm', offline > 0 ? 'font-medium text-status-critical' : 'text-muted-foreground')}>
                    {offline > 0 ? t('mobile.home.gateways_offline', { count: offline }) : t('mobile.home.gateways_ok')}
                </span>}
            </div>
            <ul className="divide-y rounded-lg border bg-card">
                {gws.map((g) => {
                    const on = g.connection_status === 'online';
                    return (
                        <li key={g.id} className="flex min-h-12 items-center gap-3 px-3 py-2">
                            <Cpu className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                            <span className="min-w-0 flex-1">
                                <span className="block truncate text-sm font-medium">{g.name}</span>
                                <span className="block text-xs text-muted-foreground">
                                    {g.driver_type}{g.last_seen ? ` · ${timeAgo(g.last_seen, i18n.language)}` : ''}
                                </span>
                            </span>
                            <span className={cn('inline-flex items-center gap-1.5 text-xs font-medium',
                                !g.enabled ? 'text-muted-foreground' : on ? 'text-status-good' : 'text-status-critical')}>
                                <span className={cn('size-2.5 rounded-full', !g.enabled ? 'bg-muted-foreground/50' : on ? 'bg-status-good' : 'bg-status-critical')} aria-hidden />
                                {!g.enabled ? t('mobile.home.gw_disabled') : on ? t('mobile.home.gw_online') : t('mobile.home.gw_offline')}
                            </span>
                        </li>
                    );
                })}
                {!isLoading && gws.length === 0 && <li className="px-3 py-3 text-sm text-muted-foreground">{t('mobile.home.no_gateways')}</li>}
            </ul>
        </section>
    );
}
