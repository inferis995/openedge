// What the office's list, the window of an order and the technician's phone
// draw the same way: priority, state, due date, steps, photos, costs.
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { cmmsApi, type WOPriority, type WOStatus, type WorkOrder } from '@/api/buildings';
import { Camera, Check } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { PriorityLabel, PriorityMark, type PriorityLevel } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { isActive, money, num } from '@/lib/buildings';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';
import { dueState } from './workOrderDue';

const LEVEL: Record<WOPriority, PriorityLevel> = { urgent: 1, high: 2, medium: 3, low: 4 };
const TONE: Record<WOStatus, StatusTone> = {
    open: 'neutral', assigned: 'neutral', in_progress: 'info', on_hold: 'warning', completed: 'good', closed: 'neutral', cancelled: 'neutral',
};

export function WorkOrderPriority({ w }: { w: Pick<WorkOrder, 'priority' | 'status'> }) {
    const { t } = useTranslation();
    return <PriorityLabel level={LEVEL[w.priority]} active={isActive(w.status)}>{t(`bld.cmms.priority.${w.priority}`)}</PriorityLabel>;
}

export function WorkOrderStatus({ status }: { status: WOStatus }) {
    const { t } = useTranslation();
    return <StatusBadge tone={TONE[status]}>{t(`bld.cmms.status.${status}`)}</StatusBadge>;
}

/** 24 dic, or 24 dic 2027 when it is not this year; with the hour where it matters. */
function useDate() {
    const { i18n } = useTranslation();
    return (at: string, withTime = false) => {
        // A bare day is a local day, not midnight in Greenwich.
        const d = new Date(/^\d{4}-\d\d-\d\d$/.test(at) ? `${at}T00:00` : at);
        const year = d.getFullYear() !== new Date().getFullYear() ? { year: 'numeric' as const } : {};
        // A day picked in a form is due at its end: the 23:59 is ours, nobody wrote it.
        const time = withTime && !(d.getHours() === 23 && d.getMinutes() === 59) ? { hour: '2-digit' as const, minute: '2-digit' as const } : {};
        return d.toLocaleString(i18n.language, { day: 'numeric', month: 'short', ...year, ...time });
    };
}

/** The due date in a word or two, and how late it is when it is late. */
export function DueDate({ w, inline = false, withNone = false }: {
    w: Pick<WorkOrder, 'due_at' | 'status'>;
    /** On one line: "22 dic, 2 giorni di ritardo". */
    inline?: boolean;
    /** Says "no due date" instead of a dash. */
    withNone?: boolean;
}) {
    const { t } = useTranslation();
    const date = useDate();
    const { state, days } = dueState(w.due_at, isActive(w.status));
    if (!w.due_at || state === 'none') return <span className="text-muted-foreground">{withNone ? t('vx.cmms.due.none') : '—'}</span>;
    if (state === 'late') {
        const how = days === 0 ? t('vx.cmms.due.late_today') : t('vx.cmms.due.late', { count: days });
        return inline
            ? <span className="font-medium text-status-critical">{how}</span>
            : <span className="block whitespace-nowrap font-medium text-status-critical">{date(w.due_at)}<span className="block text-xs">{how}</span></span>;
    }
    if (state === 'today' || state === 'tomorrow') {
        return <span className={cn('whitespace-nowrap', state === 'today' && isActive(w.status) && 'font-medium text-status-warning')}>{t(`vx.cmms.due.${state}`)}</span>;
    }
    return <span className={cn('whitespace-nowrap', !isActive(w.status) && 'text-muted-foreground')}>{date(w.due_at)}</span>;
}

/** An order on one row of a phone's list: how urgent, what, where, by when. */
export function WorkOrderRow({ w, end, children, plain }: {
    w: WorkOrder; end?: ReactNode; children?: ReactNode;
    /** Under a heading that already says the state. */
    plain?: boolean;
}) {
    const { t } = useTranslation();
    return (
        <span className="flex w-full min-w-0 items-start gap-3 px-4 py-3.5 text-left">
            <PriorityMark level={LEVEL[w.priority]} active={isActive(w.status)} label={t(`bld.cmms.priority.${w.priority}`)} className="mt-px size-6" />
            <span className="min-w-0 flex-1 space-y-1">
                <span className="line-clamp-2 text-base font-medium leading-snug">{w.title}</span>
                {w.asset && <span className="block text-sm text-muted-foreground">{w.asset}</span>}
                <span className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
                    <DueDate w={w} inline withNone />
                    {!plain && w.status !== 'open' && w.status !== 'assigned' && <WorkOrderStatus status={w.status} />}
                    {children}
                </span>
            </span>
            {end}
        </span>
    );
}

/** The steps, each a row to press. `big` is for a hand with a glove on. */
export function Steps({ w, big, disabled, onCheck }: { w: WorkOrder; big?: boolean; disabled: boolean; onCheck: (item: number, done: boolean) => void }) {
    const { t } = useTranslation();
    const steps = w.checklist ?? [];
    if (steps.length === 0) return null;
    return (
        <section className="space-y-2">
            <div className="flex items-baseline justify-between gap-3">
                <h3 className={cn('font-semibold', big ? 'text-base' : 'text-sm')}>{t('bld.cmms.checklist')}</h3>
                <span className="text-sm text-muted-foreground">{t('vx.mwo.steps_done', { done: steps.filter((c) => c.done).length, total: steps.length })}</span>
            </div>
            {(w.allowed.includes('start') || w.allowed.includes('resume')) && (
                <p className="text-sm text-muted-foreground">{t(w.allowed.includes('start') ? 'vx.mwo.start_first' : 'vx.mwo.resume_first')}</p>
            )}
            <div className="divide-y overflow-hidden rounded-lg border bg-card">
                {steps.map((c) => (
                    <button key={c.id} type="button" role="checkbox" aria-checked={c.done} disabled={disabled} onClick={() => onCheck(c.id, !c.done)}
                        className={cn('flex w-full items-center gap-3 px-3 text-left transition-colors enabled:hover:bg-accent/60 enabled:active:bg-accent focus-visible:-outline-offset-2',
                            big ? 'min-h-15 py-3 text-base' : 'min-h-10 py-2 text-sm')}>
                        <span aria-hidden className={cn('grid shrink-0 place-items-center rounded-sm border-2', big ? 'size-7' : 'size-5',
                            c.done ? 'border-primary bg-primary text-primary-foreground' : 'border-input', disabled && 'opacity-60')}>
                            {c.done && <Check size={big ? 20 : 14} />}
                        </span>
                        <span className={cn('min-w-0 flex-1', c.done && 'text-muted-foreground')}>{c.text}</span>
                    </button>
                ))}
            </div>
        </section>
    );
}

function Photo({ wo, id, name }: { wo: number; id: number; name: string }) {
    const { t } = useTranslation();
    const [url, setUrl] = useState<string | null>(null);
    useEffect(() => {
        let u: string | null = null;
        let gone = false;
        cmmsApi.photoBlob(wo, id).then((b) => { if (gone) return; u = URL.createObjectURL(b); setUrl(u); }).catch(() => undefined);
        return () => { gone = true; if (u) URL.revokeObjectURL(u); };
    }, [wo, id]);
    if (!url) return <div className="size-24 rounded-md border bg-muted" />;
    return (
        <a href={url} target="_blank" rel="noreferrer" aria-label={t('vx.cmms.open_photo', { name })} className="block size-24 overflow-hidden rounded-md border">
            <img src={url} alt="" className="size-full object-cover" />
        </a>
    );
}

export const Photos = ({ w }: { w: WorkOrder }) => ((w.photo_list ?? []).length === 0 ? null
    : <div className="flex flex-wrap gap-2">{(w.photo_list ?? []).map((p) => <Photo key={p.id} wo={w.id} id={p.id} name={p.filename} />)}</div>);

/** Takes a photo with the phone's camera, or picks a file on a computer. */
export function PhotoButton({ onPick, disabled, className }: { onPick: (f: File) => void; disabled: boolean; className?: string }) {
    const { t } = useTranslation();
    const camera = useRef<HTMLInputElement>(null);
    return (
        <>
            <input ref={camera} type="file" accept="image/*" capture="environment" className="hidden" tabIndex={-1} aria-hidden
                onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) onPick(f);
                    e.target.value = ''; // the same photo can be sent again after an error
                }} />
            <Button className={className} variant="outline" onClick={() => camera.current?.click()} disabled={disabled}>
                <Camera size={18} aria-hidden />{t('bld.cmms.photo')}
            </Button>
        </>
    );
}

export function Costs({ w }: { w: WorkOrder }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    return (
        <DetailList>
            <DetailItem label={t('bld.cmms.labor')}>
                {w.labor_hours > 0 && <span className="mr-2 font-normal text-muted-foreground">{num(w.labor_hours, lang, 2)} h</span>}{money(w.labor_cost, lang)}
            </DetailItem>
            <DetailItem label={t('bld.cmms.parts')}>{money(w.parts_cost, lang)}</DetailItem>
            <DetailItem label={t('bld.cmms.total')}><span className="font-semibold">{money(w.total_cost, lang)}</span></DetailItem>
        </DetailList>
    );
}

/** A moment: 24 dic, 09:12, or with `day` only its day. */
export function When({ at, day = false }: { at: string; day?: boolean }) {
    const date = useDate();
    return <time dateTime={at} className="whitespace-nowrap">{date(at, !day)}</time>;
}
