import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { favoritesApi, type Favorite } from '@/api/favorites';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The user's favorites in the selected organization, and how to change them. */
export function useFavorites() {
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const qc = useQueryClient();
    const key = ['favorites', orgId];
    const query = useQuery({ queryKey: key, queryFn: favoritesApi.list, enabled: !!orgId, staleTime: 30_000 });
    const refresh = () => qc.invalidateQueries({ queryKey: ['favorites'] });
    const addTag = useMutation({ mutationFn: favoritesApi.addTag, onSuccess: refresh });
    const addMachine = useMutation({ mutationFn: favoritesApi.addMachine, onSuccess: refresh });
    const remove = useMutation({
        mutationFn: favoritesApi.remove,
        // Gone at once from the list; back if the server refuses.
        onMutate: async (id: number) => {
            await qc.cancelQueries({ queryKey: key });
            const prev = qc.getQueryData<Favorite[]>(key);
            qc.setQueryData<Favorite[]>(key, (old) => (old ?? []).filter((f) => f.id !== id));
            return { prev };
        },
        onError: (_e, _id, ctx) => ctx?.prev && qc.setQueryData(key, ctx.prev),
        onSettled: refresh,
    });
    const reorder = useMutation({
        mutationFn: favoritesApi.reorder,
        onMutate: async (ids: number[]) => {
            await qc.cancelQueries({ queryKey: key });
            const prev = qc.getQueryData<Favorite[]>(key);
            const byId = new Map((prev ?? []).map((f) => [f.id, f]));
            qc.setQueryData<Favorite[]>(key, ids.map((id) => byId.get(id)).filter((f): f is Favorite => !!f));
            return { prev };
        },
        onError: (_e, _ids, ctx) => ctx?.prev && qc.setQueryData(key, ctx.prev),
        onSettled: refresh,
    });
    const favorites = query.data ?? [];
    return {
        favorites,
        isLoading: query.isLoading,
        error: query.error,
        tagFavorite: (tagId: number) => favorites.find((f) => f.kind === 'tag' && f.tag?.id === tagId),
        machineFavorite: (path: string) => favorites.find((f) => f.kind === 'machine' && f.machine?.path === path),
        addTag,
        addMachine,
        remove,
        reorder,
    };
}

/** Moves one entry up or down: the ids in their new order. */
export function moved(ids: number[], id: number, delta: -1 | 1): number[] {
    const i = ids.indexOf(id);
    const j = i + delta;
    if (i < 0 || j < 0 || j >= ids.length) return ids;
    const out = [...ids];
    [out[i], out[j]] = [out[j], out[i]];
    return out;
}
