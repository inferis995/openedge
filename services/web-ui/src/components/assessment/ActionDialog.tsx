import { useState, type ReactNode } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { assessmentApi, type ActionStatus, type RemediationAction } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fmtPct } from '@/lib/assessment';
import { ACTION_STATUSES, fmtDay } from './format';

type People = { id: number; name: string }[];

/**
 * An action whole: what to do, who and by when. A new one is written here;
 * of an existing one the assessors change owner, date and status, and its
 * owner the status only.
 */
export function ActionDialog({ org, action: a, people, writer, canMove, source, onClose }: {
    org: number; action: RemediationAction | null; people: People; writer: boolean; canMove: boolean; source?: ReactNode; onClose: () => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const [title, setTitle] = useState('');
    const [description, setDescription] = useState('');
    const [owner, setOwner] = useState(a?.owner_id ?? 0);
    const [due, setDue] = useState(a?.due_at ?? '');
    const [status, setStatus] = useState<ActionStatus>(a?.status ?? 'open');
    const [tried, setTried] = useState(false);
    const save = useMutation({
        mutationFn: () => {
            if (!a) return assessmentApi.createAction(org, { title: title.trim(), ...(description.trim() && { description: description.trim() }), ...(owner && { owner_id: owner }), ...(due && { due_at: due }) });
            return assessmentApi.updateAction(org, a.id, {
                ...(owner !== (a.owner_id ?? 0) && { owner_id: owner }), ...(due !== (a.due_at ?? '') && { due_at: due }), ...(status !== a.status && { status }),
            });
        },
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['asm'] }); showApiSuccess(t(a ? 'asm.act.saved' : 'asm.act.created')); onClose(); },
        onError: (e) => showApiError(e, t(a ? 'asm.act.update_failed' : 'asm.act.create_failed')),
    });
    const changed = !a || owner !== (a.owner_id ?? 0) || due !== (a.due_at ?? '') || status !== a.status;
    const submit = () => {
        setTried(true);
        if (a || title.trim()) save.mutate();
    };
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{a ? a.title : t('asm.act.new')}</DialogTitle>
                    <DialogDescription>{a ? source : t('asm.act.new_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
                    {!a && <>
                        <Field label={t('asm.act.what')} htmlFor="act-title" error={tried && !title.trim() && t('asm.act.need_title')}>
                            <Input id="act-title" autoFocus value={title} onChange={(e) => setTitle(e.target.value)} />
                        </Field>
                        <Field label={t('asm.act.description')} htmlFor="act-desc" optional>
                            <Textarea id="act-desc" rows={3} value={description} onChange={(e) => setDescription(e.target.value)} />
                        </Field>
                    </>}
                    {a?.description && <p className="max-h-60 overflow-y-auto whitespace-pre-line text-sm">{a.description}</p>}
                    {writer ? (
                        <div className="grid grid-cols-[minmax(0,1fr)] gap-4 sm:grid-cols-2">
                            <Field label={t('asm.act.owner')} htmlFor="act-owner" className="sm:col-span-2">
                                <NativeSelect id="act-owner" value={owner} onChange={(e) => setOwner(Number(e.target.value))}>
                                    <option value={0}>{t('asm.act.nobody')}</option>
                                    {a?.owner_id && !people.some((p) => p.id === a.owner_id) && <option value={a.owner_id}>{a.owner}</option>}
                                    {people.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('asm.act.due')} htmlFor="act-due"><Input id="act-due" type="date" value={due} onChange={(e) => setDue(e.target.value)} /></Field>
                            {a && <StatusField value={status} onChange={setStatus} disabled={!canMove} />}
                        </div>
                    ) : canMove && <StatusField value={status} onChange={setStatus} />}
                    {a && (
                        <DetailList>
                            {!writer && <DetailItem label={t('asm.act.owner')}>{a.owner}</DetailItem>}
                            {!writer && <DetailItem label={t('asm.act.due')}>{fmtDay(a.due_at, lang)}</DetailItem>}
                            {!writer && !canMove && <DetailItem label={t('asm.act.status')}>{t(`asm.action_status.${a.status}`)}</DetailItem>}
                            <DetailItem label={t('asm.risk')}>{fmtPct(a.risk, lang)}</DetailItem>
                            {a.effort_days > 0 && <DetailItem label={t('asm.kpi.effort')}>{t('asm.effort_days', { days: fmtPct(a.effort_days, lang) })}</DetailItem>}
                            {a.horizon && <DetailItem label={t('asm.horizon_label')}>{t(`asm.horizon.${a.horizon}`)}</DetailItem>}
                            {a.done_at && <DetailItem label={t('asm.act.closed_at')}>{fmtDay(a.done_at, lang)}</DetailItem>}
                        </DetailList>
                    )}
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t(writer || canMove ? 'common.cancel' : 'common.close')}</Button>
                    {(writer || canMove) && <Button disabled={!changed || save.isPending} onClick={submit}>{t(a ? 'asm.act.save' : 'asm.act.create')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function StatusField({ value, onChange, disabled }: { value: ActionStatus; onChange: (s: ActionStatus) => void; disabled?: boolean }) {
    const { t } = useTranslation();
    return (
        <Field label={t('asm.act.status')} htmlFor="act-status">
            <NativeSelect id="act-status" disabled={disabled} value={value} onChange={(e) => onChange(e.target.value as ActionStatus)}>
                {ACTION_STATUSES.map((s) => <option key={s} value={s}>{t(`asm.action_status.${s}`)}</option>)}
            </NativeSelect>
        </Field>
    );
}
