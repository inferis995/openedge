import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

const FILL: Record<StatusTone, string> = {
    good: 'bg-signal-good', warning: 'bg-signal-warning', critical: 'bg-signal-critical',
    info: 'bg-signal-info', neutral: 'bg-signal-neutral',
};

/**
 * A figure on its scale, with the notch it should reach: the needle and the
 * red line of a panel instrument, lying down. It stays grey while the figure
 * is where it should be and takes a colour only when it is not, so a column
 * of twenty of them shows the two to look at.
 */
export function RangeBar({ value, min = 0, max = 100, target, tone = 'neutral', label, className }: {
    value: number | null | undefined;
    min?: number;
    max?: number;
    /** Where the notch goes. */
    target?: number;
    tone?: StatusTone;
    /** What it measures, for a screen reader. Without it the bar is decoration next to a written figure. */
    label?: string;
    className?: string;
}) {
    const at = (v: number) => Math.min(100, Math.max(0, ((v - min) / (max - min || 1)) * 100));
    return (
        <div className={cn('relative h-2 w-full rounded-[2px] bg-secondary', className)}
            {...(label
                ? { role: 'meter', 'aria-label': label, 'aria-valuemin': min, 'aria-valuemax': max, 'aria-valuenow': value ?? undefined }
                : { 'aria-hidden': true })}>
            {value != null && <div className={cn('h-full rounded-[2px]', FILL[tone])} style={{ width: `${at(value)}%` }} />}
            {target !== undefined && (
                <div className="absolute -inset-y-1 w-0.5 -translate-x-1/2 bg-foreground" style={{ left: `${at(target)}%` }} />
            )}
        </div>
    );
}

/** A few days (or shifts, or hours) as columns, each with its figure written on it. */
export function MiniColumns({ items, max, target, format = String, height = 72, className }: {
    items: { key: string; label: string; value: number | null; tone?: StatusTone; title?: string }[];
    max?: number;
    target?: number;
    format?: (v: number) => string;
    height?: number;
    className?: string;
}) {
    const top = max ?? Math.max(1, ...items.map((i) => i.value ?? 0));
    return (
        <div className={cn('w-full', className)}>
            <div className="relative flex items-end gap-1.5 border-b border-input/70" style={{ height }}>
                {target !== undefined && (
                    <div className="absolute inset-x-0 border-t border-dashed border-foreground/60" style={{ bottom: `${(target / top) * (100 - 1800 / height)}%` }} aria-hidden />
                )}
                {items.map((i) => (
                    <div key={i.key} title={i.title} className="flex h-full min-w-0 flex-1 flex-col items-center justify-end">
                        <span className={cn('relative h-[18px] bg-card px-0.5 text-xs leading-[18px]', i.value ? 'text-foreground' : 'text-muted-foreground')}>
                            {i.value === null ? '–' : format(i.value)}
                        </span>
                        <div className={cn('w-full max-w-9 rounded-t-[2px]', FILL[i.tone ?? 'neutral'])}
                            style={{ height: i.value ? `max(2px, ${(i.value / top) * (100 - 1800 / height)}%)` : 0 }} />
                    </div>
                ))}
            </div>
            <div className="mt-1 flex gap-1.5">
                {items.map((i) => (
                    <span key={i.key} className="min-w-0 flex-1 truncate text-center text-xs text-muted-foreground">{i.label}</span>
                ))}
            </div>
        </div>
    );
}
