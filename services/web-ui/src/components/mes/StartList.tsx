// What can be started on the machine now, a row each: the whole row is the
// button, for a gloved hand.
import type { ReactNode } from 'react';
import { ChevronRight } from '@/components/icons';

export interface StartItem { id: number; name: string; detail: string; quantity: string; onStart: () => void }

export function StartList({ id, title, items, start, disabled, children }: {
    id: string; title: string; items: StartItem[]; start: string; disabled: boolean; children?: ReactNode;
}) {
    return (
        <section className="overflow-hidden rounded-lg border bg-card" aria-labelledby={id}>
            <h2 id={id} className="px-4 py-4 text-2xl font-semibold sm:px-5">{title}</h2>
            {children}
            {items.length > 0 && (
                <ul className="divide-y border-t">
                    {items.map((x) => (
                        <li key={x.id}>
                            <button type="button" disabled={disabled} onClick={x.onStart}
                                className="flex min-h-20 w-full items-center gap-4 px-4 py-3 text-left hover:bg-accent focus-visible:-outline-offset-2 disabled:opacity-50 sm:px-5">
                                <span className="min-w-0 flex-1">
                                    <span className="block truncate text-xl font-semibold">{x.name}</span>
                                    <span className="block truncate text-base text-muted-foreground">{x.detail}</span>
                                </span>
                                <span className="shrink-0 text-xl max-sm:hidden">{x.quantity}</span>
                                <span className="inline-flex shrink-0 items-center gap-1 text-lg font-semibold text-primary">{start}<ChevronRight size={20} aria-hidden /></span>
                            </button>
                        </li>
                    ))}
                </ul>
            )}
        </section>
    );
}
