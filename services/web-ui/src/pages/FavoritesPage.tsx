import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { ArrowDown, ArrowUp, Plus, Star, Trash2 } from '@/components/icons';
import { tagsApi } from '@/api/tags';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { moved, useFavorites } from '@/hooks/useFavorites';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';

const MAX_RESULTS = 20;

/**
 * The user's favorite tags and machines: what the mobile home shows. Added
 * here (tags) or with the star in the plant explorer and on an alarm
 * (machines, tags); ordered with the arrows, removed with the bin.
 */
export default function FavoritesPage() {
    const { t } = useTranslation();
    const fav = useFavorites();
    const qc = useQueryClient();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const [q, setQ] = useState('');
    const { data: tags = [] } = useQuery({ queryKey: ['tags-all', orgId], queryFn: tagsApi.getAllTags, enabled: !!orgId, staleTime: 60_000 });
    const starred = useMemo(() => new Set(fav.favorites.map((f) => f.tag?.id).filter(Boolean)), [fav.favorites]);
    const searching = q.trim().length >= 2;
    const results = useMemo(() => {
        const s = q.trim().toLowerCase();
        if (s.length < 2) return [];
        return tags.filter((tg) => !starred.has(tg.id)
            && ((tg.alias ?? '').toLowerCase().includes(s) || tg.code.toLowerCase().includes(s))).slice(0, MAX_RESULTS);
    }, [q, tags, starred]);
    const ids = fav.favorites.map((f) => f.id);
    const failed = () => toast.error(t('mobile.favorites.save_failed'));

    const add = async (tagId: number) => {
        try {
            await fav.addTag.mutateAsync(tagId);
            toast.success(t('mobile.favorites.added'));
        } catch {
            failed();
        }
    };
    const remove = (id: number) => fav.remove.mutate(id, { onError: failed });
    const move = (id: number, delta: -1 | 1) => fav.reorder.mutate(moved(ids, id, delta), { onError: failed });

    return (
        <div className="max-w-3xl space-y-4">
            <PageHeader title={t('mobile.favorites.title')} description={t('mobile.favorites.subtitle')} />

            <div className="space-y-2">
                <SearchInput value={q} onValueChange={setQ} placeholder={t('mobile.favorites.search_placeholder')} className="sm:w-full" />
                {searching && (results.length > 0 ? (
                    <ul className="max-h-96 divide-y overflow-y-auto rounded-lg border bg-card" aria-label={t('mobile.favorites.add_tag')}>
                        {results.map((tg) => (
                            <li key={tg.id}>
                                <button type="button" onClick={() => add(tg.id)} disabled={fav.addTag.isPending}
                                    className="flex min-h-12 w-full items-center gap-3 px-4 py-1.5 text-left hover:bg-accent focus-visible:-outline-offset-2 disabled:opacity-60">
                                    <span className="min-w-0 flex-1">
                                        <span className="block truncate text-sm font-medium">{tg.alias || tg.code}</span>
                                        {tg.alias && <span className="block truncate font-mono text-xs text-muted-foreground">{tg.code}</span>}
                                    </span>
                                    <Plus className="size-5 shrink-0 text-primary" aria-hidden />
                                    <span className="sr-only">{t('mobile.favorites.add')}</span>
                                </button>
                            </li>
                        ))}
                    </ul>
                ) : <p className="rounded-lg border bg-card px-4 py-3 text-sm text-muted-foreground">{t('mobile.favorites.no_match')}</p>)}
                <p className="text-sm text-muted-foreground">
                    {t('mobile.favorites.machines_text')}{' '}
                    <Link to="/uns" className="font-medium text-primary hover:underline">{t('mobile.favorites.machines_link')}</Link>
                </p>
            </div>

            {fav.isLoading ? <PageSkeleton variant="table" rows={3} /> : fav.error && fav.favorites.length === 0 ? (
                <ErrorState title={t('mobile.favorites.load_failed')} error={fav.error} onRetry={() => void qc.invalidateQueries({ queryKey: ['favorites'] })} />
            ) : fav.favorites.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={Star} title={t('mobile.home.no_favorites')} description={t('mobile.favorites.empty_desc')} />
                </div>
            ) : (
                <ol className="divide-y rounded-lg border bg-card" aria-label={t('mobile.favorites.title')}>
                    {fav.favorites.map((f, i) => {
                        const name = f.tag?.name ?? f.machine?.name ?? '';
                        // The server calls the gateway of every calculated tag "calculated".
                        const gateway = f.tag?.gateway_name === 'calculated' ? t('gatewaysPage.calculated_name') : f.tag?.gateway_name;
                        return (
                            <li key={f.id} className="flex min-h-14 items-center gap-1 py-1.5 pl-4 pr-2">
                                <span className="min-w-0 flex-1">
                                    <span className="block truncate text-sm font-medium">{name}</span>
                                    <span className="block truncate text-xs text-muted-foreground">
                                        {f.kind === 'machine'
                                            ? (f.missing ? t('mobile.home.machine_missing') : f.machine?.path)
                                            : [gateway, f.tag?.unit].filter(Boolean).join(', ')}
                                    </span>
                                </span>
                                <IconButton icon={ArrowUp} className="max-sm:size-11" disabled={i === 0}
                                    onClick={() => move(f.id, -1)} label={t('mobile.favorites.move_up', { name })} />
                                <IconButton icon={ArrowDown} className="max-sm:size-11" disabled={i === fav.favorites.length - 1}
                                    onClick={() => move(f.id, 1)} label={t('mobile.favorites.move_down', { name })} />
                                <IconButton icon={Trash2} className="text-muted-foreground max-sm:size-11"
                                    onClick={() => remove(f.id)} label={t('mobile.favorites.remove_named', { name })} />
                            </li>
                        );
                    })}
                </ol>
            )}
        </div>
    );
}
