// Shared pieces of the quality pages (module quality_nc).
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Camera, FileText, Trash2 } from '@/components/icons';
import { qualityApi, type Attachment, type Capa, type NcStatus, type Severity } from '@/api/qualityNc';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Button } from '@/components/ui/button';
import { NativeSelect } from '@/components/ui/native-select';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { NC_TONE } from '@/lib/qualityNc';
import { severityPriority, type StatusTone } from '@/lib/status';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import { usePeople } from './hooks';

/** Waiting for a signature is work in hand, not something out of place. */
const NC_STATE: Record<NcStatus, StatusTone> = { ...NC_TONE, disposition: 'info' };

export function NcStatusBadge({ status }: { status: NcStatus }) {
    const { t } = useTranslation();
    return <ToneBadge tone={NC_STATE[status]}>{t(`qnc.status.${status}`)}</ToneBadge>;
}

/** `active={false}`: a closed record keeps the shape of its severity and loses the colour. */
export function SeverityBadge({ severity, active = true }: { severity: Severity; active?: boolean }) {
    const { t } = useTranslation();
    return <PriorityLabel level={severityPriority(severity)} active={active}>{t(`qnc.severity.${severity}`)}</PriorityLabel>;
}

const CAPA_TONE: Record<Capa['status'], StatusTone> = {
    open: 'warning', analysis: 'info', actions: 'info', verification: 'info', closed: 'good', cancelled: 'neutral',
};

export function CapaStatusBadge({ status }: { status: Capa['status'] }) {
    const { t } = useTranslation();
    return <ToneBadge tone={CAPA_TONE[status]}>{t(`qnc.capa.status.${status}`)}</ToneBadge>;
}

/** A due date: plain while there is time, a red box once it has passed. */
/** inColumn: under a "Due" heading the date is enough, the sentence stays for who listens. */
export function DueDate({ at, overdue, inColumn }: { at?: string; overdue?: boolean; inColumn?: boolean }) {
    const { t, i18n } = useTranslation();
    if (!at) return <span className="text-muted-foreground">–</span>;
    const date = new Date(at).toLocaleDateString(i18n.language);
    if (!overdue) return <>{date}</>;
    const said = t('qnc.overdue_on', { date });
    return <ToneBadge tone="critical">{inColumn ? <><span aria-hidden>{date}</span><span className="sr-only">{said}</span></> : said}</ToneBadge>;
}

/**
 * How far a record has come: one bar per step, the names under them. On a
 * phone there is room only for the name of the step in hand.
 */
export function StepStrip({ steps, current, done, label }: {
    steps: { key: string; name: string; code?: string }[];
    /** The step in hand; -1 when the record was cancelled. */
    current: number;
    /** Every step is behind. */
    done?: boolean;
    label: string;
}) {
    const { t } = useTranslation();
    return (
        <div>
            <ol className="flex gap-1" aria-label={label}>
                {steps.map((s, i) => {
                    const here = i === current;
                    return (
                        <li key={s.key} aria-current={here ? 'step' : undefined}
                            className={cn('min-w-0 flex-1 border-t-4 pt-1.5 text-xs leading-snug',
                                done || i <= current ? 'border-primary' : 'border-border text-muted-foreground', here && 'font-semibold')}>
                            <span className="max-sm:sr-only">{s.code && <span className="block font-normal text-muted-foreground">{s.code}</span>}{s.name}</span>
                        </li>
                    );
                })}
            </ol>
            {current >= 0 && (
                <p className="mt-1.5 text-sm sm:hidden" aria-hidden>
                    <span className="text-muted-foreground">{t('qnc.step_n', { n: current + 1, of: steps.length })}</span> <span className="font-semibold">{steps[current].name}</span>
                </p>
            )}
        </div>
    );
}

/** A part of a record's sheet: a line, its heading, what it holds. */
export function Part({ id, title, action, children }: { id: string; title: ReactNode; action?: ReactNode; children: ReactNode }) {
    return (
        <section className="space-y-2 border-t pt-4" aria-labelledby={id}>
            <div className="flex min-h-8 flex-wrap items-center justify-between gap-2">
                <h3 id={id} className="text-sm font-semibold">{title}</h3>
                {action}
            </div>
            {children}
        </section>
    );
}

export function PersonSelect({ value, onChange, id, allowNone = true, label }: {
    value: number | ''; onChange: (v: number | '') => void; id?: string; allowNone?: boolean;
    /** Its name for a screen reader, where no label is drawn. */
    label?: string;
}) {
    const { t } = useTranslation();
    const people = usePeople();
    return (
        <NativeSelect id={id} className="w-full" value={value} aria-label={label}
            onChange={(e) => onChange(e.target.value ? Number(e.target.value) : '')}>
            {allowNone ? <option value="">{t('qnc.nobody')}</option> : value === '' && <option value="">{t('qnc.pick_person')}</option>}
            {people.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </NativeSelect>
    );
}

function Thumb({ path, a }: { path: string; a: Attachment }) {
    const { t } = useTranslation();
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
        try {
            const b = await qualityApi.attachmentBlob(path, a.id);
            const u = URL.createObjectURL(b);
            window.open(u, '_blank', 'noopener');
            setTimeout(() => URL.revokeObjectURL(u), 60_000);
        } catch (e) {
            showApiError(e, t('qnc.open_attachment_failed'));
        }
    };
    return (
        <button type="button" onClick={() => void open()} title={a.filename}
            className="flex size-24 flex-col items-center justify-center overflow-hidden rounded-md border bg-muted/50 text-xs hover:border-input">
            {url ? <img src={url} alt={a.filename} className="size-full object-cover" />
                : <><FileText size={24} className="text-muted-foreground" aria-hidden /><span className="mt-1 w-full truncate px-1.5">{a.filename}</span></>}
        </button>
    );
}

/** A record's photos and documents: thumbnails, upload (the phone's camera
 * on a phone), removal. path is the record's API path (/nc/12). */
export function Attachments({ path, list, queryKey, canRemove, compact }: {
    path: string; list: Attachment[]; queryKey: unknown[]; canRemove?: (a: Attachment) => boolean;
    /** Inside a row: the button alone while there is nothing. */
    compact?: boolean;
}) {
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
    const askRemove = async (a: Attachment) => {
        if (await confirmAction({ title: t('qnc.remove_attachment_q', { name: a.filename }), destructive: true })) remove.mutate(a.id);
    };
    return (
        <div className="space-y-2">
            {list.length > 0 ? (
                <ul className="flex flex-wrap gap-2">
                    {list.map((a) => (
                        <li key={a.id} className="relative">
                            <Thumb path={path} a={a} />
                            {canRemove?.(a) && (
                                <button type="button" onClick={() => void askRemove(a)} aria-label={t('qnc.remove_attachment', { name: a.filename })}
                                    className="absolute right-1 top-1 grid size-7 place-items-center rounded-sm border bg-card text-muted-foreground hover:text-foreground max-sm:size-9">
                                    <Trash2 size={16} aria-hidden />
                                </button>
                            )}
                        </li>
                    ))}
                </ul>
            ) : !compact && <p className="text-sm text-muted-foreground">{t('qnc.no_attachments')}</p>}
            <input ref={file} type="file" accept="image/*,application/pdf,text/plain" className="hidden"
                onChange={(e) => { const f = e.target.files?.[0]; if (f) add.mutate(f); e.target.value = ''; }} />
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <Button type="button" variant={compact ? 'ghost' : 'outline'} size="sm" className={compact ? '-ml-3' : undefined} disabled={add.isPending} onClick={() => file.current?.click()}>
                    <Camera className="size-4" aria-hidden />{t('qnc.add_photo')}
                </Button>
                {!compact && <span className="text-xs text-muted-foreground">{t('qnc.attach_hint')}</span>}
            </div>
        </div>
    );
}
