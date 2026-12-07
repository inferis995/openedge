import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesApi, type DowntimeEvent } from '@/api/mes';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { formatDuration, selectableReasons } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/mes/common';
import { fmtTime } from '@/lib/mesFormat';

/** The operator's justification of a stop: a reason from the tree (its
 * leaves, as big buttons for a touch screen) and a comment. */
export function JustifyDialog({ event, onClose }: { event: DowntimeEvent | null; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data } = useQuery({ queryKey: ['mes-reasons'], queryFn: mesApi.reasons });
    const leaves = useMemo(() => selectableReasons(data?.reasons ?? []), [data]);
    const [reason, setReason] = useState<number | ''>('');
    const [comment, setComment] = useState('');
    const save = useMutation({
        mutationFn: () => mesApi.justify(event!.id, Number(reason) || 0, comment),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['mes-downtime'] });
            qc.invalidateQueries({ queryKey: ['mes-panel'] });
            showApiSuccess(t('mes.downtime.justified'));
            onClose();
        },
        onError: (e) => showApiError(e, t('mes.downtime.justify_failed')),
    });
    return (
        <Dialog open={!!event} onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t('mes.downtime.justify')}</DialogTitle></DialogHeader>
                {event && <p className="text-sm text-muted-foreground">{event.asset_name} · {fmtTime(event.start_at)} · {formatDuration(event.seconds)}{event.state ? ` · ${event.state}` : ''}</p>}
                <div className="grid max-h-72 grid-cols-1 gap-2 overflow-y-auto sm:grid-cols-2">
                    {leaves.map((r) => (
                        <Button key={r.id} variant={reason === r.id ? 'default' : 'outline'} className="h-auto justify-start whitespace-normal py-3 text-left"
                            onClick={() => setReason(r.id)}>
                            <span>{r.name}<span className="block text-xs opacity-70">{t(`mes.category.${r.category}`)}</span></span>
                        </Button>
                    ))}
                </div>
                {leaves.length === 0 && <p className="text-sm text-muted-foreground">{t('mes.downtime.no_reasons')}</p>}
                <Field label={t('mes.downtime.comment')}><Input value={comment} onChange={(e) => setComment(e.target.value)} /></Field>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!reason || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
