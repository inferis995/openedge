// Shared pieces of the advanced buildings pages (FDD, airport, CMMS).
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { WOPriority, WOStatus } from '@/api/buildings';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { KpiTile } from '@/components/verticals/kit';
import { PriorityLabel, type PriorityLevel } from '@/components/ui/priority-mark';
import { severityPriority, type StatusTone } from '@/lib/status';

export function Tile({ label, value, unit, tone, help, period }: {
    label: string; value: string; unit?: string; tone?: 'bad' | 'good'; help?: ReactNode; period?: ReactNode;
}) {
    return <KpiTile label={label} value={value} unit={unit} help={help} period={period}
        tone={tone === 'bad' ? 'critical' : tone === 'good' ? 'good' : undefined} />;
}

export function SeverityBadge({ severity }: { severity: string }) {
    const { t } = useTranslation();
    return <PriorityLabel level={severityPriority(severity)}>{t(`bld.severity.${severity}`, { defaultValue: severity })}</PriorityLabel>;
}

const PRIORITY_LEVEL: Record<WOPriority, PriorityLevel> = { urgent: 1, high: 2, medium: 3, low: 4 };

export function PriorityBadge({ priority }: { priority: WOPriority }) {
    const { t } = useTranslation();
    return <PriorityLabel level={PRIORITY_LEVEL[priority]}>{t(`bld.cmms.priority.${priority}`)}</PriorityLabel>;
}

const STATUS_TONE: Record<WOStatus, StatusTone> = {
    open: 'warning', assigned: 'info', in_progress: 'good', on_hold: 'warning', completed: 'neutral', closed: 'neutral', cancelled: 'neutral',
};

export function StatusBadge({ status }: { status: WOStatus }) {
    const { t } = useTranslation();
    return <ToneBadge tone={STATUS_TONE[status]}>{t(`bld.cmms.status.${status}`)}</ToneBadge>;
}
