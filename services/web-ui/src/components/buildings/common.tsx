// Shared pieces of the advanced buildings pages (FDD, airport, CMMS).
import { useTranslation } from 'react-i18next';
import { Badge } from '@/components/ui/badge';
import type { WOPriority, WOStatus } from '@/api/buildings';
import { priorityVariant } from '@/lib/buildings';

export function Tile({ label, value, unit, tone }: { label: string; value: string; unit?: string; tone?: 'bad' | 'good' }) {
    return (
        <div className="rounded-lg border bg-card p-3">
            <div className="text-xs text-muted-foreground">{label}</div>
            <div className={`text-xl font-semibold tabular-nums ${tone === 'bad' ? 'text-red-500' : tone === 'good' ? 'text-emerald-500' : ''}`}>
                {value}{unit && <span className="text-sm text-muted-foreground"> {unit}</span>}
            </div>
        </div>
    );
}

export function SeverityBadge({ severity }: { severity: string }) {
    const { t } = useTranslation();
    const variant = severity === 'critical' || severity === 'high' ? 'destructive' : severity === 'info' || severity === 'low' ? 'outline' : 'default';
    return <Badge variant={variant}>{t(`bld.severity.${severity}`, { defaultValue: severity })}</Badge>;
}

export function PriorityBadge({ priority }: { priority: WOPriority }) {
    const { t } = useTranslation();
    return <Badge variant={priorityVariant(priority)}>{t(`bld.cmms.priority.${priority}`)}</Badge>;
}

export function StatusBadge({ status }: { status: WOStatus }) {
    const { t } = useTranslation();
    const variant = status === 'in_progress' ? 'default' : status === 'completed' || status === 'closed' ? 'secondary' : 'outline';
    return <Badge variant={variant}>{t(`bld.cmms.status.${status}`)}</Badge>;
}
