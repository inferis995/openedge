export type StatusTone = 'good' | 'warning' | 'critical' | 'info' | 'neutral';

/** The tone of an alarm severity, as the server spells it. */
export function severityTone(severity: string | undefined | null): StatusTone {
    switch ((severity ?? '').toLowerCase()) {
        case 'critical': case 'high': case 'p1': return 'critical';
        case 'warning': case 'medium': case 'p2': case 'p3': return 'warning';
        case 'info': case 'low': case 'p4': return 'info';
        default: return 'neutral';
    }
}

/**
 * The priority of an alarm severity, 1 (now) to 4 (for information): the same
 * as the server's (internal/alarms, PriorityFromSeverity).
 */
export function severityPriority(severity: string | undefined | null): 1 | 2 | 3 | 4 {
    switch ((severity ?? '').toLowerCase()) {
        case 'critical': case 'urgent': case 'emergency': case 'p1': return 1;
        case 'high': case 'major': case 'p2': return 2;
        case 'warning': case 'medium': case 'minor': case 'p3': return 3;
        default: return 4;
    }
}
