import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { ArrowDown, ArrowUp, Cog, FolderTree, Gauge, Plus, Search, Star, Trash2 } from '@/components/icons';
import { tagsApi } from '@/api/tags';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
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
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const [q, setQ] = useState('');
    const { data: tags = [] } = useQuery({ queryKey: ['tags-all', orgId], queryFn: tagsApi.getAllTags, enabled: !!orgId, staleTime: 60_000 });
    const starred = useMemo(() => new Set(fav.favorites.map((f) => f.tag?.id).filter(Boolean)), [fav.favorites]);
    const results = useMemo(() => {
        const s = q.trim().toLowerCase();
        if (s.length < 2) return [];
        return tags.filter((tg) => !starred.has(tg.id)
            && ((tg.alias ?? '').toLowerCase().includes(s) || tg.code.toLowerCase().includes(s))).slice(0, MAX_RESULTS);
    }, [q, tags, starred]);
    const ids = fav.favorites.map((f) => f.id);

    const add = async (tagId: number) => {
        try {
            await fav.addTag.mutateAsync(tagId);
            toast.success(t('mobile.favorites.added'));
        } catch {
            toast.error(t('mobile.favorites.save_failed'));
        }
    };
    const remove = (id: number) => fav.remove.mutate(id, { onError: () => toast.error(t('mobile.favorites.save_failed')) });
    const move = (id: number, delta: -1 | 1) => fav.reorder.mutate(moved(ids, id, delta));

    return (
        <div className="mx-auto max-w-2xl space-y-4">
            <PageHeader
                title={t('mobile.favorites.title')}
                icon={Star}
                description={t('mobile.favorites.subtitle')}
            />

            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('mobile.favorites.add_tag')}</CardTitle></CardHeader>
                <CardContent className="space-y-2">
                    <div className="relative">
                        <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
                        <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('mobile.favorites.search_placeholder')}
                            aria-label={t('mobile.favorites.search_placeholder')} className="h-11 pl-9 text-base md:text-sm" type="search" />
                    </div>
                    {results.length > 0 && (
                        <ul className="divide-y rounded-md border">
                            {results.map((tg) => (
                                <li key={tg.id}>
                                    <button type="button" onClick={() => add(tg.id)} disabled={fav.addTag.isPending}
                                        className="flex min-h-12 w-full items-center gap-3 px-3 py-2 text-left hover:bg-muted/50">
                                        <Gauge className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                                        <span className="min-w-0 flex-1">
                                            <span className="block truncate text-sm font-medium">{tg.alias || tg.code}</span>
                                            <span className="block truncate text-xs text-muted-foreground">{tg.code} · {tg.data_type}</span>
                                        </span>
                                        <Plus className="size-5 shrink-0" aria-hidden />
                                        <span className="sr-only">{t('mobile.favorites.add')}</span>
                                    </button>
                                </li>
                            ))}
                        </ul>
                    )}
                    {q.trim().length >= 2 && results.length === 0 && <p className="text-sm text-muted-foreground">{t('mobile.favorites.no_match')}</p>}
                    <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
                        <FolderTree className="size-4" aria-hidden />
                        <Link to="/uns" className="underline underline-offset-2">{t('mobile.favorites.machines_hint')}</Link>
                    </p>
                </CardContent>
            </Card>

            {fav.isLoading ? <PageSkeleton variant="table" rows={3} /> : fav.error && fav.favorites.length === 0 ? <ErrorState error={fav.error} /> : fav.favorites.length === 0 ? (
                <EmptyState icon={Star} title={t('mobile.home.no_favorites')} description={t('mobile.home.no_favorites_desc')} />
            ) : (
                <ol className="divide-y rounded-lg border bg-card" aria-label={t('mobile.favorites.title')}>
                    {fav.favorites.map((f, i) => {
                        const name = f.tag?.name ?? f.machine?.name ?? '';
                        return (
                            <li key={f.id} className="flex min-h-14 items-center gap-2 px-2 py-1.5">
                                {f.kind === 'machine' ? <Cog className="ml-1 size-4 shrink-0 text-muted-foreground" aria-hidden /> : <Gauge className="ml-1 size-4 shrink-0 text-muted-foreground" aria-hidden />}
                                <span className="min-w-0 flex-1">
                                    <span className="block truncate text-sm font-medium">{name}</span>
                                    <span className="block truncate text-xs text-muted-foreground">
                                        {f.kind === 'machine'
                                            ? (f.missing ? t('mobile.home.machine_missing') : f.machine?.path)
                                            : [f.tag?.gateway_name, f.tag?.unit].filter(Boolean).join(' · ')}
                                    </span>
                                </span>
                                <Button variant="ghost" size="icon" className="size-11" disabled={i === 0}
                                    onClick={() => move(f.id, -1)} aria-label={t('mobile.favorites.move_up', { name })}>
                                    <ArrowUp className="size-4" aria-hidden />
                                </Button>
                                <Button variant="ghost" size="icon" className="size-11" disabled={i === fav.favorites.length - 1}
                                    onClick={() => move(f.id, 1)} aria-label={t('mobile.favorites.move_down', { name })}>
                                    <ArrowDown className="size-4" aria-hidden />
                                </Button>
                                <Button variant="ghost" size="icon" className="size-11 text-status-critical hover:bg-status-critical/10"
                                    onClick={() => remove(f.id)} aria-label={t('mobile.favorites.remove_named', { name })}>
                                    <Trash2 className="size-4" aria-hidden />
                                </Button>
                            </li>
                        );
                    })}
                </ol>
            )}
        </div>
    );
}
