// Pure helpers of the special systems pages (docs/modules/SPECIAL_SYSTEMS.md).
import type { PointState, SystemKind } from '@/api/specialSystems';
import type { StatusTone } from '@/lib/status';

export const SYSTEM_KINDS: SystemKind[] = ['fire', 'intrusion', 'access', 'cctv', 'elevator', 'emergency_lighting', 'other'];
export const POINT_STATES: PointState[] = ['normal', 'alarm', 'fault', 'disabled', 'test', 'isolated'];

/** The tone of a normalized state. */
export function stateTone(s: PointState | undefined): StatusTone {
    switch (s) {
        case 'alarm': return 'critical';
        case 'fault': return 'warning';
        case 'disabled': case 'isolated': case 'test': return 'info';
        case 'normal': return 'good';
        default: return 'neutral';
    }
}

const RANK: Record<string, number> = { alarm: 5, fault: 4, isolated: 3, disabled: 3, test: 2, normal: 1 };

/** The state that needs attention most. */
export function worstState(states: PointState[]): PointState {
    return states.reduce<PointState>((w, s) => ((RANK[s] ?? 0) > (RANK[w] ?? 0) ? s : w), 'unknown');
}

/** Only http(s) links are opened or shown as images. */
export function safeLink(u: string | undefined): string | undefined {
    if (!u) return undefined;
    try {
        const p = new URL(u);
        return p.protocol === 'http:' || p.protocol === 'https:' ? p.toString() : undefined;
    } catch {
        return undefined;
    }
}
