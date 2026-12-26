import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download } from '@/components/icons';
import { assessmentApi } from '@/api/assessment';
import { DeltaTab } from '@/components/assessment/DeltaTab';
import { EvidenceTab } from '@/components/assessment/EvidenceTab';
import { GapsTab } from '@/components/assessment/GapsTab';
import { NoOrg, StatusPill } from '@/components/assessment/common';
import { fmtDay, fmtWhen, splitName } from '@/components/assessment/format';
import { ResultOverview } from '@/components/assessment/ResultOverview';
import { SignOff } from '@/components/assessment/SignOff';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { download } from '@/lib/assessmentUi';
import { fileName, fmtPct } from '@/lib/assessment';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';

/** One assessment, read as a report: the figures, the levels, the gaps and the plan, the comparison, the evidence. */
export default function AssessmentDetailPage() {
    const { t, i18n } = useTranslation();
    const { id: raw } = useParams();
    const id = Number(raw);
    const navigate = useNavigate();
    const qc = useQueryClient();
    const lang = i18n.language;
    const { org, writer } = useAssessmentOrg();
    const isAdmin = useAuthStore((s) => s.user?.role === 'admin');
    const [signing, setSigning] = useState(false);
    const [tab, setTab] = useState('overview');
    const [downloading, setDownloading] = useState(false);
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
        onSuccess: () => { void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] === 'asm-list' || (q.queryKey[0] === 'asm' && q.queryKey[3] !== id) }); navigate('/assessments'); },
        onError: (e) => showApiError(e, t('asm.delete_failed')),
    });
    const crumbs = [{ label: t('asm.title'), to: '/assessments' }];
    if (!org) return <NoOrg header={<PageHeader title={t('asm.one')} breadcrumbs={crumbs} />} />;
    const x = a.data;
    const s = score.data;
    const get = async (file: () => Promise<Blob>, name: string) => {
        setDownloading(true);
        await download(file, name, t('asm.download_failed'));
        setDownloading(false);
    };
    const dl = (kind: 'executive' | 'technical', l: 'it' | 'en', format: 'pdf' | 'xlsx' = 'pdf') => x && void get(
        () => assessmentApi.report(org, id, { kind, lang: l, format }), fileName(x.number, `${kind}-${l}.${format}`));
    const ex = (format: 'csv' | 'xlsx' | 'json', what?: 'answers' | 'gaps') => x && void get(
        () => assessmentApi.exportFile(org, id, format, { what, lang: x.language }), fileName(x.number, `${what ?? 'export'}.${format}`));
    const submit = async () => {
        if (await confirmAction({ title: t('asm.submit_confirm'), description: t('asm.submit_help'), confirmLabel: t('asm.submit') })) act.mutate('submit');
    };
    if (!x) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('asm.one')} breadcrumbs={crumbs} />
                <QueryState isLoading={a.isLoading} error={a.error} onRetry={() => void a.refetch()} errorTitle={t('asm.one_failed')}><></></QueryState>
            </div>
        );
    }
    const answering = x.status === 'in_progress' && x.can_write;
    // Once every question has its answer the next step is the review.
    const complete = answering && x.summary.applicable > 0 && x.summary.unanswered === 0;
    const interview = (
        <Button key="interview" variant={answering && !complete ? 'default' : 'outline'} asChild><Link to={`/assessments/${x.id}/interview`}>
            {t(!answering ? 'asm.answers_view' : x.summary.unanswered < x.summary.applicable ? 'asm.interview_continue' : 'asm.interview_start')}</Link></Button>
    );
    const high = (s?.gaps ?? []).filter((g) => g.level === 'high').length;
    return (
        <div className="space-y-6">
            <PageHeader title={x.title} breadcrumbs={[...crumbs, { label: x.number }]}
                description={x.frameworks.map((f) => splitName(f.name, lang).short).join(', ')}
                secondaryActions={<>
                    <DropdownMenu>
                        <DropdownMenuTrigger asChild><Button variant="outline" disabled={downloading}><Download className="size-4" aria-hidden />{t('asm.reports')}</Button></DropdownMenuTrigger>
                        <DropdownMenuContent align="end" className="w-72">
                            <DropdownMenuLabel>{t('asm.report_pdf')}</DropdownMenuLabel>
                            {(['executive', 'technical'] as const).map((kind) => (['it', 'en'] as const).map((l) => (
                                <DropdownMenuItem key={kind + l} onSelect={() => dl(kind, l)}>{t(kind === 'executive' ? 'asm.report_exec' : 'asm.report_tech')} ({t(`asm.lang.${l}`)})</DropdownMenuItem>
                            )))}
                            <DropdownMenuSeparator />
                            <DropdownMenuLabel>{t('asm.exports')}</DropdownMenuLabel>
                            <DropdownMenuItem onSelect={() => ex('xlsx')}>Excel ({t('asm.export_all')})</DropdownMenuItem>
                            <DropdownMenuItem onSelect={() => ex('csv', 'answers')}>CSV ({t('asm.export_answers')})</DropdownMenuItem>
                            <DropdownMenuItem onSelect={() => ex('csv', 'gaps')}>CSV ({t('asm.export_gaps')})</DropdownMenuItem>
                            <DropdownMenuItem onSelect={() => ex('json')}>JSON ({t('asm.export_json')})</DropdownMenuItem>
                        </DropdownMenuContent>
                    </DropdownMenu>
                    {(!answering || complete) && interview}
                    {answering && !complete && <Button variant="outline" disabled={act.isPending} onClick={() => void submit()}>{t('asm.submit')}</Button>}
                    {x.can_write && x.status === 'review' && <Button variant="outline" disabled={act.isPending} onClick={() => act.mutate('reopen')}>{t('asm.reopen')}</Button>}
                    {x.status === 'frozen' && writer && <Button variant="outline" disabled={act.isPending}
                        onClick={async () => { if (await confirmAction({ title: t('asm.reassess_confirm'), description: t('asm.reassess_help'), confirmLabel: t('asm.reassess_start') })) act.mutate('reassess'); }}>
                        {t('asm.reassess')}</Button>}
                </>}
                actions={<>
                    {complete ? <Button disabled={act.isPending} onClick={() => void submit()}>{t('asm.submit')}</Button>
                        : answering ? interview
                            : x.status === 'review' && x.can_write ? <Button onClick={() => setSigning(true)}>{t('asm.signoff')}</Button> : null}
                    <MoreActions actions={[isAdmin && x.status !== 'frozen' && {
                        id: 'delete', label: t('asm.delete'), destructive: true,
                        onSelect: async () => { if (await confirmAction({ title: t('asm.delete_confirm', { number: x.number }), description: t('asm.delete_help'), confirmLabel: t('asm.delete'), destructive: true })) remove.mutate(); },
                    }]} />
                </>}>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pt-1 text-sm text-muted-foreground">
                    <StatusPill status={x.status} />
                    <span>{x.organization}</span>
                    {x.approval && <span>{t(x.approval.kind === 'signature' ? 'asm.signed_by' : 'asm.approved_by', { name: x.approval.name, date: x.frozen_at ? fmtWhen(x.frozen_at, lang) : '' })}</span>}
                    {x.previous_number && <Link className="text-primary underline-offset-2 hover:underline" to={`/assessments/${x.previous_id}`}>{t('asm.reassessment_of', { number: x.previous_number })}</Link>}
                    {!x.can_write && x.status !== 'frozen' && <span>{t('asm.read_only')}</span>}
                </div>
            </PageHeader>
            <KpiGrid>
                <KpiTile label={t('asm.kpi.compliance')} value={fmtPct(s?.overall.compliance, lang)} unit={s?.overall.compliance == null ? undefined : '%'} help={t('asm.kpi.compliance_help')} />
                <KpiTile label={t('asm.kpi.maturity')} value={fmtPct(s?.overall.maturity, lang)} unit={s?.overall.maturity == null ? undefined : '/ 5'} help={t('asm.kpi.maturity_help')} />
                <KpiTile label={t('asm.kpi.coverage')} value={fmtPct(s?.overall.coverage, lang)} unit={s ? '%' : undefined} period={s && t('asm.kpi.answered', { done: s.overall.applicable - s.unanswered, total: s.overall.applicable })} />
                <KpiTile label={t('asm.kpi.open_gaps')} value={s ? (s.gaps?.length ?? 0) : '–'} />
                <KpiTile label={t('asm.kpi.high_gaps')} value={s ? high : '–'} tone={high ? 'warning' : undefined} />
                <KpiTile label={t('asm.kpi.effort')} value={fmtPct(s?.effort_days, lang)} unit={s ? t('asm.person_days') : undefined} help={t('asm.kpi.effort_help')} />
            </KpiGrid>
            <Tabs value={tab} onValueChange={setTab}>
                <TabsList>
                    <TabsTrigger value="overview">{t('asm.tab.overview')}</TabsTrigger>
                    <TabsTrigger value="gaps">{t('asm.tab.gaps')}</TabsTrigger>
                    {x.previous_id && <TabsTrigger value="delta">{t('asm.tab.delta')}</TabsTrigger>}
                    <TabsTrigger value="evidence">{t('asm.tab.evidence')}</TabsTrigger>
                    <TabsTrigger value="scope">{t('asm.tab.scope')}</TabsTrigger>
                </TabsList>
                <TabsContent value="overview" className="pt-2">
                    <QueryState isLoading={score.isLoading} error={s ? undefined : score.error} onRetry={() => void score.refetch()} errorTitle={t('asm.score_failed')}>
                        {s && <ResultOverview org={org} a={x} score={s} onGaps={() => setTab('gaps')} />}
                    </QueryState>
                </TabsContent>
                <TabsContent value="gaps" className="pt-2"><GapsTab org={org} a={x} writer={writer} /></TabsContent>
                {x.previous_id && <TabsContent value="delta" className="pt-2"><DeltaTab org={org} a={x} /></TabsContent>}
                <TabsContent value="evidence" className="pt-2"><EvidenceTab org={org} a={x} /></TabsContent>
                <TabsContent value="scope" className="pt-2">
                    <div className="grid max-w-5xl grid-cols-[minmax(0,1fr)] gap-x-12 gap-y-6 lg:grid-cols-2">
                        <div className="space-y-6">
                            <DetailList>
                                <DetailItem label={t('asm.lead')}>{x.lead}</DetailItem>
                                <DetailItem label={t('asm.assessors')}>{x.assessors.join(', ')}</DetailItem>
                                <DetailItem label={t('asm.started')}>{fmtDay(x.started_at, lang)}</DetailItem>
                                {x.submitted_at && <DetailItem label={t('asm.submitted')}>{fmtWhen(x.submitted_at, lang)}, {x.submitted_by}</DetailItem>}
                                {x.frozen_at && <DetailItem label={t('asm.frozen_at')}>{fmtWhen(x.frozen_at, lang)}, {x.frozen_by}</DetailItem>}
                                {x.snapshot_hash && <DetailItem label="SHA-256"><span className="break-all font-mono text-xs font-normal">{x.snapshot_hash}</span></DetailItem>}
                            </DetailList>
                            {x.zones.length > 0 && (
                                <section>
                                    <h2 className="mb-1 text-base font-semibold">{t('asm.zones')}</h2>
                                    <DetailList>{x.zones.map((z) => <DetailItem key={z.id} label={z.name}>{t('asm.sl_wanted', { sl: z.sl_target })}</DetailItem>)}</DetailList>
                                </section>
                            )}
                        </div>
                        <div className="space-y-5 text-sm">
                            <section><h2 className="mb-1 text-base font-semibold">{t('asm.scope')}</h2>
                                {x.scope.description && <p className="whitespace-pre-line">{x.scope.description}</p>}
                                {(x.scope.lines ?? []).length > 0 && <p className="text-muted-foreground">{t('asm.lines')}: {x.scope.lines.join(', ')}</p>}
                                {!x.scope.description && !(x.scope.lines ?? []).length && <p className="text-muted-foreground">–</p>}
                            </section>
                            <section><h2 className="mb-1 text-base font-semibold">{t('asm.frameworks')}</h2>
                                <ul className="space-y-2">{x.frameworks.map((f) => {
                                    const n = splitName(f.name, lang);
                                    return (
                                        <li key={f.key}>
                                            <p className="font-medium">{n.short}</p>{n.rest && <p>{n.rest}</p>}
                                            <p className="text-muted-foreground">{t('asm.fw_meta', { version: f.version, count: f.questions })}{f.entity_type && `, ${t(`asm.entity.${f.entity_type}`).toLowerCase()}`}</p>
                                            {f.latest && f.latest !== f.version && <p className="text-muted-foreground">{t('asm.catalog_newer', { version: f.latest })}</p>}
                                        </li>
                                    );
                                })}</ul>
                            </section>
                            {x.method && <section><h2 className="mb-1 text-base font-semibold">{t('asm.method')}</h2><p className="whitespace-pre-line text-muted-foreground">{x.method}</p></section>}
                        </div>
                    </div>
                </TabsContent>
            </Tabs>
            {signing && <SignOff org={org} a={x} onClose={() => setSigning(false)} />}
        </div>
    );
}
