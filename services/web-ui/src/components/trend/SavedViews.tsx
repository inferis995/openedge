import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import axios from 'axios';
import { toast } from 'sonner';
import { useTranslation } from 'react-i18next';
import { trendViewsApi, type SavedTrendView } from '@/api/trendViews';
import { Bookmark, Pencil, Trash2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { useAuthStore } from '@/stores/useAuthStore';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';

const refusal = (e: unknown): { status?: number; code?: string; id?: number } => (axios.isAxiosError(e) ? { status: e.response?.status, ...(e.response?.data as { code?: string; id?: number } | undefined) } : {});

/** The organization's saved views: open one, save this one, give it another name. */
export function SavedViews({ orgId, query, opened, onOpen, onOpened }: {
    orgId: number;
    /** What is on screen, as it would be saved. */
    query: string;
    opened: SavedTrendView | null;
    onOpen: (v: SavedTrendView) => void;
    onOpened: (v: SavedTrendView | null) => void;
}) {
    const { t, i18n } = useTranslation();
    const client = useQueryClient();
    const user = useAuthStore(s => s.user);
    const [open, setOpen] = useState(false);
    const [name, setName] = useState('');
    const [renaming, setRenaming] = useState<SavedTrendView | null>(null);
    const list = useQuery({ queryKey: ['trend-views', orgId], queryFn: ({ signal }) => trendViewsApi.list(signal), enabled: open });
    const views = list.data ?? [];
    const mine = (v: SavedTrendView) => user?.role === 'admin' || v.created_by === user?.id;
    const changed = opened && opened.query !== query;

    const failed = (e: unknown) => {
        const r = refusal(e);
        toast.error(t(r.code === 'tags_not_found' ? 'trendPage.view_tags_gone' : r.status === 403 ? 'trendPage.view_not_yours' : 'trendPage.view_save_failed'));
    };
    /** Asks before writing over a view that has the name already. */
    const write = async (as: string, what: string, replace: boolean): Promise<SavedTrendView | null> => {
        try {
            const { id } = await trendViewsApi.save(as, what, replace);
            return { id, name: as, query: what, created_by: user?.id, updated_at: new Date().toISOString() };
        } catch (e) {
            if (refusal(e).code !== 'name_taken') throw e;
            if (!(await confirmAction({ title: t('trendPage.view_replace_title', { name: as }), description: t('trendPage.view_replace_text'), confirmLabel: t('trendPage.view_replace') }))) return null;
            return write(as, what, true);
        }
    };
    const save = useMutation({
        mutationFn: ({ as, replace }: { as: string; replace: boolean }) => write(as, query, replace),
        onSuccess: v => {
            if (!v) return;
            onOpened(v);
            setName('');
            toast.success(t('trendPage.view_saved', { name: v.name }));
        },
        onError: failed,
        onSettled: () => client.invalidateQueries({ queryKey: ['trend-views', orgId] }),
    });
    // Saved under the new name first: if anything goes wrong there are two, never none.
    const rename = useMutation({
        mutationFn: async ({ view, as }: { view: SavedTrendView; as: string }) => {
            const v = await write(as, view.query, false);
            if (v && v.id !== view.id) await trendViewsApi.remove(view.id);
            return v && { from: view.id, to: v };
        },
        onSuccess: r => {
            if (!r) return;
            if (opened?.id === r.from) onOpened(r.to);
            setRenaming(null);
        },
        onError: failed,
        onSettled: () => client.invalidateQueries({ queryKey: ['trend-views', orgId] }),
    });
    const remove = async (v: SavedTrendView) => {
        if (!(await confirmAction({ title: t('trendPage.view_delete_title', { name: v.name }), description: t('trendPage.view_delete_text'), confirmLabel: t('trendPage.view_delete'), destructive: true }))) return;
        try {
            await trendViewsApi.remove(v.id);
            if (opened?.id === v.id) onOpened(null);
        } catch (e) {
            toast.error(t(refusal(e).status === 403 ? 'trendPage.view_not_yours' : 'trendPage.view_delete_failed'));
        }
        void client.invalidateQueries({ queryKey: ['trend-views', orgId] });
    };
    const submit = (e: FormEvent) => {
        e.preventDefault();
        const as = name.trim();
        if (as) save.mutate({ as, replace: false });
    };

    return (
        <Popover open={open} onOpenChange={o => { setOpen(o); setRenaming(null); }}>
            <PopoverTrigger asChild>
                <Button variant="outline" className="max-w-64 max-sm:size-11 pointer-coarse:size-11 max-sm:px-0" title={t('trendPage.views')}>
                    <Bookmark size={16} />
                    <span className="truncate max-lg:sr-only">{opened ? opened.name : t('trendPage.views')}</span>
                    {changed && <span className="shrink-0 font-normal text-muted-foreground max-lg:sr-only">{t('trendPage.view_changed')}</span>}
                </Button>
            </PopoverTrigger>
            <PopoverContent align="end" className="w-96 max-w-[calc(100vw-1rem)] p-0">
                <div className="max-h-72 overflow-y-auto">
                    {list.error ? <ErrorState error={list.error} onRetry={() => void list.refetch()} className="m-3" />
                        : list.isLoading ? <div className="p-3"><PageSkeleton rows={3} /></div>
                            : !views.length ? <p className="p-4 text-sm text-muted-foreground">{t('trendPage.views_empty')}</p> : (
                                <ul className="divide-y">
                                    {views.map(v => (renaming?.id === v.id ? (
                                        <li key={v.id}>
                                            <form className="flex items-center gap-2 p-2" onSubmit={e => { e.preventDefault(); if (renaming.name.trim()) rename.mutate({ view: v, as: renaming.name.trim() }); }}>
                                                <Input value={renaming.name} maxLength={100} autoFocus aria-label={t('trendPage.view_name')} onChange={e => setRenaming({ ...renaming, name: e.target.value })} />
                                                <Button type="submit" size="sm" variant="outline" disabled={rename.isPending || !renaming.name.trim()}>{t('trendPage.view_rename')}</Button>
                                            </form>
                                        </li>
                                    ) : (
                                        <li key={v.id} className={cn('flex items-center pr-1', opened?.id === v.id && 'bg-accent')}>
                                            <button type="button" className="min-h-11 min-w-0 flex-1 px-3 py-1.5 text-left hover:bg-accent" onClick={() => { onOpen(v); setOpen(false); }}>
                                                <span className="block truncate text-sm font-medium">{v.name}</span>
                                                <span className="block truncate text-xs text-muted-foreground">
                                                    {[v.author, new Date(v.updated_at).toLocaleDateString(i18n.language)].filter(Boolean).join(', ')}
                                                </span>
                                            </button>
                                            {mine(v) && <IconButton icon={Pencil} size="sm" className="max-sm:size-11 pointer-coarse:size-11" label={t('trendPage.view_rename_name', { name: v.name })} onClick={() => setRenaming(v)} />}
                                            {mine(v) && <IconButton icon={Trash2} size="sm" className="max-sm:size-11 pointer-coarse:size-11" label={t('trendPage.view_delete_name', { name: v.name })} onClick={() => void remove(v)} />}
                                        </li>
                                    )))}
                                </ul>
                            )}
                </div>
                <div className="grid gap-3 border-t p-3">
                    {opened && changed && mine(opened) && (
                        <Button variant="outline" disabled={save.isPending} onClick={() => save.mutate({ as: opened.name, replace: true })}>
                            <span className="truncate">{t('trendPage.view_save_changes', { name: opened.name })}</span>
                        </Button>
                    )}
                    <form onSubmit={submit}>
                        <Field label={t('trendPage.view_save_as')} htmlFor="trend-view-name">
                            <div className="flex gap-2">
                                <Input id="trend-view-name" value={name} maxLength={100} placeholder={t('trendPage.view_name')} onChange={e => setName(e.target.value)} />
                                <Button type="submit" disabled={!name.trim() || save.isPending}>{t('trendPage.view_save')}</Button>
                            </div>
                        </Field>
                    </form>
                </div>
            </PopoverContent>
        </Popover>
    );
}
