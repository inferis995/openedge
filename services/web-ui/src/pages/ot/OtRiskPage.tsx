import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, Flame, History, Plus } from 'lucide-react';
import { riskApi, type HeatCell, type Risk, type Scales } from '@/api/otIdsRisk';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { RiskDialog } from '@/components/ot/RiskDialog';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import { bandTone, HEAT_CLASS, level4 } from '@/lib/otIdsRisk';
import { cn } from '@/lib/utils';

/**
 * Sicurezza OT › Analisi del rischio (IEC 62443-3-2): the register of the
 * zones' and conduits' risks, the heat map with the SL-T each zone's risks
 * call for, the trend over the reviews.
 */
export default function OtRiskPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const [editing, setEditing] = useState<Risk | 'new' | null>(null);
    const [q, setQ] = useState('');
    const list = useQuery({ queryKey: ['otrisk', 'list', org], queryFn: () => riskApi.list(org as number), enabled: !!org });
    const scales = useQuery({ queryKey: ['otrisk', 'scales', org], queryFn: () => riskApi.settings(org as number), enabled: !!org });
    const threats = useQuery({ queryKey: ['otrisk', 'threats', org], queryFn: () => riskApi.threats(org as number), enabled: !!org });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['otrisk'] });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const sum = list.data?.summary;
    const sc = scales.data;
    const rows = (list.data?.risks ?? []).filter((r) => !q || `${r.number} ${r.title} ${r.zone_name} ${r.conduit_name}`.toLowerCase().includes(q.toLowerCase()));
    const getReport = async (format: 'pdf' | 'xlsx', l: string) => {
        try { download(await riskApi.report(org, l, format), `ot-risk-${l}.${format}`); } catch (e) { showApiError(e, t('otrisk.report_failed')); }
    };
    return (
        <div className="space-y-4">
            <PageHeader title={t('otrisk.title')} icon={Flame} description={t('otrisk.help')} secondaryActions={<>
                <OrgPicker />
                <DropdownMenu>
                    <DropdownMenuTrigger asChild><Button variant="outline" size="sm"><Download className="mr-1 size-4" aria-hidden />{t('otrisk.report')}</Button></DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                        <DropdownMenuItem onClick={() => void getReport('pdf', lang)}>PDF</DropdownMenuItem>
                        <DropdownMenuItem onClick={() => void getReport('xlsx', lang)}>Excel</DropdownMenuItem>
                        <DropdownMenuItem onClick={() => void getReport('pdf', lang === 'it' ? 'en' : 'it')}>PDF ({lang === 'it' ? 'English' : 'italiano'})</DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
                {writer && <Button size="sm" onClick={() => setEditing('new')}><Plus className="mr-1 size-4" aria-hidden />{t('otrisk.new')}</Button>}
            </>} />
            <KpiGrid>
                <KpiTile label={t('otrisk.kpi.risks')} value={sum?.risks ?? '—'} />
                <KpiTile label={t('otrisk.kpi.high')} value={sum ? (sum.inherent_bands.high ?? 0) + (sum.inherent_bands.critical ?? 0) : '—'} help={t('otrisk.kpi.high_help')} />
                <KpiTile label={t('otrisk.kpi.above')} value={sum?.above_tolerable ?? '—'} tone={sum?.above_tolerable ? 'warning' : 'good'} help={t('otrisk.kpi.above_help', { n: sc?.tolerable ?? '' })} />
                <KpiTile label={t('otrisk.kpi.decision')} value={sum?.needs_decision ?? '—'} tone={sum?.needs_decision ? 'critical' : undefined} help={t('otrisk.kpi.decision_help')} />
                <KpiTile label={t('otrisk.kpi.accepted')} value={sum?.accepted ?? '—'} />
            </KpiGrid>
            <Tabs defaultValue="register">
                <TabsList>
                    <TabsTrigger value="register">{t('otrisk.tab.register')}</TabsTrigger>
                    <TabsTrigger value="heatmap">{t('otrisk.tab.heatmap')}</TabsTrigger>
                    <TabsTrigger value="trend">{t('otrisk.tab.trend')}</TabsTrigger>
                </TabsList>
                <TabsContent value="register" className="space-y-3">
                    <Input className="h-8 w-64" placeholder={t('otrisk.search')} aria-label={t('otrisk.search')} value={q} onChange={(e) => setQ(e.target.value)} />
                    <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                        {rows.length === 0 ? <EmptyState icon={Flame} title={t('otrisk.empty')} description={t('otrisk.empty_help')}
                            action={writer ? <Button size="sm" onClick={() => setEditing('new')}>{t('otrisk.new')}</Button> : undefined} /> : (
                            <div className="overflow-x-auto rounded-md border"><Table>
                                <TableHeader><TableRow><TableHead>N.</TableHead><TableHead>{t('otrisk.where')}</TableHead><TableHead>{t('otrisk.title_label')}</TableHead>
                                    <TableHead className="text-center">P × I</TableHead><TableHead>{t('otrisk.inherent')}</TableHead><TableHead>{t('otrisk.residual')}</TableHead>
                                    <TableHead>{t('otrisk.treatment')}</TableHead><TableHead>{t('otrisk.state')}</TableHead></TableRow></TableHeader>
                                <TableBody>{rows.map((r) => (
                                    <TableRow key={r.id} className="cursor-pointer" onClick={() => setEditing(r)}>
                                        <TableCell className="font-mono text-xs">{r.number}</TableCell>
                                        <TableCell className="text-xs">{r.zone_name || r.conduit_name}{r.conduit_id && <span className="ml-1 text-muted-foreground">({t('otrisk.conduit')})</span>}</TableCell>
                                        <TableCell className="max-w-md text-sm">{r.title}{r.threat_key && <span className="ml-1 text-xs text-muted-foreground">{r.threat_key}</span>}</TableCell>
                                        <TableCell className="text-center tabular-nums text-xs">{r.likelihood} × {r.result.impact}</TableCell>
                                        <TableCell><StatusBadge tone={bandTone(sc ? level4(sc, r.result.inherent) : r.result.inherent_band)}>{r.result.inherent}</StatusBadge></TableCell>
                                        <TableCell><StatusBadge tone={bandTone(sc ? level4(sc, r.result.residual) : r.result.residual_band)}>{r.result.residual}</StatusBadge></TableCell>
                                        <TableCell className="text-xs">{r.treatment ? t(`otrisk.tr.${r.treatment}`) : '—'}{r.actions.length > 0 && <span className="ml-1 text-muted-foreground">· {t('otrisk.n_actions', { count: r.actions.length })}</span>}</TableCell>
                                        <TableCell>{r.acceptance_valid ? <StatusBadge tone="good">{t('otrisk.st.accepted')}</StatusBadge>
                                            : r.status === 'accepted' ? <StatusBadge tone="warning">{t('otrisk.st.lapsed')}</StatusBadge>
                                                : r.needs_decision ? <StatusBadge tone="critical">{t('otrisk.st.decide')}</StatusBadge>
                                                    : <StatusBadge tone="neutral">{t('otrisk.st.assessed')}</StatusBadge>}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table></div>
                        )}
                    </QueryState>
                </TabsContent>
                <TabsContent value="heatmap">{sc && <HeatMapTab org={org} scales={sc} writer={writer} lang={lang} />}</TabsContent>
                <TabsContent value="trend"><TrendTab org={org} writer={writer} /></TabsContent>
            </Tabs>
            {editing && sc && (
                <RiskDialog org={org} risk={editing === 'new' ? null : editing} scales={sc} threats={threats.data ?? []} writer={writer}
                    onClose={() => setEditing(null)} onSaved={(r) => { refresh(); setEditing(r); }} />
            )}
        </div>
    );
}

function Grid({ cells, scales, title }: { cells: HeatCell[][]; scales: Scales; title: string }) {
    const { t } = useTranslation();
    return (
        <figure className="space-y-1">
            <figcaption className="text-sm font-medium">{title}</figcaption>
            <div className="flex">
                <div className="mr-1 flex w-4 items-center justify-center text-[11px] text-muted-foreground [writing-mode:vertical-rl] rotate-180">{t('otrisk.likelihood')}</div>
                <div role="table" aria-label={title} className="grid grid-cols-5 gap-1">
                    {cells.flat().map((c) => (
                        <div role="cell" key={`${c.likelihood}-${c.impact}`} title={`P${c.likelihood} × I${c.impact} = ${c.score}${c.risks.length ? ': ' + c.risks.join(', ') : ''}`}
                            className={cn('flex size-14 flex-col items-center justify-center rounded text-xs sm:size-16', HEAT_CLASS[level4(scales, c.score)])}>
                            <span className="text-base font-semibold tabular-nums">{c.count || ''}</span>
                            <span className="text-[10px] opacity-70">{c.likelihood}×{c.impact}</span>
                        </div>
                    ))}
                </div>
            </div>
            <div className="pl-5 text-center text-[11px] text-muted-foreground">{t('otrisk.impact')}</div>
        </figure>
    );
}

function HeatMapTab({ org, scales, writer, lang }: { org: number; scales: Scales; writer: boolean; lang: string }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const hm = useQuery({ queryKey: ['otrisk', 'heat', org], queryFn: () => riskApi.heatmap(org) });
    const sl = useQuery({ queryKey: ['otrisk', 'sl', org, lang], queryFn: () => riskApi.sl(org, lang) });
    const apply = useMutation({
        mutationFn: (zone: number) => riskApi.applySL(org, zone),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['otrisk'] }); void qc.invalidateQueries({ queryKey: ['ota'] }); showApiSuccess(t('otrisk.sl_applied')); },
        onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    return (
        <div className="space-y-6">
            <QueryState isLoading={hm.isLoading} error={hm.error} onRetry={() => void hm.refetch()}>
                {hm.data && <div className="flex flex-wrap gap-8">
                    <Grid cells={hm.data.inherent} scales={scales} title={t('otrisk.inherent')} />
                    <Grid cells={hm.data.residual} scales={scales} title={t('otrisk.residual')} />
                </div>}
            </QueryState>
            <section className="space-y-2">
                <h2 className="text-base font-semibold">{t('otrisk.sl_title')}</h2>
                <p className="text-sm text-muted-foreground">{t('otrisk.sl_help')}</p>
                <div className="overflow-x-auto rounded-md border"><Table>
                    <TableHeader><TableRow><TableHead>{t('otrisk.zone')}</TableHead><TableHead className="text-center">{t('otrisk.sl_current')}</TableHead>
                        <TableHead className="text-center">{t('otrisk.sl_suggested')}</TableHead><TableHead>{t('otrisk.sl_driver')}</TableHead><TableHead /></TableRow></TableHeader>
                    <TableBody>{(sl.data ?? []).map((z) => (
                        <TableRow key={z.zone_id}>
                            <TableCell className="text-sm">{z.zone_name}</TableCell>
                            <TableCell className="text-center tabular-nums">{z.current}</TableCell>
                            <TableCell className="text-center">{z.risks ? <StatusBadge tone={z.status === 'raise' ? 'critical' : z.status === 'above' ? 'info' : 'good'}>{z.suggested}</StatusBadge> : '—'}</TableCell>
                            <TableCell className="text-xs">{z.risks ? <>
                                <div>{z.driver}</div>
                                <details><summary className="cursor-pointer text-muted-foreground">{t(`otrisk.sl_status.${z.status}`)}</summary>
                                    <ul className="list-disc pl-4">{z.explanation.map((x) => <li key={x}>{x}</li>)}</ul></details>
                            </> : <span className="text-muted-foreground">{t('otrisk.sl_status.no_risks')}</span>}</TableCell>
                            <TableCell>{writer && z.risks > 0 && z.suggested !== z.current &&
                                <Button size="sm" variant="outline" onClick={() => apply.mutate(z.zone_id)} disabled={apply.isPending}>{t('otrisk.sl_apply', { sl: z.suggested })}</Button>}</TableCell>
                        </TableRow>
                    ))}</TableBody>
                </Table></div>
            </section>
        </div>
    );
}

function TrendTab({ org, writer }: { org: number; writer: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [title, setTitle] = useState('');
    const data = useQuery({ queryKey: ['otrisk', 'reviews', org], queryFn: () => riskApi.reviews(org) });
    const create = useMutation({
        mutationFn: () => riskApi.createReview(org, title),
        onSuccess: () => { setTitle(''); void qc.invalidateQueries({ queryKey: ['otrisk'] }); showApiSuccess(t('otrisk.review_made')); },
        onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    const points = [...(data.data?.reviews ?? []).map((r) => ({ key: String(r.id), label: r.title, date: r.created_at, s: r.summary })),
        ...(data.data ? [{ key: 'now', label: t('otrisk.now'), date: '', s: data.data.current }] : [])];
    const max = Math.max(1, ...points.map((p) => p.s.inherent_total));
    return (
        <div className="space-y-4">
            <p className="text-sm text-muted-foreground">{t('otrisk.trend_help')}</p>
            {writer && (
                <form className="flex flex-wrap gap-2" onSubmit={(e) => { e.preventDefault(); create.mutate(); }}>
                    <Input className="h-8 w-64" placeholder={t('otrisk.review_title')} aria-label={t('otrisk.review_title')} value={title} onChange={(e) => setTitle(e.target.value)} />
                    <Button size="sm" type="submit" disabled={create.isPending}><History className="mr-1 size-4" aria-hidden />{t('otrisk.make_review')}</Button>
                </form>
            )}
            <QueryState isLoading={data.isLoading} error={data.error} onRetry={() => void data.refetch()}>
                <div className="space-y-2">{points.map((p) => (
                    <div key={p.key} className="grid grid-cols-[10rem_1fr_auto] items-center gap-2 text-xs">
                        <div className="truncate" title={p.label}>{p.label}{p.date && <div className="text-muted-foreground">{new Date(p.date).toLocaleDateString(i18n.language)}</div>}</div>
                        <div className="space-y-0.5" aria-hidden>
                            <div className="h-2 rounded bg-orange-300 dark:bg-orange-700" style={{ width: `${(100 * p.s.inherent_total) / max}%` }} />
                            <div className="h-2 rounded bg-emerald-400 dark:bg-emerald-700" style={{ width: `${(100 * p.s.residual_total) / max}%` }} />
                        </div>
                        <div className="tabular-nums">{t('otrisk.trend_row', { risks: p.s.risks, inherent: p.s.inherent_total, residual: p.s.residual_total, above: p.s.above_tolerable })}</div>
                    </div>
                ))}</div>
                <p className="text-xs text-muted-foreground"><span className="mr-1 inline-block size-2 rounded bg-orange-300" />{t('otrisk.inherent_total')}
                    <span className="mx-1 ml-3 inline-block size-2 rounded bg-emerald-400" />{t('otrisk.residual_total')}</p>
            </QueryState>
        </div>
    );
}
