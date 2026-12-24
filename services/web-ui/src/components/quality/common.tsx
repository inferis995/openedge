// Shared pieces of the quality pages (module quality_nc).
import { useEffect, useRef, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Camera, FileText, Paperclip, Trash2 } from '@/components/icons';
import { qualityApi, type Attachment, type Capa, type NcStatus, type Severity } from '@/api/qualityNc';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Button } from '@/components/ui/button';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { NC_TONE } from '@/lib/qualityNc';
import { severityPriority } from '@/lib/status';
import { showApiError } from '@/lib/api-error-handler';
import { usePeople } from './hooks';
import type { StatusTone } from '@/lib/status';
import { NativeSelect } from '@/components/ui/native-select';

export function NcStatusBadge({ status }: { status: NcStatus }) {
    const { t } = useTranslation();
    return <ToneBadge tone={NC_TONE[status]}>{t(`qnc.status.${status}`)}</ToneBadge>;
}

export function SeverityBadge({ severity }: { severity: Severity }) {
    const { t } = useTranslation();
    return <PriorityLabel level={severityPriority(severity)}>{t(`qnc.severity.${severity}`)}</PriorityLabel>;
}

const CAPA_TONE: Record<Capa['status'], StatusTone> = {
    open: 'warning', analysis: 'info', actions: 'info', verification: 'warning', closed: 'good', cancelled: 'neutral',
};

export function CapaStatusBadge({ status }: { status: Capa['status'] }) {
    const { t } = useTranslation();
    return <ToneBadge tone={CAPA_TONE[status]}>{t(`qnc.capa.status.${status}`)}</ToneBadge>;
}

export function PersonSelect({ value, onChange, id, allowNone = true }: { value: number | ''; onChange: (v: number | '') => void; id?: string; allowNone?: boolean }) {
    const { t } = useTranslation();
    const people = usePeople();
    return (
        <NativeSelect id={id} className="w-full" value={value}
            onChange={(e) => onChange(e.target.value ? Number(e.target.value) : '')}>
            {allowNone && <option value="">{t('qnc.nobody')}</option>}
            {people.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </NativeSelect>
    );
}

function Thumb({ path, a }: { path: string; a: Attachment }) {
    const [url, setUrl] = useState('');
    useEffect(() => {
        if (!a.content_type.startsWith('image/') || a.content_type === 'image/heic') return;
        let u = '';
        let gone = false;
        qualityApi.attachmentBlob(path, a.id).then((b) => {
            if (gone) return;
            u = URL.createObjectURL(b);
            setUrl(u);
        }).catch(() => undefined);
        return () => { gone = true; if (u) URL.revokeObjectURL(u); };
    }, [path, a.id, a.content_type]);
    const open = async () => {
        const b = await qualityApi.attachmentBlob(path, a.id);
        const u = URL.createObjectURL(b);
        window.open(u, '_blank', 'noopener');
        setTimeout(() => URL.revokeObjectURL(u), 60_000);
    };
    return (
        <button type="button" onClick={() => void open()} className="group flex h-24 w-24 shrink-0 flex-col items-center justify-center overflow-hidden rounded-md border bg-muted/40 text-xs"
            title={a.filename}>
            {url ? <img src={url} alt={a.filename} className="h-full w-full object-cover" /> : <><FileText className="h-6 w-6 text-muted-foreground" aria-hidden /><span className="mt-1 w-full truncate px-1">{a.filename}</span></>}
        </button>
    );
}

/** A record's photos and documents: thumbnails, upload (the phone's camera
 * on a phone), removal. path is the record's API path (/nc/12). */
export function Attachments({ path, list, queryKey, canRemove }: { path: string; list: Attachment[]; queryKey: unknown[]; canRemove?: (a: Attachment) => boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const file = useRef<HTMLInputElement>(null);
    const add = useMutation({
        mutationFn: (f: File) => qualityApi.attach(path, f),
        onSuccess: () => qc.invalidateQueries({ queryKey }),
        onError: (e) => showApiError(e, t('qnc.attach_failed')),
    });
    const remove = useMutation({
        mutationFn: (id: number) => qualityApi.removeAttachment(path, id),
        onSuccess: () => qc.invalidateQueries({ queryKey }),
        onError: (e) => showApiError(e, t('qnc.attach_failed')),
    });
    return (
        <div className="space-y-2">
            <div className="flex flex-wrap gap-2">
                {list.map((a) => (
                    <div key={a.id} className="relative">
                        <Thumb path={path} a={a} />
                        {canRemove?.(a) && (
                            <button type="button" className="absolute right-1 top-1 rounded bg-background/90 p-1 text-status-critical shadow"
                                aria-label={t('qnc.remove_attachment', { name: a.filename })} onClick={() => remove.mutate(a.id)}>
                                <Trash2 className="size-4" aria-hidden />
                            </button>
                        )}
                    </div>
                ))}
                {list.length === 0 && <p className="text-sm text-muted-foreground">{t('qnc.no_attachments')}</p>}
            </div>
            <input ref={file} type="file" accept="image/*,application/pdf,text/plain" className="hidden"
                onChange={(e) => { const f = e.target.files?.[0]; if (f) add.mutate(f); e.target.value = ''; }} />
            <div className="flex gap-2">
                <Button type="button" variant="outline" size="sm" className="gap-1" disabled={add.isPending} onClick={() => file.current?.click()}>
                    <Camera className="size-4" aria-hidden />{t('qnc.add_photo')}
                </Button>
                <span className="inline-flex items-center gap-1 text-xs text-muted-foreground"><Paperclip className="h-3 w-3" aria-hidden />{t('qnc.attach_hint')}</span>
            </div>
        </div>
    );
}
