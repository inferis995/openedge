import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

import type { StatusTone } from '@/lib/status';

const TONES: Record<StatusTone, string> = {
    good: 'border-status-good/30 bg-status-good/10 text-status-good',
    warning: 'border-status-warning/30 bg-status-warning/10 text-status-warning',
    critical: 'border-status-critical/30 bg-status-critical/10 text-status-critical',
    info: 'border-status-info/30 bg-status-info/10 text-status-info',
    neutral: 'border-border bg-muted text-status-neutral',
};

const DOTS: Record<StatusTone, string> = {
    good: 'bg-status-good',
    warning: 'bg-status-warning',
    critical: 'bg-status-critical',
    info: 'bg-status-info',
    neutral: 'bg-status-neutral',
};

/**
 * A state in a word: online, in alarm, disabled. Four meanings, four
 * colours, from the design tokens (--status-*), the same in every page and
 * readable in both themes. The dot repeats the tone for who cannot tell red
 * from green, the word says it for everybody.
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
        <span className={cn('inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2 py-0.5 text-xs font-medium', TONES[tone], className)}>
            {dot && <span aria-hidden className={cn('size-1.5 shrink-0 rounded-full', DOTS[tone], pulse && 'animate-pulse')} />}
            {children}
        </span>
    );
}
