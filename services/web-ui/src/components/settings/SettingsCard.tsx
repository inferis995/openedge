import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

/**
 * One block of a settings page: what it is, what it does, the controls, and
 * (when the block saves together) a footer with the save button. Blocks that
 * save as soon as they are changed say so in the footer note instead.
 */
export function SettingsCard({ title, description, actions, children, footer, className }: {
    title: ReactNode;
    description?: ReactNode;
    /** At the end of the heading: a switch, a small button. */
    actions?: ReactNode;
    /** Nothing: the heading (and its action) is the whole block. */
    children?: ReactNode;
    footer?: ReactNode;
    className?: string;
}) {
    const empty = children === undefined || children === null || children === false;
    return (
        <section className={cn('rounded-lg border bg-card', className)}>
            <header className={cn('flex items-start justify-between gap-4 px-4 pt-4 sm:px-5', empty && 'pb-4')}>
                <div className="min-w-0 space-y-0.5">
                    <h2 className="text-base font-semibold">{title}</h2>
                    {description && <p className="max-w-[72ch] text-sm text-muted-foreground">{description}</p>}
                </div>
                {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
            </header>
            {!empty && <div className="px-4 py-4 sm:px-5">{children}</div>}
            {footer && (
                <footer className="flex flex-col-reverse gap-2 border-t bg-muted/30 px-4 py-3 sm:flex-row sm:items-center sm:justify-end sm:px-5">
                    {footer}
                </footer>
            )}
        </section>
    );
}
