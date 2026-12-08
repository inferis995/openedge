import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, Circle, FileDown, Plus } from 'lucide-react';
import { toast } from 'sonner';
import { qualityApi, type ActionKind, type Capa, type CapaAction, type CapaInput, type CapaTransition } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { CAPA_STEPS, capaNext } from '@/lib/qualityNc';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { fmtTime } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';
import { Attachments, CapaStatusBadge, PersonSelect } from './common';
import { useQualityRole } from './hooks';
import { FiveWhys, Ishikawa } from './RootCause';

function Discipline({ d, title, children, done }: { d: string; title: string; children: React.ReactNode; done?: boolean }) {
    return (
        <section className="space-y-2 rounded-lg border p-3" aria-label={`${d} ${title}`}>
            <h4 className="flex items-center gap-2 text-sm font-semibold">
                <span className={cn('rounded px-1.5 py-0.5 font-mono text-xs', done ? 'bg-status-good/15 text-status-good' : 'bg-muted')}>{d}</span>{title}
            </h4>
            {children}
        </section>
    );
}

function ActionRow({ capa, a, canEdit, me }: { capa: Capa; a: CapaAction; canEdit: boolean; me: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [evidence, setEvidence] = useState(a.evidence);
    const mine = a.owner_id === me;
    const save = useMutation({
        mutationFn: (patch: Partial<CapaAction>) => qualityApi.saveAction(capa.id, { id: a.id, ...patch }),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['qcapa', capa.id] }),
        onError: (e) => showApiError(e, t('qnc.capa.action_failed')),
    });
    const closed = capa.status === 'closed' || capa.status === 'cancelled';
    return (
        <li className="space-y-2 rounded-md border p-2">
            <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0">
                    <div className="flex items-center gap-2 text-sm font-medium">
                        {a.status === 'done' ? <CheckCircle2 className="h-4 w-4 text-status-good" aria-hidden /> : <Circle className="h-4 w-4 text-muted-foreground" aria-hidden />}
                        {a.description}
                    </div>
                    <div className="text-xs text-muted-foreground">
                        {a.owner || t('qnc.nobody')}{a.due_at && ` · ${t('qnc.due')} ${new Date(a.due_at).toLocaleDateString()}`}
                        {a.done_at && ` · ${t('qnc.capa.done_by', { who: a.done_by, at: fmtTime(a.done_at) })}`}
                    </div>
                </div>
                <div className="flex gap-1">
                    {a.overdue && <ToneBadge tone="critical">{t('qnc.overdue')}</ToneBadge>}
                    <ToneBadge tone={a.status === 'done' ? 'good' : a.status === 'cancelled' ? 'neutral' : 'warning'}>{t(`qnc.capa.action_status.${a.status}`)}</ToneBadge>
                </div>
            </div>
            {!closed && (canEdit || mine) && a.status === 'open' && (
                <div className="flex flex-wrap items-end gap-2">
                    <Input className="min-w-48 flex-1" aria-label={t('qnc.capa.evidence')} placeholder={t('qnc.capa.evidence_placeholder')} value={evidence} onChange={(e) => setEvidence(e.target.value)} />
                    <Button size="sm" disabled={save.isPending} onClick={() => save.mutate({ status: 'done', evidence })}>{t('qnc.capa.mark_done')}</Button>
                    {canEdit && <Button size="sm" variant="ghost" onClick={() => save.mutate({ status: 'cancelled' })}>{t('qnc.capa.drop_action')}</Button>}
                </div>
            )}
            {a.evidence && a.status === 'done' && <p className="text-sm"><span className="text-muted-foreground">{t('qnc.capa.evidence')}:</span> {a.evidence}</p>}
            <Attachments path={`/capa/${capa.id}/actions/${a.id}`} list={a.attachments ?? []} queryKey={['qcapa', capa.id]} canRemove={() => canEdit || mine} />
        </li>
    );
}

function NewAction({ capa, kind }: { capa: Capa; kind: ActionKind }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [desc, setDesc] = useState('');
    const [owner, setOwner] = useState<number | ''>('');
    const [due, setDue] = useState('');
    const add = useMutation({
        mutationFn: () => qualityApi.saveAction(capa.id, { kind, description: desc, owner_id: owner || undefined,
            due_at: due ? new Date(`${due}T23:59:00`).toISOString() : undefined }),
        onSuccess: () => { setDesc(''); setOwner(''); setDue(''); qc.invalidateQueries({ queryKey: ['qcapa', capa.id] }); },
        onError: (e) => showApiError(e, t('qnc.capa.action_failed')),
    });
    return (
        <form className="grid gap-2 sm:grid-cols-[2fr_1fr_auto_auto]" onSubmit={(e) => { e.preventDefault(); if (desc.trim()) add.mutate(); }}>
            <Input aria-label={t('qnc.capa.new_action', { kind: t(`qnc.capa.kind_action.${kind}`) })} placeholder={t('qnc.capa.new_action', { kind: t(`qnc.capa.kind_action.${kind}`) })}
                value={desc} onChange={(e) => setDesc(e.target.value)} />
            <PersonSelect value={owner} onChange={setOwner} />
            <Input type="date" aria-label={t('qnc.due')} value={due} onChange={(e) => setDue(e.target.value)} />
            <Button type="submit" size="sm" className="h-10 gap-1" disabled={!desc.trim() || add.isPending}><Plus className="h-4 w-4" aria-hidden />{t('qnc.add')}</Button>
        </form>
    );
}

/** A CAPA as an 8D: the steps on top, each discipline below, the next
 * step as the main button. */
export default function CapaDetail({ id }: { id: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const role = useQualityRole();
    const { data: c, isLoading, error, refetch } = useQuery({ queryKey: ['qcapa', id], queryFn: () => qualityApi.capa(id) });
    const [draft, setDraft] = useState<CapaInput>({});
    const [effect, setEffect] = useState<null | { result: 'effective' | 'not_effective'; notes: string }>(null);
    const save = useMutation({
        mutationFn: () => qualityApi.updateCapa(id, draft),
        onSuccess: () => { setDraft({}); qc.invalidateQueries({ queryKey: ['qcapa', id] }); qc.invalidateQueries({ queryKey: ['qcapa-list'] }); toast.success(t('qnc.saved')); },
        onError: (e) => showApiError(e, t('qnc.capa.save_failed')),
    });
    const move = useMutation({
        mutationFn: ({ action, result, notes }: { action: CapaTransition; result?: string; notes?: string }) => qualityApi.transition(id, action, { result, notes }),
        onSuccess: () => { setEffect(null); qc.invalidateQueries({ queryKey: ['qcapa', id] }); qc.invalidateQueries({ queryKey: ['qcapa-list'] }); },
        onError: (e) => showApiError(e, t('qnc.capa.move_failed')),
    });
    const pdf = useMutation({
        mutationFn: () => qualityApi.report8D(id, i18n.language === 'en' ? 'en' : 'it'),
        onSuccess: (b) => saveBlob(b, `${c?.number ?? 'capa'}-8d.pdf`),
        onError: (e) => showApiError(e, t('qnc.capa.pdf_failed')),
    });
    if (isLoading) return <PageSkeleton variant="form" rows={8} />;
    if (error || !c) return <ErrorState error={error} onRetry={() => void refetch()} />;
    const closed = c.status === 'closed' || c.status === 'cancelled';
    const canEdit = !closed && (role.manager || c.owner_id === role.userId);
    const v = <K extends keyof CapaInput>(k: K, cur: NonNullable<CapaInput[K]>): NonNullable<CapaInput[K]> => (draft[k] ?? cur) as NonNullable<CapaInput[K]>;
    const set = (patch: CapaInput) => setDraft((d) => ({ ...d, ...patch }));
    const dirty = Object.keys(draft).length > 0;
    const next = capaNext({ ...c, root_cause: v('root_cause', c.root_cause) });
    const stepIndex = CAPA_STEPS.findIndex((s) => s.status === c.status);
    const actions = (k: ActionKind) => (c.actions ?? []).filter((a) => a.kind === k);
    const actionBlock = (k: ActionKind) => (
        <>
            <ul className="space-y-2">{actions(k).map((a) => <ActionRow key={a.id} capa={c} a={a} canEdit={canEdit} me={role.userId} />)}</ul>
            {actions(k).length === 0 && <p className="text-sm text-muted-foreground">{t('qnc.capa.no_actions')}</p>}
            {canEdit && <NewAction capa={c} kind={k} />}
        </>
    );
    const runNext = () => {
        if (!next) return;
        if (next === 'effectiveness') setEffect({ result: 'effective', notes: '' });
        else move.mutate({ action: next });
    };
    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0 space-y-1">
                    <div className="font-mono text-xs text-muted-foreground">{c.number} · {t(`qnc.capa.kind.${c.kind}`)}</div>
                    <h3 className="text-lg font-semibold">{c.title}</h3>
                    <div className="flex flex-wrap gap-1"><CapaStatusBadge status={c.status} />{c.overdue && <ToneBadge tone="critical">{t('qnc.overdue')}</ToneBadge>}</div>
                </div>
                <div className="flex flex-wrap gap-2">
                    <Button size="sm" variant="outline" className="gap-1" disabled={pdf.isPending} onClick={() => pdf.mutate()}><FileDown className="h-4 w-4" aria-hidden />{t('qnc.capa.pdf')}</Button>
                    {next && (next !== 'close' || role.manager) && (role.manager || c.owner_id === role.userId) && (
                        <Button size="sm" disabled={move.isPending || dirty} title={dirty ? t('qnc.capa.save_first') : undefined} onClick={runNext}>{t(`qnc.capa.next.${next}`)}</Button>
                    )}
                    {role.manager && !closed && <Button size="sm" variant="ghost" onClick={() => move.mutate({ action: 'cancel' })}>{t('qnc.capa.cancel')}</Button>}
                </div>
            </div>
            <ol className="grid grid-cols-5 gap-1" aria-label={t('qnc.capa.steps')}>
                {CAPA_STEPS.map((s, i) => (
                    <li key={s.status} aria-current={i === stepIndex ? 'step' : undefined}
                        className={cn('rounded-md border px-2 py-1 text-center text-xs', i < stepIndex || c.status === 'closed' ? 'border-status-good/40 bg-status-good/10' : i === stepIndex ? 'border-primary bg-primary/10 font-semibold' : 'text-muted-foreground')}>
                        <div className="font-mono">{s.d}</div><div className="truncate">{t(`qnc.capa.status.${s.status}`)}</div>
                    </li>
                ))}
            </ol>
            {c.status === 'verification' && c.effectiveness_due_at && !c.effectiveness_result && (
                <p className="rounded-md bg-status-info/10 p-2 text-sm">{t('qnc.capa.check_on', { date: new Date(c.effectiveness_due_at).toLocaleDateString() })}</p>
            )}
            {dirty && canEdit && (
                <div className="sticky top-0 z-10 flex items-center justify-between gap-2 rounded-md border bg-background/95 p-2 shadow-sm">
                    <span className="text-sm">{t('qnc.unsaved')}</span>
                    <div className="flex gap-2"><Button size="sm" variant="outline" onClick={() => setDraft({})}>{t('common.cancel')}</Button>
                        <Button size="sm" disabled={save.isPending} onClick={() => save.mutate()}>{t('qnc.save')}</Button></div>
                </div>
            )}
            <div className="grid gap-3 lg:grid-cols-2">
                <Discipline d="D1" title={t('qnc.capa.d1')} done={c.team.length > 0}>
                    <div className="grid gap-2 sm:grid-cols-2">
                        <div className="grid gap-1"><Label htmlFor="capa-owner">{t('qnc.owner')}</Label>
                            {role.manager && !closed ? <PersonSelect id="capa-owner" value={(draft.owner_id ?? c.owner_id ?? '') as number | ''} onChange={(x) => set({ owner_id: x || null })} />
                                : <span className="text-sm">{c.owner || '—'}</span>}</div>
                        <div className="grid gap-1"><Label htmlFor="capa-due">{t('qnc.due')}</Label>
                            <Input id="capa-due" type="date" disabled={!role.manager || closed} value={(draft.due_at ?? c.due_at ?? '').slice(0, 10)}
                                onChange={(e) => set({ due_at: e.target.value ? new Date(`${e.target.value}T23:59:00`).toISOString() : null })} /></div>
                    </div>
                    <Label htmlFor="capa-team">{t('qnc.capa.team')}</Label>
                    <Textarea id="capa-team" rows={2} readOnly={!canEdit} placeholder={t('qnc.capa.team_placeholder')} value={v('team', c.team).join('\n')}
                        onChange={(e) => set({ team: e.target.value.split('\n').map((x) => x.trim()).filter(Boolean) })} />
                </Discipline>
                <Discipline d="D2" title={t('qnc.capa.d2')} done={!!c.problem}>
                    <Textarea rows={3} readOnly={!canEdit} aria-label={t('qnc.capa.d2')} placeholder={t('qnc.capa.problem_placeholder')} value={v('problem', c.problem)} onChange={(e) => set({ problem: e.target.value })} />
                    <div className="text-xs text-muted-foreground">{t('qnc.capa.ncs')}</div>
                    <ul className="flex flex-wrap gap-2">{c.ncs.map((n) => (
                        <li key={n.id}><Link className="rounded border px-2 py-1 text-xs underline" to={`/quality/nc?nc=${n.id}`}>{n.number} · {n.title}</Link></li>
                    ))}{c.ncs.length === 0 && <li className="text-sm text-muted-foreground">—</li>}</ul>
                </Discipline>
                <Discipline d="D3" title={t('qnc.capa.d3')} done={!!c.containment || actions('containment').length > 0}>
                    <Textarea rows={2} readOnly={!canEdit} aria-label={t('qnc.capa.d3')} placeholder={t('qnc.capa.containment_placeholder')} value={v('containment', c.containment)} onChange={(e) => set({ containment: e.target.value })} />
                    {actionBlock('containment')}
                </Discipline>
                <Discipline d="D4" title={t('qnc.capa.d4')} done={!!c.root_cause}>
                    <Label>{t('qnc.rca.five_whys')}</Label>
                    <FiveWhys value={v('whys', c.whys)} onChange={(w) => set({ whys: w })} readOnly={!canEdit} />
                    <Label htmlFor="capa-root">{t('qnc.capa.root_cause')}</Label>
                    <Textarea id="capa-root" rows={2} readOnly={!canEdit} placeholder={t('qnc.capa.root_placeholder')} value={v('root_cause', c.root_cause)} onChange={(e) => set({ root_cause: e.target.value })} />
                </Discipline>
            </div>
            <Discipline d="D4" title={t('qnc.rca.ishikawa')} done={Object.values(c.ishikawa).some((x) => (x ?? []).length > 0)}>
                <Ishikawa value={v('ishikawa', c.ishikawa)} onChange={(x) => set({ ishikawa: x })} problem={v('problem', c.problem) || c.title} readOnly={!canEdit} />
            </Discipline>
            <div className="grid gap-3 lg:grid-cols-2">
                <Discipline d="D5–D6" title={t('qnc.capa.d5')} done={actions('corrective').some((a) => a.status === 'done')}>{actionBlock('corrective')}</Discipline>
                <Discipline d="D7" title={t('qnc.capa.d7')} done={c.effectiveness_result === 'effective'}>
                    {actionBlock('preventive')}
                    <div className="grid gap-1 pt-2">
                        <Label htmlFor="capa-eff">{t('qnc.capa.effectiveness_days')}</Label>
                        <Input id="capa-eff" type="number" min={0} max={730} className="w-32" readOnly={!canEdit} value={v('effectiveness_days', c.effectiveness_days)}
                            onChange={(e) => set({ effectiveness_days: Number(e.target.value) || 0 })} />
                    </div>
                    {c.effectiveness_result && (
                        <p className="text-sm">{t(`qnc.capa.result.${c.effectiveness_result}`)} · {c.effectiveness_by} {c.effectiveness_at && fmtTime(c.effectiveness_at)}
                            {c.effectiveness_notes && <span className="block text-muted-foreground">{c.effectiveness_notes}</span>}</p>
                    )}
                </Discipline>
            </div>
            <Discipline d="D8" title={t('qnc.capa.d8')} done={c.status === 'closed'}>
                <Textarea rows={2} readOnly={!canEdit} aria-label={t('qnc.capa.d8')} placeholder={t('qnc.capa.recognition_placeholder')} value={v('recognition', c.recognition)} onChange={(e) => set({ recognition: e.target.value })} />
                {c.closed_at && <p className="text-sm text-muted-foreground">{t('qnc.capa.closed_by', { who: c.closed_by, at: fmtTime(c.closed_at) })}{c.close_signature_id ? ` · ${t('qnc.signed')}` : ''}</p>}
            </Discipline>
            <section className="space-y-2"><h4 className="text-sm font-semibold">{t('qnc.attachments')}</h4>
                <Attachments path={`/capa/${c.id}`} list={c.attachments ?? []} queryKey={['qcapa', id]} canRemove={() => canEdit} /></section>
            <CustomFieldsCard key={`${c.id}-${c.status}`} entity="capa" id={c.id} compact title={t('qnc.custom_fields')} />
            {effect && (
                <Dialog open onOpenChange={(o) => !o && setEffect(null)}>
                    <DialogContent className="max-w-md">
                        <DialogHeader><DialogTitle>{t('qnc.capa.next.effectiveness')}</DialogTitle></DialogHeader>
                        <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label={t('qnc.capa.next.effectiveness')}>
                            {(['effective', 'not_effective'] as const).map((r) => (
                                <Button key={r} type="button" role="radio" aria-checked={effect.result === r} variant={effect.result === r ? 'default' : 'outline'}
                                    onClick={() => setEffect({ ...effect, result: r })}>{t(`qnc.capa.result.${r}`)}</Button>
                            ))}
                        </div>
                        <Textarea rows={3} aria-label={t('qnc.note')} placeholder={t('qnc.capa.effect_placeholder')} value={effect.notes} onChange={(e) => setEffect({ ...effect, notes: e.target.value })} />
                        {effect.result === 'not_effective' && <p className="text-sm text-muted-foreground">{t('qnc.capa.not_effective_hint')}</p>}
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setEffect(null)}>{t('common.cancel')}</Button>
                            <Button disabled={move.isPending || !effect.notes.trim()} onClick={() => move.mutate({ action: 'effectiveness', result: effect.result, notes: effect.notes })}>{t('qnc.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </div>
    );
}
