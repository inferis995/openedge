import type { ReactNode } from 'react';

/** What a tab is for, and what one can do there. */
export default function TabIntro({ text, children }: { text: ReactNode; children?: ReactNode }) {
    return (
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between sm:gap-6">
            <p className="max-w-[80ch] text-sm text-muted-foreground">{text}</p>
            {children && <div className="shrink-0">{children}</div>}
        </div>
    );
}
