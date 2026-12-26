import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { historyApi, type StorageAnswer } from '@/api/history';
import { requestsFor } from '@/lib/storageBulk';
import type { StorageDraft } from '@/lib/storageSettings';
import { useNavigationStore } from '@/stores/useNavigationStore';

const KEY = 'history-storage';
/** The most the server lists at once. */
const PAGE = 1000;

/** Every tag the user sees, with how it is stored and what that makes. */
export const useStorageList = () => useQuery({
    queryKey: [KEY, useNavigationStore((s) => s.selectedOrgId), 'all'],
    queryFn: async ({ signal }): Promise<StorageAnswer> => {
        const first = await historyApi.storage.list({ limit: PAGE }, signal);
        const tags = [...first.tags];
        while (tags.length < first.total) {
            const next = await historyApi.storage.list({ limit: PAGE, offset: tags.length }, signal);
            // Tags deleted in the meantime: what there is, is all there is.
            if (next.tags.length === 0) break;
            tags.push(...next.tags);
        }
        return { ...first, tags };
    },
    staleTime: 60_000,
    // A tag may have been changed on another page.
    refetchOnMount: 'always',
});

/** One tag; with none (a new one), only what holds for the installation. */
export const useTagStorage = (id: number | null) => useQuery({
    queryKey: [KEY, 'tag', id, 'of', useNavigationStore((s) => s.selectedOrgId)],
    queryFn: ({ signal }) => historyApi.storage.list({ tag_ids: [id ?? 0], limit: 1 }, signal),
    staleTime: 60_000,
});

/** Changes how some tags are stored; past a thousand in several requests, each whole or not at all. */
export function useSaveStorage() {
    const client = useQueryClient();
    return useMutation({
        mutationFn: async ({ tags, draft }: { tags: { id: number }[]; draft: StorageDraft }) => {
            let updated = 0;
            for (const change of requestsFor(tags, draft)) updated += (await historyApi.storage.update(change)).updated;
            return updated;
        },
        retry: false,
        // Also after a failure: some of the requests may have been taken.
        onSettled: () => Promise.all([client.invalidateQueries({ queryKey: [KEY] }), client.invalidateQueries({ queryKey: ['tags'] })]),
    });
}
