// Shared helpers of the interlocks and sequences pages (docs/modules/SEQUENCES.md).
import type { RunStatus } from '@/api/sequences';
import type { StatusTone } from '@/lib/status';

export const SEVERITIES = ['info', 'warning', 'critical'];

export const RUN_TONE: Record<RunStatus, StatusTone> = {
    running: 'info', held: 'warning', completed: 'good', aborted: 'neutral', failed: 'critical',
};

export const formatTime = (iso: string | null | undefined, lang: string) =>
    iso ? new Date(iso).toLocaleString(lang, { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '–';
