import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import { ClipboardCheck, ListChecks, Plus, ShieldCheck, Trash2 } from 'lucide-react';
import { assessmentApi, type CreateInput, type EntityType } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { OrgPicker, StatusPill } from '@/components/assessment/common';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { chartBase, useChartTheme } from '@/hooks/useChartTheme';
import { complianceTone, fmtPct, tx } from '@/lib/assessment';
import { InventoryZonePicker } from '@/components/ot/common';
import { showApiError } from '@/lib/api-error-handler';

interface ZoneDraft { name: string; sl_target: number; description: string; zone_ref?: number }

function NewAssessment({ org, onClose }: { org: number; onClose: (id?: number) => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const fws = useQuery({ queryKey: ['asm-frameworks', org], queryFn: () => assessmentApi.frameworks(org) });
    const [title, setTitle] = useState('');
    const [picked, setPicked] = useState<string[]>(['quickcheck']);
    const [lang, setLang] = useState<'it' | 'en'>(i18n.language.startsWith('en') ? 'en' : 'it');
    const [zones, setZones] = useState<ZoneDraft[]>([{ name: t('asm.zone_default'), sl_target: 2, description: '' }]);
    const [scope, setScope] = useState('');
    const [lines, setLines] = useState('');
    // A catalog whose questions depend on the entity type (ACN baseline): the
    // organization's own is proposed, important when its NIS2 profile has none.
    const me = useQuery({ queryKey: ['asm-me', org], queryFn: () => assessmentApi.me(org), staleTime: 30_000 });
    const [entityPicked, setEntityPicked] = useState<EntityType | null>(null);
    const entity: EntityType = entityPicked ?? (me.data?.entity_type || 'important');
    const entityScoped = (fws.data ?? []).find((f) => f.by_entity && picked.includes(f.key));
    const zoneScoped = (fws.data ?? []).some((f) => f.zone_scoped && picked.includes(f.key));
    const save = useMutation({
        mutationFn: () => {
            const body: CreateInput = {
                title, frameworks: picked, language: lang,
                scope: { description: scope.trim(), lines: lines.split(',').map((l) => l.trim()).filter(Boolean) },
            };
            if (entityScoped) body.entity_type = entity;
            if (zoneScoped) body.zones = zones.filter((z) => z.name.trim()).map((z) => ({ ...z, name: z.name.trim() }));
            return assessmentApi.create(org, body);
        },
        onSuccess: (a) => { void qc.invalidateQueries({ queryKey: ['asm-list'] }); onClose(a.id); },
        onError: (e) => showApiError(e, t('asm.create_failed')),
    });
    const toggle = (k: string) => setPicked((p) => (p.includes(k) ? p.filter((x) => x !== k) : [...p, k]));
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('asm.new')}</DialogTitle>
                    <DialogDescription>{t('asm.new_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4">
                    <div className="grid gap-1"><Label htmlFor="asm-title">{t('asm.title_field')}</Label>
                        <Input id="asm-title" value={title} onChange={(e) => setTitle(e.target.value)} placeholder={t('asm.title_placeholder')} autoFocus /></div>
                    <fieldset className="space-y-2">
                        <legend className="text-sm font-medium">{t('asm.frameworks')}</legend>
                        {(fws.data ?? []).map((f) => (
                            <label key={f.key} className="flex cursor-pointer items-start gap-3 rounded-md border p-3 hover:bg-muted/50">
                                <input type="checkbox" className="mt-1" checked={picked.includes(f.key)} onChange={() => toggle(f.key)} />
                                <span className="min-w-0">
                                    <span className="block text-sm font-medium">{tx(f.name, i18n.language)}</span>
                                    <span className="block text-xs text-muted-foreground">{tx(f.description, i18n.language)}</span>
                                    <span className="block text-xs text-muted-foreground">
                                        {t('asm.fw_meta', { version: f.version, count: f.questions })}{f.custom ? ` · ${t('asm.fw_custom', { count: f.custom })}` : ''}
                                    </span>
                                </span>
                            </label>
                        ))}
                    </fieldset>
                    {entityScoped?.by_entity && (
                        <div className="grid gap-1"><Label htmlFor="asm-entity">{t('asm.entity.label')}</Label>
                            <select id="asm-entity" className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={entity}
                                onChange={(e) => setEntityPicked(e.target.value as EntityType)}>
                                {(['important', 'essential'] as const).map((k) => (
                                    <option key={k} value={k}>{t(`asm.entity.${k}`)} — {t('asm.entity.requirements', { count: entityScoped.by_entity?.[k] ?? 0 })}</option>
                                ))}
                            </select>
                            <p className="text-xs text-muted-foreground">{t(me.data?.entity_type ? 'asm.entity.from_profile' : 'asm.entity.not_recorded')}</p>
                        </div>
                    )}
                    {zoneScoped && (
                        <fieldset className="space-y-2">
                            <legend className="text-sm font-medium">{t('asm.zones')}</legend>
                            <p className="text-xs text-muted-foreground">{t('asm.zones_help')}</p>
                            {zones.map((z, i) => (
                                <div key={i} className="grid grid-cols-[1fr_7rem_auto] items-end gap-2">
                                    <div className="grid gap-1"><Label htmlFor={`z-n-${i}`} className="text-xs">{t('asm.zone_name')}</Label>
                                        <Input id={`z-n-${i}`} value={z.name} onChange={(e) => setZones((zs) => zs.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))} /></div>
                                    <div className="grid gap-1"><Label htmlFor={`z-s-${i}`} className="text-xs">SL-T</Label>
                                        <select id={`z-s-${i}`} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={z.sl_target}
                                            onChange={(e) => setZones((zs) => zs.map((x, j) => (j === i ? { ...x, sl_target: Number(e.target.value) } : x)))}>
                                            {[1, 2, 3, 4].map((s) => <option key={s} value={s}>SL {s}</option>)}
                                        </select></div>
                                    <Button type="button" variant="ghost" size="icon" aria-label={t('asm.zone_remove')} disabled={zones.length < 2}
                                        onClick={() => setZones((zs) => zs.filter((_, j) => j !== i))}><Trash2 className="size-4" aria-hidden /></Button>
                                </div>
                            ))}
                            <InventoryZonePicker org={org} taken={zones.flatMap((z) => (z.zone_ref ? [z.zone_ref] : []))}
                                onPick={(z) => setZones((zs) => [...zs.filter((x) => x.name.trim() && x.name !== t('asm.zone_default')), z])} />
                            <Button type="button" variant="outline" size="sm" onClick={() => setZones((zs) => [...zs, { name: '', sl_target: 2, description: '' }])}>
                                <Plus className="mr-1 size-4" aria-hidden />{t('asm.zone_add')}</Button>
                        </fieldset>
                    )}
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid gap-1"><Label htmlFor="asm-lines">{t('asm.lines')}</Label>
                            <Input id="asm-lines" value={lines} onChange={(e) => setLines(e.target.value)} placeholder={t('asm.lines_placeholder')} /></div>
                        <div className="grid gap-1"><Label htmlFor="asm-lang">{t('asm.language')}</Label>
                            <select id="asm-lang" className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={lang} onChange={(e) => setLang(e.target.value as 'it' | 'en')}>
                                <option value="it">Italiano</option><option value="en">English</option>
                            </select></div>
                    </div>
                    <div className="grid gap-1"><Label htmlFor="asm-scope">{t('asm.scope')}</Label>
                        <Textarea id="asm-scope" rows={2} value={scope} onChange={(e) => setScope(e.target.value)} placeholder={t('asm.scope_placeholder')} /></div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onClose()}>{t('common.cancel')}</Button>
                    <Button disabled={!title.trim() || picked.length === 0 || save.isPending} onClick={() => save.mutate()}>{t('asm.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** Assessments: per customer at a glance, the trend, the list; a new one. */
export default function AssessmentsPage() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const theme = useChartTheme();
    const { org, isGlobal, writer, orgs } = useAssessmentOrg();
    const [creating, setCreating] = useState(false);
    const [onlyOpen, setOnlyOpen] = useState(false);
    const list = useQuery({ queryKey: ['asm-list', org, onlyOpen], queryFn: () => assessmentApi.list(org as number, onlyOpen ? 'in_progress,review' : undefined), enabled: !!org });
    const all = isGlobal || orgs.length > 1;
    const dash = useQuery({ queryKey: ['asm-dash', org, all], queryFn: () => assessmentApi.dashboard(org, all), enabled: !!org || isGlobal });
    const lang = i18n.language;
    const mine = useMemo(() => (dash.data ?? []).find((o) => o.org_id === org), [dash.data, org]);
    if (!org && !isGlobal) return <p className="p-6 text-muted-foreground">{t('asm.no_org')}</p>;
    const trendOption = (() => {
        const base = chartBase(theme);
        const series = (dash.data ?? []).filter((o) => o.trend.length > 0).slice(0, 8).map((o, i) => ({
            name: o.name, type: 'line', showSymbol: true, data: o.trend.map((p) => [p.at, p.compliance]),
            itemStyle: { color: theme.series[i % theme.series.length] },
        }));
        return {
            ...base, tooltip: { ...base.tooltip, trigger: 'axis' }, legend: { ...base.legend, bottom: 0, type: 'scroll' },
            grid: { left: 44, right: 16, top: 16, bottom: 48 },
            xAxis: { type: 'time', axisLabel: { color: theme.muted } },
            yAxis: { type: 'value', min: 0, max: 100, name: '%', axisLabel: { color: theme.muted }, splitLine: { lineStyle: { color: theme.grid } } },
            series,
        };
    })();
    const hasTrend = (dash.data ?? []).some((o) => o.trend.length > 0);
    return (
        <div className="space-y-6">
            <PageHeader title={t('asm.title')} icon={ShieldCheck} description={t('asm.help')}
                secondaryActions={<>
                    <OrgPicker />
                    <Button asChild size="sm" variant="outline" className="gap-1"><Link to="/assessments/actions"><ListChecks className="size-4" aria-hidden />{t('asm.nav.actions')}</Link></Button>
                </>}
                actions={writer && org ? <Button size="sm" onClick={() => setCreating(true)}><Plus className="mr-1 size-4" aria-hidden />{t('asm.new')}</Button> : undefined} />
            {mine && (
                <KpiGrid>
                    <KpiTile label={t('asm.kpi.assessments')} value={String(mine.assessments)} period={t('asm.kpi.in_progress', { count: mine.in_progress })} />
                    <KpiTile label={t('asm.kpi.compliance')} value={fmtPct(mine.latest?.summary.compliance, lang)} unit="%" tone={complianceTone(mine.latest?.summary.compliance)}
                        period={mine.latest?.number} help={t('asm.kpi.compliance_help')} />
                    <KpiTile label={t('asm.kpi.maturity')} value={fmtPct(mine.latest?.summary.maturity, lang)} unit="/ 5" period={mine.latest?.number} />
                    <KpiTile label={t('asm.kpi.open_gaps')} value={String(mine.open_gaps)} period={mine.latest?.number} />
                    <KpiTile label={t('asm.kpi.high_gaps')} value={String(mine.high_gaps)} tone={mine.high_gaps ? 'critical' : undefined} period={mine.latest?.number} />
                    <KpiTile label={t('asm.kpi.open_actions')} value={String(mine.open_actions)} tone={mine.overdue_actions ? 'warning' : undefined}
                        period={t('asm.kpi.overdue', { count: mine.overdue_actions })} />
                </KpiGrid>
            )}
            {all && (dash.data ?? []).length > 0 && (
                <Section title={t('asm.by_customer')} description={t('asm.by_customer_help')}>
                    <div className="grid gap-4 xl:grid-cols-[3fr_2fr]">
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('asm.customer')}</TableHead><TableHead className="text-right">{t('asm.kpi.assessments')}</TableHead>
                                    <TableHead>{t('asm.latest')}</TableHead><TableHead className="text-right">{t('asm.kpi.compliance')}</TableHead>
                                    <TableHead className="text-right">{t('asm.kpi.open_gaps')}</TableHead><TableHead className="text-right">{t('asm.kpi.open_actions')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>{(dash.data ?? []).map((o) => (
                                    <TableRow key={o.org_id}>
                                        <TableCell className="font-medium">{o.name}</TableCell>
                                        <TableCell className="text-right tabular-nums">{o.assessments}</TableCell>
                                        <TableCell>{o.latest ? <span className="flex items-center gap-2"><span className="whitespace-nowrap font-mono text-xs">{o.latest.number}</span><StatusPill status={o.latest.status} /></span> : '—'}</TableCell>
                                        <TableCell className="text-right tabular-nums">{fmtPct(o.latest?.summary.compliance, lang)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{o.open_gaps}{o.high_gaps ? <span className="ml-1 text-status-critical">({o.high_gaps})</span> : null}</TableCell>
                                        <TableCell className="text-right tabular-nums">{o.open_actions}{o.overdue_actions ? <span className="ml-1 text-status-warning">({o.overdue_actions})</span> : null}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                        {hasTrend ? <ReactECharts style={{ height: 280 }} option={trendOption} notMerge aria-label={t('asm.trend')} />
                            : <EmptyState icon={ClipboardCheck} title={t('asm.trend_empty')} className="rounded-md border" />}
                    </div>
                </Section>
            )}
            {!all && hasTrend && (
                <Section title={t('asm.trend')} description={t('asm.trend_help')}>
                    <ReactECharts style={{ height: 240 }} option={trendOption} notMerge aria-label={t('asm.trend')} />
                </Section>
            )}
            {org ? (
                <Section title={t('asm.list')} actions={<label className="flex min-h-9 items-center gap-2 text-sm">
                    <input type="checkbox" checked={onlyOpen} onChange={(e) => setOnlyOpen(e.target.checked)} />{t('asm.only_open')}</label>}>
                    <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} errorTitle={t('asm.load_failed')}>
                        {(list.data ?? []).length === 0 ? (
                            <EmptyState icon={ShieldCheck} title={t('asm.empty')} description={writer ? t('asm.empty_help') : undefined}
                                action={writer ? <Button size="sm" onClick={() => setCreating(true)}><Plus className="mr-1 size-4" aria-hidden />{t('asm.new')}</Button> : undefined} />
                        ) : (
                            <div className="overflow-x-auto rounded-md border">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('asm.number')}</TableHead><TableHead>{t('asm.title_field')}</TableHead><TableHead>{t('asm.status_label')}</TableHead>
                                        <TableHead className="hidden md:table-cell">{t('asm.frameworks')}</TableHead>
                                        <TableHead className="text-right">{t('asm.progress')}</TableHead>
                                        <TableHead className="text-right">{t('asm.kpi.compliance')}</TableHead>
                                        <TableHead className="hidden text-right sm:table-cell">{t('asm.kpi.open_gaps')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>{(list.data ?? []).map((a) => (
                                        <TableRow key={a.id} className="cursor-pointer" onClick={() => navigate(`/assessments/${a.id}`)}>
                                            <TableCell className="font-mono text-xs"><Link to={`/assessments/${a.id}`} onClick={(e) => e.stopPropagation()} className="hover:underline">{a.number}</Link></TableCell>
                                            <TableCell className="max-w-72 truncate">{a.title}</TableCell>
                                            <TableCell><StatusPill status={a.status} /></TableCell>
                                            <TableCell className="hidden max-w-60 truncate text-xs text-muted-foreground md:table-cell">{a.frameworks.map((f) => f.key).join(', ')}</TableCell>
                                            <TableCell className="text-right tabular-nums">{a.summary.applicable ? `${Math.round(a.summary.coverage)}%` : '—'}</TableCell>
                                            <TableCell className="text-right tabular-nums">{fmtPct(a.summary.compliance, lang)}</TableCell>
                                            <TableCell className="hidden text-right tabular-nums sm:table-cell">{a.summary.gaps}</TableCell>
                                        </TableRow>
                                    ))}</TableBody>
                                </Table>
                            </div>
                        )}
                    </QueryState>
                </Section>
            ) : <p className="text-sm text-muted-foreground">{t('asm.pick_org')}</p>}
            {creating && org && <NewAssessment org={org} onClose={(id) => { setCreating(false); if (id) navigate(`/assessments/${id}`); }} />}
        </div>
    );
}
