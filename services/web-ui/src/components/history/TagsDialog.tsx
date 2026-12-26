import { useDeferredValue, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { SearchInput } from '@/components/ui/filters';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { usePhone } from '@/hooks/usePhone';
import { cn } from '@/lib/utils';
import { findTags, useTagList } from './useTagList';

export interface TagsDialogProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    chosen: number[];
    onChoose: (ids: number[]) => void;
    max: number;
}

/** As many as a list can show at once: beyond them, more letters. */
const SHOWN = 200;

/** Chooses tags among all those of the organization. */
export function TagsDialog({ open, onOpenChange, ...rest }: TagsDialogProps) {
    const { t } = useTranslation();
    const phone = usePhone();
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            {/* On a phone the keyboard would cover the list before it is seen. */}
            <DialogContent className="max-w-2xl focus-visible:outline-none"
                onOpenAutoFocus={(e) => { if (phone) { e.preventDefault(); (e.currentTarget as HTMLElement).focus(); } }}>
                <DialogHeader>
                    <DialogTitle>{t('historyTools.choose.title')}</DialogTitle>
                    <DialogDescription>{t('historyTools.choose.subtitle', { max: rest.max })}</DialogDescription>
                </DialogHeader>
                <Choose {...rest} onClose={() => onOpenChange(false)} />
            </DialogContent>
        </Dialog>
    );
}

function Choose({ chosen, onChoose, max, onClose }: Omit<TagsDialogProps, 'open' | 'onOpenChange'> & { onClose: () => void }) {
    const { t } = useTranslation();
    const { tags, error, refetch } = useTagList();
    const [query, setQuery] = useState('');
    const late = useDeferredValue(query);
    const [picked, setPicked] = useState<ReadonlySet<number>>(new Set(chosen));
    const found = useMemo(() => findTags(tags ?? [], late), [tags, late]);
    const shown = found.slice(0, SHOWN);
    const others = found.filter((x) => !picked.has(x.id));
    const full = picked.size >= max;

    const pick = (ids: number[], on: boolean) => setPicked((p) => {
        const next = new Set(p);
        for (const id of ids) {
            if (on) next.add(id);
            else next.delete(id);
        }
        return next;
    });

    return (
        <form className="grid min-w-0 gap-3" onSubmit={(e) => { e.preventDefault(); onChoose([...picked]); onClose(); }}>
            <SearchInput value={query} onValueChange={setQuery} placeholder={t('historyTools.choose.search')} className="sm:w-full" autoComplete="off" />
            {error && !tags ? <ErrorState title={t('historyTools.choose.failed')} error={error} onRetry={() => void refetch()} />
                : !tags ? <PageSkeleton rows={6} />
                    : (
                        <div className="h-[50vh] min-h-40 overflow-y-auto overscroll-contain rounded-md border">
                            {shown.length === 0 && <p className="p-4 text-sm text-muted-foreground">{t(tags.length ? 'historyTools.choose.none_found' : 'historyTools.choose.no_tags', { query: late })}</p>}
                            <ul className="divide-y">
                                {shown.map((x, i) => {
                                    const on = picked.has(x.id);
                                    return (
                                        <li key={x.id}>
                                            {x.path !== shown[i - 1]?.path && <p className="bg-muted px-3 py-1 text-xs text-muted-foreground">{x.path}</p>}
                                            <label className={cn('flex min-h-10 cursor-pointer items-center gap-3 px-3 py-1.5 max-sm:min-h-11', on ? 'bg-primary/5' : 'hover:bg-accent', !on && full && 'cursor-not-allowed opacity-60')}>
                                                <Checkbox checked={on} disabled={!on && full} onCheckedChange={(v) => pick([x.id], v)} />
                                                <span className="min-w-0 flex-1">
                                                    <span className="block truncate text-sm">{x.name}{x.unit && <span className="text-muted-foreground"> {x.unit}</span>}</span>
                                                    {x.code !== x.name && <span className="block truncate text-xs text-muted-foreground">{x.code}</span>}
                                                </span>
                                                {!x.stored && <span className="shrink-0 text-xs text-muted-foreground">{t('historyTools.choose.not_stored')}</span>}
                                            </label>
                                        </li>
                                    );
                                })}
                            </ul>
                            {found.length > SHOWN && <p className="border-t p-3 text-xs text-muted-foreground">{t('historyTools.choose.more', { count: found.length - SHOWN })}</p>}
                        </div>
                    )}
            <div className="flex min-h-8 flex-wrap items-center gap-2 text-sm" role="status">
                <span className={cn('mr-auto', full && 'font-medium text-status-warning')}>{t(full ? 'historyTools.choose.full' : 'historyTools.choose.picked', { count: picked.size, max })}</span>
                {late.trim() !== '' && others.length > 1 && picked.size + others.length <= max && (
                    <Button type="button" variant="ghost" size="sm" onClick={() => pick(others.map((x) => x.id), true)}>{t('historyTools.choose.all_found', { count: others.length })}</Button>
                )}
                {picked.size > 0 && <Button type="button" variant="ghost" size="sm" onClick={() => setPicked(new Set())}>{t('historyTools.choose.none')}</Button>}
            </div>
            <DialogFooter>
                <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button type="submit" disabled={!tags}>{t('historyTools.choose.confirm')}</Button>
            </DialogFooter>
        </form>
    );
}
