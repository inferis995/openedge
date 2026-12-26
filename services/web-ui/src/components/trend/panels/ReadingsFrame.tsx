import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';
import { WIDE_BOX } from './box';

/**
 * Around a table of readings, which stays a table on a phone too: its few
 * narrow columns fit, and a card for each reading would hide how they go on.
 * The heading and the times stay in sight while the rest scrolls.
 */
export function ReadingsFrame({ busy, wide, children }: {
    busy?: boolean;
    /** Many columns: the first, with the times, stays when they scroll sideways. */
    wide?: boolean;
    children: ReactNode;
}) {
    return (
        <div className={cn(WIDE_BOX, 'overflow-auto transition-opacity sm:max-h-[70vh] in-data-panel:max-h-none in-data-panel:min-h-36 in-data-panel:flex-1', busy && 'opacity-60')} aria-busy={busy}>
            {/* design-ok: narrow columns that are read down, on a phone too */}
            <table className={cn(
                'w-full border-separate border-spacing-0 text-sm',
                // Lines on the cells: those of a row do not follow a heading that stays.
                '[&_td]:border-b [&_tr:last-child_td]:border-b-0 [&_tr]:border-0',
                '[&_thead_th]:sticky [&_thead_th]:top-0 [&_thead_th]:z-10 [&_thead_th]:border-b [&_thead_th]:bg-muted',
                wide && '[&_tr>*:first-child]:sticky [&_tr>*:first-child]:left-0 [&_tbody_tr>*:first-child]:bg-card [&_thead_tr>*:first-child]:z-20',
            )}>
                {children}
            </table>
        </div>
    );
}
