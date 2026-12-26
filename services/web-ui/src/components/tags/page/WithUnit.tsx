import type { ReactNode } from 'react';

/** A field for a figure, with its unit after it. */
export function WithUnit({ unit, children }: { unit?: string; children: ReactNode }) {
    return (
        <div className="flex items-center gap-2">
            <div className="min-w-0 flex-1">{children}</div>
            {unit && <span className="shrink-0 text-sm text-muted-foreground">{unit}</span>}
        </div>
    );
}
