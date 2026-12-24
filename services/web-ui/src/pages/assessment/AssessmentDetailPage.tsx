import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import {
    ClipboardList, Copy, Download, FileText, Fingerprint, ListChecks, Lock, MessageSquareText, Paperclip, Play, RotateCcw, Send, ShieldCheck, Trash2,
} from 'lucide-react';
import { assessmentApi, type Assessment, type GapRow, type Horizon } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { ScoreNote, SLRadar, StatusPill } from '@/components/assessment/common';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { domainChart, download } from '@/lib/assessmentUi';
import { useChartTheme } from '@/hooks/useChartTheme';
import { complianceTone, fileName, fmtPct, tx } from '@/lib/assessment';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';

const HORIZONS: Horizon[] = ['quick_win', '3_months', '12_months'];

function SignOff({ org, a, onClose }: { org: number; a: Assessment; onClose: (done: boolean) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [note, setNote] = useState('');
    const freeze = useMutation({
        mutationFn: () => assessmentApi.freeze(org, a.id, note),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['asm'] });
            void qc.invalidateQueries({ queryKey: ['asm-list'] });
            showApiSuccess(t('asm.frozen_done'));
            onClose(true);
        },
        onError: (e) => showApiError(e, t('asm.freeze_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose(false)}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('asm.signoff')}</DialogTitle>
                    <DialogDescription>{t('asm.signoff_help')}</DialogDescription>
                </DialogHeader>
                <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
                    <li>{t('asm.signoff_point1', { answered: a.summary.answered, total: a.summary.applicable })}</li>
                    {a.summary.unanswered > 0 && <li className="text-status-warning">{t('asm.signoff_unanswered', { count: a.summary.unanswered })}</li>}
                    <li>{t('asm.signoff_point2')}</li>
                    <li>{t('asm.signoff_point3')}</li>
                </ul>
                <div className="grid gap-1"><Label htmlFor="so-note">{t('asm.signoff_note')}</Label>
                    <Textarea id="so-note" rows={3} value={note} onChange={(e) => setNote(e.target.value)} /></div>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onClose(false)}>{t('common.cancel')}</Button>
                    <Button onClick={() => freeze.mutate()} disabled={freeze.isPending}><Lock className="mr-1 size-4" aria-hidden />{t('asm.signoff_confirm')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function GapsTab({ org, a, writer }: { org: number; a: Assessment; writer: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const lang = i18n.language;
    const gaps = useQuery({ queryKey: ['asm', 'gaps', org, a.id], queryFn: () => assessmentApi.gaps(org, a.id) });
    const [picked, setPicked] = useState<string[]>([]);
    const make = useMutation({
        mutationFn: (keys: string[]) => assessmentApi.actionsFromGaps(org, a.id, { keys }),
        onSuccess: (r) => { showApiSuccess(t('asm.actions_made', { count: r.length })); setPicked([]); void qc.invalidateQueries({ queryKey: ['asm'] }); },
        onError: (e) => showApiError(e, t('asm.actions_failed')),
    });
    const rows: GapRow[] = gaps.data?.gaps ?? [];
    const free = rows.filter((g) => !g.action).map((g) => g.key);
    return (
        <QueryState isLoading={gaps.isLoading} error={gaps.error} onRetry={() => void gaps.refetch()}>
            <div className="space-y-5">
                <Section title={t('asm.roadmap')} description={t('asm.roadmap_help')}>
                    <div className="grid gap-3 sm:grid-cols-3">
                        {HORIZONS.map((h) => {
                            const r = gaps.data?.roadmap.find((x) => x.key === h);
                            return (
                                <div key={h} className="rounded-lg border bg-card p-3">
                                    <div className="text-xs font-medium text-muted-foreground">{t(`asm.horizon.${h}`)}</div>
                                    <div className="mt-1 text-2xl font-semibold tabular-nums">{r?.gaps ?? 0}</div>
                                    <div className="text-xs text-muted-foreground">{t('asm.effort_days', { days: fmtPct(r?.effort_days ?? 0, lang) })} · {t('asm.risk_sum', { risk: fmtPct(r?.risk ?? 0, lang) })}</div>
                                </div>
                            );
                        })}
                    </div>
                </Section>
                <Section title={t('asm.gaps')} description={t('asm.gaps_help')}
                    actions={writer && free.length > 0 ? <>
                        <Button size="sm" variant="outline" disabled={picked.length === 0 || make.isPending} onClick={() => make.mutate(picked)}>
                            <ListChecks className="mr-1 size-4" aria-hidden />{t('asm.actions_selected', { count: picked.length })}</Button>
                        <Button size="sm" disabled={make.isPending} onClick={() => make.mutate(free)}>{t('asm.actions_all', { count: free.length })}</Button>
                    </> : undefined}>
                    {rows.length === 0 ? <EmptyState icon={ShieldCheck} title={t('asm.no_gaps')} className="rounded-md border" /> : (
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader><TableRow>
                                    {writer && <TableHead className="w-8"><span className="sr-only">{t('asm.select')}</span></TableHead>}
                                    <TableHead>#</TableHead><TableHead>{t('asm.question')}</TableHead><TableHead>{t('asm.answer')}</TableHead>
                                    <TableHead className="text-right">{t('asm.risk')}</TableHead><TableHead className="hidden lg:table-cell">{t('asm.remediation')}</TableHead>
                                    <TableHead>{t('asm.horizon_label')}</TableHead><TableHead>{t('asm.action')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>{rows.map((g, i) => (
                                    <TableRow key={g.key}>
                                        {writer && <TableCell>{!g.action && <input type="checkbox" aria-label={t('asm.select_gap', { id: g.question_id })} checked={picked.includes(g.key)}
                                            onChange={(e) => setPicked((p) => (e.target.checked ? [...p, g.key] : p.filter((x) => x !== g.key)))} />}</TableCell>}
                                        <TableCell className="tabular-nums">{i + 1}</TableCell>
                                        <TableCell className="min-w-64">
                                            <div className="font-mono text-xs text-muted-foreground">{g.question_id}{g.zone ? ` · ${g.zone}` : ''}</div>
                                            <div className="text-sm">{tx(g.text, lang)}</div>
                                        </TableCell>
                                        <TableCell className="whitespace-nowrap text-sm">{t(`asm.value.${g.value || 'none'}`)}{g.maturity != null ? ` · M${g.maturity}` : ''}</TableCell>
                                        <TableCell className="text-right"><StatusBadge tone={g.level === 'high' ? 'critical' : g.level === 'medium' ? 'warning' : 'neutral'}>{fmtPct(g.risk, lang)}</StatusBadge></TableCell>
                                        <TableCell className="hidden max-w-md text-sm text-muted-foreground lg:table-cell">{tx(g.remediation, lang)}</TableCell>
                                        <TableCell className="whitespace-nowrap text-xs">{t(`asm.horizon.${g.horizon}`)}<div className="text-muted-foreground">{t('asm.effort_days', { days: fmtPct(g.effort_days, lang) })}</div></TableCell>
                                        <TableCell className="whitespace-nowrap text-xs">{g.action ? <Link className="hover:underline" to={`/assessments/actions?assessment=${a.id}`}>{t(`asm.action_status.${g.action.status}`)}{g.action.owner ? ` · ${g.action.owner}` : ''}</Link> : '—'}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                    )}
                </Section>
            </div>
        </QueryState>
    );
}

function DeltaTab({ org, a }: { org: number; a: Assessment }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const d = useQuery({ queryKey: ['asm', 'delta', org, a.id], queryFn: () => assessmentApi.delta(org, a.id) });
    const sign = (v: number | null | undefined) => (v == null ? '—' : `${v > 0 ? '+' : ''}${fmtPct(v, lang)}`);
    return (
        <QueryState isLoading={d.isLoading} error={d.error} onRetry={() => void d.refetch()}>
            {d.data && (
                <div className="space-y-5">
                    <KpiGrid>
                        <KpiTile label={t('asm.delta.before', { number: d.data.previous_number })} value={fmtPct(d.data.before, lang)} unit="%" />
                        <KpiTile label={t('asm.delta.after')} value={fmtPct(d.data.after, lang)} unit="%" />
                        <KpiTile label={t('asm.delta.change')} value={sign(d.data.change)} unit="pt" tone={d.data.change == null ? undefined : d.data.change >= 0 ? 'good' : 'critical'} />
                        <KpiTile label={t('asm.delta.gaps')} value={`${d.data.gaps_before} → ${d.data.gaps_after}`} />
                    </KpiGrid>
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader><TableRow><TableHead>{t('asm.domain')}</TableHead><TableHead className="text-right">{t('asm.delta.before_short')}</TableHead>
                                <TableHead className="text-right">{t('asm.delta.after_short')}</TableHead><TableHead className="text-right">{t('asm.delta.change')}</TableHead></TableRow></TableHeader>
                            <TableBody>{d.data.domains.map((x) => (
                                <TableRow key={x.framework + x.domain}><TableCell>{tx(x.name, lang)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{fmtPct(x.before, lang)}</TableCell><TableCell className="text-right tabular-nums">{fmtPct(x.after, lang)}</TableCell>
                                    <TableCell className={`text-right tabular-nums ${x.change != null && x.change < 0 ? 'text-status-critical' : x.change ? 'text-status-good' : ''}`}>{sign(x.change)}</TableCell></TableRow>
                            ))}</TableBody>
                        </Table>
                    </div>
                    {(['improved', 'worsened'] as const).map((k) => d.data[k].length > 0 && (
                        <Section key={k} title={t(`asm.delta.${k}`, { count: d.data[k].length })}>
                            <ul className="divide-y rounded-md border">{d.data[k].map((x) => (
                                <li key={x.framework + x.question_id + (x.zone ?? '')} className="flex flex-wrap items-baseline gap-2 p-2 text-sm">
                                    <span className="font-mono text-xs text-muted-foreground">{x.question_id}{x.zone ? ` · ${x.zone}` : ''}</span>
                                    <span className="min-w-0 flex-1">{tx(x.text, lang)}</span>
                                    <span className="whitespace-nowrap text-xs">{x.before} → <b>{x.after}</b></span>
                                </li>
                            ))}</ul>
                        </Section>
                    ))}
                </div>
            )}
        </QueryState>
    );
}

function EvidenceTab({ org, a }: { org: number; a: Assessment }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const ev = useQuery({ queryKey: ['asm', 'evidence', org, a.id], queryFn: () => assessmentApi.evidence(org, a.id) });
    const del = useMutation({
        mutationFn: (eid: number) => assessmentApi.deleteEvidence(org, a.id, eid),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['asm', 'evidence', org, a.id] }),
        onError: (e) => showApiError(e, t('asm.evidence_delete_failed')),
    });
    return (
        <QueryState isLoading={ev.isLoading} error={ev.error} onRetry={() => void ev.refetch()}>
            {(ev.data ?? []).length === 0 ? <EmptyState icon={Paperclip} title={t('asm.no_evidence')} description={t('asm.no_evidence_help')} className="rounded-md border" /> : (
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader><TableRow><TableHead>{t('asm.file')}</TableHead><TableHead>{t('asm.question')}</TableHead>
                            <TableHead className="text-right">KB</TableHead><TableHead className="hidden md:table-cell">SHA-256</TableHead>
                            <TableHead>{t('asm.uploaded_by')}</TableHead><TableHead><span className="sr-only">{t('asm.actions_col')}</span></TableHead></TableRow></TableHeader>
                        <TableBody>{(ev.data ?? []).map((e) => (
                            <TableRow key={e.id}>
                                <TableCell><button type="button" className="text-left hover:underline" onClick={() => void download(() => assessmentApi.evidenceBlob(org, a.id, e.id), e.filename, t('asm.download_failed'))}>{e.filename}</button></TableCell>
                                <TableCell className="font-mono text-xs">{e.question_id || '—'}</TableCell>
                                <TableCell className="text-right tabular-nums">{Math.max(1, Math.round(e.size / 1024))}</TableCell>
                                <TableCell className="hidden font-mono text-[11px] text-muted-foreground md:table-cell" title={e.sha256}>{e.sha256.slice(0, 16)}…</TableCell>
                                <TableCell className="text-xs">{e.uploaded_by}<div className="text-muted-foreground">{new Date(e.uploaded_at).toLocaleString(i18n.language)}</div></TableCell>
                                <TableCell>{a.can_write && <Button variant="ghost" size="icon" aria-label={t('asm.evidence_delete')}
                                    onClick={async () => { if (await confirmAction({ title: t('asm.evidence_delete_confirm', { name: e.filename }), destructive: true })) del.mutate(e.id); }}>
                                    <Trash2 className="size-4" aria-hidden /></Button>}</TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table>
                </div>
            )}
        </QueryState>
    );
}

/** One assessment: figures, SL radar, gaps and roadmap, comparison, evidence; the workflow and the reports. */
export default function AssessmentDetailPage() {
    const { t, i18n } = useTranslation();
    const { id: raw } = useParams();
    const id = Number(raw);
    const navigate = useNavigate();
    const qc = useQueryClient();
    const theme = useChartTheme();
    const lang = i18n.language;
    const { org, writer } = useAssessmentOrg();
    const isAdmin = useAuthStore((s) => s.user?.role === 'admin');
    const [signing, setSigning] = useState(false);
    const a = useQuery({ queryKey: ['asm', 'one', org, id], queryFn: () => assessmentApi.get(org as number, id), enabled: !!org && id > 0 });
    const score = useQuery({ queryKey: ['asm', 'score', org, id], queryFn: () => assessmentApi.score(org as number, id), enabled: !!org && id > 0 });
    const refresh = () => { void qc.invalidateQueries({ queryKey: ['asm'] }); void qc.invalidateQueries({ queryKey: ['asm-list'] }); };
    const act = useMutation({
        mutationFn: (k: 'submit' | 'reopen' | 'reassess') => assessmentApi[k](org as number, id),
        onSuccess: (r, k) => { refresh(); if (k === 'reassess') navigate(`/assessments/${r.id}`); },
        onError: (e) => showApiError(e, t('asm.action_failed')),
    });
    const remove = useMutation({
        mutationFn: () => assessmentApi.remove(org as number, id),
        onSuccess: () => { refresh(); navigate('/assessments'); },
        onError: (e) => showApiError(e, t('asm.delete_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const x = a.data;
    const s = score.data;
    const dl = (kind: 'executive' | 'technical', l: 'it' | 'en', format: 'pdf' | 'xlsx' = 'pdf') => x && void download(
        () => assessmentApi.report(org, id, { kind, lang: l, format }), fileName(x.number, `${kind}-${l}.${format}`), t('asm.download_failed'));
    const ex = (format: 'csv' | 'xlsx' | 'json', what?: 'answers' | 'gaps') => x && void download(
        () => assessmentApi.exportFile(org, id, format, { what, lang: x.language }), fileName(x.number, `${what ?? 'export'}.${format}`), t('asm.download_failed'));
    return (
        <QueryState isLoading={a.isLoading} error={a.error} onRetry={() => void a.refetch()} skeleton="cards">
            {x && (
                <div className="space-y-5">
                    <PageHeader title={<span className="flex flex-wrap items-center gap-2">{x.title}</span>} icon={ShieldCheck}
                        breadcrumbs={[{ label: t('asm.title'), to: '/assessments' }, { label: x.number }]}
                        description={`${x.organization} · ${x.frameworks.map((f) => tx(f.name, lang).split(' — ')[0]).join(' · ')}`}
                        secondaryActions={<>
                            <DropdownMenu>
                                <DropdownMenuTrigger asChild><Button size="sm" variant="outline"><Download className="mr-1 size-4" aria-hidden />{t('asm.reports')}</Button></DropdownMenuTrigger>
                                <DropdownMenuContent align="end" className="w-64">
                                    <DropdownMenuLabel>{t('asm.report_pdf')}</DropdownMenuLabel>
                                    <DropdownMenuItem onSelect={() => dl('executive', 'it')}><FileText className="mr-2 size-4" aria-hidden />{t('asm.report_exec')} · IT</DropdownMenuItem>
                                    <DropdownMenuItem onSelect={() => dl('executive', 'en')}><FileText className="mr-2 size-4" aria-hidden />{t('asm.report_exec')} · EN</DropdownMenuItem>
                                    <DropdownMenuItem onSelect={() => dl('technical', 'it')}><FileText className="mr-2 size-4" aria-hidden />{t('asm.report_tech')} · IT</DropdownMenuItem>
                                    <DropdownMenuItem onSelect={() => dl('technical', 'en')}><FileText className="mr-2 size-4" aria-hidden />{t('asm.report_tech')} · EN</DropdownMenuItem>
                                    <DropdownMenuSeparator />
                                    <DropdownMenuLabel>{t('asm.exports')}</DropdownMenuLabel>
                                    <DropdownMenuItem onSelect={() => ex('xlsx')}>Excel ({t('asm.export_all')})</DropdownMenuItem>
                                    <DropdownMenuItem onSelect={() => ex('csv', 'answers')}>CSV · {t('asm.export_answers')}</DropdownMenuItem>
                                    <DropdownMenuItem onSelect={() => ex('csv', 'gaps')}>CSV · {t('asm.export_gaps')}</DropdownMenuItem>
                                    <DropdownMenuItem onSelect={() => ex('json')}>JSON ({t('asm.export_json')})</DropdownMenuItem>
                                </DropdownMenuContent>
                            </DropdownMenu>
                            {x.can_write && x.status === 'in_progress' && <Button size="sm" variant="outline" disabled={act.isPending}
                                onClick={async () => { if (await confirmAction({ title: t('asm.submit_confirm'), description: t('asm.submit_help') })) act.mutate('submit'); }}>
                                <Send className="mr-1 size-4" aria-hidden />{t('asm.submit')}</Button>}
                            {x.can_write && x.status === 'review' && <Button size="sm" variant="outline" disabled={act.isPending} onClick={() => act.mutate('reopen')}>
                                <RotateCcw className="mr-1 size-4" aria-hidden />{t('asm.reopen')}</Button>}
                            {x.status === 'frozen' && writer && <Button size="sm" variant="outline" disabled={act.isPending}
                                onClick={async () => { if (await confirmAction({ title: t('asm.reassess_confirm'), description: t('asm.reassess_help') })) act.mutate('reassess'); }}>
                                <Copy className="mr-1 size-4" aria-hidden />{t('asm.reassess')}</Button>}
                            {isAdmin && x.status !== 'frozen' && <Button size="sm" variant="ghost" aria-label={t('asm.delete')}
                                onClick={async () => { if (await confirmAction({ title: t('asm.delete_confirm', { number: x.number }), destructive: true })) remove.mutate(); }}>
                                <Trash2 className="size-4" aria-hidden /></Button>}
                        </>}
                        actions={x.status === 'in_progress' && x.can_write
                            ? <Button size="sm" asChild><Link to={`/assessments/${x.id}/interview`}><Play className="mr-1 size-4" aria-hidden />{t('asm.interview')}</Link></Button>
                            : x.status === 'review' && x.can_write
                                ? <Button size="sm" onClick={() => setSigning(true)}><Lock className="mr-1 size-4" aria-hidden />{t('asm.signoff')}</Button>
                                : undefined}>
                        <div className="flex flex-wrap items-center gap-2 pt-1 text-xs text-muted-foreground">
                            <span className="font-mono">{x.number}</span><StatusPill status={x.status} />
                            {x.previous_number && <Link className="hover:underline" to={`/assessments/${x.previous_id}`}>{t('asm.reassessment_of', { number: x.previous_number })}</Link>}
                            {x.frameworks.some((f) => f.latest && f.latest !== f.version) && <StatusBadge tone="info">{t('asm.catalog_newer')}</StatusBadge>}
                            {x.snapshot_hash && <span className="inline-flex items-center gap-1" title={x.snapshot_hash}><Fingerprint className="size-3.5" aria-hidden />{x.snapshot_hash.slice(0, 12)}…</span>}
                            {x.approval && <span>{x.approval.kind === 'signature' ? t('asm.signed_by', { name: x.approval.name }) : t('asm.approved_by', { name: x.approval.name })}</span>}
                            {!x.can_write && x.status !== 'frozen' && <StatusBadge tone="neutral">{t('asm.read_only')}</StatusBadge>}
                        </div>
                    </PageHeader>
                    <KpiGrid>
                        <KpiTile label={t('asm.kpi.compliance')} value={fmtPct(s?.overall.compliance, lang)} unit="%" tone={complianceTone(s?.overall.compliance)} help={t('asm.kpi.compliance_help')} />
                        <KpiTile label={t('asm.kpi.maturity')} value={fmtPct(s?.overall.maturity, lang)} unit="/ 5" help={t('asm.kpi.maturity_help')} />
                        <KpiTile label={t('asm.kpi.coverage')} value={fmtPct(s?.overall.coverage, lang)} unit="%" period={t('asm.kpi.answered', { done: s?.overall.answered ?? 0, total: s?.overall.applicable ?? 0 })} />
                        <KpiTile label={t('asm.kpi.open_gaps')} value={String(s?.gaps?.length ?? 0)} />
                        <KpiTile label={t('asm.kpi.high_gaps')} value={String((s?.gaps ?? []).filter((g) => g.level === 'high').length)} tone={(s?.gaps ?? []).some((g) => g.level === 'high') ? 'critical' : undefined} />
                        <KpiTile label={t('asm.kpi.effort')} value={fmtPct(s?.effort_days, lang)} unit={t('asm.person_days')} help={t('asm.kpi.effort_help')} />
                    </KpiGrid>
                    <Tabs defaultValue="overview">
                        <TabsList className="flex-wrap">
                            <TabsTrigger value="overview">{t('asm.tab.overview')}</TabsTrigger>
                            <TabsTrigger value="gaps">{t('asm.tab.gaps')}</TabsTrigger>
                            {x.previous_id && <TabsTrigger value="delta">{t('asm.tab.delta')}</TabsTrigger>}
                            <TabsTrigger value="evidence">{t('asm.tab.evidence')}</TabsTrigger>
                            <TabsTrigger value="scope">{t('asm.tab.scope')}</TabsTrigger>
                        </TabsList>
                        <TabsContent value="overview" className="space-y-5 pt-3">
                            {(s?.frameworks ?? []).map((f) => (
                                <Section key={f.key} title={tx(f.name, lang)} description={t('asm.fw_figures', { compliance: fmtPct(f.compliance, lang), coverage: fmtPct(f.coverage, lang) })}>
                                    {f.requirements && (
                                        <p className="text-sm" data-testid={`requirements-${f.key}`}>
                                            <b>{t('asm.requirements.met', { met: f.requirements.met, total: f.requirements.total })}</b>
                                            <span className="text-muted-foreground"> · {t('asm.requirements.rest', { partial: f.requirements.partial, not_met: f.requirements.not_met, na: f.requirements.na, open: f.requirements.open })}</span>
                                        </p>
                                    )}
                                    <ScoreNote note={x.frameworks.find((k) => k.key === f.key)?.score_note} lang={lang} />
                                    {f.zones && f.zones.length > 0 ? (
                                        <div className="grid gap-4 xl:grid-cols-[2fr_3fr]">
                                            <SLRadar zones={f.zones} />
                                            <div className="overflow-x-auto rounded-md border">
                                                <Table>
                                                    <TableHeader><TableRow><TableHead>{t('asm.zone')}</TableHead>{f.zones[0].frs.map((fr) => <TableHead key={fr.fr} className="text-center">{fr.fr}</TableHead>)}</TableRow></TableHeader>
                                                    <TableBody>{f.zones.map((z) => (
                                                        <TableRow key={z.zone_id}>
                                                            <TableCell className="font-medium">{z.name}<div className="text-xs text-muted-foreground">SL-T {z.sl_target}</div></TableCell>
                                                            {z.frs.map((fr) => (
                                                                <TableCell key={fr.fr} className="text-center tabular-nums" title={tx(fr.name, lang)}>
                                                                    <span className={fr.sl_achieved >= fr.sl_target ? 'text-status-good' : 'text-status-critical'}>{fr.sl_achieved}</span>
                                                                    <span className="text-muted-foreground">/{fr.sl_target}</span>
                                                                </TableCell>
                                                            ))}
                                                        </TableRow>
                                                    ))}</TableBody>
                                                </Table>
                                                <p className="p-2 text-xs text-muted-foreground">{t('asm.sl_help')}</p>
                                            </div>
                                        </div>
                                    ) : (
                                        <div className="grid gap-4 xl:grid-cols-2">
                                            <ReactECharts style={{ height: 320 }} option={domainChart(f, lang, theme, t('asm.kpi.compliance'))} notMerge aria-label={t('asm.domain_chart')} />
                                            <div className="overflow-x-auto rounded-md border">
                                                <Table>
                                                    <TableHeader><TableRow><TableHead>{t('asm.domain')}</TableHead><TableHead className="text-right">%</TableHead>
                                                        <TableHead className="text-right">{t('asm.kpi.maturity')}</TableHead><TableHead className="text-right">{t('asm.answered')}</TableHead></TableRow></TableHeader>
                                                    <TableBody>{f.domains.map((d) => (
                                                        <TableRow key={d.key}><TableCell className="text-sm">{tx(d.name, lang)}</TableCell>
                                                            <TableCell className="text-right tabular-nums">{fmtPct(d.compliance, lang)}</TableCell>
                                                            <TableCell className="text-right tabular-nums">{fmtPct(d.maturity, lang)}</TableCell>
                                                            <TableCell className="text-right text-xs tabular-nums text-muted-foreground">{d.answered}/{d.applicable}</TableCell></TableRow>
                                                    ))}</TableBody>
                                                </Table>
                                            </div>
                                        </div>
                                    )}
                                </Section>
                            ))}
                        </TabsContent>
                        <TabsContent value="gaps" className="pt-3"><GapsTab org={org} a={x} writer={writer} /></TabsContent>
                        {x.previous_id && <TabsContent value="delta" className="pt-3"><DeltaTab org={org} a={x} /></TabsContent>}
                        <TabsContent value="evidence" className="pt-3"><EvidenceTab org={org} a={x} /></TabsContent>
                        <TabsContent value="scope" className="space-y-4 pt-3">
                            <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[12rem_1fr]">
                                <dt className="text-muted-foreground">{t('asm.lead')}</dt><dd>{x.lead}</dd>
                                <dt className="text-muted-foreground">{t('asm.assessors')}</dt><dd>{x.assessors.join(', ') || '—'}</dd>
                                <dt className="text-muted-foreground">{t('asm.scope')}</dt><dd>{[x.scope.description, ...(x.scope.lines ?? [])].filter(Boolean).join(' · ') || '—'}</dd>
                                <dt className="text-muted-foreground">{t('asm.method')}</dt><dd className="whitespace-pre-line">{x.method}</dd>
                                <dt className="text-muted-foreground">{t('asm.frameworks')}</dt>
                                <dd>{x.frameworks.map((f) => <div key={f.key}>{tx(f.name, lang)} <span className="text-xs text-muted-foreground">v{f.version} · {t('asm.questions_count', { count: f.questions })}{f.entity_type ? ` · ${t(`asm.entity.${f.entity_type}`)}` : ''}</span></div>)}</dd>
                                {x.zones.length > 0 && <><dt className="text-muted-foreground">{t('asm.zones')}</dt><dd>{x.zones.map((z) => <div key={z.id}>{z.name} <span className="text-xs text-muted-foreground">SL-T {z.sl_target}</span></div>)}</dd></>}
                                {x.submitted_at && <><dt className="text-muted-foreground">{t('asm.submitted')}</dt><dd>{new Date(x.submitted_at).toLocaleString(lang)} · {x.submitted_by}</dd></>}
                                {x.frozen_at && <><dt className="text-muted-foreground">{t('asm.frozen_at')}</dt><dd>{new Date(x.frozen_at).toLocaleString(lang)} · {x.frozen_by}</dd></>}
                                {x.snapshot_hash && <><dt className="text-muted-foreground">SHA-256</dt><dd className="break-all font-mono text-xs">{x.snapshot_hash}</dd></>}
                            </dl>
                            <div className="flex flex-wrap gap-2">
                                <Button asChild size="sm" variant="outline"><Link to={`/assessments/${x.id}/interview`}><ClipboardList className="mr-1 size-4" aria-hidden />{x.status === 'in_progress' && x.can_write ? t('asm.interview') : t('asm.answers_view')}</Link></Button>
                                <Button asChild size="sm" variant="outline"><Link to={`/assessments/actions?assessment=${x.id}`}><MessageSquareText className="mr-1 size-4" aria-hidden />{t('asm.nav.actions')}</Link></Button>
                            </div>
                        </TabsContent>
                    </Tabs>
                    {signing && <SignOff org={org} a={x} onClose={() => setSigning(false)} />}
                </div>
            )}
        </QueryState>
    );
}
