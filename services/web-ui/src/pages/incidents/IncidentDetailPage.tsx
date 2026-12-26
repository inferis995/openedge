import { useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { AlertTriangle, CheckCircle2, ClipboardCopy, Download, FileJson, FileText, Plus, Send, ShieldAlert, Trash2, Upload } from 'lucide-react';
import {
    incidentsApi, type Action, type Answer, type Asset, type Draft, type IOC, type Impact, type Incident, type IncidentInput,
    type IncidentStatus, type Meta, type Phase, type ServiceLevel, type Severity, type Stage,
} from '@/api/incidents';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { InfoTip } from '@/components/verticals/kit';
import { DeadlineBadge, DeadlineStrip, IncidentStatusBadge, RowsEditor, SeverityBadge, SignificanceBadge } from '@/components/incidents/common';
import { useNow } from '@/hooks/useNow';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import {
    defaultChannel, draftText, formatCountdown, fromLocalInput, openDeadline, remainingSeconds, reportedToCSIRT, stageNow, suggest, toCSIRT, toLocalInput,
} from '@/lib/incidents';

const STATUSES: IncidentStatus[] = ['open', 'investigating', 'contained', 'recovered', 'closed', 'dismissed'];
const SEVERITIES: Severity[] = ['low', 'medium', 'high', 'critical'];
const SELECT = 'h-9 w-full rounded-md border border-input bg-background px-2 text-sm disabled:opacity-70';

/**
 * One incident: what to send now and by when, the reporting deadlines, the
 * record, the significance assessment, the timeline, the response actions,
 * the evidence, the reports sent and the lessons learned.
 */
export default function IncidentDetailPage() {
    const { t } = useTranslation();
    const { id: idParam } = useParams();
    const id = Number(idParam);
    const navigate = useNavigate();
    const qc = useQueryClient();
    const { org } = useAssessmentOrg();
    const now = useNow(15_000);
    const me = useQuery({ queryKey: ['nis2', 'me', org], queryFn: () => incidentsApi.me(org as number), enabled: !!org, retry: false });
    const meta = useQuery({ queryKey: ['nis2', 'meta', org], queryFn: () => incidentsApi.meta(org as number), enabled: !!org && !!me.data });
    const inc = useQuery({ queryKey: ['nis2', 'incident', org, id], queryFn: () => incidentsApi.get(org as number, id), enabled: !!org && !!me.data && id > 0,
        refetchInterval: 60_000 });
    const [stage, setStage] = useState<Stage | null>(null);
    const [tab, setTab] = useState('details');
    const [statusNote, setStatusNote] = useState<{ to: IncidentStatus } | null>(null);
    const [confirmDelete, setConfirmDelete] = useState(false);
    const x = inc.data;
    const manager = !!me.data?.manager;
    const current = x ? (stage ?? stageNow(x, now)) : null;
    const invalidate = () => void qc.invalidateQueries({ queryKey: ['nis2'] });
    const update = useMutation({
        mutationFn: (body: IncidentInput) => incidentsApi.update(org as number, id, body),
        onSuccess: () => { toast.success(t('common.saved')); invalidate(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const remove = useMutation({
        mutationFn: () => incidentsApi.remove(org as number, id),
        onSuccess: () => { invalidate(); navigate('/incidents'); },
        onError: (e) => showApiError(e, t('nis2.delete_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('nis2.pick_org')}</p>;
    if (me.isError) return <EmptyState icon={ShieldAlert} title={t('nis2.no_access')} description={t('nis2.no_access_help')} />;
    return (
        <QueryState isLoading={inc.isLoading || me.isLoading} error={inc.error} onRetry={() => void inc.refetch()} skeleton="form">
            {x && meta.data && (
                <div className="space-y-4">
                    <PageHeader title={`${x.number} · ${x.title}`} icon={ShieldAlert}
                        breadcrumbs={[{ label: t('nis2.title'), to: '/incidents' }, { label: x.number }]}
                        secondaryActions={<div className="flex flex-wrap items-center gap-2">
                            <Button variant="outline" size="sm" onClick={() => void incidentsApi.exportJson(org, id).then((b) => saveBlob(b, `${x.number.toLowerCase()}.json`))}>
                                <FileJson className="mr-1 size-4" aria-hidden />{t('nis2.export_json')}
                            </Button>
                            {manager && (x.reports ?? []).length === 0 && (
                                <Button variant="ghost" size="sm" onClick={() => setConfirmDelete(true)} aria-label={t('common.delete')}><Trash2 className="size-4" aria-hidden /></Button>
                            )}
                        </div>}
                        actions={manager ? (
                            <label className="flex items-center gap-2 text-sm">
                                <span className="text-muted-foreground">{t('nis2.status_label')}</span>
                                <select aria-label={t('nis2.status_label')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={x.status}
                                    onChange={(e) => setStatusNote({ to: e.target.value as IncidentStatus })}>
                                    {STATUSES.map((s) => <option key={s} value={s}>{t(`nis2.status.${s}`)}</option>)}
                                </select>
                            </label>
                        ) : undefined}>
                        <div className="flex flex-wrap items-center gap-2">
                            <IncidentStatusBadge status={x.status} />
                            <SeverityBadge severity={x.severity} />
                            <SignificanceBadge significant={x.significant} />
                            {x.drill && <StatusBadge tone="info">{t('nis2.drill_long')}</StatusBadge>}
                            {x.source === 'alarm' && x.alarm_event_id && <Link className="text-xs underline" to={`/alarms/${x.alarm_event_id}`}>{t('nis2.open_alarm')}</Link>}
                        </div>
                    </PageHeader>
                    {x.drill && (
                        <div role="note" className="rounded-md border border-status-info/40 bg-status-info/10 p-3 text-sm">{t('nis2.drill_banner')}</div>
                    )}
                    {x.significant === null && x.status !== 'dismissed' && (
                        <div role="note" className="flex items-start gap-2 rounded-md border border-status-warning/40 bg-status-warning/10 p-3 text-sm">
                            <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-warning" aria-hidden />
                            <span>{t('nis2.undecided_banner')} <button type="button" className="font-medium underline" onClick={() => setTab('significance')}>{t('nis2.assess_now')}</button></span>
                        </div>
                    )}
                    {x.status !== 'dismissed' && openDeadline(x.deadlines, 'gdpr')?.state === 'condition' && (
                        <div role="note" className="flex items-start gap-2 rounded-md border border-status-warning/40 bg-status-warning/10 p-3 text-sm">
                            <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-warning" aria-hidden />
                            <span>{t('nis2.personal_data_banner')} <button type="button" className="font-medium underline" onClick={() => setTab('details')}>{t('nis2.answer_now')}</button></span>
                        </div>
                    )}
                    <section aria-labelledby="nis2-deadlines" className="space-y-2">
                        <h2 id="nis2-deadlines" className="text-sm font-semibold">{t('nis2.deadlines')} <span className="font-normal text-muted-foreground">· {t('nis2.from_awareness')}</span></h2>
                        <DeadlineStrip deadlines={x.deadlines} now={now} tz={x.timezone} active={current} onPick={setStage} />
                    </section>
                    {current && <SendNowPanel org={org} x={x} stage={current} now={now} manager={manager} meta={meta.data} onSent={invalidate} />}
                    <Tabs value={tab} onValueChange={setTab}>
                        <TabsList className="flex h-auto flex-wrap justify-start">
                            {['details', 'significance', 'timeline', 'actions', 'evidence', 'reports', 'lessons'].map((k) => (
                                <TabsTrigger key={k} value={k}>{t(`nis2.tab.${k}`)}</TabsTrigger>
                            ))}
                        </TabsList>
                        <TabsContent value="details"><DetailsTab key={x.updated_at} org={org} x={x} meta={meta.data} manager={manager} onSave={(b) => update.mutate(b)} saving={update.isPending} /></TabsContent>
                        <TabsContent value="significance"><SignificanceTab key={x.updated_at} org={org} x={x} meta={meta.data} manager={manager} onDone={invalidate} /></TabsContent>
                        <TabsContent value="timeline"><TimelineTab org={org} x={x} meta={meta.data} /></TabsContent>
                        <TabsContent value="actions"><ActionsTab org={org} x={x} manager={manager} me={me.data?.user_id ?? 0} /></TabsContent>
                        <TabsContent value="evidence"><EvidenceTab org={org} x={x} manager={manager} /></TabsContent>
                        <TabsContent value="reports"><ReportsTab org={org} x={x} manager={manager} onDone={invalidate} /></TabsContent>
                        <TabsContent value="lessons"><LessonsTab key={x.updated_at} x={x} manager={manager} onSave={(b) => update.mutate(b)} saving={update.isPending} /></TabsContent>
                    </Tabs>
                    <StatusDialog key={statusNote?.to ?? 'none'} to={statusNote?.to ?? null} owed={x.deadlines.filter((d) => d.required && !d.submitted_at && d.state !== 'condition').map((d) => d.stage)} onClose={() => setStatusNote(null)}
                        onConfirm={(note) => { if (statusNote) update.mutate({ status: statusNote.to, note }); setStatusNote(null); }} />
                    <ConfirmDialog open={confirmDelete} onCancel={() => setConfirmDelete(false)} title={t('nis2.delete_title')} description={t('nis2.delete_help')}
                        confirmLabel={t('common.delete')} destructive onConfirm={() => { setConfirmDelete(false); remove.mutate(); }} />
                </div>
            )}
        </QueryState>
    );
}

function StatusDialog({ to, owed, onClose, onConfirm }: { to: IncidentStatus | null; owed: Stage[]; onClose: () => void; onConfirm: (note: string) => void }) {
    const { t } = useTranslation();
    const [note, setNote] = useState('');
    const needs = to === 'dismissed';
    return (
        <Dialog open={!!to} onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>{to ? t('nis2.status_to', { status: t(`nis2.status.${to}`) }) : ''}</DialogTitle>
                    <DialogDescription>{needs ? t('nis2.dismiss_help') : t('nis2.status_note_help')}</DialogDescription>
                </DialogHeader>
                {to === 'closed' && owed.length > 0 && (
                    <p role="note" className="rounded-md bg-status-warning/10 p-2 text-sm">
                        {t('nis2.close_owed', { list: [...new Set(owed)].map((s) => t(`nis2.stage.${s}`)).join(', ') })}
                    </p>
                )}
                <Textarea rows={3} value={note} onChange={(e) => setNote(e.target.value)} aria-label={t('nis2.note')} />
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={needs && !note.trim()} onClick={() => onConfirm(note)}>{t('common.confirm')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/**
 * "What to send now": the stage's notification filled from the record,
 * what is missing, the deadline, and how to send it (PDF, JSON, text to
 * paste), then the record of the submission.
 */
function SendNowPanel({ org, x, stage, now, manager, meta, onSent }: {
    org: number; x: Incident; stage: Stage; now: number; manager: boolean; meta: Meta; onSent: () => void;
}) {
    const { t, i18n } = useTranslation();
    const [lang, setLang] = useState<'it' | 'en'>(i18n.language.startsWith('en') ? 'en' : 'it');
    const [submitting, setSubmitting] = useState(false);
    const draft = useQuery({ queryKey: ['nis2', 'draft', org, x.id, stage, lang, x.updated_at], queryFn: () => incidentsApi.draft(org, x.id, stage, lang) });
    const d = openDeadline(x.deadlines, stage);
    const info = meta.stages.find((s) => s.key === stage);
    const rem = d ? remainingSeconds(d.due_at, now) : null;
    const fmt = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'full', timeStyle: 'short', timeZone: x.timezone || undefined });
    return (
        <section aria-labelledby="nis2-send-now" className="rounded-lg border-2 border-primary/40 bg-card p-4 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                    <h2 id="nis2-send-now" className="text-lg font-semibold">{t('nis2.send_now')}: {t(`nis2.stage.${stage}`)}</h2>
                    <p className="text-sm text-muted-foreground">{info?.what[lang === 'en' ? 'en' : 'it']}</p>
                    {d?.due_at && (
                        <p className="mt-1 text-sm">
                            {t('nis2.due')}: <strong>{fmt.format(new Date(d.due_at))}</strong>{d.provisional ? ` (${t('nis2.estimate')})` : ''}
                            {rem !== null && <span className="ml-2"><DeadlineBadge d={d} now={now} withStage={false} /></span>}
                        </p>
                    )}
                    {d?.state === 'to_send' && <p className="mt-1 text-sm">{t('nis2.due')}: <strong>{t('nis2.without_delay')}</strong></p>}
                    {d?.state === 'condition' && !toCSIRT(stage) && <p className="mt-1 text-sm text-status-warning">{t(`nis2.condition_help.${stage}`)}</p>}
                    {rem !== null && rem < 0 && d?.state !== 'condition' && !d?.submitted_at && <p className="mt-1 text-sm text-status-critical">{t('nis2.late_still_send', { time: formatCountdown(-rem, i18n.language) })}</p>}
                </div>
                <div role="group" aria-label={t('nis2.language')} className="inline-flex rounded-md border p-0.5">
                    {(['it', 'en'] as const).map((l) => (
                        <Button key={l} size="sm" variant={lang === l ? 'secondary' : 'ghost'} aria-pressed={lang === l} onClick={() => setLang(l)}>{l.toUpperCase()}</Button>
                    ))}
                </div>
            </div>
            <QueryState isLoading={draft.isLoading} error={draft.error} onRetry={() => void draft.refetch()} skeleton="form">
                {draft.data && <DraftView d={draft.data} />}
            </QueryState>
            <div className="mt-3 flex flex-wrap gap-2">
                <Button variant="outline" size="sm" onClick={() => void incidentsApi.draftPdf(org, x.id, stage, lang).then((b) => saveBlob(b, `${x.number.toLowerCase()}-${stage}-${lang}.pdf`))
                    .catch((e) => showApiError(e, t('nis2.pdf_failed')))}>
                    <FileText className="mr-1 size-4" aria-hidden />{t('nis2.download_pdf')}
                </Button>
                <Button variant="outline" size="sm" disabled={!draft.data}
                    onClick={() => draft.data && saveBlob(new Blob([JSON.stringify(draft.data, null, 2)], { type: 'application/json' }), `${x.number.toLowerCase()}-${stage}-${lang}.json`)}>
                    <Download className="mr-1 size-4" aria-hidden />{t('nis2.download_json')}
                </Button>
                <Button variant="outline" size="sm" disabled={!draft.data}
                    onClick={() => { if (draft.data) void navigator.clipboard?.writeText(draftText(draft.data)).then(() => toast.success(t('nis2.copied'))); }}>
                    <ClipboardCopy className="mr-1 size-4" aria-hidden />{t('nis2.copy_text')}
                </Button>
                {manager && (
                    <Button size="sm" className="ml-auto" onClick={() => setSubmitting(true)}>
                        <Send className="mr-1 size-4" aria-hidden />{t('nis2.record_submission')}
                    </Button>
                )}
            </div>
            <p className="mt-2 text-xs text-muted-foreground">{t(toCSIRT(stage) ? 'nis2.manual_submission' : `nis2.manual_${stage}`)}</p>
            {submitting && <SubmitDialog org={org} x={x} stage={stage} lang={lang} channels={meta.channels} open onOpenChange={setSubmitting} incomplete={draft.data ? !draft.data.complete : false}
                onDone={onSent} />}
        </section>
    );
}

function DraftView({ d }: { d: Draft }) {
    const { t } = useTranslation();
    const row = (f: Draft['fields'][number]) => (
        <div key={f.key} className="grid gap-1 border-b py-1.5 last:border-0 sm:grid-cols-[14rem_1fr]">
            <dt className="text-xs font-medium text-muted-foreground">{f.label}{f.required && <span aria-hidden> *</span>}</dt>
            <dd className="whitespace-pre-wrap text-sm">
                {f.value || (f.missing ? <span className="font-medium text-status-critical">{t('nis2.missing_field')}</span> : <span className="text-muted-foreground">—</span>)}
            </dd>
        </div>
    );
    return (
        <div className="mt-3 space-y-3">
            {d.complete ? (
                <p className="flex items-center gap-1 text-sm text-status-good"><CheckCircle2 className="size-4" aria-hidden />{t('nis2.draft_complete')}</p>
            ) : (
                <p className="flex items-center gap-1 text-sm text-status-warning"><AlertTriangle className="size-4" aria-hidden />{t('nis2.draft_missing', { count: d.missing.length })}</p>
            )}
            <div className="grid gap-4 lg:grid-cols-2">
                <dl aria-label={t('nis2.entity')}>{d.entity.map(row)}</dl>
                <dl aria-label={t('nis2.content')}>{d.fields.map(row)}</dl>
            </div>
            <p className="text-xs text-muted-foreground">{d.reference}</p>
        </div>
    );
}

function SubmitDialog({ org, x, stage, lang, channels, open, onOpenChange, incomplete, onDone }: {
    org: number; x: Incident; stage: Stage; lang: 'it' | 'en'; channels: string[]; open: boolean; onOpenChange: (v: boolean) => void; incomplete: boolean; onDone: () => void;
}) {
    const { t } = useTranslation();
    const [at, setAt] = useState(toLocalInput(new Date().toISOString()));
    const [protocol, setProtocol] = useState('');
    const [channel, setChannel] = useState(defaultChannel(stage));
    const [note, setNote] = useState('');
    const submit = useMutation({
        mutationFn: () => incidentsApi.submit(org, x.id, { stage, language: lang, submitted_at: fromLocalInput(at), protocol, channel, note }),
        onSuccess: (r) => { toast.success(t('nis2.recorded', { hash: r.sha256.slice(0, 12) })); onOpenChange(false); onDone(); },
        onError: (e) => showApiError(e, t('nis2.submit_failed')),
    });
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>{t('nis2.record_submission')} — {t(`nis2.stage.${stage}`)}</DialogTitle>
                    <DialogDescription>{t('nis2.record_help')}</DialogDescription>
                </DialogHeader>
                {x.drill && <p className="rounded-md bg-status-info/10 p-2 text-sm">{t('nis2.drill_submit')}</p>}
                {incomplete && <p className="rounded-md bg-status-warning/10 p-2 text-sm">{t('nis2.incomplete_submit')}</p>}
                <form id="nis2-submit" className="space-y-3" onSubmit={(e) => { e.preventDefault(); submit.mutate(); }}>
                    <div className="space-y-1">
                        <Label htmlFor="nis2-sub-at">{t('nis2.submitted_at')}</Label>
                        <Input id="nis2-sub-at" type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} required />
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="nis2-sub-proto">{t('nis2.protocol')}</Label>
                        <Input id="nis2-sub-proto" value={protocol} onChange={(e) => setProtocol(e.target.value)} placeholder={t('nis2.protocol_placeholder')} />
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="nis2-sub-ch">{t('nis2.channel')}</Label>
                        <select id="nis2-sub-ch" className={SELECT} value={channel} onChange={(e) => setChannel(e.target.value)}>
                            {[...new Set([defaultChannel(stage), ...channels])].map((c) => <option key={c} value={c}>{t(`nis2.channels.${c}`)}</option>)}
                        </select>
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="nis2-sub-note">{t('nis2.note')}</Label>
                        <Textarea id="nis2-sub-note" rows={2} value={note} onChange={(e) => setNote(e.target.value)} />
                    </div>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button type="submit" form="nis2-submit" disabled={submit.isPending}>{t('nis2.record')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

// ---- the record ---------------------------------------------------------------

function Field({ id, label, help, children, className }: { id: string; label: string; help?: string; children: React.ReactNode; className?: string }) {
    return (
        <div className={`space-y-1 ${className ?? ''}`}>
            <div className="flex items-center gap-1"><Label htmlFor={id}>{label}</Label>{help && <InfoTip>{help}</InfoTip>}</div>
            {children}
        </div>
    );
}

function DetailsTab({ org, x, meta, manager, onSave, saving }: {
    org: number; x: Incident; meta: Meta; manager: boolean; onSave: (b: IncidentInput) => void; saving: boolean;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const people = useQuery({ queryKey: ['nis2', 'people', org], queryFn: () => incidentsApi.people(org), enabled: manager });
    const init = useMemo(() => ({
        title: x.title, description: x.description, severity: x.severity, category: x.category, subcategory: x.subcategory, root_cause: x.root_cause,
        occurred: toLocalInput(x.occurred_at), detected: toLocalInput(x.detected_at), aware: toLocalInput(x.aware_at), resolved: toLocalInput(x.resolved_at),
        handler: x.handler_user_id ?? 0, services: x.affected.services ?? '', affectedDesc: x.affected.description ?? '', impact: { ...x.impact } as Impact,
        assets: x.assets.map((a) => ({ ...a })) as Asset[], iocs: x.iocs.map((i) => ({ ...i })) as IOC[], states: (x.impact.cross_border_states ?? []).join(', '),
        breachAware: toLocalInput(x.impact.personal_data_aware_at),
    }), [x]);
    const [f, setF] = useState(init);
    const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((s) => ({ ...s, [k]: v }));
    const setImpact = <K extends keyof Impact>(k: K, v: Impact[K]) => setF((s) => ({ ...s, impact: { ...s.impact, [k]: v } }));
    const cat = meta.taxonomy.categories.find((c) => c.key === f.category);
    const ro = !manager;
    // The clock of a report already sent does not move.
    const clockLocked = (x.reports ?? []).length > 0;
    const breachNotified = (x.reports ?? []).some((r) => r.stage === 'gdpr');
    const breach = f.impact.personal_data ?? '';
    const sameTime = (k: 'detected' | 'aware' | 'breachAware') => f[k] === init[k];
    const num = (v: string) => (v === '' ? undefined : Number(v));
    const save = () => {
        const impact: Impact = { ...f.impact, cross_border_states: f.states.split(',').map((s) => s.trim()).filter(Boolean),
            personal_data_aware_at: sameTime('breachAware') ? x.impact.personal_data_aware_at : fromLocalInput(f.breachAware) };
        const body: IncidentInput = {
            title: f.title, description: f.description, severity: f.severity, category: f.category, subcategory: f.subcategory, root_cause: f.root_cause,
            affected: { services: f.services, description: f.affectedDesc }, impact,
            assets: f.assets.filter((a) => a.label.trim()), iocs: f.iocs.filter((i) => i.value.trim()), handler_user_id: f.handler,
        };
        // The fields hold minutes: a time nobody touched keeps its seconds, and
        // two that show the same minute are the same time.
        const together = f.aware === f.detected;
        if (!sameTime('detected')) body.detected_at = together && sameTime('aware') ? x.aware_at : fromLocalInput(f.detected);
        if (!sameTime('aware') && !clockLocked) body.aware_at = together && sameTime('detected') ? x.detected_at : fromLocalInput(f.aware);
        if (f.occurred) body.occurred_at = fromLocalInput(f.occurred);
        if (f.resolved) body.resolved_at = fromLocalInput(f.resolved);
        onSave(body);
    };
    return (
        <form className="space-y-6" onSubmit={(e) => { e.preventDefault(); save(); }}>
            <fieldset disabled={ro} className="grid gap-4 md:grid-cols-2">
                <legend className="sr-only">{t('nis2.tab.details')}</legend>
                <Field id="d-title" label={t('nis2.f.title')} className="md:col-span-2"><Input id="d-title" value={f.title} onChange={(e) => set('title', e.target.value)} /></Field>
                <Field id="d-desc" label={t('nis2.f.description')} className="md:col-span-2">
                    <Textarea id="d-desc" rows={4} value={f.description} onChange={(e) => set('description', e.target.value)} />
                </Field>
                <Field id="d-sev" label={t('nis2.severity_label')}>
                    <select id="d-sev" className={SELECT} value={f.severity} onChange={(e) => set('severity', e.target.value as Severity)}>
                        {SEVERITIES.map((s) => <option key={s} value={s}>{t(`nis2.severity.${s}`)}</option>)}
                    </select>
                </Field>
                <Field id="d-handler" label={t('nis2.f.handler')}>
                    <select id="d-handler" className={SELECT} value={f.handler} onChange={(e) => set('handler', Number(e.target.value))}>
                        <option value={0}>—</option>
                        {(people.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                        {!people.data && x.handler_user_id && <option value={x.handler_user_id}>{x.handler}</option>}
                    </select>
                </Field>
                <Field id="d-cat" label={t('nis2.f.category')} help={meta.taxonomy.note[lang]}>
                    <select id="d-cat" className={SELECT} value={f.category} onChange={(e) => setF((s) => ({ ...s, category: e.target.value, subcategory: '' }))}>
                        <option value="">{t('nis2.f.category_unknown')}</option>
                        {meta.taxonomy.categories.map((c) => <option key={c.key} value={c.key}>{c.name[lang]}</option>)}
                    </select>
                </Field>
                <Field id="d-sub" label={t('nis2.f.subcategory')}>
                    <select id="d-sub" className={SELECT} value={f.subcategory} onChange={(e) => set('subcategory', e.target.value)} disabled={ro || !cat}>
                        <option value="">—</option>
                        {(cat?.types ?? []).map((ty) => <option key={ty.key} value={ty.key}>{ty.name[lang]}</option>)}
                    </select>
                </Field>
                <Field id="d-root" label={t('nis2.f.root_cause')}>
                    <select id="d-root" className={SELECT} value={f.root_cause} onChange={(e) => set('root_cause', e.target.value)}>
                        <option value="">{t('nis2.f.root_unknown')}</option>
                        {meta.taxonomy.root_causes.map((r) => <option key={r.key} value={r.key}>{r.name[lang]}</option>)}
                    </select>
                </Field>
                <Field id="d-acn" label={t('nis2.f.acn_class')} help={t('nis2.f.acn_class_help')}>
                    <Input id="d-acn" value={f.impact.acn_class ?? ''} onChange={(e) => setImpact('acn_class', e.target.value)} />
                </Field>
                <Field id="d-occ" label={t('nis2.occurred_at')}><Input id="d-occ" type="datetime-local" value={f.occurred} onChange={(e) => set('occurred', e.target.value)} /></Field>
                <Field id="d-det" label={t('nis2.detected_at')}><Input id="d-det" type="datetime-local" value={f.detected} onChange={(e) => set('detected', e.target.value)} /></Field>
                <Field id="d-aware" label={t('nis2.aware_at')} help={t('nis2.aware_help')}>
                    <Input id="d-aware" type="datetime-local" value={f.aware} onChange={(e) => set('aware', e.target.value)} disabled={ro || clockLocked} />
                </Field>
                <Field id="d-res" label={t('nis2.resolved_at')} help={t('nis2.resolved_help')}>
                    <Input id="d-res" type="datetime-local" value={f.resolved} onChange={(e) => set('resolved', e.target.value)} />
                </Field>
            </fieldset>
            <fieldset disabled={ro} className="grid gap-4 rounded-md border p-4 md:grid-cols-3">
                <legend className="px-1 text-sm font-semibold">{t('nis2.impact')}</legend>
                <Field id="i-svc" label={t('nis2.i.services')} className="md:col-span-3">
                    <Input id="i-svc" value={f.impact.services_disrupted ?? ''} onChange={(e) => setImpact('services_disrupted', e.target.value)} />
                </Field>
                <Field id="i-users" label={t('nis2.i.users')}><Input id="i-users" type="number" min={0} value={f.impact.users_affected ?? ''} onChange={(e) => setImpact('users_affected', num(e.target.value))} /></Field>
                <Field id="i-dur" label={t('nis2.i.duration')}><Input id="i-dur" type="number" min={0} value={f.impact.duration_minutes ?? ''} onChange={(e) => setImpact('duration_minutes', num(e.target.value))} /></Field>
                <Field id="i-fin" label={t('nis2.i.financial')}><Input id="i-fin" type="number" min={0} value={f.impact.financial_eur ?? ''} onChange={(e) => setImpact('financial_eur', num(e.target.value))} /></Field>
                <Field id="i-geo" label={t('nis2.i.geo')}>
                    <select id="i-geo" className={SELECT} value={f.impact.geographic_spread ?? ''} onChange={(e) => setImpact('geographic_spread', e.target.value as Impact['geographic_spread'])}>
                        <option value="">—</option>
                        {['local', 'regional', 'national', 'cross_border'].map((g) => <option key={g} value={g}>{t(`nis2.i.geo_${g}`)}</option>)}
                    </select>
                </Field>
                <Field id="i-mal" label={t('nis2.i.malicious')}>
                    <select id="i-mal" className={SELECT} value={f.impact.malicious ?? ''} onChange={(e) => setImpact('malicious', e.target.value as Impact['malicious'])}>
                        <option value="">—</option>
                        {(['yes', 'no', 'unknown'] as const).map((v) => <option key={v} value={v}>{t(`nis2.answer.${v}`)}</option>)}
                    </select>
                </Field>
                <Field id="i-cb" label={t('nis2.i.cross_border')}>
                    <select id="i-cb" className={SELECT} value={f.impact.cross_border === undefined ? '' : String(f.impact.cross_border)}
                        onChange={(e) => setImpact('cross_border', e.target.value === '' ? undefined : e.target.value === 'true')}>
                        <option value="">—</option>
                        <option value="false">{t('common.no')}</option>
                        <option value="true">{t('common.yes')}</option>
                    </select>
                </Field>
                {f.impact.cross_border && (
                    <Field id="i-states" label={t('nis2.i.states')} className="md:col-span-2"><Input id="i-states" value={f.states} onChange={(e) => set('states', e.target.value)} placeholder="DE, FR" /></Field>
                )}
                <Field id="i-safety" label={t('nis2.i.safety')}>
                    <select id="i-safety" className={SELECT} value={f.impact.safety ?? ''} onChange={(e) => setImpact('safety', e.target.value as Impact['safety'])}>
                        <option value="">—</option>
                        {['none', 'potential', 'actual'].map((v) => <option key={v} value={v}>{t(`nis2.i.safety_${v}`)}</option>)}
                    </select>
                </Field>
                <Field id="i-notes" label={t('nis2.i.notes')} className="md:col-span-3">
                    <Textarea id="i-notes" rows={2} value={f.impact.notes ?? ''} onChange={(e) => setImpact('notes', e.target.value)} />
                </Field>
            </fieldset>
            <fieldset disabled={ro} className="grid gap-4 rounded-md border p-4 md:grid-cols-2">
                <legend className="px-1 text-sm font-semibold">{t('nis2.pd.title')}</legend>
                <Field id="p-pd" label={t('nis2.pd.question')} help={t('nis2.pd.help')}>
                    <select id="p-pd" className={SELECT} value={breach} disabled={ro || breachNotified} onChange={(e) => setImpact('personal_data', e.target.value as Impact['personal_data'])}>
                        <option value="">{t('nis2.pd.unanswered')}</option>
                        {(['yes', 'no_risk', 'no', 'unknown'] as const).map((v) => <option key={v} value={v}>{t(`nis2.pd.${v}`)}</option>)}
                    </select>
                </Field>
                {(breach === 'yes' || breach === 'unknown') ? (
                    <Field id="p-aware" label={t('nis2.pd.aware_at')} help={t('nis2.pd.aware_help')}>
                        <Input id="p-aware" type="datetime-local" value={f.breachAware} onChange={(e) => set('breachAware', e.target.value)}
                            disabled={ro || breachNotified} />
                    </Field>
                ) : <div className="hidden md:block" />}
                {(breach === 'yes' || breach === 'no_risk') && (
                    <Field id="p-note" label={t(breach === 'no_risk' ? 'nis2.pd.why_no_risk' : 'nis2.pd.note')} className="md:col-span-2">
                        <Textarea id="p-note" rows={2} required={breach === 'no_risk'} value={f.impact.personal_data_note ?? ''} onChange={(e) => setImpact('personal_data_note', e.target.value)} />
                    </Field>
                )}
                {breach === 'yes' && (<>
                    <Field id="p-cons" label={t('nis2.pd.consequences')}>
                        <Textarea id="p-cons" rows={2} value={f.impact.personal_data_consequences ?? ''} onChange={(e) => setImpact('personal_data_consequences', e.target.value)} />
                    </Field>
                    <Field id="p-delay" label={t('nis2.pd.delay')} help={t('nis2.pd.delay_help')}>
                        <Textarea id="p-delay" rows={2} value={f.impact.personal_data_delay ?? ''} onChange={(e) => setImpact('personal_data_delay', e.target.value)} />
                    </Field>
                </>)}
                <Field id="r-notice" label={t('nis2.rcp.question')} help={t('nis2.rcp.help')}>
                    <select id="r-notice" className={SELECT} value={f.impact.recipients_notice ?? ''} onChange={(e) => setImpact('recipients_notice', e.target.value as Impact['recipients_notice'])}>
                        <option value="">{t('nis2.pd.unanswered')}</option>
                        {(['yes', 'no', 'unknown'] as const).map((v) => <option key={v} value={v}>{t(`nis2.answer.${v}`)}</option>)}
                    </select>
                </Field>
                {f.impact.recipients_notice === 'yes' && (<>
                    <Field id="r-who" label={t('nis2.rcp.who')}><Input id="r-who" value={f.impact.recipients_who ?? ''} onChange={(e) => setImpact('recipients_who', e.target.value)} /></Field>
                    <Field id="r-advice" label={t('nis2.rcp.advice')} className="md:col-span-2">
                        <Textarea id="r-advice" rows={2} value={f.impact.recipients_advice ?? ''} onChange={(e) => setImpact('recipients_advice', e.target.value)} />
                    </Field>
                </>)}
            </fieldset>
            <fieldset disabled={ro} className="space-y-3 rounded-md border p-4">
                <legend className="px-1 text-sm font-semibold">{t('nis2.affected')}</legend>
                <Field id="a-svc" label={t('nis2.a.services')}><Input id="a-svc" value={f.services} onChange={(e) => set('services', e.target.value)} /></Field>
                <Field id="a-desc" label={t('nis2.a.description')}><Textarea id="a-desc" rows={2} value={f.affectedDesc} onChange={(e) => set('affectedDesc', e.target.value)} /></Field>
                <RowsEditor label={t('nis2.a.assets')} help={t('nis2.a.assets_help')} rows={f.assets} ro={ro}
                    onChange={(rows) => set('assets', rows)} blank={{ kind: 'asset', label: '' }}
                    render={(a, upd) => (<>
                        <select aria-label={t('nis2.a.kind')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={a.kind}
                            onChange={(e) => upd({ ...a, kind: e.target.value as Asset['kind'] })}>
                            {['asset', 'system', 'service', 'site'].map((k) => <option key={k} value={k}>{t(`nis2.a.kind_${k}`)}</option>)}
                        </select>
                        <Input aria-label={t('nis2.a.label')} value={a.label} onChange={(e) => upd({ ...a, label: e.target.value })} className="flex-1" />
                    </>)} />
                <RowsEditor label={t('nis2.iocs')} help={t('nis2.iocs_help')} rows={f.iocs} ro={ro} onChange={(rows) => set('iocs', rows)} blank={{ type: 'ip', value: '' }}
                    render={(i, upd) => (<>
                        <select aria-label={t('nis2.ioc_type')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={i.type}
                            onChange={(e) => upd({ ...i, type: e.target.value })}>
                            {meta.ioc_types.map((k) => <option key={k} value={k}>{k}</option>)}
                        </select>
                        <Input aria-label={t('nis2.ioc_value')} value={i.value} onChange={(e) => upd({ ...i, value: e.target.value })} className="flex-1 font-mono" />
                        <Input aria-label={t('nis2.note')} value={i.note ?? ''} onChange={(e) => upd({ ...i, note: e.target.value })} className="w-48" placeholder={t('nis2.note')} />
                    </>)} />
            </fieldset>
            {manager && <div className="flex justify-end"><Button type="submit" disabled={saving}>{t('common.save')}</Button></div>}
            <p className="text-xs text-muted-foreground">{t('nis2.reported_by', { who: x.reporter || x.created_by, when: new Date(x.created_at).toLocaleString(i18n.language) })}</p>
        </form>
    );
}

// ---- significance ---------------------------------------------------------------

/** The criteria judged on thresholds the organization set, and which ones. */
const LEVELS_OF: Record<string, ServiceLevel['kind'] | undefined> = { acn_service_levels: 'service', acn_essential_extra: 'access' };

/** The thresholds set in the module's settings, next to the question they answer. */
function Levels({ list, manager }: { list: ServiceLevel[]; manager: boolean }) {
    const { t } = useTranslation();
    if (list.length === 0) {
        return (
            <p className="mt-1 text-xs text-status-warning">{t('nis2.sig.no_levels')}{' '}
                {manager && <Link to="/settings/modules/nis2" className="font-medium underline">{t('nis2.sig.set_levels')}</Link>}
            </p>
        );
    }
    return (
        <ul className="mt-1 list-disc pl-4 text-xs">
            {list.map((l, i) => <li key={i}><strong>{l.name}</strong>{l.measure && <> · {l.measure}</>}: {l.threshold}</li>)}
        </ul>
    );
}

function SignificanceTab({ org, x, meta, manager, onDone }: { org: number; x: Incident; meta: Meta; manager: boolean; onDone: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const [answers, setAnswers] = useState<Record<string, Answer | undefined>>(x.significance.answers ?? {});
    const [rationale, setRationale] = useState(x.significance.rationale ?? '');
    const essential = meta.entity_type === 'essential';
    const s = suggest(meta.criteria, answers, essential);
    const save = useMutation({
        mutationFn: (significant?: boolean) => incidentsApi.significance(org, x.id, {
            answers: Object.fromEntries(Object.entries(answers).filter(([, v]) => !!v)) as Record<string, Answer>, rationale, significant }),
        onSuccess: () => { toast.success(t('common.saved')); onDone(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const groups: Meta['criteria'][number]['group'][] = ['directive', 'acn', 'ir2690'];
    return (
        <div className="space-y-4">
            <p className="text-sm text-muted-foreground">{t('nis2.sig.help')}</p>
            {groups.map((g) => (
                <fieldset key={g} className="space-y-2 rounded-md border p-4" disabled={!manager}>
                    <legend className="px-1 text-sm font-semibold">{t(`nis2.sig.group_${g}`)}</legend>
                    {meta.criteria.filter((c) => c.group === g && (!c.essential_only || essential)).map((c) => (
                        <div key={c.key} className="grid gap-2 border-b pb-2 last:border-0 md:grid-cols-[1fr_auto]">
                            <div>
                                <p className="text-sm">{c.text[lang]}</p>
                                <p className="text-xs text-muted-foreground">
                                    {c.ref}{c.uncertain && <StatusBadge tone="warning" className="ml-2" dot={false}>{t('nis2.to_verify')}</StatusBadge>}
                                    {!c.binding && <StatusBadge tone="neutral" className="ml-2" dot={false}>{t('nis2.sig.guidance')}</StatusBadge>}
                                </p>
                                {c.note && <p className="text-xs text-muted-foreground">{c.note[lang]}</p>}
                                {LEVELS_OF[c.key] && <Levels list={(meta.service_levels ?? []).filter((l) => l.kind === LEVELS_OF[c.key])} manager={manager} />}
                            </div>
                            <div role="radiogroup" aria-label={c.text[lang]} className="inline-flex h-9 rounded-md border p-0.5">
                                {(['yes', 'no', 'unknown'] as const).map((v) => (
                                    <Button key={v} type="button" size="sm" role="radio" aria-checked={answers[c.key] === v} variant={answers[c.key] === v ? 'secondary' : 'ghost'}
                                        onClick={() => setAnswers((a) => ({ ...a, [c.key]: v }))}>{t(`nis2.answer.${v}`)}</Button>
                                ))}
                            </div>
                        </div>
                    ))}
                </fieldset>
            ))}
            <div className="rounded-md border p-4">
                <p className="text-sm">{t('nis2.sig.suggestion')}: <strong>{t(`nis2.sig.verdict_${s.verdict}`)}</strong></p>
                {s.unknown.length > 0 && <p className="text-xs text-muted-foreground">{t('nis2.sig.unknown_left', { count: s.unknown.length })}</p>}
                <p className="mt-1 text-xs text-muted-foreground">{t('nis2.sig.not_legal')}</p>
                {x.significant !== null && (
                    <p className="mt-2 text-sm">{t('nis2.sig.decided', { decision: t(x.significant ? 'nis2.sig.significant' : 'nis2.sig.not_significant'), who: x.significance_by ?? '' })}</p>
                )}
                <Label htmlFor="sig-rat" className="mt-3 block">{t('nis2.sig.rationale')}</Label>
                <Textarea id="sig-rat" rows={2} value={rationale} onChange={(e) => setRationale(e.target.value)} disabled={!manager} />
                {manager && (
                    <div className="mt-3 flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => save.mutate(undefined)} disabled={save.isPending}>{t('nis2.sig.save_answers')}</Button>
                        <Button variant="destructive" onClick={() => save.mutate(true)} disabled={save.isPending}>{t('nis2.sig.decide_yes')}</Button>
                        <Button variant="secondary" onClick={() => save.mutate(false)} disabled={save.isPending || reportedToCSIRT(x.reports)}>{t('nis2.sig.decide_no')}</Button>
                    </div>
                )}
            </div>
        </div>
    );
}

// ---- timeline -------------------------------------------------------------------

function TimelineTab({ org, x, meta }: { org: number; x: Incident; meta: Meta }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const tl = useQuery({ queryKey: ['nis2', 'timeline', org, x.id, x.updated_at], queryFn: () => incidentsApi.timeline(org, x.id) });
    const [kind, setKind] = useState('note');
    const [text, setText] = useState('');
    const [at, setAt] = useState('');
    const add = useMutation({
        mutationFn: () => incidentsApi.addEvent(org, x.id, { kind, text, at: fromLocalInput(at) }),
        onSuccess: () => { setText(''); setAt(''); void qc.invalidateQueries({ queryKey: ['nis2'] }); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const fmt = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'short', timeStyle: 'medium', timeZone: x.timezone || undefined });
    return (
        <div className="space-y-4">
            <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); if (text.trim()) add.mutate(); }}>
                <select aria-label={t('nis2.kind')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={kind} onChange={(e) => setKind(e.target.value)}>
                    {meta.event_kinds.map((k) => <option key={k} value={k}>{t(`nis2.kinds.${k}`)}</option>)}
                </select>
                <Input aria-label={t('nis2.when')} type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} className="w-52" />
                <Input aria-label={t('nis2.what_happened')} value={text} onChange={(e) => setText(e.target.value)} placeholder={t('nis2.what_happened')} className="min-w-64 flex-1" />
                <Button type="submit" disabled={!text.trim() || add.isPending}><Plus className="mr-1 size-4" aria-hidden />{t('common.add')}</Button>
            </form>
            <QueryState isLoading={tl.isLoading} error={tl.error}>
                <ol className="relative space-y-3 border-l pl-4">
                    {(tl.data ?? []).map((e) => (
                        <li key={e.id} className="text-sm">
                            <span className="absolute -left-1.5 mt-1.5 size-3 rounded-full border bg-background" aria-hidden />
                            <div className="text-xs text-muted-foreground">{fmt.format(new Date(e.at))} · {t(`nis2.kinds.${e.kind}`, { defaultValue: e.kind })} · {e.by}</div>
                            <div className="whitespace-pre-wrap">{e.text || (e.kind === 'status' ? `${String(e.details.from)} → ${String(e.details.to)}` : '')}</div>
                        </li>
                    ))}
                </ol>
            </QueryState>
        </div>
    );
}

// ---- actions --------------------------------------------------------------------

function ActionsTab({ org, x, manager, me }: { org: number; x: Incident; manager: boolean; me: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['nis2', 'actions', org, x.id], queryFn: () => incidentsApi.actions(org, x.id) });
    const people = useQuery({ queryKey: ['nis2', 'people', org], queryFn: () => incidentsApi.people(org), enabled: manager });
    const [phase, setPhase] = useState<Phase>('containment');
    const [title, setTitle] = useState('');
    const save = useMutation({
        mutationFn: ({ body, aid }: { body: Partial<Action>; aid?: number }) => incidentsApi.saveAction(org, x.id, body, aid),
        onSuccess: () => { setTitle(''); void qc.invalidateQueries({ queryKey: ['nis2'] }); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    return (
        <div className="space-y-4">
            <p className="text-sm text-muted-foreground">{t('nis2.act.help')}</p>
            {manager && (
                <form className="flex flex-wrap gap-2" onSubmit={(e) => { e.preventDefault(); if (title.trim()) save.mutate({ body: { phase, title } }); }}>
                    <select aria-label={t('nis2.act.phase')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={phase} onChange={(e) => setPhase(e.target.value as Phase)}>
                        {(['containment', 'eradication', 'recovery', 'lessons'] as Phase[]).map((p) => <option key={p} value={p}>{t(`nis2.act.phases.${p}`)}</option>)}
                    </select>
                    <Input aria-label={t('nis2.act.title')} value={title} onChange={(e) => setTitle(e.target.value)} placeholder={t('nis2.act.placeholder')} className="min-w-64 flex-1" />
                    <Button type="submit" disabled={!title.trim() || save.isPending}><Plus className="mr-1 size-4" aria-hidden />{t('common.add')}</Button>
                </form>
            )}
            <QueryState isLoading={list.isLoading} error={list.error}>
                {(list.data ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('nis2.act.empty')}</p> : (
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('nis2.act.phase')}</TableHead><TableHead>{t('nis2.act.title')}</TableHead><TableHead>{t('nis2.act.owner')}</TableHead>
                                <TableHead>{t('nis2.act.due')}</TableHead><TableHead>{t('nis2.act.status')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>{(list.data ?? []).map((a) => (
                                <TableRow key={a.id}>
                                    <TableCell className="text-sm">{t(`nis2.act.phases.${a.phase}`)}</TableCell>
                                    <TableCell className="min-w-64 text-sm">{a.title}</TableCell>
                                    <TableCell className="text-sm">
                                        {manager ? (
                                            <select aria-label={t('nis2.act.owner')} className="h-8 max-w-48 rounded-md border border-input bg-background px-2 text-sm" value={a.owner_id ?? 0}
                                                onChange={(e) => save.mutate({ aid: a.id, body: { owner_id: Number(e.target.value) } })}>
                                                <option value={0}>—</option>
                                                {(people.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                                            </select>
                                        ) : (a.owner || '—')}
                                    </TableCell>
                                    <TableCell>
                                        {manager ? <Input type="date" className="h-8 w-40" value={a.due_at ?? ''} aria-label={t('nis2.act.due')}
                                            onChange={(e) => save.mutate({ aid: a.id, body: { due_at: e.target.value } })} /> : <span className="text-sm">{a.due_at ?? '—'}</span>}
                                        {a.overdue && <StatusBadge tone="critical" className="mt-1">{t('nis2.act.late')}</StatusBadge>}
                                    </TableCell>
                                    <TableCell>
                                        <select aria-label={t('nis2.act.status')} disabled={!manager && a.owner_id !== me} className="h-8 rounded-md border border-input bg-background px-2 text-sm"
                                            value={a.status} onChange={(e) => save.mutate({ aid: a.id, body: { status: e.target.value as Action['status'] } })}>
                                            {(['open', 'in_progress', 'done', 'cancelled'] as const).map((s) => <option key={s} value={s}>{t(`nis2.act.statuses.${s}`)}</option>)}
                                        </select>
                                    </TableCell>
                                </TableRow>
                            ))}</TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
        </div>
    );
}

// ---- evidence -------------------------------------------------------------------

function EvidenceTab({ org, x, manager }: { org: number; x: Incident; manager: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['nis2', 'evidence', org, x.id], queryFn: () => incidentsApi.evidence(org, x.id) });
    const [note, setNote] = useState('');
    const upload = useMutation({
        mutationFn: (file: File) => {
            const fd = new FormData();
            fd.append('file', file);
            fd.append('note', note);
            fd.append('client_id', `${file.name}-${file.size}-${file.lastModified}`);
            return incidentsApi.uploadEvidence(org, x.id, fd);
        },
        onSuccess: () => { setNote(''); void qc.invalidateQueries({ queryKey: ['nis2'] }); },
        onError: (e) => showApiError(e, t('nis2.ev.upload_failed')),
    });
    const del = useMutation({
        mutationFn: (eid: number) => incidentsApi.deleteEvidence(org, x.id, eid),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['nis2'] }),
        onError: (e) => showApiError(e, t('nis2.ev.delete_failed')),
    });
    const nf = new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 1 });
    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-end gap-2">
                <Input aria-label={t('nis2.note')} value={note} onChange={(e) => setNote(e.target.value)} placeholder={t('nis2.ev.note')} className="min-w-64 flex-1" />
                <label className="inline-flex h-9 cursor-pointer items-center rounded-md border px-3 text-sm hover:bg-muted">
                    <Upload className="mr-1 size-4" aria-hidden />{upload.isPending ? t('common.loading') : t('nis2.ev.upload')}
                    <input type="file" className="sr-only" onChange={(e) => { const f = e.target.files?.[0]; if (f) upload.mutate(f); e.target.value = ''; }} />
                </label>
            </div>
            <p className="text-xs text-muted-foreground">{t('nis2.ev.help')}</p>
            <QueryState isLoading={list.isLoading} error={list.error}>
                {(list.data ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('nis2.ev.empty')}</p> : (
                    <ul className="divide-y rounded-md border">
                        {(list.data ?? []).map((e) => (
                            <li key={e.id} className="flex flex-wrap items-center gap-2 p-2 text-sm">
                                <button type="button" className="font-medium hover:underline" onClick={() => void incidentsApi.evidenceBlob(org, x.id, e.id).then((b) => saveBlob(b, e.filename))}>{e.filename}</button>
                                <span className="text-xs text-muted-foreground">{nf.format(e.size / 1024)} kB · {e.uploaded_by} · SHA-256 <code>{e.sha256.slice(0, 16)}…</code></span>
                                {e.note && <span className="text-xs">{e.note}</span>}
                                {manager && <Button variant="ghost" size="sm" className="ml-auto" aria-label={t('common.delete')} onClick={() => del.mutate(e.id)}><Trash2 className="size-4" aria-hidden /></Button>}
                            </li>
                        ))}
                    </ul>
                )}
            </QueryState>
        </div>
    );
}

// ---- reports sent ----------------------------------------------------------------

function ReportsTab({ org, x, manager, onDone }: { org: number; x: Incident; manager: boolean; onDone: () => void }) {
    const { t, i18n } = useTranslation();
    const [due, setDue] = useState('');
    const [verify, setVerify] = useState<Record<number, boolean>>({});
    const request = useMutation({
        mutationFn: () => incidentsApi.requestIntermediate(org, x.id, { due_at: fromLocalInput(due) as string }),
        onSuccess: () => { setDue(''); onDone(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const fmt = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'short', timeStyle: 'short', timeZone: x.timezone || undefined });
    const reports = x.reports ?? [];
    return (
        <div className="space-y-4">
            {reports.length === 0 ? <p className="text-sm text-muted-foreground">{t('nis2.rep.empty')}</p> : (
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2.rep.stage')}</TableHead><TableHead>{t('nis2.submitted_at')}</TableHead><TableHead>{t('nis2.protocol')}</TableHead>
                            <TableHead>{t('nis2.rep.by')}</TableHead><TableHead>{t('nis2.rep.fingerprint')}</TableHead><TableHead />
                        </TableRow></TableHeader>
                        <TableBody>{reports.map((r) => (
                            <TableRow key={r.id}>
                                <TableCell className="text-sm">{t(`nis2.stage.${r.stage}`)}{r.drill && <StatusBadge tone="info" className="ml-2">{t('nis2.drill')}</StatusBadge>}</TableCell>
                                <TableCell className="text-sm">{fmt.format(new Date(r.submitted_at))}</TableCell>
                                <TableCell className="text-sm">{r.protocol || '—'} <span className="text-xs text-muted-foreground">({t(`nis2.channels.${r.channel}`, { defaultValue: r.channel })})</span></TableCell>
                                <TableCell className="text-sm">{r.submitted_by}</TableCell>
                                <TableCell className="text-xs">
                                    <code title={r.sha256}>{r.sha256.slice(0, 16)}…</code>
                                    {r.audit_seq && <span className="ml-1 text-muted-foreground">· audit #{r.audit_seq}</span>}
                                    {verify[r.id] !== undefined && (verify[r.id]
                                        ? <StatusBadge tone="good" className="ml-2">{t('nis2.rep.intact')}</StatusBadge>
                                        : <StatusBadge tone="critical" className="ml-2">{t('nis2.rep.altered')}</StatusBadge>)}
                                </TableCell>
                                <TableCell className="whitespace-nowrap text-right">
                                    <Button variant="ghost" size="sm" onClick={() => void incidentsApi.report(org, x.id, r.id).then((s) => setVerify((v) => ({ ...v, [r.id]: s.valid && s.in_audit })))}>
                                        {t('nis2.rep.verify')}
                                    </Button>
                                    <Button variant="ghost" size="sm" aria-label={t('nis2.download_pdf')}
                                        onClick={() => void incidentsApi.reportPdf(org, x.id, r.id).then((b) => saveBlob(b, `${x.number.toLowerCase()}-${r.stage}-${r.id}.pdf`))}>
                                        <FileText className="size-4" aria-hidden />
                                    </Button>
                                </TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table>
                </div>
            )}
            {manager && (
                <form className="flex flex-wrap items-end gap-2 rounded-md border p-4" onSubmit={(e) => { e.preventDefault(); if (due) request.mutate(); }}>
                    <div className="space-y-1">
                        <Label htmlFor="rep-due">{t('nis2.rep.intermediate_due')}</Label>
                        <Input id="rep-due" type="datetime-local" value={due} onChange={(e) => setDue(e.target.value)} />
                    </div>
                    <Button type="submit" variant="outline" disabled={!due || request.isPending}>{t('nis2.rep.intermediate_request')}</Button>
                    <p className="w-full text-xs text-muted-foreground">{t('nis2.rep.intermediate_help')}</p>
                </form>
            )}
        </div>
    );
}

// ---- lessons learned -------------------------------------------------------------

function LessonsTab({ x, manager, onSave, saving }: { x: Incident; manager: boolean; onSave: (b: IncidentInput) => void; saving: boolean }) {
    const { t } = useTranslation();
    const [l, setL] = useState(x.lessons);
    const [asm, setAsm] = useState(x.assessment_id ? String(x.assessment_id) : '');
    const gaps = l.gaps ?? [];
    return (
        <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); onSave({ lessons: l, assessment_id: asm ? Number(asm) : 0 } as IncidentInput); }}>
            <p className="text-sm text-muted-foreground">{t('nis2.les.help')}</p>
            <fieldset disabled={!manager} className="grid gap-4 md:grid-cols-2">
                {(['summary', 'root_cause', 'what_worked', 'improve'] as const).map((k) => (
                    <Field key={k} id={`l-${k}`} label={t(`nis2.les.${k}`)}>
                        <Textarea id={`l-${k}`} rows={3} value={l[k] ?? ''} onChange={(e) => setL({ ...l, [k]: e.target.value })} />
                    </Field>
                ))}
                <Field id="l-asm" label={t('nis2.les.assessment')} help={t('nis2.les.assessment_help')}>
                    <Input id="l-asm" type="number" min={0} value={asm} onChange={(e) => setAsm(e.target.value)} />
                </Field>
                <div className="flex items-end text-sm">{x.assessment_id && <Link className="underline" to={`/assessments/${x.assessment_id}`}>{x.assessment_number || `#${x.assessment_id}`}</Link>}</div>
            </fieldset>
            <RowsEditor label={t('nis2.les.gaps')} help={t('nis2.les.gaps_help')} rows={gaps} ro={!manager} blank={{ framework: 'nis2', question_id: '', note: '' }}
                onChange={(rows) => setL({ ...l, gaps: rows })}
                render={(g, upd) => (<>
                    <Input aria-label={t('nis2.les.question')} value={g.question_id ?? ''} onChange={(e) => upd({ ...g, question_id: e.target.value })} className="w-40 font-mono" placeholder="NIS2-B-01" />
                    <Input aria-label={t('nis2.note')} value={g.note} onChange={(e) => upd({ ...g, note: e.target.value })} className="flex-1" />
                </>)} />
            {manager && <div className="flex justify-end"><Button type="submit" disabled={saving}>{t('common.save')}</Button></div>}
        </form>
    );
}
