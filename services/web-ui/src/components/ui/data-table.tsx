import type { ReactNode } from 'react';
import { ChevronLeft, ChevronRight, Columns3, Search, X } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
    DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuLabel, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { cn } from '@/lib/utils';
import type { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import type { MoreRows } from '@/hooks/useCursorList';

/*
 * The conventions of a list page, as pieces a page composes around its own
 * <Table>: the toolbar (search left, filters, column choice and actions
 * right), the pager under the table, and the hooks that keep the state. A
 * table is never replaced: the page keeps its rows and cells.
 */

export function DataTableToolbar({ search, onSearch, searchPlaceholder, filters, actions, className }: {
    search?: string;
    onSearch?: (v: string) => void;
    searchPlaceholder?: string;
    /** Selects, toggles: what narrows the rows. */
    filters?: ReactNode;
    /** Column choice, export, refresh. */
    actions?: ReactNode;
    className?: string;
}) {
    const { t } = useTranslation();
    const label = searchPlaceholder ?? t('shell.table.search');
    return (
        <div className={cn('flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center', className)}>
            {onSearch && (
                <div className="relative w-full sm:w-64">
                    <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
                    <Input value={search ?? ''} onChange={(e) => onSearch(e.target.value)} placeholder={label}
                        aria-label={label} className="pl-8 pr-8 [&::-webkit-search-cancel-button]:hidden" type="search" />
                    {search && (
                        <button type="button" onClick={() => onSearch('')} aria-label={t('shell.table.clear_search')}
                            className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-0.5 text-muted-foreground hover:text-foreground">
                            <X className="size-4" />
                        </button>
                    )}
                </div>
            )}
            {filters && <div className="flex flex-wrap items-center gap-2">{filters}</div>}
            {actions && <div className="flex flex-wrap items-center gap-2 sm:ml-auto">{actions}</div>}
        </div>
    );
}

export function ColumnVisibilityMenu({ columns, isVisible, toggle }: ReturnType<typeof useColumnVisibility>) {
    const { t } = useTranslation();
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <Button variant="outline" className="gap-2">
                    <Columns3 className="size-4" aria-hidden /> <span className="max-sm:sr-only">{t('shell.table.columns')}</span>
                </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
                <DropdownMenuLabel>{t('shell.table.show_columns')}</DropdownMenuLabel>
                {columns.map((c) => (
                    <DropdownMenuCheckboxItem key={c.id} checked={isVisible(c.id)} disabled={c.locked}
                        onCheckedChange={() => toggle(c.id)} onSelect={(e) => e.preventDefault()}>
                        {c.label}
                    </DropdownMenuCheckboxItem>
                ))}
            </DropdownMenuContent>
        </DropdownMenu>
    );
}

/**
 * The pager under a table. `more`: the list comes from the server a page at
 * a time (useCursorList), and while it has more the pager offers them.
 */
export function DataTablePagination({ page, pages, setPage, total, pageSize, more }: Omit<ReturnType<typeof usePagination>, 'visible'> & { more?: MoreRows }) {
    const { t } = useTranslation();
    const hasMore = !!more?.hasMore;
    if (total <= pageSize && !hasMore) return null;
    const from = total === 0 ? 0 : page * pageSize + 1;
    const to = Math.min(total, (page + 1) * pageSize);
    return (
        <div className="flex flex-wrap items-center justify-between gap-2 px-1 py-2 text-sm text-muted-foreground">
            <span>{t(hasMore ? 'shell.table.range_more' : 'shell.table.range', { from, to, total })}</span>
            <div className="flex items-center gap-1">
                {hasMore && (
                    <Button variant="outline" size="sm" className="mr-2 h-8" disabled={more?.loadingMore} onClick={() => more?.loadMore()}>
                        {more?.loadingMore ? t('shell.table.loading_more') : t('shell.table.load_more')}
                    </Button>
                )}
                <Button variant="outline" size="icon" className="size-8" disabled={page === 0}
                    onClick={() => setPage(page - 1)} aria-label={t('shell.table.prev')}>
                    <ChevronLeft className="size-4" />
                </Button>
                <span className="px-2 tabular-nums">{page + 1} / {pages}</span>
                <Button variant="outline" size="icon" className="size-8" disabled={page >= pages - 1}
                    onClick={() => setPage(page + 1)} aria-label={t('shell.table.next')}>
                    <ChevronRight className="size-4" />
                </Button>
            </div>
        </div>
    );
}
