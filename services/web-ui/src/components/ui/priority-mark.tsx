import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

export type PriorityLevel = 1 | 2 | 3 | 4;

const SHAPES: Record<PriorityLevel, { path: string; y: number; fill: string }> = {
    1: { path: 'M3 1h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H3a2 2 0 0 1-2-2V3a2 2 0 0 1 2-2Z', y: 14.3, fill: 'fill-signal-critical' },
    2: { path: 'M8.9.9a1.6 1.6 0 0 1 2.2 0l8 8a1.6 1.6 0 0 1 0 2.2l-8 8a1.6 1.6 0 0 1-2.2 0l-8-8a1.6 1.6 0 0 1 0-2.2Z', y: 14.1, fill: 'fill-signal-critical' },
    3: { path: 'M8.7 1.7a1.5 1.5 0 0 1 2.6 0l8.3 14.6a1.5 1.5 0 0 1-1.3 2.2H1.7a1.5 1.5 0 0 1-1.3-2.2Z', y: 16.4, fill: 'fill-signal-warning' },
    4: { path: 'M10 .8a9.2 9.2 0 1 1 0 18.4A9.2 9.2 0 0 1 10 .8Z', y: 14.2, fill: 'fill-signal-info' },
};

/**
 * How urgent something is, said three times: by shape, by colour and by
 * number (ISA-101). A red square and a red diamond are told apart without
 * colours, in a photocopy and from across the room.
 *
 * `active={false}` is the same mark switched off: an alarm that went back to
 * normal keeps its shape and loses its colour, so what is still open stands out.
 */
export function PriorityMark({ level, active = true, label, className }: {
    level: PriorityLevel;
    active?: boolean;
    /** Read by a screen reader when the mark stands alone, without a word next to it. */
    label?: string;
    className?: string;
}) {
    const s = SHAPES[level];
    return (
        <svg viewBox="0 0 20 20" className={cn('size-5 shrink-0', className)}
            {...(label ? { role: 'img', 'aria-label': label } : { 'aria-hidden': true })}>
            {label && <title>{label}</title>}
            <path d={s.path} className={active ? s.fill : 'fill-transparent stroke-signal-neutral'} strokeWidth={active ? 0 : 1.4} />
            <text x="10" y={s.y} textAnchor="middle" fontSize={level === 3 ? 11 : 12} fontWeight="720"
                className={!active ? 'fill-muted-foreground' : level === 3 ? 'fill-[#1c1a10]' : 'fill-white'}>{level}</text>
        </svg>
    );
}

/** The mark with its word: "Critico", "P1". */
export function PriorityLabel({ level, active = true, children, className }: {
    level: PriorityLevel;
    active?: boolean;
    children: ReactNode;
    className?: string;
}) {
    return (
        <span className={cn('inline-flex items-center gap-1.5 whitespace-nowrap text-sm font-medium',
            active ? 'text-foreground' : 'text-muted-foreground', className)}>
            <PriorityMark level={level} active={active} className="size-[1.125rem]" />
            {children}
        </span>
    );
}
