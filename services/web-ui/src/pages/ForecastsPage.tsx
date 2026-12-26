import { useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Building2, TrendingUp } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { PageSkeleton, QueryState } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { UPlotChart, type PenSeries } from '@/components/historian/UPlotChart';
import { ForecastProfileForm } from '@/components/forecast/ForecastProfileForm';
import { ForecastRiskList } from '@/components/forecast/ForecastRisks';
import { MachinesSection } from '@/components/forecast/MachinesSection';
import { ProductionSection } from '@/components/forecast/ProductionSection';
import { SetupGuide } from '@/components/forecast/SetupGuide';
import { UpcomingSection } from '@/components/forecast/UpcomingSection';
import { TagForecastTab } from '@/components/tags/TagForecastTab';
import { InfoTip, Section } from '@/components/verticals/kit';
import { useChartTheme } from '@/hooks/useChartTheme';
import { setupProgress, useSetupSteps } from '@/hooks/useForecastSetup';
import { forecastProfileKey, gatewayText, isSerious, shownStatus, tagForecastKey } from '@/lib/forecastUi';
import {
    forecastApi, forecastOverviewApi, type ForecastOverviewTag, type ForecastScope, type ForecastStatus,
} from '@/api/forecast';
import { historyApi } from '@/api/history';
import { tagsApi } from '@/api/tags';
import { alignPens } from '@/lib/trendAlign';
import { forecastEnd, forecastPenId, forecastPoints, isDrawable, lastReading } from '@/lib/forecastTrend';
import { formatLiveValue } from '@/lib/format';
import { timeAgo } from '@/lib/relativeTime';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { TrendDataPoint } from '@/types/trend';

type StatusFilter = 'all' | ForecastStatus | 'at_risk' | 'anomalous';
const STATUSES: ForecastStatus[] = ['ok', 'unreliable', 'learning', 'pending', 'disabled', 'error'];
/** The first pen colour of the trend page, as its links write it. */
const TREND_PEN = '0074b9';

/**
 * Forecasts, for the organization: what is coming in dates and amounts, where
 * every tag is going and how far that can be trusted, and the settings that
 * shape them, level by level.
 */
export default function ForecastsPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [params, setParams] = useSearchParams();
    const setTab = (v: string) => setParams(p => { p.set('tab', v); return p; }, { replace: true });

    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['forecast-overview', selectedOrgId],
        queryFn: () => forecastOverviewApi.get(),
        enabled: !!selectedOrgId,
        refetchInterval: 60_000,
    });
    const steps = useSetupSteps(data);
    const progress = setupProgress(steps);
    const incomplete = progress.total > 0 && progress.done < progress.total;
    const { isAdmin } = useAuthStore();

    if (!selectedOrgId) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('forecast.page_title')} description={t('forecast.page_subtitle')} />
                <EmptyState className="rounded-lg border bg-card" icon={Building2} title={t('forecast.select_org')} />
            </div>
        );
    }

    const tags = data?.tags ?? [];
    const guide = <SetupGuide steps={steps} onTab={setTab} />;
    // One entry per tab, in the order shown; the first one is the default.
    const tabs: { id: string; label: string; content: ReactNode }[] = [
        { id: 'upcoming', label: t('outlook.tab'), content: <UpcomingSection key={selectedOrgId} /> },
        {
            id: 'tags', label: t('forecast.tab_tags'), content: (
                <QueryState isLoading={isLoading} error={data ? undefined : error} errorTitle={t('forecast.load_failed')} onRetry={() => void refetch()}>
                    {isAdmin() && incomplete && (
                        <div className="mb-6 flex flex-col gap-3 rounded-lg border bg-card px-4 py-3 text-sm sm:flex-row sm:items-center sm:justify-between">
                            <p>
                                <span className="font-medium">{t('forecast.setup_banner', progress)}</span>{' '}
                                <span className="text-muted-foreground">{t('forecast.setup_missing', { list: steps.filter(st => st.state === 'todo').map(st => st.title).join(', ') })}</span>
                            </p>
                            <Button size="sm" variant="outline" className="shrink-0 self-start sm:self-auto" onClick={() => setTab('settings')}>{t('forecast.setup_complete')}</Button>
                        </div>
                    )}
                    <TagsSection tags={tags} engines={data?.engines ?? []} />
                </QueryState>
            ),
        },
        { id: 'machines', label: t('forecast.tab_machines'), content: <MachinesSection tags={tags} /> },
        { id: 'production', label: t('forecast.tab_production'), content: <ProductionSection tags={tags} tagsError={data ? undefined : error} onRetryTags={() => void refetch()} /> },
        {
            id: 'settings', label: t('forecast.tab_settings'), content: (
                <div className="space-y-8">
                    {incomplete && guide}
                    <SettingsSection orgId={selectedOrgId} tags={tags} />
                    {!incomplete && guide}
                </div>
            ),
        },
    ];
    const tab = tabs.find(x => x.id === params.get('tab'))?.id ?? tabs[0].id;

    return (
        <div className="space-y-6">
            <PageHeader title={t('forecast.page_title')} description={t('forecast.page_subtitle')} />
            <Tabs value={tab} onValueChange={setTab}>
                <TabsList>{tabs.map(x => <TabsTrigger key={x.id} value={x.id}>{x.label}</TabsTrigger>)}</TabsList>
                {tabs.map(x => <TabsContent key={x.id} value={x.id} className="mt-6">{x.content}</TabsContent>)}
            </Tabs>
        </div>
    );
}

// ── Tags ─────────────────────────────────────────────────────────────────────

const isAnomalous = (tg: ForecastOverviewTag) => (tg.anomaly?.outside ?? 0) > 0;

function matchFilter(tg: ForecastOverviewTag, f: StatusFilter) {
    if (f === 'at_risk') return (tg.risks ?? []).some(isSerious);
    if (f === 'anomalous') return isAnomalous(tg);
    return f === 'all' || tg.status === f;
}

/** What needs a look first: a limit about to be crossed, then values outside the forecast, then the rest. */
const rank = (tg: ForecastOverviewTag) => ((tg.risks ?? []).some(isSerious) ? 0 : isAnomalous(tg) ? 1 : (tg.risks ?? []).length > 0 ? 2 : 3);
const soonest = (tg: ForecastOverviewTag) => tg.risks?.[0]?.at ?? '';

function TagsSection({ tags, engines }: { tags: ForecastOverviewTag[]; engines: string[] }) {
    const { t, i18n } = useTranslation();
    const [query, setQuery] = useState('');
    const [site, setSite] = useState('all');
    const [status, setStatus] = useState<StatusFilter>('all');
    const [open, setOpen] = useState<ForecastOverviewTag | null>(null);

    const sites = useMemo(() => {
        const m = new Map<number, string>();
        for (const tg of tags) m.set(tg.site_id, tg.site_name);
        return [...m.entries()].sort((a, b) => a[1].localeCompare(b[1]));
    }, [tags]);
    const inSite = useMemo(() => tags.filter(tg => site === 'all' || String(tg.site_id) === site), [tags, site]);
    const count = (s: StatusFilter) => inSite.filter(tg => matchFilter(tg, s)).length;
    const shown = useMemo(() => {
        const q = query.trim().toLowerCase();
        return inSite.filter(tg => matchFilter(tg, status) && (!q
            || tg.alias.toLowerCase().includes(q) || tg.gateway_name.toLowerCase().includes(q)
            || tg.area_name.toLowerCase().includes(q)))
            .sort((a, b) => rank(a) - rank(b) || soonest(a).localeCompare(soonest(b)));
    }, [inSite, status, query]);

    if (tags.length === 0) {
        return <EmptyState className="rounded-lg border bg-card" icon={TrendingUp} title={t('forecast.empty')} description={t('forecast.empty_desc')}
            action={<Button variant="outline" asChild><Link to="/tags">{t('forecast.setup_open_tags')}</Link></Button>} />;
    }

    const chips: { key: StatusFilter; label: string }[] = [
        { key: 'at_risk', label: t('forecast.tile_at_risk') },
        { key: 'anomalous', label: t('forecast.tile_anomalous') },
        ...STATUSES.map(s => ({ key: s, label: t(`forecast.status_${s}`) })),
    ];
    const place = (tg: ForecastOverviewTag) => [sites.length > 1 && tg.site_name, tg.area_name, gatewayText(tg.gateway_name)].filter(Boolean).join(', ');
    const statistical = engines.length > 0 && engines.every(e => e === 'statistical');

    return (
        <div className="space-y-4">
            <Toolbar>
                <SearchInput value={query} onValueChange={setQuery} placeholder={t('forecast.search')} aria-label={t('forecast.search')} />
                {sites.length > 1 && (
                    <Select value={site} onValueChange={setSite}>
                        <SelectTrigger className="w-full sm:w-56" aria-label={t('forecast.level_site')}><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{t('forecast.all_sites')}</SelectItem>
                            {sites.map(([id, name]) => <SelectItem key={id} value={String(id)}>{name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                )}
                {chips.filter(c => c.key === 'at_risk' || c.key === 'anomalous' || c.key === status || count(c.key) > 0).map(c => (
                    <FilterChip key={c.key} pressed={status === c.key} onPressedChange={on => setStatus(on ? c.key : 'all')} count={count(c.key)}>{c.label}</FilterChip>
                ))}
            </Toolbar>

            {shown.length === 0
                ? <EmptyState icon={TrendingUp} title={t('forecast.empty_filtered')}
                    action={<Button variant="outline" onClick={() => { setQuery(''); setSite('all'); setStatus('all'); }}>{t('forecast.clear_filters')}</Button>} />
                : (<>
                    <ul className="divide-y rounded-lg border bg-card sm:hidden">
                        {shown.map(tg => (
                            <li key={tg.tag_id}>
                                <button type="button" onClick={() => setOpen(tg)} className="grid w-full gap-2 px-4 py-3 text-left text-sm active:bg-muted/60">
                                    <span className="min-w-0">
                                        <span className="flex items-baseline justify-between gap-3">
                                            <span className="min-w-0 break-words font-medium">{tg.alias}</span>
                                            <span className="shrink-0">{isExpected(tg) ? <ExpectedValue tag={tg} /> : <StatusCell tag={tg} />}</span>
                                        </span>
                                        <span className="flex items-baseline justify-between gap-3 text-xs text-muted-foreground">
                                            <span className="min-w-0 truncate">{place(tg)}</span>
                                            {isExpected(tg) && <span className="shrink-0"><ExpectedBand tag={tg} /></span>}
                                        </span>
                                    </span>
                                    {(isAnomalous(tg) || (tg.risks ?? []).length > 0) && <span><RiskCell tag={tg} /></span>}
                                </button>
                            </li>
                        ))}
                    </ul>
                    <Card className="overflow-hidden max-sm:hidden">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('forecast.col_tag')}</TableHead>
                                    <TableHead className="min-w-60">{t('forecast.col_risk')}</TableHead>
                                    <TableHead className="text-right">{t('forecast.col_expected')}</TableHead>
                                    <TableHead className="w-40"><span className="inline-flex items-center gap-1">{t('forecast.col_skill')}<InfoTip className="-my-2">{t('forecast.skill_help')}</InfoTip></span></TableHead>
                                    <TableHead>{t('forecast.col_status')}</TableHead>
                                    <TableHead>{t('forecast.col_kind')}</TableHead>
                                    <TableHead className="max-2xl:hidden">{t('forecast.col_generated')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {shown.map(tg => (
                                    <TableRow key={tg.tag_id} className="cursor-pointer" onClick={() => setOpen(tg)}>
                                        <TableCell>
                                            <button type="button" className="text-left font-medium hover:underline" onClick={e => { e.stopPropagation(); setOpen(tg); }}>{tg.alias}</button>
                                            <div className="text-xs text-muted-foreground">{place(tg)}</div>
                                        </TableCell>
                                        <TableCell><RiskCell tag={tg} /></TableCell>
                                        <TableCell className="whitespace-nowrap text-right">
                                            {isExpected(tg) ? <><ExpectedValue tag={tg} /><div className="text-xs text-muted-foreground"><ExpectedBand tag={tg} /></div></> : <span className="text-muted-foreground">–</span>}
                                        </TableCell>
                                        <TableCell><Skill skill={tg.skill} /></TableCell>
                                        <TableCell><StatusCell tag={tg} /></TableCell>
                                        <TableCell className="text-muted-foreground">{tg.kind ? t(`forecast.kind_short_${tg.kind}`) : '–'}</TableCell>
                                        <TableCell className="whitespace-nowrap text-muted-foreground max-2xl:hidden">{tg.generated_at ? timeAgo(Date.parse(tg.generated_at), i18n.language) : '–'}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </Card>
                </>)}

            {engines.length > 0 && (
                <p className="flex items-center gap-1 text-xs text-muted-foreground">
                    {t('forecast.engines_used', { list: engines.map(e => t(`forecast.engine_${e}`, { defaultValue: e })).join(', ') })}
                    {statistical && <InfoTip className="-my-2">{t('forecast.no_model')}</InfoTip>}
                </p>
            )}

            <Dialog open={!!open} onOpenChange={o => { if (!o) setOpen(null); }}>
                {open && (
                    <DialogContent className="max-w-3xl">
                        <DialogHeader>
                            <DialogTitle>{open.alias}</DialogTitle>
                            <DialogDescription>{[open.site_name, open.area_name, gatewayText(open.gateway_name)].join(', ')}</DialogDescription>
                        </DialogHeader>
                        <ForecastChart tag={open} />
                        <TagForecastTab tagId={open.tag_id} unit={open.unit} sticky />
                    </DialogContent>
                )}
            </Dialog>
        </div>
    );
}

/** The soonest rule the forecast may trip, and how many more. */
function RiskCell({ tag }: { tag: ForecastOverviewTag }) {
    const { t } = useTranslation();
    const risks = tag.risks ?? [];
    const outside = isAnomalous(tag) && <StatusBadge tone="warning">{t('forecast.anomaly_badge')}</StatusBadge>;
    if (risks.length === 0) return outside || <span className="text-muted-foreground">–</span>;
    return (
        <div className="space-y-1">
            <ForecastRiskList risks={risks.slice(0, 1)} unit={tag.unit} compact />
            {risks.length > 1 && <span className="block text-xs text-muted-foreground">{t('forecast.risks_more', { count: risks.length - 1 })}</span>}
            {outside}
        </div>
    );
}

/** A forecast that works is the normal case: plain words, a mark only when none could be made. */
function StatusCell({ tag }: { tag: ForecastOverviewTag }) {
    const { t } = useTranslation();
    const s = shownStatus(tag.status, tag.stable);
    if (s === 'error') return <span title={tag.reason}><StatusBadge tone="warning">{t('forecast.status_error')}</StatusBadge></span>;
    return <span title={tag.reason} className={cn(tag.status !== 'ok' && 'text-muted-foreground')}>{t(`forecast.status_${s}`)}</span>;
}

/** How much better than repeating the last value, as a bar: 0 to 100%. */
function Skill({ skill }: { skill?: number }) {
    if (skill === undefined) return <span className="text-muted-foreground">–</span>;
    const p = Math.round(skill * 100);
    return (
        <span className="flex items-center gap-3">
            {p > 0 ? <RangeBar value={p} className="w-16" /> : <span className="w-16" />}
            <span className={cn('w-12 text-right', p <= 0 && 'text-muted-foreground')}>{Math.max(0, p)} <span className="text-muted-foreground">%</span></span>
        </span>
    );
}

const isExpected = (tg: ForecastOverviewTag) => tg.status === 'ok' && !!tg.end && tg.end.q50 !== null;

/** The value the tag is expected to have at the end of the horizon. */
function ExpectedValue({ tag }: { tag: ForecastOverviewTag }) {
    const { i18n } = useTranslation();
    return (
        <span className="font-semibold">
            {formatLiveValue(tag.end?.q50 ?? null, undefined, i18n.language)}{tag.unit && <span className="ml-1 font-normal text-muted-foreground">{tag.unit}</span>}
        </span>
    );
}

function ExpectedBand({ tag }: { tag: ForecastOverviewTag }) {
    const { t, i18n } = useTranslation();
    const fmt = (v: number | null | undefined) => (v == null ? '–' : formatLiveValue(v, undefined, i18n.language));
    return <>{t('forecast.expected_band', { low: fmt(tag.end?.q10), high: fmt(tag.end?.q90), h: tag.horizon_hours })}</>;
}

/** The tag's recent history with its forecast after now. */
function ForecastChart({ tag }: { tag: ForecastOverviewTag }) {
    const { t } = useTranslation();
    const [window] = useState(() => {
        const now = Date.now();
        const span = Math.min(30, Math.max(1, (tag.horizon_hours * 3) / 24)) * 86400e3;
        return { from: now - span, to: now };
    });
    const { data: fc } = useQuery({
        queryKey: tagForecastKey(tag.tag_id),
        queryFn: () => forecastApi.getTagForecast(tag.tag_id),
    });
    const { data: hist } = useQuery({
        queryKey: ['forecast-history', tag.tag_id, window.from],
        queryFn: () => historyApi.batchQuery({
            tag_ids: [tag.tag_id], start: new Date(window.from).toISOString(), end: new Date(window.to).toISOString(),
            agg: 'mean', points: 400,
        }),
    });
    const color = useChartTheme().series[0];
    const { pens, timestamps, values, bands, ahead } = useMemo(() => {
        const series = (hist as Record<number, TrendDataPoint[]> | undefined)?.[tag.tag_id] ?? [];
        const data: Record<number, TrendDataPoint[]> = { [tag.tag_id]: series };
        const ps: PenSeries[] = [{ tagId: tag.tag_id, label: tag.alias, unit: tag.unit, color, visible: true, step: tag.data_type === 'BOOL' }];
        let ahd = 0;
        if (isDrawable(fc)) {
            data[forecastPenId(tag.tag_id)] = forecastPoints(fc, lastReading(series));
            ps.push({ tagId: forecastPenId(tag.tag_id), label: `${tag.alias} (${t('trendPage.forecast_suffix')})`, unit: tag.unit, color, visible: true, ghost: true });
            ahd = Math.max(0, forecastEnd([fc]) - window.to);
        }
        return { pens: ps, ahead: ahd, ...alignPens(ps, data) };
    }, [hist, fc, tag, t, window.to, color]);

    const trendLink = `/trend?pens=${tag.tag_id}:${TREND_PEN}&range=${tag.horizon_hours > 48 ? '7d' : '24h'}&live=1&fc=1`;
    return (
        <section className="space-y-2">
            <div className="flex items-center justify-between gap-2">
                <h3 className="text-sm font-semibold">{t('forecast.chart_title')}</h3>
                <Button variant="outline" size="sm" asChild>
                    <Link to={trendLink}>{t('forecast.open_trend')}</Link>
                </Button>
            </div>
            <div className="h-64 rounded-lg border p-2">
                <UPlotChart timestamps={timestamps} values={values} bands={bands} pens={pens} range={window} ahead={ahead} />
            </div>
        </section>
    );
}

// ── Settings by level ──────────────────────────────────────────────────────────

const byName = <T extends { name: string }>(list?: T[] | null) => [...(list ?? [])].sort((a, b) => a.name.localeCompare(b.name));

interface Level {
    scope: ForecastScope;
    id: number;
    name: string;
    depth: number;
    /** The names of the levels above, for the header. */
    path: string[];
}

function SettingsSection({ orgId, tags }: { orgId: number; tags: ForecastOverviewTag[] }) {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const { data: hier } = useQuery({
        queryKey: ['tags-hierarchy'],
        queryFn: () => tagsApi.getHierarchy(),
        staleTime: 60_000,
    });
    const levels = useMemo<Level[]>(() => {
        const org = hier?.organizations?.find(o => o.id === orgId) ?? hier?.organizations?.[0];
        if (!org) return [];
        const out: Level[] = [{ scope: 'org', id: org.id, name: org.name, depth: 0, path: [] }];
        // The server's order changes at every call.
        for (const s of byName(org.sites)) {
            out.push({ scope: 'site', id: s.id, name: s.name, depth: 1, path: [org.name] });
            for (const a of byName(s.areas)) {
                out.push({ scope: 'area', id: a.id, name: a.name, depth: 2, path: [org.name, s.name] });
                for (const g of byName(a.gateways)) {
                    out.push({ scope: 'gateway', id: g.id, name: gatewayText(g.name), depth: 3, path: [org.name, s.name, a.name] });
                }
            }
        }
        return out;
    }, [hier, orgId]);
    const { data: custom } = useQuery({
        queryKey: ['forecast-custom-profiles', orgId],
        queryFn: () => forecastApi.customProfiles(),
        staleTime: 60_000,
    });
    const own = useMemo(() => new Set((custom ?? []).map(c => `${c.scope}:${c.scope_id}`)), [custom]);
    const [selKey, setSelKey] = useState<string | null>(null);
    const formRef = useRef<HTMLDivElement>(null);
    const select = (key: string) => {
        setSelKey(key);
        // On a phone the form is under the list: bring it into view.
        if (window.matchMedia('(max-width: 1023px)').matches) {
            requestAnimationFrame(() => formRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' }));
        }
    };
    const sel = levels.find(l => `${l.scope}:${l.id}` === selKey) ?? levels[0];

    const { data: profile } = useQuery({
        queryKey: sel ? forecastProfileKey(sel.scope, sel.id) : ['forecast-profile', 'none'],
        queryFn: () => (sel ? forecastApi.getProfile(sel.scope, sel.id) : Promise.reject(new Error('no level'))),
        enabled: !!sel,
    });

    if (!sel) return <PageSkeleton variant="form" />;

    const applies = tags.filter(tg => sel.scope === 'org'
        || (sel.scope === 'site' && tg.site_id === sel.id)
        || (sel.scope === 'area' && tg.area_id === sel.id)
        || (sel.scope === 'gateway' && tg.gateway_id === sel.id)).length;

    return (
        <Section title={t('forecast.settings_by_level')} description={t('forecast.settings_intro')}>
            <div className="grid rounded-lg border bg-card lg:grid-cols-[18rem_minmax(0,1fr)]">
                <nav aria-label={t('forecast.levels')} className="border-b p-2 lg:border-b-0 lg:border-r">
                    <ul className="max-h-72 overflow-y-auto lg:max-h-[28rem]">
                        {levels.map(l => {
                            const key = `${l.scope}:${l.id}`;
                            const active = l === sel;
                            return (
                                <li key={key}>
                                    <button type="button" onClick={() => select(key)} aria-current={active ? 'true' : undefined}
                                        className={cn('flex w-full min-w-0 items-center gap-2 rounded-sm py-1.5 pr-2 text-left text-sm transition-colors max-lg:py-2.5',
                                            active ? 'bg-accent font-medium' : 'text-muted-foreground hover:bg-muted/60 hover:text-foreground')}
                                        style={{ paddingLeft: `${0.5 + l.depth}rem` }}>
                                        <span className="truncate">{l.name}</span>
                                        {own.has(key) && <span className="ml-auto shrink-0 text-xs font-normal text-muted-foreground">{t('forecast.level_custom')}</span>}
                                    </button>
                                </li>
                            );
                        })}
                    </ul>
                </nav>
                <div ref={formRef} className="min-w-0 scroll-mt-4 space-y-5 p-4">
                    <div>
                        <h3 className="text-base font-semibold">{sel.name}</h3>
                        <p className="text-sm text-muted-foreground">
                            {t(`forecast.level_${sel.scope}`)}, {t('forecast.applies_to', { count: applies })}
                            {sel.path.length > 0 && <>. {t('forecast.inherits_from', { path: sel.path[sel.path.length - 1] })}</>}
                        </p>
                    </div>
                    {!isAdmin() && <p className="text-sm text-muted-foreground">{t('forecast.readonly')}</p>}
                    {profile
                        ? <ForecastProfileForm key={`${sel.scope}:${sel.id}:${JSON.stringify(profile.settings)}`}
                            scope={sel.scope} scopeId={sel.id} profile={profile} canEdit={isAdmin()} />
                        : <PageSkeleton variant="form" rows={2} />}
                </div>
            </div>
        </Section>
    );
}
