import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

import type { StatusTone } from '@/lib/status';

const TONES: Record<StatusTone, string> = {
    good: 'border-transparent px-0 text-foreground',
    warning: 'border-status-warning/35 bg-status-warning/10 text-status-warning',
    critical: 'border-status-critical/35 bg-status-critical/10 text-status-critical',
    info: 'border-status-info/30 bg-status-info/8 text-status-info',
    neutral: 'border-transparent px-0 text-muted-foreground',
};

const DOTS: Record<StatusTone, string> = {
    good: 'bg-signal-good',
    warning: 'bg-signal-warning',
    critical: 'bg-signal-critical',
    info: 'bg-signal-info',
    neutral: 'bg-signal-neutral',
};

/**
 * A state in a word: online, in alarm, disabled. Four meanings, four
 * colours, from the design tokens, the same in every page and readable in
 * both themes. What is normal is a lamp and plain words; only what wants
 * attention gets a box, so in a table of two hundred rows the eye lands on
 * the three that matter (ISA-101).
 */
export function StatusBadge({ tone, children, dot = true, pulse = false, className }: {
    tone: StatusTone;
    children: ReactNode;
    dot?: boolean;
    /** A pulsing dot for a state that needs attention now (an active alarm). */
    pulse?: boolean;
    className?: string;
}) {
    return (
        <span className={cn('inline-flex items-center gap-1.5 whitespace-nowrap rounded-sm border px-1.5 py-px text-xs font-medium', TONES[tone], className)}>
            {dot && <span aria-hidden className={cn('size-2 shrink-0 rounded-full', DOTS[tone], pulse && 'animate-pulse')} />}
            {children}
        </span>
    );
}
