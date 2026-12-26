import type { ReactNode } from 'react';

/** A part of a long form: its heading, and a line above it when it is not the first. */
export function FormSection({ title, action, children }: { title?: ReactNode; action?: ReactNode; children: ReactNode }) {
    return (
        <section className="space-y-3 border-t pt-4 first:border-t-0 first:pt-0">
            {(title || action) && (
                <div className="flex min-h-8 items-center justify-between gap-3">
                    <h3 className="flex items-center gap-1 text-base font-semibold">{title}</h3>
                    {action}
                </div>
            )}
            {children}
        </section>
    );
}
