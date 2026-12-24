// Shared pieces of the buildings pages (HVAC faults, work orders, tenants, occupancy, special systems).
import { useEffect, useRef, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { WOPriority, WOStatus } from '@/api/buildings';
import { Building2, ChevronLeft } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { KpiTile } from '@/components/verticals/kit';
import { PriorityLabel, type PriorityLevel } from '@/components/ui/priority-mark';
import { severityPriority, type StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

/** A page of one organization, opened before one is chosen. */
export function PickOrg({ title }: { title: string }) {
    const { t } = useTranslation();
    return (
        <div className="space-y-6">
            <PageHeader title={title} />
            <Card><EmptyState icon={Building2} title={t('bld.pick_org')} /></Card>
        </div>
    );
}

/**
 * A list and, beside it, the one thing picked from it. Where there is no room
 * for both the pick takes the place of the list, with a way back.
 */
export function ListDetail({ list, picked, onBack, backLabel, children, className }: {
    list: ReactNode;
    /** What was picked by hand: null shows the list alone on a narrow screen. */
    picked: number | null;
    onBack: () => void;
    backLabel: string;
    children: ReactNode;
    /** The two widths, from `xl` up. */
    className?: string;
}) {
    const listRef = useRef<HTMLDivElement>(null);
    const detailRef = useRef<HTMLDivElement>(null);
    useEffect(() => {
        // The list is gone and the reader was half way down it: back to the top of the pick.
        if (picked !== null && listRef.current?.offsetParent === null) detailRef.current?.scrollIntoView?.({ block: 'start' });
    }, [picked]);
    return (
        <div className={cn('grid grid-cols-[minmax(0,1fr)] items-start gap-6', className)}>
            <div ref={listRef} className={cn('min-w-0', picked !== null && 'max-xl:hidden')}>{list}</div>
            <div ref={detailRef} className={cn('min-w-0 scroll-mt-20', picked === null && 'max-xl:hidden')}>
                <Button variant="ghost" className="-ml-2 mb-2 gap-1 px-2 xl:hidden" onClick={onBack}><ChevronLeft size={16} aria-hidden />{backLabel}</Button>
                {children}
            </div>
        </div>
    );
}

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
