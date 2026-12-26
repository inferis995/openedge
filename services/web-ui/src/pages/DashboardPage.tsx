import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router-dom';
import { ArrowDown, ArrowUp, ChefHat, ChevronRight, LogIn, Pencil, Tv, Wrench } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { useAuthStore } from '@/stores/useAuthStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { gatewaysApi } from '@/api/gateways';
import { sitesApi } from '@/api/sites';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { StatusBadge } from '@/components/ui/status-badge';
import { severityPriority } from '@/lib/status';
import { gatewayName } from '@/lib/gatewayDrivers';
import { cn } from '@/lib/utils';
import type { Gateway } from '@/types';

import { dashboardApi, type ActivityEvent, type AlarmSummary, type KPIWidget } from '@/api/dashboard';
import { OEEPanel } from '@/components/oee/OEEPanel';
import { formatKpi, formatTarget, kpiChange, kpiRemark } from '@/lib/kpi';
import { dayOf, formatPercent, MISSING, onClock } from '@/lib/oee';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog';
import { SeverityBadge } from '@/components/alarms/SeverityBadge';
import { PriorityMark, type PriorityLevel } from '@/components/ui/priority-mark';
import { MiniColumns, RangeBar } from '@/components/ui/range-bar';
import PinnedSynopticCard from '@/components/synoptics/PinnedSynopticCard';
import { usePinnedSynoptics } from '@/hooks/usePinnedSynoptics';
import { useTranslation } from 'react-i18next';
import i18n from '@/i18n';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { KpiGrid } from '@/components/verticals/kit';

const hhmm = (iso: string, tz: string) => onClock(iso, tz, i18n.language, { hour: '2-digit', minute: '2-digit' });

// Refresh ogni 30s — bilancia "dati freschi" col carico DB. Sparkplug WS
// (già in piedi globalmente via useSparkplugListener) aggiorna i tag tra
// un refresh e l'altro per chi guarda valori specifici (Trend page).
const REFRESH_MS = 30_000;

// Mappa KPI key → pagina di drill-down. Click sul valore porta dritto
// all'elenco filtrato. KPI senza pagina di destinazione (es. logins_24h)
// restano non-cliccabili — meglio non promettere navigazione che non c'è.
const KPI_DESTINATION: Record<string, string | undefined> = {
    alarms_per_day: '/alarms',
    open_critical: '/alarms',
    writes_24h: undefined,        // niente pagina audit dedicata
    recipe_loads_24h: '/recipes',
    logins_24h: undefined,
    bad_quality: '/tags',
};

/** Of a custom KPI, the page it is defined on. */
const kpiDestination = (key: string) => (key.startsWith('custom_') ? '/kpis' : KPI_DESTINATION[key]);

type Overview = NonNullable<ReturnType<typeof useDashboard>['data']>;

const formatDuration = (sec: number): string => {
    if (!sec || sec < 0) return '–';
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (d > 0) return i18n.t('dashboardPage.dur_dh', { d, h });
    if (h > 0) return i18n.t('dashboardPage.dur_hm', { h, m });
    return i18n.t('dashboardPage.dur_m', { m });
};

const formatRelative = (iso: string): string => {
    const diffSec = Math.floor((Date.now() - new Date(iso).getTime()) / 1000);
    if (diffSec < 5) return i18n.t('dashboardPage.ago_now');
    if (diffSec < 60) return i18n.t('dashboardPage.ago_s', { n: diffSec });
    if (diffSec < 3600) return i18n.t('dashboardPage.ago_m', { n: Math.floor(diffSec / 60) });
    if (diffSec < 86400) return i18n.t('dashboardPage.ago_h', { n: Math.floor(diffSec / 3600) });
    return i18n.t('dashboardPage.ago_d', { n: Math.floor(diffSec / 86400) });
};

// The server writes the KPI labels and the activity titles in Italian; the
// page says them in the user's language from the KPI key and the event type.
const kpiLabel = (k: KPIWidget) => i18n.t(`coreDash.kpi.${k.key}`, { defaultValue: k.label });
const kpiUnit = (k: KPIWidget) => i18n.t(`coreDash.kpi_unit.${k.key}`, { defaultValue: k.unit });
const severityWord = (severity: string) => {
    const word: string = i18n.t(`alarmsPage.severity_${severity}`, { defaultValue: severity });
    return word.charAt(0).toUpperCase() + word.slice(1);
};
const activityTitle = (e: ActivityEvent): string => {
    switch (e.type) {
        case 'write': return i18n.t('coreDash.activity_write');
        case 'login': return i18n.t('coreDash.activity_login', { who: e.title.replace(/^Login\s*/, '') });
        case 'recipe': return i18n.t('coreDash.activity_recipe', { name: e.title.replace(/^Ricetta\s*/, '') });
        case 'alarm': return /^Allarme\s/.test(e.title) ? i18n.t('coreDash.activity_alarm', { tag: e.details ?? '' }) : e.title;
        default: return e.title;
    }
};

/** A block that opens the page behind it, when there is one. */
const Opens = ({ to, children, className }: { to?: string; children: ReactNode; className?: string }) => (
    to
        ? <Link to={to} className={cn('block hover:bg-accent/60 focus-visible:-outline-offset-2', className)}>{children}</Link>
        : <div className={className}>{children}</div>
);

const PanelLink = ({ to, children }: { to: string; children: ReactNode }) => (
    <Link to={to} className="inline-flex shrink-0 items-center gap-0.5 text-sm font-medium text-primary hover:underline max-sm:min-h-10">
        {children}<ChevronRight size={16} />
    </Link>
);

// ─────────────────────────────────────────────────────────────────────────────
// The first line of the page: is something wrong, is the plant connected, who
// is on shift, is the system well. Four gauges of one panel, each opens its page.
// ─────────────────────────────────────────────────────────────────────────────
const Cell = ({ to, label, children }: { to?: string; label: string; children: ReactNode }) => (
    <Opens to={to} className="min-w-0 bg-card px-4 py-3.5 max-sm:px-3">
        <p className="text-sm text-muted-foreground">{label}</p>
        {children}
    </Opens>
);
const Figure = ({ children, className }: { children: ReactNode; className?: string }) => (
    <p className={cn('mt-0.5 truncate text-2xl font-semibold', className)}>{children}</p>
);

const PRIORITIES: PriorityLevel[] = [1, 2, 3, 4];
const PRIORITY_WORD: Record<PriorityLevel, string> = { 1: 'critical', 2: 'high', 3: 'medium', 4: 'low' };

/** Open alarms by priority. The rules write severities by several names (warning, medium): one count for each priority. */
const alarmsByPriority = (byLevel: Record<string, number>): Record<PriorityLevel, number> => {
    const n: Record<PriorityLevel, number> = { 1: 0, 2: 0, 3: 0, 4: 0 };
    for (const [sev, count] of Object.entries(byLevel)) n[severityPriority(sev)] += count;
    return n;
};

const StatusStrip = ({ data, withShift }: { data: Overview; withShift: boolean }) => {
    const { t } = useTranslation();
    // The diagnostics belong to the server, not to an organization.
    const seesServer = useAuthStore((s) => s.user?.role === 'admin' && !s.user?.org_id);
    const prio = alarmsByPriority(data.alarms.active_by_level);
    const active = data.alarms.active_total ?? PRIORITIES.reduce((a, p) => a + prio[p], 0);
    const g = data.gateways;
    const gateways = g.online + g.offline + g.unknown;
    const sysOk = data.system.ready && data.system.db_ok;
    const shift = data.shift;
    const totalMin = shift ? Math.max(1, Math.round((Date.parse(shift.ends_at) - Date.parse(shift.started_at)) / 60_000)) : 1;

    return (
        <Card className={cn('grid grid-cols-2 overflow-hidden *:-ml-px *:-mt-px *:border-l *:border-t', withShift ? 'xl:grid-cols-4' : 'xl:grid-cols-3')}>
            <Cell to="/alarms" label={t('dashboardPage.active_alarms')}>
                <Figure>{active}</Figure>
                <div className="mt-1.5 flex h-5 items-center gap-3.5 text-sm">
                    {active === 0
                        ? <span className="text-muted-foreground">{t('dashboardPage.no_active_alarms')}</span>
                        : PRIORITIES.filter((p) => prio[p] > 0).map((p) => (
                            <span key={p} className="inline-flex items-center gap-1.5 font-medium">
                                <PriorityMark level={p} label={severityWord(PRIORITY_WORD[p])} />{prio[p]}
                            </span>
                        ))}
                </div>
            </Cell>
            <Cell to="/gateways" label={t('dashboardPage.gateways_connected')}>
                <Figure>{gateways > 0 ? t('dashboardPage.n_of_m', { n: g.online, m: gateways }) : '–'}</Figure>
                <div className="mt-1.5 flex h-5 items-center text-sm text-muted-foreground">
                    {gateways === 0 ? t('dashboardPage.no_gateways')
                        : g.offline > 0
                            ? <StatusBadge tone="critical" className="min-w-0"><span className="truncate">{(g.offline_list ?? []).map((x) => gatewayName({ name: x.name, driver_type: x.driver_type as Gateway['driver_type'] })).join(', ') || t('dashboardPage.n_not_answering', { count: g.offline })}</span></StatusBadge>
                            : g.unknown > 0 ? <StatusBadge tone="neutral">{t('dashboardPage.n_no_data', { count: g.unknown })}</StatusBadge>
                                : <StatusBadge tone="good">{t('dashboardPage.all_answering')}</StatusBadge>}
                </div>
            </Cell>
            {withShift && (
                <Cell to="/shifts" label={t('coreDash.current_shift')}>
                    {shift ? (
                        <>
                            <Figure className="max-sm:whitespace-normal max-sm:break-words">{shift.name}</Figure>
                            <RangeBar value={totalMin - shift.time_left_min} max={totalMin} className="mt-2.5 h-1.5" />
                            <div className="mt-1.5 flex flex-wrap justify-between gap-x-2 text-xs text-muted-foreground">
                                <span className="whitespace-nowrap">{hhmm(shift.started_at, data.tz)}–{hhmm(shift.ends_at, data.tz)}</span>
                                {shift.time_left_min > 0 && <span className="whitespace-nowrap">{t('dashboardPage.time_left', { value: formatDuration(shift.time_left_min * 60) })}</span>}
                            </div>
                            <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground" title={shift.operators.join(', ')}>
                                {shift.operators.length > 0 ? shift.operators.join(', ') : t('dashboardPage.no_operators')}
                            </p>
                        </>
                    ) : (
                        <>
                            <Figure className="text-muted-foreground">–</Figure>
                            <p className="mt-1.5 text-sm text-muted-foreground">{t('dashboardPage.no_shift')}</p>
                        </>
                    )}
                </Cell>
            )}
            <Cell to={seesServer ? '/settings/system/diagnostics' : undefined} label={t('coreDash.system_health')}>
                <Figure>{sysOk ? t('dashboardPage.system_ok') : t('dashboardPage.system_error')}</Figure>
                <div className="mt-1.5 flex h-5 items-center text-sm text-muted-foreground">
                    {sysOk
                        ? <StatusBadge tone="good">{t('dashboardPage.uptime', { value: formatDuration(data.system.api_uptime_sec) })}</StatusBadge>
                        : <StatusBadge tone="critical">{t(data.system.db_ok ? 'dashboardPage.not_ready' : 'dashboardPage.db_down')}</StatusBadge>}
                </div>
            </Cell>
        </Card>
    );
};

const Pair = ({ label, children }: { label: ReactNode; children: ReactNode }) => (
    <div className="flex items-baseline justify-between gap-3">
        <dt className="text-muted-foreground">{label}</dt>
        <dd className="text-right font-medium">{children}</dd>
    </div>
);

// ─────────────────────────────────────────────────────────────────────────────
// KPIs — a strip of gauges. The figure is black while it is on target.
// ─────────────────────────────────────────────────────────────────────────────
const KPICell = ({ k }: { k: KPIWidget }) => {
    const { t, i18n: { language } } = useTranslation();
    const change = kpiChange(k);
    const remark = kpiRemark(k);
    const missed = k.target_met === false;
    const unit = kpiUnit(k);
    const withUnit = (v: string) => (unit && v !== MISSING ? <>{v}<span className="ml-0.5 text-sm font-medium text-muted-foreground">{unit}</span></> : v);
    const judged = k.good_when !== 'flat' && !(k.good_when === 'up' && k.target === 0);
    return (
        // Its three rows are the grid's: the figures stand in a line, however long the names are.
        <Opens to={kpiDestination(k.key)} className="grid grid-rows-subgrid gap-0 px-4 py-3">
            <p className="text-sm leading-snug text-muted-foreground">{kpiLabel(k)}</p>
            <p className="flex flex-wrap items-baseline gap-x-2 pt-1.5">
                <span className={cn('text-2xl font-semibold', k.value === null && 'text-muted-foreground', missed && (k.key === 'open_critical' ? 'text-status-critical' : 'text-status-warning'))}>
                    {withUnit(formatKpi(k.value, k.decimals, language))}
                </span>
                {change && (
                    <span className={cn('inline-flex items-center gap-0.5 text-xs', change.bad ? 'text-status-warning' : 'text-muted-foreground')}
                        title={t('dashboardPage.vs_previous')}>
                        {change.up ? <ArrowUp size={16} /> : <ArrowDown size={16} />}{formatKpi(change.pct, 0, language)}%
                    </span>
                )}
            </p>
            <div className="space-y-0.5 pt-0.5 text-xs text-muted-foreground">
                {remark && <p>{t(`dashboardPage.kpi_${remark.key}`, { value: formatPercent(k.coverage, 0, language) })}</p>}
                {k.target !== undefined && judged && !(k.good_when === 'up' && k.target === 0) && (
                    <p>{t(k.good_when === 'down' ? 'dashboardPage.target_max' : 'dashboardPage.target_min', { value: `${formatTarget(k.target, language)}${unit && ` ${unit}`}` })}</p>
                )}
            </div>
        </Opens>
    );
};

// ─────────────────────────────────────────────────────────────────────────────
const RecentAlarmsCard = ({ alarms }: { alarms: AlarmSummary[] }) => {
    const { t } = useTranslation();
    return (
        <Card className="flex flex-col">
            <CardHeader className="flex-row items-center justify-between gap-3 space-y-0">
                <CardTitle>{t('dashboardPage.latest_alarms')}</CardTitle>
                <PanelLink to="/alarms">{t('dashboardPage.all_alarms')}</PanelLink>
            </CardHeader>
            {alarms.length === 0
                ? <CardContent className="text-sm text-muted-foreground">{t('dashboardPage.no_recent_alarms')}</CardContent>
                : (
                    <ul className="divide-y border-t">
                        {alarms.map((a) => {
                            const open = a.status !== 'CLEARED';
                            return (
                                <li key={a.id}>
                                    <Opens to="/alarms" className="flex items-center gap-3 px-4 py-2.5">
                                        <SeverityBadge severity={a.severity} active={open} className="w-24 shrink-0" />
                                        <div className="min-w-0 flex-1">
                                            <p className={cn('line-clamp-3 sm:line-clamp-1', open ? 'font-medium' : 'text-muted-foreground')}>{a.message || a.tag_alias || t('dashboardPage.alarm_n', { id: a.id })}</p>
                                            <p className="truncate text-xs text-muted-foreground max-sm:whitespace-normal">{[a.tag_alias, a.gateway_name === 'calculated' ? t('gatewaysPage.calculated_name') : a.gateway_name].filter(Boolean).join(', ')}</p>
                                        </div>
                                        <div className="shrink-0 text-right text-xs text-muted-foreground">
                                            <p>{formatRelative(a.trigger_time)}</p>
                                            <p>{t(open ? 'dashboardPage.alarm_open' : 'dashboardPage.alarm_over')}</p>
                                        </div>
                                    </Opens>
                                </li>
                            );
                        })}
                    </ul>
                )}
        </Card>
    );
};

const AlarmsWeekCard = ({ data }: { data: Overview }) => {
    const { t } = useTranslation();
    const a = data.alarms;
    return (
        <Card>
            <CardHeader><CardTitle>{t('dashboardPage.alarms_7d')}</CardTitle></CardHeader>
            <CardContent>
                <MiniColumns height={128} items={a.trend_7d.map((d) => ({
                    key: d.date, label: dayOf(d.date, i18n.language, { weekday: 'short' }), value: d.count, title: `${dayOf(d.date, i18n.language, { dateStyle: 'medium' })}: ${d.count}`,
                }))} />
                <dl className="mt-4 space-y-1 text-sm">
                    <Pair label={t('dashboardPage.last_24h')}>{a.last_24h_fired}</Pair>
                    {data.shift && <Pair label={t('dashboardPage.alarms_this_shift')}>{data.shift.alarms_this_shift}</Pair>}
                </dl>
            </CardContent>
        </Card>
    );
};

// Mappa tipo evento → pagina di drill-down per i row della timeline.
const ACTIVITY_DESTINATION: Record<string, string | undefined> = {
    alarm: '/alarms',
    recipe: '/recipes',
    write: undefined,
    login: undefined,
};

const ActivityMark = ({ e }: { e: ActivityEvent }) => {
    if (e.type === 'alarm') return <PriorityMark level={severityPriority(e.severity)} className="size-4" />;
    const Icon = e.type === 'recipe' ? ChefHat : e.type === 'login' ? LogIn : Pencil;
    return <Icon size={16} className="shrink-0 text-muted-foreground" />;
};

const ActivityCard = ({ events }: { events: ActivityEvent[] }) => {
    const { t } = useTranslation();
    return (
        <Card className="flex flex-col">
            <CardHeader><CardTitle>{t('dashboardPage.recent_activity')}</CardTitle></CardHeader>
            {events.length === 0
                ? <CardContent className="text-sm text-muted-foreground">{t('dashboardPage.no_recent_activity')}</CardContent>
                : (
                    <ul className="max-h-72 divide-y overflow-auto border-t">
                        {events.map((e, i) => (
                            <li key={i}>
                                <Opens to={ACTIVITY_DESTINATION[e.type]} className="flex items-center gap-3 px-4 py-2 text-sm">
                                    <ActivityMark e={e} />
                                    <span className="min-w-0 flex-1 truncate">
                                        <span>{activityTitle(e)}</span>
                                        {e.details && e.type !== 'alarm' && <span className="text-muted-foreground">, {e.details}</span>}
                                    </span>
                                    <span className="shrink-0 text-xs text-muted-foreground">{formatRelative(e.timestamp)}</span>
                                </Opens>
                            </li>
                        ))}
                    </ul>
                )}
        </Card>
    );
};

const OperationsCard = ({ data }: { data: Overview }) => {
    const { t } = useTranslation();
    const o = data.operations;
    const onOff = (on: boolean) => <StatusBadge tone={on ? 'good' : 'neutral'}>{t(on ? 'coreDash.on' : 'coreDash.off')}</StatusBadge>;
    return (
        <Card>
            <CardHeader><CardTitle>{t('dashboardPage.operations_24h')}</CardTitle></CardHeader>
            <CardContent>
                <dl className="space-y-1.5 text-sm">
                    <Pair label={t('dashboardPage.recipe_loads')}>{o.recipe_loads_24h}</Pair>
                    <Pair label={t('dashboardPage.plc_writes')}>{o.writes_24h}</Pair>
                    <Pair label={t('dashboardPage.logins')}>{o.logins_24h}</Pair>
                </dl>
                <dl className="mt-3 space-y-1.5 border-t pt-3 text-sm">
                    <Pair label={t('dashboardPage.email_alerts')}>{onOff(o.notif_email_enabled)}</Pair>
                    <Pair label={t('dashboardPage.telegram_alerts')}>{onOff(o.notif_telegram_enabled)}</Pair>
                    <Pair label={t('dashboardPage.min_severity')}>{severityWord(o.notif_min_severity)}</Pair>
                </dl>
            </CardContent>
        </Card>
    );
};

const useDashboard = (orgId: number | null) => {
    return useQuery({
        // Per organization: a global admin switching organization must not
        // see the previous one's numbers while the new ones load.
        queryKey: ['dashboard-overview', orgId],
        queryFn: ({ signal }) => dashboardApi.overview(signal),
        refetchInterval: REFRESH_MS,
        placeholderData: (prev) => prev,
    });
};

// ─────────────────────────────────────────────────────────────────────────────
// Pinned synoptics — pages pinned from /synoptics, live, click to enlarge,
// TV button rotates them full-screen like the OEE kiosk.
// ─────────────────────────────────────────────────────────────────────────────
const PinnedSection = () => {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { pins } = usePinnedSynoptics();
    const [openId, setOpenId] = useState<number | null>(null);

    if (pins.length === 0) return null;
    return (
        <section className="space-y-2">
            <div className="flex items-center justify-between">
                <h2 className="text-base font-semibold">{t('dashboardPage.pinned')}</h2>
                <Button variant="ghost" size="sm" onClick={() => navigate('/tv/synoptics')}>
                    <Tv size={16} /> {t('dashboardPage.tv_mode')}
                </Button>
            </div>
            <div className="flex gap-4 overflow-x-auto pb-1">
                {pins.map(id => (
                    <PinnedSynopticCard key={id} synopticId={id} height={200} onOpen={() => setOpenId(id)} />
                ))}
            </div>
            <Dialog open={openId !== null} onOpenChange={(o) => { if (!o) setOpenId(null); }}>
                <DialogContent className="max-w-6xl w-[96vw]">
                    <DialogTitle className="sr-only">{t('dashboardPage.pinned')}</DialogTitle>
                    {openId !== null && (
                        <PinnedSynopticCard synopticId={openId} height={520} showTitle={false} />
                    )}
                </DialogContent>
            </Dialog>
        </section>
    );
};

const DashboardPage = () => {
    const { t } = useTranslation();
    const selectedOrgId = useNavigationStore((s) => s.selectedOrgId);
    const { data, isLoading, isError, error, refetch } = useDashboard(selectedOrgId);
    // An organization with no PLC yet: the dashboard has nothing to show, and
    // a new user does not know that a gateway needs an area and a site first.
    // Point them at the guided setup. Judged on the SELECTED organization's
    // plant — keyed by it, so a global admin who switches organization never
    // sees the banner of the one they left (nor misses this one's).
    const { isAdmin, user } = useAuthStore();
    // Organization modules: an org without OEE/shifts/KPIs gets a
    // data-logger dashboard (gateways, data, alarms) instead of plant cards.
    const orgModules = useOrgModules(user?.org_id ?? selectedOrgId);
    const modOn = (m: string) => !orgModules || orgModules.has(m);
    const { data: plant } = useQuery({
        queryKey: ['dashboard-onboarding', selectedOrgId],
        queryFn: async () => {
            const [gateways, sites] = await Promise.all([gatewaysApi.getAll(), sitesApi.getAll(selectedOrgId as number)]);
            return { gateways: gateways.length, sites: sites.length };
        },
        enabled: isAdmin() && !!selectedOrgId,
        staleTime: 30_000,
    });
    const empty = !!plant && plant.gateways === 0;

    if (isLoading && !data) {
        return <PageSkeleton variant="cards" />;
    }
    if (isError || !data) {
        return <ErrorState title={t('dashboardPage.load_error')} error={error} onRetry={() => void refetch()} />;
    }

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('nav.dashboard')}
                description={t('dashboardPage.updated', { when: formatRelative(data.generated_at) })}
            />

            {empty && (
                <Card className="flex flex-col gap-4 border-l-4 border-l-primary p-4 sm:flex-row sm:items-center" data-testid="onboarding-banner">
                    <div className="min-w-0 flex-1">
                        <p className="text-base font-semibold">{t('setup.dash_title')}</p>
                        <p className="text-sm text-muted-foreground">
                            {plant && plant.sites > 0 ? t('coreDash.onboarding_has_sites', { count: plant.sites }) : t('setup.dash_desc')}
                        </p>
                    </div>
                    <Button asChild><Link to="/setup">{t('plantWizard.cta')}</Link></Button>
                </Card>
            )}

            {/* Manutenzione in corso — sopra a tutto: spiega anche perché le
                notifiche potrebbero non arrivare. */}
            {data.maintenance && (
                <Link to="/maintenance" className="flex items-start gap-3 rounded-lg border border-l-4 border-l-signal-warning bg-card px-4 py-3 hover:bg-accent/60">
                    <Wrench size={20} className="mt-0.5 shrink-0 text-status-warning" />
                    <div className="min-w-0 flex-1">
                        <p className="font-semibold">{t('dashboardPage.maintenance_active', { title: data.maintenance.title })}</p>
                        <p className="text-sm text-muted-foreground">
                            {t('dashboardPage.maintenance_muted', { until: onClock(data.maintenance.ends_at, data.tz, i18n.language, { dateStyle: 'short', timeStyle: 'short' }) })}
                            {data.maintenance.reason && ` (${data.maintenance.reason})`}
                        </p>
                    </div>
                </Link>
            )}

            <StatusStrip data={data} withShift={modOn('shifts')} />

            <PinnedSection />

            {(data.oee || data.oee_error) && modOn('oee') && <OEEPanel overview={data.oee} error={data.oee_error} onRetry={() => void refetch()} />}

            {modOn('kpis') && data.kpi.length > 0 && (
                <KpiGrid>
                    {data.kpi.map((k) => <KPICell key={k.key} k={k} />)}
                </KpiGrid>
            )}

            <div className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1fr)_22rem]">
                <RecentAlarmsCard alarms={data.alarms.recent_top5} />
                <AlarmsWeekCard data={data} />
                <ActivityCard events={data.activity} />
                <OperationsCard data={data} />
            </div>
        </div>
    );
};

export default DashboardPage;
