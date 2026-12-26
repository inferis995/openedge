import { useMemo, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useQueries, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Asset, ChevronRight, Gateway, Star, Wrench } from '@/components/icons';
import { alarmsApi, type AlarmEvent } from '@/api/alarms';
import { gatewaysApi } from '@/api/gateways';
import { tagsApi } from '@/api/tags';
import { unsApi } from '@/api/uns';
import type { Favorite, FavoriteMachine, FavoriteTag } from '@/api/favorites';
import { Card, CardContent } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { PriorityMark } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { severityPriority, type StatusTone } from '@/lib/status';
import { useFavorites } from '@/hooks/useFavorites';
import { useRealtime } from '@/hooks/useRealtime';
import { formatLiveValue } from '@/lib/format';
import { alarmTypeBadgeLabel } from '@/lib/alarmTypes';
import { timeAgo } from '@/lib/relativeTime';
import { trendUrl } from '@/lib/trendView';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { PageHeader } from '@/components/ui/page-header';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { ConnectionBanner } from '@/components/verticals/kit';
import { useQueryHealth } from '@/hooks/useQueryHealth';
import MyHoursLink from '@/components/labor/MyHoursLink';
import { driverLabel, gatewayName } from '@/lib/gatewayDrivers';

/** The technician's work orders (module cmms), when the module is on. */
function MyWorkOrdersLink() {
    const { t } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const mods = useOrgModules(orgId);
    if (mods && !mods.has('cmms')) return null;
    return (
        <Link to="/m/work-orders" className="flex min-h-14 items-center gap-3 rounded-lg border bg-card px-3 py-2 hover:bg-accent/60">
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
    const { favorites, isLoading, error } = useFavorites();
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
                    <SectionLink to="/favorites">{t('mobile.home.manage')}</SectionLink>
                </div>
                {error && favorites.length === 0 ? (
                    <p className="rounded-lg border bg-card px-3 py-3 text-sm text-muted-foreground">{t('mobile.favorites.load_failed')}</p>
                ) : !isLoading && tags.length === 0 && machines.length === 0 ? (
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
                    <div className="divide-y overflow-hidden rounded-lg border bg-card">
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
    const { data, isError } = useQuery({
        queryKey: ['alarms-active'],
        queryFn: alarmsApi.getActiveAlarms,
        refetchInterval: 30_000,
    });
    const open = useMemo(() => [...(data ?? [])].sort((a, b) =>
        severityPriority(a.severity) - severityPriority(b.severity)
        || Date.parse(b.trigger_time) - Date.parse(a.trigger_time)), [data]);
    const unacked = open.filter((a) => a.status === 'ACTIVE');
    const critical = unacked.filter((a) => a.severity === 'critical').length;
    return (
        <Card className="overflow-hidden">
            <div className={cn('flex items-center justify-between gap-3 border-l-4 px-3 py-2', critical > 0 ? 'border-l-signal-critical' : unacked.length > 0 ? 'border-l-signal-warning' : data ? 'border-l-signal-good' : 'border-l-signal-neutral')}>
                <div className="min-w-0">
                    <h2 className="text-base font-semibold">{t('mobile.home.alarms')}</h2>
                    {/* Not read is not "none": without an answer the page does not say that all is well. */}
                    {!data ? (isError ? <p className="text-sm text-muted-foreground">{t('mobile.home.alarms_failed')}</p> : <Skeleton className="h-5 w-48" />) : (
                        <p className={cn('text-sm', critical > 0 ? 'font-medium text-status-critical' : 'text-muted-foreground')} aria-live="polite">
                            {unacked.length === 0
                                ? t('mobile.home.no_unacked')
                                : t('mobile.home.unacked', { count: unacked.length, critical })}
                        </p>
                    )}
                </div>
                <SectionLink to="/alarms">{t('mobile.home.all_alarms')}</SectionLink>
            </div>
            {open.length > 0 && (
                <ul className="divide-y border-t">
                    {open.slice(0, 5).map((a: AlarmEvent) => (
                        <li key={a.id}>
                            <Link to={`/alarms/${a.id}`} className="flex min-h-14 items-center gap-3 px-3 py-2 hover:bg-accent/60">
                                <PriorityMark level={severityPriority(a.severity)} label={t(`alarmsPage.severity_${a.severity}`, { defaultValue: a.severity })} className="size-6" />
                                <span className="min-w-0 flex-1">
                                    <span className="line-clamp-2 text-sm font-medium">{a.message || alarmTypeBadgeLabel(a.alarm_type)}</span>
                                    <span className="block text-xs text-muted-foreground">
                                        {timeAgo(Date.parse(a.trigger_time), i18n.language)}{a.status === 'ACKNOWLEDGED' && `, ${t('mobile.home.acked')}`}
                                    </span>
                                </span>
                                <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                            </Link>
                        </li>
                    ))}
                </ul>
            )}
        </Card>
    );
}

/** The link at the end of a section's title: tall enough for a thumb. */
const SectionLink = ({ to, children }: { to: string; children: ReactNode }) => (
    <Link to={to} className="inline-flex min-h-11 shrink-0 items-center gap-0.5 text-sm font-medium text-primary">
        {children}<ChevronRight className="size-4" aria-hidden />
    </Link>
);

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
            {!connected && <StatusBadge tone="warning">{t('mobile.home.not_live')}</StatusBadge>}
            <ul className="grid grid-cols-2 overflow-hidden rounded-lg border bg-card sm:grid-cols-3">
                {favorites.map((f, i) => {
                    const tag = f.tag;
                    const v = live.get(tag.id) ?? initial[i]?.data;
                    const bad = v?.quality !== undefined && v.quality !== 0;
                    return (
                        <li key={f.id} className="-ml-px -mt-px border-l border-t last:odd:col-span-2 sm:last:odd:col-span-1">
                            <Link to={trendUrl({ pens: [tag.id], period: { preset: '1h' } })}
                                className="flex h-full min-h-24 flex-col justify-between p-3 hover:bg-accent/60">
                                <span className="line-clamp-2 text-sm text-muted-foreground">{tag.name}</span>
                                <span className={cn('mt-1 text-3xl font-semibold', bad && 'text-muted-foreground')}>
                                    {v ? formatLiveValue(v.value, tag.decimals) : '–'}
                                    {tag.unit && <span className="ml-1 text-sm font-medium text-muted-foreground">{tag.unit}</span>}
                                </span>
                                {bad
                                    ? <StatusBadge tone="critical" className="mt-1 self-start">{t('mobile.home.bad_quality')}</StatusBadge>
                                    : <span className="text-xs text-muted-foreground">{v?.timestamp ? timeAgo(v.timestamp, i18n.language) : ''}</span>}
                            </Link>
                        </li>
                    );
                })}
            </ul>
        </>
    );
}

const STATE_TONE: Record<string, StatusTone> = {
    running: 'good', stopped: 'neutral', fault: 'critical', alarm: 'critical', setup: 'info', idle: 'warning',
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
        <Link to={`/uns?path=${encodeURIComponent(m.path)}`} className="flex min-h-16 items-center gap-3 p-3 hover:bg-accent/60">
            <Asset className="size-5 shrink-0 text-muted-foreground" aria-hidden />
            <span className="min-w-0 flex-1">
                <span className="block truncate font-medium">{m.name}</span>
                <span className="block truncate text-xs text-muted-foreground">
                    {fav.missing ? t('mobile.home.machine_missing') : m.path.split('/').slice(1, -1).join(', ') || m.path}
                </span>
            </span>
            <span className="flex shrink-0 flex-col items-end gap-1">
                {state && <StatusBadge tone={STATE_TONE[state] ?? 'neutral'}>{t(`uns.state.${state}`, state)}</StatusBadge>}
                {openAlarms > 0 && <StatusBadge tone="critical">{t('mobile.home.machine_alarms', { count: openAlarms })}</StatusBadge>}
                {data?.state?.since && <span className="text-xs text-muted-foreground">{timeAgo(data.state.since, i18n.language)}</span>}
            </span>
        </Link>
    );
}

function GatewayStatus() {
    const { t, i18n } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data, isError } = useQuery({
        queryKey: ['gateways-status', orgId],
        queryFn: () => gatewaysApi.getAll(),
        enabled: !!orgId,
        refetchInterval: 30_000,
    });
    const gws = useMemo(() => [...(data ?? [])].sort((a, b) =>
        Number(a.connection_status === 'online') - Number(b.connection_status === 'online') || gatewayName(a).localeCompare(gatewayName(b))), [data]);
    const offline = gws.filter((g) => g.enabled && g.connection_status !== 'online').length;
    return (
        <section aria-labelledby="gw-status" className="space-y-2">
            <div className="flex items-center justify-between">
                <h2 id="gw-status" className="text-base font-semibold">{t('mobile.home.gateways')}</h2>
                {gws.length > 0 && <StatusBadge tone={offline > 0 ? 'critical' : 'good'}>
                    {offline > 0 ? t('mobile.home.gateways_offline', { count: offline }) : t('mobile.home.gateways_ok')}
                </StatusBadge>}
            </div>
            <ul className="divide-y rounded-lg border bg-card">
                {gws.map((g) => {
                    const on = g.connection_status === 'online';
                    return (
                        <li key={g.id} className="flex min-h-12 items-center gap-3 px-3 py-2">
                            <Gateway className="size-5 shrink-0 text-muted-foreground" aria-hidden />
                            <span className="min-w-0 flex-1">
                                <span className="block truncate text-sm font-medium">{gatewayName(g)}</span>
                                <span className="block text-xs text-muted-foreground">
                                    {driverLabel(g.driver_type)}{g.last_seen ? `, ${timeAgo(g.last_seen, i18n.language)}` : ''}
                                </span>
                            </span>
                            <StatusBadge tone={!g.enabled ? 'neutral' : on ? 'good' : 'critical'}>
                                {!g.enabled ? t('mobile.home.gw_disabled') : on ? t('mobile.home.gw_online') : t('mobile.home.gw_offline')}
                            </StatusBadge>
                        </li>
                    );
                })}
                {data?.length === 0 && <li className="px-3 py-3 text-sm text-muted-foreground">{t('mobile.home.no_gateways')}</li>}
                {!data && <li className="px-3 py-3 text-sm text-muted-foreground">{isError ? t('coreTables.gw.load_error') : orgId ? <Skeleton className="h-5 w-48" /> : t('utility.select_org')}</li>}
            </ul>
        </section>
    );
}
