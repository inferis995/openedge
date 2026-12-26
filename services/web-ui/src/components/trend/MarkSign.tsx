import { useTranslation } from 'react-i18next';
import { MessageSquare } from '@/components/icons';
import { PriorityMark } from '@/components/ui/priority-mark';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';
import type { Mark } from './chart/types';

/** What stands before something that happened, in a list: the priority of an alarm, the lamp of a gateway. */
export function MarkSign({ mark: { kind, severity, tone, open }, className }: { mark: Mark; className?: string }) {
    const { t } = useTranslation();
    if (kind === 'alarm') {
        return <PriorityMark level={severityPriority(severity)} active={open} label={t(`alarmsPage.severity_${(severity ?? '').toLowerCase()}`, { defaultValue: severity })} className={cn('size-[1.125rem]', className)} />;
    }
    return (
        <span className={cn('flex size-[1.125rem] shrink-0 items-center justify-center text-muted-foreground', className)} aria-hidden>
            {kind === 'note' ? <MessageSquare size={16} /> : <span className={cn('size-2 rounded-full', tone === 'warning' ? 'bg-signal-warning' : 'bg-signal-neutral')} />}
        </span>
    );
}
