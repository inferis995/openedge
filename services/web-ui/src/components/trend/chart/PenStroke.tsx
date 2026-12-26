import { cn } from '@/lib/utils';
import { dashOf } from './scene';

/** A bit of the pen's line, as it is on the chart: colour and dash. */
export function PenStroke({ color, slot, width = 3, className }: { color: string; slot: number; width?: number; className?: string }) {
    return (
        <svg width="18" height="10" viewBox="0 0 18 10" aria-hidden="true" className={cn('shrink-0', className)}>
            <line x1="0" y1="5" x2="18" y2="5" stroke={color} strokeWidth={width} strokeDasharray={dashOf(slot).map(n => n / 1.5).join(' ')} />
        </svg>
    );
}
