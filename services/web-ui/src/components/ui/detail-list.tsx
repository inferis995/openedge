import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

/**
 * What a thing is, field by field: name on the left, value next to it. The
 * plate on a machine. `columns` puts the pairs side by side where there is room.
 */
export function DetailList({ children, columns = 1, className }: { children: ReactNode; columns?: 1 | 2 | 3; className?: string }) {
    return (
        <dl className={cn('grid gap-x-8 text-sm', columns === 2 && 'md:grid-cols-2', columns === 3 && 'md:grid-cols-2 xl:grid-cols-3', className)}>
            {children}
        </dl>
    );
}

export function DetailItem({ label, children, className }: { label: ReactNode; children?: ReactNode; className?: string }) {
    const empty = children === undefined || children === null || children === '' || children === false;
    return (
        <div className={cn('flex min-w-0 items-baseline justify-between gap-4 border-b py-2 last:border-b-0', className)}>
            <dt className="shrink-0 text-muted-foreground">{label}</dt>
            <dd className="min-w-0 break-words text-right font-medium">{empty ? <span className="font-normal text-muted-foreground">—</span> : children}</dd>
        </div>
    );
}
