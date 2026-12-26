import { memo, useDeferredValue, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { tagsApi } from '@/api/tags';
import { Check, Plus } from '@/components/icons';
import { FavoriteStar } from '@/components/mobile/FavoriteStar';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { SearchInput, Segmented } from '@/components/ui/filters';
import { useFavorites } from '@/hooks/useFavorites';
import { searchTags, type TrendTag } from '@/hooks/useTrendTags';
import { cn } from '@/lib/utils';
import { isState } from '@/lib/trendData';
import { formatValue, NONE, stateName } from '@/lib/trendFormat';
import { MAX_PENS } from '@/lib/trendView';

/** Dragged from here onto the chart: tag ids, comma separated. */
export const TAG_DRAG = 'application/x-openedge-tags';
/** As many as a list can show at once: beyond them, more letters. */
const SHOWN = 200;

export interface TagPickerProps {
    orgId: number;
    tags: TrendTag[];
    loading: boolean;
    error: unknown;
    onRetry: () => void;
    chosen: number[];
    onAdd: (ids: number[]) => void;
    onRemove: (id: number) => void;
    className?: string;
}

/** Every tag of the organization, found by name, address, unit or place. */
export function TagPicker({ orgId, tags, loading, error, onRetry, chosen, onAdd, onRemove, className }: TagPickerProps) {
    const { t, i18n } = useTranslation();
    const [query, setQuery] = useState('');
    const [only, setOnly] = useState<'all' | 'favorites'>('all');
    const late = useDeferredValue(query);
    const { favorites, isLoading: favoritesLoading, error: favoritesError } = useFavorites();
    const list = useRef<HTMLDivElement>(null);

    const starred = useMemo(() => new Set(favorites.flatMap(f => (f.tag ? [f.tag.id] : []))), [favorites]);
    const found = useMemo(() => searchTags(only === 'favorites' ? tags.filter(x => starred.has(x.id)) : tags, late), [tags, late, only, starred]);
    const shown = found.slice(0, SHOWN);
    const ids = shown.map(x => x.id);
    const last = useQuery({
        queryKey: ['trend-last-values', orgId, ids], queryFn: () => tagsApi.getShadows(ids), enabled: ids.length > 0,
        refetchInterval: 15_000, staleTime: 10_000, placeholderData: keepPreviousData,
    });
    const values = useMemo(() => new Map((last.data ?? []).map(v => [v.tag_id, v])), [last.data]);
    const words = { yes: t('trendPage.state_yes'), no: t('trendPage.state_no') };
    const valueOf = (x: TrendTag): string => {
        const v = values.get(x.id);
        if (!v || v.value === null || v.value === undefined || v.quality === 2) return NONE;
        if (x.tag.data_type === 'STRING') return String(v.value);
        const n = typeof v.value === 'boolean' ? Number(v.value) : Number(v.value);
        if (!Number.isFinite(n)) return NONE;
        return isState(x.tag) ? stateName(x.tag, n, [], words, i18n.language) : `${formatValue(n, x.tag.decimals, i18n.language)}${x.unit && ` ${x.unit}`}`;
    };
    const full = chosen.length >= MAX_PENS;

    // Up and down through the results, from the field too: nothing to reach for the mouse for.
    const walk = (e: KeyboardEvent) => {
        if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
        const rows = [...(list.current?.querySelectorAll<HTMLButtonElement>('[data-tag]') ?? [])];
        const at = rows.indexOf(document.activeElement as HTMLButtonElement);
        const next = rows[at < 0 ? 0 : at + (e.key === 'ArrowDown' ? 1 : -1)];
        if (!next) return;
        e.preventDefault();
        next.focus();
    };

    const nothing = only === 'favorites' && !starred.size ? t('trendPage.no_favorites') : tags.length ? t('trendPage.no_tag_found', { query: late }) : t('trendPage.no_tags');
    return (
        <div className={cn('flex min-h-0 flex-col', className)} onKeyDown={walk}>
            <div className="grid gap-2 p-3">
                <SearchInput value={query} onValueChange={setQuery} placeholder={t('trendPage.search_tags')} className="sm:w-full" autoComplete="off" />
                <div className="flex items-center justify-between gap-2">
                    <Segmented label={t('trendPage.which_tags')} value={only} onValueChange={setOnly}
                        options={[{ value: 'all', label: t('trendPage.all_tags') }, { value: 'favorites', label: t('trendPage.favorites') }]} />
                    <span className={cn('text-xs text-muted-foreground', full && 'font-medium text-status-warning')}>{t('trendPage.pens_of', { count: chosen.length, max: MAX_PENS })}</span>
                </div>
                {full && <p className="text-xs text-status-warning" role="status">{t('trendPage.pens_limit', { max: MAX_PENS })}</p>}
            </div>
            <div ref={list} className="min-h-0 flex-1 overflow-y-auto overscroll-contain border-t">
                {error || (only === 'favorites' && favoritesError) ? <ErrorState error={error ?? favoritesError} onRetry={onRetry} className="m-3" />
                    : loading || (only === 'favorites' && favoritesLoading) ? <div className="p-3"><PageSkeleton rows={5} /></div>
                        : !shown.length ? <p className="p-4 text-sm text-muted-foreground">{nothing}</p> : (
                            <ul className="divide-y">
                                {shown.map((x, i) => (
                                    <TagItem key={x.id} tag={x} value={valueOf(x)} on={chosen.includes(x.id)} full={full} onAdd={onAdd} onRemove={onRemove}
                                        path={i && shown[i - 1].path === x.path ? '' : x.path} />
                                ))}
                            </ul>
                        )}
                {found.length > SHOWN && <p className="p-3 text-xs text-muted-foreground">{t('trendPage.more_tags', { count: found.length - SHOWN })}</p>}
            </div>
        </div>
    );
}

const TagItem = memo(function TagItem({ tag, value, path, on, full, onAdd, onRemove }: {
    tag: TrendTag; value: string; path: string; on: boolean; full: boolean; onAdd: (ids: number[]) => void; onRemove: (id: number) => void;
}) {
    const { t } = useTranslation();
    return (
        <li className={cn(on && 'bg-accent/60')}>
            {path && <p className="bg-muted/70 px-3 py-1 text-xs text-muted-foreground">{path}</p>}
            <div className="flex items-center gap-1 pr-1">
                <button type="button" data-tag={tag.id} disabled={!on && full} aria-pressed={on} draggable={!on && !full}
                    title={t(on ? 'trendPage.remove_pen' : 'trendPage.add_pen', { name: tag.name })}
                    onDragStart={e => { e.dataTransfer.setData(TAG_DRAG, String(tag.id)); e.dataTransfer.effectAllowed = 'copy'; }}
                    onClick={() => (on ? onRemove(tag.id) : onAdd([tag.id]))}
                    className="flex min-h-11 min-w-0 flex-1 items-center gap-2 px-3 py-1.5 text-left outline-hidden hover:bg-accent focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring disabled:opacity-50">
                    <span className={cn('flex size-5 shrink-0 items-center justify-center rounded-sm border', on ? 'border-primary bg-primary text-primary-foreground' : 'border-input text-muted-foreground')}>
                        {on ? <Check size={20} /> : <Plus size={16} />}
                    </span>
                    <span className="min-w-0 flex-1">
                        <span className="block truncate text-sm font-medium">{tag.name}</span>
                        <span className="block truncate text-xs text-muted-foreground">{tag.historize ? tag.code : t('trendPage.not_stored')}</span>
                    </span>
                    <span className="max-w-28 shrink-0 truncate text-right text-sm">{value}</span>
                </button>
                <FavoriteStar tagId={tag.id} className="max-md:size-11 pointer-coarse:size-11" />
            </div>
        </li>
    );
});
