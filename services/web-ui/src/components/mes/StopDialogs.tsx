// A stop entered by hand, its times corrected, one stop made two, and what
// was changed of it.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { mesApi, type DowntimeChange, type DowntimeEvent } from '@/api/mes';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { Field, MachineSelect } from '@/components/mes/common';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { formatDuration, selectableReasons } from '@/lib/mes';
import { fmtWhen, fromLocalInput, toLocalInput } from '@/lib/mesFormat';

function useStopsChanged() {
    const qc = useQueryClient();
    return () => ['mes-downtime', 'mes-panel', 'mes-pareto', 'mes-reliability', 'mes-stop-changes', 'mes-order'].forEach((k) => void qc.invalidateQueries({ queryKey: [k] }));
}

/** A stop nobody detected: the machine without detection, or one the detector missed. */
export function RecordStopDialog({ open, machine, onClose }: { open: boolean; machine?: number | ''; onClose: () => void }) {
    return <Dialog open={open} onOpenChange={(o) => !o && onClose()}>{open && <RecordBody machine={machine} onClose={onClose} />}</Dialog>;
}

function RecordBody({ machine, onClose }: { machine?: number | ''; onClose: () => void }) {
    const { t } = useTranslation();
    const changed = useStopsChanged();
    const { data } = useQuery({ queryKey: ['mes-reasons'], queryFn: mesApi.reasons });
    const cf = useCustomForm('downtime_event');
    const [asset, setAsset] = useState<number | ''>(machine ?? '');
    const [start, setStart] = useState('');
    const [end, setEnd] = useState(() => toLocalInput(new Date()));
    const [reason, setReason] = useState('');
    const [comment, setComment] = useState('');
    const save = useMutation({
        mutationFn: () => mesApi.recordDowntime({ asset_id: Number(asset), start_at: fromLocalInput(start) ?? '', end_at: fromLocalInput(end) ?? '',
            reason_id: Number(reason) || undefined, comment, custom: cf.payload() }),
        onSuccess: () => { changed(); showApiSuccess(t('prod.stop.recorded')); onClose(); },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t('prod.stop.record_failed')); },
    });
    return (
        <DialogContent className="max-w-xl">
            <DialogHeader><DialogTitle>{t('prod.stop.record')}</DialogTitle><DialogDescription>{t('prod.stop.record_help')}</DialogDescription></DialogHeader>
            <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t('mes.machine')} className="sm:col-span-2"><MachineSelect value={asset} onChange={setAsset} /></Field>
                <Field label={t('mes.downtime.start')}><Input type="datetime-local" max={end} value={start} onChange={(e) => setStart(e.target.value)} /></Field>
                <Field label={t('prod.stop.end')}><Input type="datetime-local" min={start} value={end} onChange={(e) => setEnd(e.target.value)} /></Field>
                <Field label={t('mes.downtime.reason')} className="sm:col-span-2">
                    <NativeSelect value={reason} onChange={(e) => setReason(e.target.value)}>
                        <option value="">{t('mes.downtime.to_justify')}</option>
                        {selectableReasons(data?.reasons ?? []).map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
                    </NativeSelect>
                </Field>
                <Field label={t('mes.downtime.comment')} optional className="sm:col-span-2"><Input value={comment} onChange={(e) => setComment(e.target.value)} /></Field>
            </div>
            {cf.has && <CustomFieldsForm {...cf.formProps} idPrefix="new-stop-cf" />}
            <DialogFooter>
                <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button disabled={!asset || !start || !end || end <= start || save.isPending} onClick={() => { if (cf.validate()) save.mutate(); }}>{t('prod.stop.record')}</Button>
            </DialogFooter>
        </DialogContent>
    );
}

export type StopEditMode = 'correct' | 'split' | 'history';

export function StopEditDialog({ edit, onClose }: { edit: { stop: DowntimeEvent; mode: StopEditMode } | null; onClose: () => void }) {
    return (
        <Dialog open={!!edit} onOpenChange={(o) => !o && onClose()}>
            {edit?.mode === 'correct' && <CorrectBody stop={edit.stop} onClose={onClose} />}
            {edit?.mode === 'split' && <SplitBody stop={edit.stop} onClose={onClose} />}
            {edit?.mode === 'history' && <HistoryBody stop={edit.stop} />}
        </Dialog>
    );
}

const what = (e: DowntimeEvent, lasted: string) => `${e.asset_name}, ${fmtWhen(e.start_at)}, ${lasted}`;

/** datetime-local with its seconds: a stop is corrected to the second. */
const withSeconds = (iso: string) => { const d = new Date(iso); return `${toLocalInput(d)}:${String(d.getSeconds()).padStart(2, '0')}`; };

function CorrectBody({ stop, onClose }: { stop: DowntimeEvent; onClose: () => void }) {
    const { t } = useTranslation();
    const changed = useStopsChanged();
    const before = { start: withSeconds(stop.start_at), end: stop.end_at ? withSeconds(stop.end_at) : '' };
    const [start, setStart] = useState(before.start);
    const [end, setEnd] = useState(before.end);
    const [reason, setReason] = useState('');
    const save = useMutation({
        mutationFn: () => mesApi.editDowntime(stop.id, {
            start_at: start !== before.start ? fromLocalInput(start) : undefined,
            end_at: end !== before.end ? fromLocalInput(end) : undefined, reason,
        }),
        onSuccess: () => { changed(); showApiSuccess(t('prod.stop.corrected')); onClose(); },
        onError: (e) => showApiError(e, t('prod.stop.correct_failed')),
    });
    const same = start === before.start && end === before.end;
    return (
        <DialogContent className="max-w-xl">
            <DialogHeader><DialogTitle>{t('prod.stop.correct')}</DialogTitle>
                <DialogDescription>{what(stop, t('vx.downtime.lasted', { duration: formatDuration(stop.seconds) }))}</DialogDescription></DialogHeader>
            <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t('mes.downtime.start')}><Input type="datetime-local" step={1} value={start} onChange={(e) => setStart(e.target.value)} /></Field>
                {stop.end_at ? <Field label={t('prod.stop.end')}><Input type="datetime-local" step={1} value={end} onChange={(e) => setEnd(e.target.value)} /></Field>
                    : <p className="self-end text-sm text-muted-foreground">{t('prod.stop.still_open')}</p>}
                <Field label={t('prod.why')} className="sm:col-span-2"><Input maxLength={1000} value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
            </div>
            <DialogFooter>
                <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button disabled={same || !start || !reason.trim() || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
            </DialogFooter>
        </DialogContent>
    );
}

function SplitBody({ stop, onClose }: { stop: DowntimeEvent; onClose: () => void }) {
    const { t } = useTranslation();
    const changed = useStopsChanged();
    const from = new Date(stop.start_at).getTime();
    const [at, setAt] = useState(() => withSeconds(new Date(from + (stop.seconds * 1000) / 2).toISOString()));
    const [reason, setReason] = useState('');
    const cut = at ? new Date(at).getTime() : NaN;
    const first = (cut - from) / 1000;
    const inside = first > 0 && first < stop.seconds;
    const save = useMutation({
        mutationFn: () => mesApi.splitDowntime(stop.id, fromLocalInput(at) ?? '', reason),
        onSuccess: () => { changed(); showApiSuccess(t('prod.stop.split_done')); onClose(); },
        onError: (e) => showApiError(e, t('prod.stop.split_failed')),
    });
    return (
        <DialogContent className="max-w-xl">
            <DialogHeader><DialogTitle>{t('prod.stop.split')}</DialogTitle>
                <DialogDescription>{what(stop, t('vx.downtime.lasted', { duration: formatDuration(stop.seconds) }))}</DialogDescription></DialogHeader>
            <Field label={t('prod.stop.split_at')} hint={inside ? t('prod.stop.split_hint', { first: formatDuration(first), second: formatDuration(stop.seconds - first) }) : t('prod.stop.split_outside')}>
                <Input type="datetime-local" step={1} value={at} onChange={(e) => setAt(e.target.value)} />
            </Field>
            <Field label={t('prod.why')} optional><Input maxLength={1000} value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
            <DialogFooter>
                <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button disabled={!inside || save.isPending} onClick={() => save.mutate()}>{t('prod.stop.split')}</Button>
            </DialogFooter>
        </DialogContent>
    );
}

function HistoryBody({ stop }: { stop: DowntimeEvent }) {
    const { t } = useTranslation();
    const q = useQuery({ queryKey: ['mes-stop-changes', stop.id], queryFn: () => mesApi.downtimeChanges({ event_id: stop.id }) });
    return (
        <DialogContent className="max-w-xl">
            <DialogHeader><DialogTitle>{t('prod.stop.history')}</DialogTitle>
                <DialogDescription>{what(stop, t('vx.downtime.lasted', { duration: formatDuration(stop.seconds) }))}</DialogDescription></DialogHeader>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {(q.data ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('prod.stop.no_changes')}</p> : <ChangeList changes={q.data ?? []} />}
            </QueryState>
        </DialogContent>
    );
}

/** What was changed, by whom, from what to what. */
export function ChangeList({ changes, machine }: { changes: DowntimeChange[]; machine?: boolean }) {
    const { t } = useTranslation();
    const span = (e: DowntimeEvent) => `${fmtWhen(e.start_at)}, ${formatDuration(e.seconds)}, ${e.reason_name || t('mes.downtime.to_justify').toLowerCase()}`;
    return (
        <ol className="divide-y rounded-lg border bg-card">
            {changes.map((c) => (
                <li key={c.id} className="space-y-0.5 px-4 py-2.5 text-sm">
                    <div className="flex items-baseline justify-between gap-3">
                        <span className="font-medium">{machine && `${c.asset_name}: `}{t(`prod.stop.change.${c.action}`)}</span>
                        <time dateTime={c.at} className="shrink-0 text-xs text-muted-foreground">{fmtWhen(c.at)}</time>
                    </div>
                    <p><span className="text-muted-foreground">{t('prod.stop.before')}</span> {span(c.before)}</p>
                    {c.after && <p><span className="text-muted-foreground">{t('prod.stop.after')}</span> {span(c.after)}</p>}
                    {(c.by_user || c.reason) && <p className="text-xs text-muted-foreground">{[c.by_user, c.reason].filter(Boolean).join(', ')}</p>}
                </li>
            ))}
        </ol>
    );
}
