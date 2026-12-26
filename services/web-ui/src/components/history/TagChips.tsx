import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { HistoryTag } from '@/api/history';
import { X } from '@/components/icons';
import { Button } from '@/components/ui/button';

/** Chips in sight before the list is opened. */
const SOME = 12;

/** The tags something is about, each with a way to take it off. */
export function TagChips({ tags, onRemove, removeLabel, children }: {
    tags: Pick<HistoryTag, 'id' | 'name' | 'path' | 'unit'>[];
    /** Without it they are only shown. */
    onRemove?: (id: number) => void;
    removeLabel: (name: string) => string;
    /** After the last one: a way to add others. */
    children?: ReactNode;
}) {
    const { t } = useTranslation();
    const [all, setAll] = useState(false);
    return (
        <ul className="flex flex-wrap items-center gap-1.5">
            {(all ? tags : tags.slice(0, SOME)).map((g) => (
                <li key={g.id} className="inline-flex h-8 max-w-full items-center rounded-md border bg-muted pl-2.5 text-sm max-sm:h-11" title={g.path}>
                    <span className="truncate">{g.name}</span>
                    {g.unit && <span className="ml-1.5 text-muted-foreground">{g.unit}</span>}
                    {onRemove ? (
                        <button type="button" className="grid h-full w-8 shrink-0 place-items-center text-muted-foreground hover:text-foreground max-sm:w-11"
                            aria-label={removeLabel(g.name)} title={removeLabel(g.name)} onClick={() => onRemove(g.id)}>
                            <X size={16} />
                        </button>
                    ) : <span className="w-2.5" />}
                </li>
            ))}
            {!all && tags.length > SOME && (
                <li><Button type="button" variant="ghost" size="sm" onClick={() => setAll(true)}>{t('historyTools.export.other_tags', { count: tags.length - SOME })}</Button></li>
            )}
            {children && <li>{children}</li>}
        </ul>
    );
}
