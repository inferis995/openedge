import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesApi, type DowntimeEvent } from '@/api/mes';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { formatDuration, selectableReasons } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/mes/common';
import { fmtWhen } from '@/lib/mesFormat';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';

/** The operator's justification of a stop: a reason from the tree (its
 * leaves, as big buttons for a touch screen) and a comment. */
export function JustifyDialog({ event, onClose }: { event: DowntimeEvent | null; onClose: () => void }) {
    return (
        <Dialog open={!!event} onOpenChange={(o) => !o && onClose()}>
            {event && <JustifyBody key={event.id} event={event} onClose={onClose} />}
        </Dialog>
    );
}

function JustifyBody({ event, onClose }: { event: DowntimeEvent; onClose: () => void }) {
    const { t } = useTranslation();
    const cf = useCustomForm('downtime_event', { initial: event.custom ?? {} });
    const qc = useQueryClient();
    const { data } = useQuery({ queryKey: ['mes-reasons'], queryFn: mesApi.reasons });
    const leaves = useMemo(() => selectableReasons(data?.reasons ?? []), [data]);
    const [reason, setReason] = useState<number | ''>('');
    const [comment, setComment] = useState('');
    const save = useMutation({
        mutationFn: () => mesApi.justify(event.id, Number(reason) || 0, comment, cf.payload()),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['mes-downtime'] });
            qc.invalidateQueries({ queryKey: ['mes-panel'] });
            showApiSuccess(t('mes.downtime.justified'));
            onClose();
        },
        onError: (e) => { if (!cf.serverErrors(e)) showApiError(e, t('mes.downtime.justify_failed')); },
    });
    return (
        <DialogContent className="max-w-xl">
            <DialogHeader>
                <DialogTitle>{t('mes.downtime.justify')}</DialogTitle>
                <DialogDescription>
                    {event.asset_name}, {fmtWhen(event.start_at)}, {t('vx.downtime.lasted', { duration: formatDuration(event.seconds) })}
                </DialogDescription>
            </DialogHeader>
            {(['unplanned', 'planned'] as const).map((category) => {
                const list = leaves.filter((r) => r.category === category);
                return list.length > 0 && (
                    <section key={category} aria-label={t(`mes.category.${category}`)} className="space-y-2">
                        <h3 className="text-sm font-semibold">{t(`mes.category.${category}`)}</h3>
                        <div className="grid gap-2 sm:grid-cols-2">
                            {list.map((r) => (
                                <Button key={r.id} variant={reason === r.id ? 'default' : 'outline'} aria-pressed={reason === r.id}
                                    className="h-auto min-h-12 justify-start whitespace-normal py-2 text-left text-base" onClick={() => setReason(r.id)}>
                                    {r.name}
                                </Button>
                            ))}
                        </div>
                    </section>
                );
            })}
            {leaves.length === 0 && <p className="text-sm text-muted-foreground">{t('mes.downtime.no_reasons')}</p>}
            <Field label={t('mes.downtime.comment')} optional><Input value={comment} onChange={(e) => setComment(e.target.value)} /></Field>
            {cf.has && <CustomFieldsForm {...cf.formProps} idPrefix={`stop-cf-${event.id}`} columns={1} />}
            <DialogFooter>
                <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button disabled={!reason || save.isPending} onClick={() => { if (cf.validate()) save.mutate(); }}>{t('common.save')}</Button>
            </DialogFooter>
        </DialogContent>
    );
}
