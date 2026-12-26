// Shared helpers of the interlocks and sequences pages (docs/modules/SEQUENCES.md).
import type { RunStatus } from '@/api/sequences';
import type { StatusTone } from '@/lib/status';

export const SEVERITIES = ['info', 'warning', 'critical'];

export const RUN_TONE: Record<RunStatus, StatusTone> = {
    running: 'info', held: 'warning', completed: 'good', aborted: 'neutral', failed: 'critical',
};

/**
 * How often a live page asks again. Until something has loaded, slowly: each new try clears the error,
 * so at the live pace the page would show its skeleton for ever and never say what is wrong.
 */
export const livePoll = (ms: number) => (q: { state: { data?: unknown } }) => (q.state.data === undefined ? 30_000 : ms);

export const formatTime = (iso: string | null | undefined, lang: string) =>
    iso ? new Date(iso).toLocaleString(lang, { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '–';
