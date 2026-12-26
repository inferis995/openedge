import type { TrendNote } from '@/api/history';

/** The two measuring cursors: instants, or not placed. */
export interface Measure { a: number | null; b: number | null }

/** Something that happened, on the time axis. */
export interface Mark {
    id: string;
    kind: 'alarm' | 'outage' | 'note';
    from: number;
    /** null: at one instant, or still going on. */
    to: number | null;
    open?: boolean;
    tone: 'critical' | 'warning' | 'info' | 'neutral';
    /** Of an alarm: as the server names it. */
    severity?: string;
    title: string;
    text: string;
    /** Whose it is. */
    source?: string;
    note?: TrendNote;
}
