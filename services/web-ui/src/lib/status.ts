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
