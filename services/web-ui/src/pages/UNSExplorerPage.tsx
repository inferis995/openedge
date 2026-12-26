import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { FolderTree } from '@/components/icons';
import type { UNSNode } from '@/api/uns';
import { useRealtime } from '@/hooks/useRealtime';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { UnsDetails } from '@/components/uns/UnsDetails';
import { UnsResults, UnsTree } from '@/components/uns/UnsTree';
import { LiveValues, useUnsLevel, VisibleTags } from '@/components/uns/live';

// The Unified Namespace: the tree of topics on the left, what was chosen in
// it (a machine or a measure) on the right, each with its own scroll.

export default function UNSExplorerPage() {
    const { t } = useTranslation();
    const { user } = useAuthStore();
    const { selectedOrgId } = useNavigationStore();
    const orgId = user?.org_id ?? selectedOrgId ?? undefined;
    // ?path=site/area/line/machine[/measure] opens that node (the mobile
    // home's machine cards link here).
    const [selected, setSelectedState] = useState<UNSNode | null>(() => nodeFromPath(orgId, new URLSearchParams(window.location.search).get('path')));
    const setSelected = useCallback((n: UNSNode) => {
        setSelectedState(n);
        // On a phone the details are under the tree: bring them into view.
        if (window.matchMedia?.('(max-width: 1023px)').matches) {
            requestAnimationFrame(() => document.getElementById('uns-details')?.scrollIntoView({ behavior: 'smooth', block: 'start' }));
        }
    }, []);
    const [query, setQuery] = useState('');
    const [debounced, setDebounced] = useState('');
    useEffect(() => {
        const h = setTimeout(() => setDebounced(query.trim()), 300);
        return () => clearTimeout(h);
    }, [query]);

    // Reference-counted set of the measures on screen.
    const [counts, setCounts] = useState<Map<number, number>>(new Map());
    const register = useCallback((ids: number[]) => {
        setCounts((prev) => {
            const next = new Map(prev);
            for (const id of ids) next.set(id, (next.get(id) ?? 0) + 1);
            return next;
        });
        return () => setCounts((prev) => {
            const next = new Map(prev);
            for (const id of ids) {
                const n = (next.get(id) ?? 0) - 1;
                if (n <= 0) next.delete(id); else next.set(id, n);
            }
            return next;
        });
    }, []);
    const visible = useMemo(() => new Set(counts.keys()), [counts]);
    // An empty filter means "everything" to the hook: with nothing on
    // screen, no socket at all.
    const { values: live, connected } = useRealtime(visible.size > 0 ? orgId : undefined, visible);

    const root = useUnsLevel(orgId, '');

    if (!orgId) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('uns.title')} />
                <div className="rounded-lg border bg-card"><EmptyState icon={FolderTree} title={t('uns.no_org')} /></div>
            </div>
        );
    }

    if (root.data?.children.length === 0) {
        return (
            <div className="space-y-4">
                <PageHeader title={t('uns.title')} description={t('uns.subtitle', { root: `uns/${orgId}/` })} />
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={FolderTree} title={t('uns.empty_title')} description={t('uns.empty')} />
                </div>
            </div>
        );
    }

    return (
        <VisibleTags.Provider value={register}>
            <LiveValues.Provider value={live}>
                <div className="space-y-4">
                    <PageHeader title={t('uns.title')} description={t('uns.subtitle', { root: `uns/${orgId}/` })} />
                    <div className="grid overflow-hidden rounded-lg border bg-card lg:h-[calc(100dvh-11.5rem)] lg:min-h-[28rem] lg:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
                        <div className="flex min-h-0 min-w-0 flex-col">
                            <div className="flex items-center gap-3 border-b p-3">
                                <SearchInput value={query} onValueChange={setQuery} placeholder={t('uns.search_placeholder')} className="min-w-0 flex-1 sm:w-auto" />
                                {visible.size > 0 && (
                                    <StatusBadge tone={connected ? 'good' : 'neutral'}>{connected ? t('uns.live') : t('uns.not_live')}</StatusBadge>
                                )}
                            </div>
                            <div className="min-h-0 flex-1 py-1 lg:overflow-y-auto">
                                {debounced.length >= 2
                                    ? <UnsResults orgId={orgId} query={debounced} selected={selected} onSelect={setSelected} />
                                    : <UnsTree orgId={orgId} selected={selected} onSelect={setSelected} />}
                            </div>
                        </div>
                        <div id="uns-details" className="min-h-0 min-w-0 scroll-mt-4 max-lg:border-t lg:overflow-y-auto lg:border-l">
                            {selected
                                ? <UnsDetails key={selected.path} orgId={orgId} node={selected} />
                                : <EmptyState icon={FolderTree} title={t('uns.details')} description={t('uns.select_hint')} className="h-full max-lg:hidden" />}
                        </div>
                    </div>
                </div>
            </LiveValues.Provider>
        </VisibleTags.Provider>
    );
}

/** The node a ?path= names: a machine (4 levels) or a measure (5). */
function nodeFromPath(orgId: number | undefined, raw: string | null): UNSNode | null {
    const path = (raw ?? '').replace(/^\/+|\/+$/g, '');
    const levels = path.split('/').filter(Boolean);
    if (!orgId || (levels.length !== 4 && levels.length !== 5)) return null;
    const name = levels[levels.length - 1];
    return { name, label: name, path: levels.join('/'), topic: `uns/${orgId}/${levels.join('/')}`,
        kind: levels.length === 4 ? 'machine' : 'measure', count: 0 };
}
