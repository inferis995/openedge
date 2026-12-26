import { useId, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus } from '@/components/icons';
import { toast } from 'sonner';
import { qualityApi, type ActionKind, type Capa, type CapaAction, type CapaInput, type CapaTransition } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Textarea } from '@/components/ui/textarea';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { CAPA_STEPS, capaNext } from '@/lib/qualityNc';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { fmtWhen, toLocalInput } from '@/lib/mesFormat';
import { Attachments, CapaStatusBadge, DueDate, PersonSelect, StepStrip } from './common';
import { useQualityRole } from './hooks';
import { FiveWhys, Ishikawa } from './RootCause';

const day = (iso?: string | null) => (iso ? toLocalInput(new Date(iso)).slice(0, 10) : '');
const endOf = (date: string) => new Date(`${date}T23:59:00`).toISOString();

/** A discipline of the 8D: its number and name on the left, what was written on the right. */
function Discipline({ d, title, children }: { d: string; title: string; children: ReactNode }) {
    const id = useId();
    return (
        <section aria-labelledby={id} className="grid gap-x-6 gap-y-3 border-t py-5 lg:grid-cols-[11rem_minmax(0,1fr)]">
            <h3 id={id} className="text-sm font-semibold"><span className="mr-1.5 text-muted-foreground lg:mr-0 lg:block">{d}</span>{title}</h3>
            <div className="min-w-0 space-y-4">{children}</div>
        </section>
    );
}

/** What was written: a field for whoever may change it, plain text for the others. */
function Written({ label, value, onChange, readOnly, placeholder, rows = 3, hidden, id }: {
    label: string; value: string; onChange: (v: string) => void; readOnly: boolean; placeholder: string; rows?: number; id: string;
    /** The section's own heading already says the label. */
    hidden?: boolean;
}) {
    if (readOnly) {
        return (
            <div className="space-y-1 text-sm">
                {!hidden && <p className="font-medium">{label}</p>}
                {value ? <p className="max-w-[80ch] whitespace-pre-wrap">{value}</p> : <p className="text-muted-foreground">–</p>}
            </div>
        );
    }
    const area = <Textarea id={id} rows={rows} aria-label={hidden ? label : undefined} placeholder={placeholder} value={value} onChange={(e) => onChange(e.target.value)} />;
    return hidden ? area : <Field label={label} htmlFor={id}>{area}</Field>;
}

/** The team, a name per line. The text is kept as typed: read back from the
 * list, a line still empty would vanish under the cursor. */
function Team({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
    const { t } = useTranslation();
    const parse = (s: string) => s.split('\n').map((x) => x.trim()).filter(Boolean);
    const [text, setText] = useState(value.join('\n'));
    if (parse(text).join('\n') !== value.join('\n')) setText(value.join('\n'));
    return (
        <Field label={t('qnc.capa.team')} htmlFor="capa-team" hint={t('qnc.capa.team_hint')}>
            <Textarea id="capa-team" rows={3} placeholder={t('qnc.capa.team_placeholder')} value={text}
                onChange={(e) => { setText(e.target.value); onChange(parse(e.target.value)); }} />
        </Field>
    );
}

function ActionRow({ capa, a, canEdit, me }: { capa: Capa; a: CapaAction; canEdit: boolean; me: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [evidence, setEvidence] = useState(a.evidence);
    const [closing, setClosing] = useState(false);
    const mine = a.owner_id === me;
    const save = useMutation({
        mutationFn: (patch: Partial<CapaAction>) => qualityApi.saveAction(capa.id, { id: a.id, ...patch }),
        onSuccess: () => { setClosing(false); qc.invalidateQueries({ queryKey: ['qcapa', capa.id] }); },
        onError: (e) => showApiError(e, t('qnc.capa.action_failed')),
    });
    const closed = capa.status === 'closed' || capa.status === 'cancelled';
    const mayDo = !closed && (canEdit || mine) && a.status === 'open';
    const drop = async () => {
        if (await confirmAction({ title: t('qnc.capa.drop_action_q'), description: a.description, destructive: true })) save.mutate({ status: 'cancelled' });
    };
    return (
        <li className="space-y-2 py-3">
            <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-1">
                <div className="min-w-0 flex-1 basis-64 text-sm">
                    <p className="font-medium">{a.description}</p>
                    <p className="text-muted-foreground">
                        {a.done_at ? t('qnc.capa.done_by', { who: a.done_by, at: fmtWhen(a.done_at) })
                            : a.due_at && !a.overdue ? t('qnc.capa.owner_due', { who: a.owner || t('qnc.nobody'), date: new Date(a.due_at).toLocaleDateString(i18n.language) })
                                : a.owner || t('qnc.nobody')}
                    </p>
                    {a.evidence && a.status === 'done' && <p className="mt-1 whitespace-pre-wrap">{a.evidence}</p>}
                </div>
                {a.status === 'open' && a.overdue ? <DueDate at={a.due_at} overdue />
                    : <ToneBadge tone={a.status === 'done' ? 'good' : a.status === 'cancelled' ? 'neutral' : 'info'}>{t(`qnc.capa.action_status.${a.status}`)}</ToneBadge>}
            </div>
            {closing && (
                <div className="space-y-3 border-l-2 pl-3">
                    <Field label={t('qnc.capa.evidence')} htmlFor={`ev-${a.id}`} optional>
                        <Input id={`ev-${a.id}`} autoFocus placeholder={t('qnc.capa.evidence_placeholder')} value={evidence} onChange={(e) => setEvidence(e.target.value)} />
                    </Field>
                    <div className="flex justify-end gap-2">
                        <Button size="sm" variant="outline" onClick={() => setClosing(false)}>{t('common.cancel')}</Button>
                        <Button size="sm" disabled={save.isPending} onClick={() => save.mutate({ status: 'done', evidence })}>{t('qnc.capa.mark_done')}</Button>
                    </div>
                </div>
            )}
            {(mayDo || (a.attachments ?? []).length > 0 || (!closed && (canEdit || mine))) && (
                <div className="flex flex-wrap items-end justify-between gap-2">
                    <Attachments compact path={`/capa/${capa.id}/actions/${a.id}`} list={a.attachments ?? []} queryKey={['qcapa', capa.id]} canRemove={() => canEdit || mine} />
                    {mayDo && !closing && (
                        <div className="flex gap-1">
                            <Button size="sm" variant="outline" onClick={() => setClosing(true)}>{t('qnc.capa.mark_done')}</Button>
                            <MoreActions size="sm" actions={[canEdit && { id: 'drop', label: t('qnc.capa.drop_action'), destructive: true, disabled: save.isPending, onSelect: () => void drop() }]} />
                        </div>
                    )}
                </div>
            )}
        </li>
    );
}

function NewAction({ capa, kind }: { capa: Capa; kind: ActionKind }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [open, setOpen] = useState(false);
    const [desc, setDesc] = useState('');
    const [owner, setOwner] = useState<number | ''>('');
    const [due, setDue] = useState('');
    const add = useMutation({
        mutationFn: () => qualityApi.saveAction(capa.id, { kind, description: desc, owner_id: owner || undefined, due_at: due ? endOf(due) : undefined }),
        onSuccess: () => { setDesc(''); setOwner(''); setDue(''); setOpen(false); qc.invalidateQueries({ queryKey: ['qcapa', capa.id] }); },
        onError: (e) => showApiError(e, t('qnc.capa.action_failed')),
    });
    if (!open) {
        return <Button type="button" size="sm" variant="outline" onClick={() => setOpen(true)}><Plus className="size-4" aria-hidden />{t('qnc.capa.add_action')}</Button>;
    }
    const name = t('qnc.capa.new_action', { kind: t(`qnc.capa.kind_action.${kind}`) });
    const id = `act-${kind}`;
    return (
        <form className="grid gap-3 border-l-2 pl-3 sm:grid-cols-2" aria-label={name} onSubmit={(e) => { e.preventDefault(); if (desc.trim()) add.mutate(); }}>
            <Field label={name} htmlFor={id} className="sm:col-span-2">
                <Input id={id} autoFocus placeholder={t('qnc.capa.action_placeholder')} value={desc} onChange={(e) => setDesc(e.target.value)} />
            </Field>
            <Field label={t('qnc.owner')} htmlFor={`${id}-o`}><PersonSelect id={`${id}-o`} value={owner} onChange={setOwner} /></Field>
            <Field label={t('qnc.due')} htmlFor={`${id}-d`} optional><Input id={`${id}-d`} type="date" value={due} onChange={(e) => setDue(e.target.value)} /></Field>
            <div className="flex justify-end gap-2 sm:col-span-2">
                <Button type="button" size="sm" variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                <Button type="submit" size="sm" disabled={!desc.trim() || add.isPending}>{t('qnc.add')}</Button>
            </div>
        </form>
    );
}

/** A CAPA as an 8D, the content of its dialog: the steps on top, the
 * disciplines in the order of the form, the next step at the bottom. */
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
    if (isLoading || error || !c) {
        return (
            <>
                <DialogHeader><DialogTitle>CAPA</DialogTitle></DialogHeader>
                {isLoading ? <PageSkeleton variant="form" rows={8} /> : <ErrorState error={error} onRetry={() => void refetch()} />}
            </>
        );
    }
    const closed = c.status === 'closed' || c.status === 'cancelled';
    const canEdit = !closed && (role.manager || c.owner_id === role.userId);
    const v = <K extends keyof CapaInput>(k: K, cur: NonNullable<CapaInput[K]>): NonNullable<CapaInput[K]> => (draft[k] ?? cur) as NonNullable<CapaInput[K]>;
    const set = (patch: CapaInput) => setDraft((d) => ({ ...d, ...patch }));
    const dirty = canEdit && Object.keys(draft).length > 0;
    const next = capaNext({ ...c, root_cause: v('root_cause', c.root_cause) });
    const actions = (k: ActionKind) => (c.actions ?? []).filter((a) => a.kind === k);
    const actionBlock = (k: ActionKind) => (
        <div className="space-y-2">
            {actions(k).length > 0 ? <ul className="-mt-3 divide-y">{actions(k).map((a) => <ActionRow key={a.id} capa={c} a={a} canEdit={canEdit} me={role.userId} />)}</ul>
                : <p className="text-sm text-muted-foreground">{t('qnc.capa.no_actions')}</p>}
            {canEdit && <NewAction capa={c} kind={k} />}
        </div>
    );
    const runNext = () => {
        if (!next) return;
        if (next === 'effectiveness') setEffect({ result: 'effective', notes: '' });
        else move.mutate({ action: next });
    };
    const cancel = async () => {
        if (await confirmAction({ title: t('qnc.capa.cancel_q', { number: c.number }), description: t('qnc.capa.cancel_hint'), confirmLabel: t('qnc.capa.cancel'), cancelLabel: t('common.back'), destructive: true })) move.mutate({ action: 'cancel' });
    };
    const mayMove = next && (next !== 'close' || role.manager) && canEdit;
    // Why the next step is not offered yet.
    const waiting = !canEdit || next ? null
        : c.status === 'analysis' ? t('qnc.capa.wait_root')
            : c.status === 'actions' ? t(c.actions_open + c.actions_done === 0 ? 'qnc.capa.wait_first_action' : 'qnc.capa.wait_actions')
                : c.status === 'verification' && c.effectiveness_due_at ? t('qnc.capa.check_on', { date: new Date(c.effectiveness_due_at).toLocaleDateString(i18n.language) }) : null;
    const ishikawa = v('ishikawa', c.ishikawa);
    const whys = v('whys', c.whys);
    return (
        <>
            <DialogHeader>
                <DialogTitle className="text-xl">{c.title}</DialogTitle>
                <DialogDescription>{t('qnc.opened_by', { number: c.number, who: c.created_by, at: fmtWhen(c.created_at) })}</DialogDescription>
            </DialogHeader>
            {c.status !== 'cancelled' && (
                <StepStrip label={t('qnc.capa.steps')} current={CAPA_STEPS.findIndex((s) => s.status === c.status)} done={c.status === 'closed'}
                    steps={CAPA_STEPS.map((s) => ({ key: s.status, code: s.d, name: t(`qnc.capa.status.${s.status}`) }))} />
            )}
            <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-sm">
                {c.status === 'cancelled' && <CapaStatusBadge status={c.status} />}
                <span>{t(`qnc.capa.kind.${c.kind}`)}</span>
                {c.overdue && <DueDate at={c.due_at} overdue />}
            </div>
            <div>
                <Discipline d="D1" title={t('qnc.capa.d1')}>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('qnc.owner')} htmlFor="capa-owner">
                            {role.manager && !closed ? <PersonSelect id="capa-owner" allowNone={!c.owner_id} value={(draft.owner_id ?? c.owner_id ?? '') as number | ''} onChange={(x) => set({ owner_id: x || null })} />
                                : <p className="text-sm">{c.owner || '–'}</p>}
                        </Field>
                        <Field label={t('qnc.due')} htmlFor="capa-due">
                            {role.manager && !closed ? <Input id="capa-due" type="date" value={day(draft.due_at ?? c.due_at)} onChange={(e) => { if (e.target.value) set({ due_at: endOf(e.target.value) }); }} />
                                : <p className="text-sm">{c.due_at ? new Date(c.due_at).toLocaleDateString(i18n.language) : '–'}</p>}
                        </Field>
                    </div>
                    {canEdit ? <Team value={v('team', c.team)} onChange={(team) => set({ team })} />
                        : c.team.length > 0 && <ul className="text-sm">{c.team.map((x, i) => <li key={i}>{x}</li>)}</ul>}
                </Discipline>
                <Discipline d="D2" title={t('qnc.capa.d2')}>
                    <Written id="capa-problem" hidden label={t('qnc.capa.d2')} readOnly={!canEdit} placeholder={t('qnc.capa.problem_placeholder')} value={v('problem', c.problem)} onChange={(problem) => set({ problem })} />
                    <div className="text-sm">
                        <p className="font-medium">{t('qnc.capa.ncs')}</p>
                        {c.ncs.length === 0 ? <p className="text-muted-foreground">{t('qnc.capa.no_ncs')}</p> : (
                            <ul className="divide-y">{c.ncs.map((n) => (
                                <li key={n.id} className="flex flex-wrap gap-x-3 py-1.5">
                                    <span className="text-muted-foreground">{n.number}</span>
                                    <Link className="min-w-0 text-primary underline-offset-2 hover:underline" to={`/quality/nc?nc=${n.id}`}>{n.title}</Link>
                                </li>
                            ))}</ul>
                        )}
                    </div>
                </Discipline>
                <Discipline d="D3" title={t('qnc.capa.d3')}>
                    <Written id="capa-cont" hidden rows={2} label={t('qnc.capa.d3')} readOnly={!canEdit} placeholder={t('qnc.capa.containment_placeholder')} value={v('containment', c.containment)} onChange={(containment) => set({ containment })} />
                    {actionBlock('containment')}
                </Discipline>
                <Discipline d="D4" title={t('qnc.capa.d4')}>
                    {(canEdit || whys.length > 0) && (
                        <div className="space-y-2">
                            <p className="text-sm font-medium">{t('qnc.rca.five_whys')}</p>
                            <FiveWhys value={whys} onChange={(w) => set({ whys: w })} readOnly={!canEdit} />
                        </div>
                    )}
                    {(canEdit || Object.values(ishikawa).some((x) => (x ?? []).length > 0)) && (
                        <div className="space-y-2">
                            <p className="text-sm font-medium">{t('qnc.rca.ishikawa')}</p>
                            <Ishikawa value={ishikawa} onChange={(x) => set({ ishikawa: x })} problem={v('problem', c.problem) || c.title} readOnly={!canEdit} />
                        </div>
                    )}
                    <Written id="capa-root" rows={2} label={t('qnc.capa.root_cause')} readOnly={!canEdit} placeholder={t('qnc.capa.root_placeholder')} value={v('root_cause', c.root_cause)} onChange={(root_cause) => set({ root_cause })} />
                </Discipline>
                <Discipline d="D5–D6" title={t('qnc.capa.d5')}>{actionBlock('corrective')}</Discipline>
                <Discipline d="D7" title={t('qnc.capa.d7')}>
                    {actionBlock('preventive')}
                    <Field label={t('qnc.capa.effectiveness_days')} htmlFor="capa-eff">
                        <div className="flex items-center gap-2 text-sm">
                            {canEdit ? <Input id="capa-eff" type="number" min={0} max={730} className="w-24" value={v('effectiveness_days', c.effectiveness_days)}
                                onChange={(e) => set({ effectiveness_days: Number(e.target.value) || 0 })} /> : <span>{c.effectiveness_days}</span>}
                            <span className="text-muted-foreground">{t('qnc.capa.days_after_actions')}</span>
                        </div>
                    </Field>
                    {c.effectiveness_result && (
                        <div className="space-y-1 text-sm">
                            <p className="flex flex-wrap items-center gap-x-3 gap-y-1">
                                <ToneBadge tone={c.effectiveness_result === 'effective' ? 'good' : 'critical'}>{t(`qnc.capa.result.${c.effectiveness_result}`)}</ToneBadge>
                                <span className="text-muted-foreground">{c.effectiveness_by}{c.effectiveness_at && `, ${fmtWhen(c.effectiveness_at)}`}</span>
                            </p>
                            {c.effectiveness_notes && <p className="whitespace-pre-wrap">{c.effectiveness_notes}</p>}
                        </div>
                    )}
                </Discipline>
                <Discipline d="D8" title={t('qnc.capa.d8')}>
                    <Written id="capa-rec" hidden rows={2} label={t('qnc.capa.d8')} readOnly={!canEdit} placeholder={t('qnc.capa.recognition_placeholder')} value={v('recognition', c.recognition)} onChange={(recognition) => set({ recognition })} />
                    {c.closed_at && <p className="text-sm text-muted-foreground">{t(c.close_signature_id ? 'qnc.capa.closed_signed_by' : 'qnc.capa.closed_by', { who: c.closed_by, at: fmtWhen(c.closed_at) })}</p>}
                </Discipline>
                <Discipline d="" title={t('qnc.attachments')}>
                    <Attachments path={`/capa/${c.id}`} list={c.attachments ?? []} queryKey={['qcapa', id]} canRemove={() => canEdit} />
                </Discipline>
                <CustomFieldsCard key={`${c.id}-${c.status}`} entity="capa" id={c.id} plain title={t('qnc.custom_fields')} />
            </div>
            <DialogFooter className="max-sm:flex-row max-sm:flex-wrap max-sm:[&>button]:flex-1">
                {dirty ? (
                    <>
                        <span className="self-center text-sm max-sm:basis-full sm:mr-auto" role="status">{t('qnc.unsaved')}</span>
                        <Button variant="outline" onClick={() => setDraft({})}>{t('qnc.discard')}</Button>
                        <Button disabled={save.isPending} onClick={() => save.mutate()}>{t('qnc.save')}</Button>
                    </>
                ) : (
                    <>
                        <div className="max-sm:order-last sm:mr-auto">
                            <MoreActions actions={[role.manager && !closed && { id: 'cancel', label: t('qnc.capa.cancel'), destructive: true, onSelect: () => void cancel() }]} />
                        </div>
                        {waiting && <span className="self-center text-sm text-muted-foreground max-sm:order-first max-sm:basis-full">{waiting}</span>}
                        <Button variant="outline" disabled={pdf.isPending} onClick={() => pdf.mutate()}>{t('qnc.capa.pdf')}</Button>
                        {mayMove && <Button className="max-sm:order-first max-sm:basis-full" disabled={move.isPending} onClick={runNext}>{t(`qnc.capa.next.${next}`)}</Button>}
                    </>
                )}
            </DialogFooter>
            {effect && (
                <Dialog open onOpenChange={(o) => !o && setEffect(null)}>
                    <DialogContent className="max-w-md">
                        <DialogHeader>
                            <DialogTitle>{t('qnc.capa.next.effectiveness')}</DialogTitle>
                            <DialogDescription>{c.number}, {c.title}</DialogDescription>
                        </DialogHeader>
                        <Segmented className="w-full" label={t('qnc.capa.next.effectiveness')} value={effect.result} onValueChange={(result) => setEffect({ ...effect, result })}
                            options={(['effective', 'not_effective'] as const).map((r) => ({ value: r, label: t(`qnc.capa.result.${r}`) }))} />
                        {effect.result === 'not_effective' && <p className="text-sm">{t('qnc.capa.not_effective_hint')}</p>}
                        <Field label={t('qnc.capa.effect_label')} htmlFor="capa-effect" hint={t('qnc.why_hint')}>
                            <Textarea id="capa-effect" rows={3} placeholder={t('qnc.capa.effect_placeholder')} value={effect.notes} onChange={(e) => setEffect({ ...effect, notes: e.target.value })} />
                        </Field>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setEffect(null)}>{t('common.cancel')}</Button>
                            <Button disabled={move.isPending || !effect.notes.trim()} onClick={() => move.mutate({ action: 'effectiveness', result: effect.result, notes: effect.notes })}>{t('qnc.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </>
    );
}
