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
import { severityPriority, type StatusTone } from '@/lib/status';
import { gatewayName } from '@/lib/gatewayDrivers';
import { cn } from '@/lib/utils';
import type { Gateway } from '@/types';

import {
    dashboardApi, oeeApi,
    ActivityEvent, AlarmSummary, KPIWidget,
    OEESnapshot, OEEOverview, type OEESource } from '@/api/dashboard';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog';
import { SeverityBadge } from '@/components/alarms/SeverityBadge';
import { PriorityMark, type PriorityLevel } from '@/components/ui/priority-mark';
import { MiniColumns, RangeBar } from '@/components/ui/range-bar';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import PinnedSynopticCard from '@/components/synoptics/PinnedSynopticCard';
import { usePinnedSynoptics } from '@/hooks/usePinnedSynoptics';
import { useTranslation } from 'react-i18next';
import i18n from '@/i18n';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { KpiGrid } from '@/components/verticals/kit';

// Local wall-clock time. toISOString() gave UTC: a 06:00–14:00 shift read
// 04:00–12:00 in Italy in summer.
const hhmm = (iso: string) =>
    new Date(iso).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit', hour12: false });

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
    bad_quality_1h: '/tags',
};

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

const decimal = (v: number, digits: number) =>
    v.toLocaleString(i18n.language, { minimumFractionDigits: digits, maximumFractionDigits: digits });

/** "gio 24": the bucket is a UTC day, read as such. */
const dayLabel = (iso: string) => new Date(iso).toLocaleDateString(i18n.language, { weekday: 'short', timeZone: 'UTC' });
const dayTitle = (iso: string) => new Date(iso).toLocaleDateString(i18n.language, { dateStyle: 'medium', timeZone: 'UTC' });

// The server writes the KPI labels and the activity titles in Italian; the
// page says them in the user's language from the KPI key and the event type.
const kpiLabel = (k: KPIWidget) => i18n.t(`coreDash.kpi.${k.key}`, { defaultValue: k.label });
const kpiUnit = (k: KPIWidget) => (k.unit === '/g' ? i18n.t('coreDash.unit_per_day') : k.unit);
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
                                <PriorityMark level={p} label={t(`alarmsPage.severity_${PRIORITY_WORD[p]}`)} />{prio[p]}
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
                            <Figure>{shift.name}</Figure>
                            <RangeBar value={totalMin - shift.time_left_min} max={totalMin} className="mt-2.5 h-1.5" />
                            <div className="mt-1.5 flex flex-wrap justify-between gap-x-2 text-xs text-muted-foreground">
                                <span className="whitespace-nowrap">{hhmm(shift.started_at)}–{hhmm(shift.ends_at)}</span>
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

// ─────────────────────────────────────────────────────────────────────────────
// OEE — one row per line, the total on top: where it is, where it should be
// (the notch), and which of the three factors holds it back. A bar stays grey
// on target and turns amber under it; red is for alarms.
// ─────────────────────────────────────────────────────────────────────────────
const WORLD_CLASS = 85; // ISO 22400 reference, used when no target is set
const oeeTone = (o: OEESnapshot): StatusTone => (o.oee >= (o.target ?? 65) ? 'neutral' : 'warning');

/** The factor that costs the most, when something is lost at all. */
const worstFactor = (o: OEESnapshot): 'availability' | 'performance' | 'quality' | null => {
    const f = (['availability', 'performance', 'quality'] as const).filter((k) => o[`${k}_source`] !== 'none');
    const low = f.sort((a, b) => o[a] - o[b])[0];
    return low && o[low] < 95 ? low : null;
};

const Factor = ({ value, source, worst }: { value: number; source: OEESource; worst: boolean }) => {
    const { t } = useTranslation();
    // Not measured: the 100 behind it is a neutral factor, not a reading.
    if (source === 'none') return <span className="text-muted-foreground" title={t('dashboardPage.source_none_hint')}>{t('dashboardPage.source_none')}</span>;
    return (
        <span className={cn(worst ? 'font-semibold' : 'text-muted-foreground')} title={source === 'fallback' ? t('dashboardPage.source_auto_hint') : undefined}>
            {decimal(value, 0)}%{source === 'fallback' && <span className="font-normal text-muted-foreground"> {t('dashboardPage.source_auto')}</span>}
        </span>
    );
};

interface OEELine { key: string; name: string; area?: string; o: OEESnapshot; total?: boolean }

const OEEFigure = ({ o, className }: { o: OEESnapshot; className?: string }) => (
    <span className={cn('font-semibold', className)}>{decimal(o.oee, 1)}<span className="ml-0.5 text-[0.7em] font-medium text-muted-foreground">%</span></span>
);

const OEEPanel = ({ overview }: { overview: OEEOverview }) => {
    const { t } = useTranslation();
    const profiles = overview.mode === 'profiles' ? overview.profiles ?? [] : [];
    const total = overview.mode === 'legacy' ? overview.legacy : overview.rollup;
    const { data: history } = useQuery({
        queryKey: ['oee-history'],
        queryFn: oeeApi.history,
        refetchInterval: 5 * 60_000,
        placeholderData: (prev) => prev,
    });
    if (!total && profiles.length === 0) return null;

    const lines: OEELine[] = [
        ...(total ? [{ key: 'total', name: profiles.length > 0 ? t('dashboardPage.oee_overall') : t('dashboardPage.oee_plant'), o: total, total: true }] : []),
        ...profiles.map((p) => ({ key: String(p.profile_id), name: p.name, area: p.area_name, o: p.snapshot })),
    ];
    const windowMin = lines[0].o.window_minutes;
    const windowH = windowMin / 60;
    const target = total?.target;
    const estimated = overview.mode === 'legacy' && !!total
        && [total.availability_source, total.performance_source, total.quality_source].every((s) => s !== 'tag');

    return (
        <Card>
            <CardHeader className="flex-row items-center justify-between gap-3 space-y-0">
                <CardTitle>{t('dashboardPage.oee_title', { count: windowH, hours: windowH.toLocaleString(i18n.language, { maximumFractionDigits: 1 }) })}</CardTitle>
                <PanelLink to="/oee-profiles">{t('dashboardPage.oee_configure')}</PanelLink>
            </CardHeader>
            <CardContent className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_18rem]">
                <div className="min-w-0">
                    {/* A table where there is room for one beside the menu, blocks on anything narrower. */}
                    <div className="hidden lg:block">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('dashboardPage.oee_line')}</TableHead>
                                <TableHead className="pr-0">OEE</TableHead>
                                <TableHead className="w-[32%]" aria-hidden />
                                <TableHead className="text-right">{t('dashboardPage.availability')}</TableHead>
                                <TableHead className="text-right">{t('dashboardPage.performance')}</TableHead>
                                <TableHead className="text-right">{t('dashboardPage.quality')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {lines.map((l) => {
                                const worst = worstFactor(l.o);
                                return (
                                    <TableRow key={l.key}>
                                        <TableCell>
                                            <div className={cn('font-medium', l.total && 'font-semibold')}>{l.name}</div>
                                            {l.area && <div className="text-xs text-muted-foreground">{l.area}</div>}
                                        </TableCell>
                                        {l.o.unplanned
                                            ? <TableCell colSpan={5} className="text-muted-foreground">{t('dashboardPage.off_shift')}</TableCell>
                                            : (
                                                <>
                                                    <TableCell className="whitespace-nowrap pr-0"><OEEFigure o={l.o} className={l.total ? 'text-2xl' : 'text-lg'} /></TableCell>
                                                    <TableCell title={l.o.target !== undefined ? t('dashboardPage.target', { value: `${decimal(l.o.target, 0)}%` }) : undefined}>
                                                        <RangeBar value={l.o.oee} target={l.o.target ?? WORLD_CLASS} tone={oeeTone(l.o)} label={`OEE ${l.name}`} className={l.total ? 'h-3' : undefined} />
                                                        {/* The note under the table says the target of the total: a line with its own says it here. */}
                                                        {l.o.target !== undefined && l.o.target !== target && <span className="mt-1 block text-xs text-muted-foreground">{t('dashboardPage.target', { value: `${decimal(l.o.target, 0)}%` })}</span>}
                                                    </TableCell>
                                                    {(['availability', 'performance', 'quality'] as const).map((k) => (
                                                        <TableCell key={k} className="whitespace-nowrap text-right"><Factor value={l.o[k]} source={l.o[`${k}_source`]} worst={worst === k} /></TableCell>
                                                    ))}
                                                </>
                                            )}
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                    </div>
                    <ul className="divide-y lg:hidden">
                        {lines.map((l) => {
                            const worst = worstFactor(l.o);
                            return (
                                <li key={l.key} className="py-3 first:pt-0 last:pb-0">
                                    <div className="flex items-baseline justify-between gap-3">
                                        <div className="min-w-0">
                                            <p className={cn('truncate font-medium', l.total && 'text-base font-semibold')}>{l.name}</p>
                                            {l.area && <p className="truncate text-xs text-muted-foreground">{l.area}</p>}
                                        </div>
                                        {!l.o.unplanned && <OEEFigure o={l.o} className={l.total ? 'text-3xl' : 'text-xl'} />}
                                    </div>
                                    {l.o.unplanned
                                        ? <p className="mt-1 text-sm text-muted-foreground">{t('dashboardPage.off_shift')}</p>
                                        : (
                                            <>
                                                <RangeBar value={l.o.oee} target={l.o.target ?? WORLD_CLASS} tone={oeeTone(l.o)} label={`OEE ${l.name}`} className="my-2.5" />
                                                {l.o.target !== undefined && l.o.target !== target && <p className="mb-1.5 text-xs text-muted-foreground">{t('dashboardPage.target', { value: `${decimal(l.o.target, 0)}%` })}</p>}
                                                <dl className="grid grid-cols-3 gap-2 text-sm">
                                                    {(['availability', 'performance', 'quality'] as const).map((k) => (
                                                        <div key={k}>
                                                            <dt className="truncate text-xs text-muted-foreground">{t(`dashboardPage.${k}`)}</dt>
                                                            <dd><Factor value={l.o[k]} source={l.o[`${k}_source`]} worst={worst === k} /></dd>
                                                        </div>
                                                    ))}
                                                </dl>
                                            </>
                                        )}
                                </li>
                            );
                        })}
                    </ul>
                    <p className="mt-3 text-xs text-muted-foreground">
                        {target !== undefined
                            ? t('dashboardPage.oee_notch_target', { value: decimal(target, 0) })
                            : t('dashboardPage.oee_notch_reference', { value: WORLD_CLASS })}
                    </p>
                    {estimated && (
                        <p className="mt-1 text-xs text-muted-foreground">
                            {t('dashboardPage.nudge_before')} <Link to="/oee-profiles" className="font-medium text-primary underline underline-offset-2">{t('nav.oee_profiles')}</Link> {t('dashboardPage.nudge_after')}
                        </p>
                    )}
                </div>
                <div className="xl:border-l xl:pl-6">
                    <p className="mb-2 text-sm font-medium">{t('dashboardPage.last_7_days')}</p>
                    <MiniColumns
                        height={112} max={100} target={target ?? WORLD_CLASS}
                        format={(v) => decimal(v, 0)}
                        items={(history ?? []).map((d) => ({
                            key: d.bucket, label: dayLabel(d.bucket), value: d.unplanned ? null : d.oee,
                            title: `${dayTitle(d.bucket)}: ${d.unplanned ? t('dashboardPage.off_shift') : `${decimal(d.oee, 1)}%`}`,
                        }))}
                    />
                    {total && (total.critical_downtime_min > 0 || !!total.pieces_produced || !!total.pieces_good) && (
                        <dl className="mt-4 space-y-1 text-sm">
                            {total.critical_downtime_min > 0 && <Pair label={t('dashboardPage.critical_downtime')}>{decimal(total.critical_downtime_min, 0)} min</Pair>}
                            {!!total.pieces_produced && <Pair label={t('dashboardPage.pieces_produced')}>{decimal(total.pieces_produced, 0)}</Pair>}
                            {!!total.pieces_good && <Pair label={t('dashboardPage.pieces_good')}>{decimal(total.pieces_good, 0)}</Pair>}
                        </dl>
                    )}
                </div>
            </CardContent>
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
    const { t } = useTranslation();
    const good = k.trend === k.good_when;
    const judged = k.good_when === 'up' || k.good_when === 'down';
    const Arrow = k.trend === 'up' ? ArrowUp : k.trend === 'down' ? ArrowDown : null;
    const missed = k.target_met === false;
    const value = decimal(k.value, Number.isInteger(k.value) ? 0 : 2);
    return (
        <Opens to={KPI_DESTINATION[k.key]} className="flex flex-col bg-card px-4 py-3">
            <p className="text-sm leading-snug text-muted-foreground">{kpiLabel(k)}</p>
            <p className="mt-auto flex flex-wrap items-baseline gap-x-2 pt-1.5">
                <span className={cn('text-2xl font-semibold', missed && (k.key === 'open_critical' ? 'text-status-critical' : 'text-status-warning'))}>
                    {value}{k.unit && <span className="ml-0.5 text-sm font-medium text-muted-foreground">{kpiUnit(k)}</span>}
                </span>
                {Arrow && (
                    <span className={cn('inline-flex items-center gap-0.5 text-xs', judged && !good ? 'text-status-warning' : 'text-muted-foreground')}
                        title={t('dashboardPage.vs_previous')}>
                        <Arrow size={16} />{Math.abs(k.delta_pct).toFixed(0)}%
                    </span>
                )}
            </p>
            <p className="mt-0.5 min-h-[1.125rem] text-xs text-muted-foreground">
                {k.target !== undefined && judged && !(k.good_when === 'up' && k.target === 0)
                    && t(k.good_when === 'down' ? 'dashboardPage.target_max' : 'dashboardPage.target_min', { value: `${decimal(k.target, Number.isInteger(k.target) ? 0 : 2)}${kpiUnit(k)}` })}
            </p>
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
                    key: d.bucket, label: dayLabel(d.bucket), value: d.count, title: `${dayTitle(d.bucket)}: ${d.count}`,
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
                    <Pair label={t('dashboardPage.min_severity')}>{t(`alarmsPage.severity_${o.notif_min_severity}`, { defaultValue: o.notif_min_severity })}</Pair>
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
        queryFn: dashboardApi.overview,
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
                            {t('dashboardPage.maintenance_muted', { until: new Date(data.maintenance.ends_at).toLocaleString(i18n.language) })}
                            {data.maintenance.reason && ` (${data.maintenance.reason})`}
                        </p>
                    </div>
                </Link>
            )}

            <StatusStrip data={data} withShift={modOn('shifts')} />

            <PinnedSection />

            {data.oee && modOn('oee') && <OEEPanel overview={data.oee} />}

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
