import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
    ChevronDown, ChevronRight, Cog, Copy, Factory, FolderTree, Gauge, GitBranch, MapPin, Search,
} from 'lucide-react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableRow } from '@/components/ui/table';
import { useRealtime } from '@/hooks/useRealtime';
import { showApiError } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { unsApi, type UNSDetails, type UNSKind, type UNSNode } from '@/api/uns';
import { FavoriteStar } from '@/components/mobile/FavoriteStar';
import { PageHeader } from '@/components/ui/page-header';

// The organization's Unified Namespace as a tree: site → area → line →
// machine → measure, each level read when it is opened. Measures show their
// live value (the realtime WebSocket, for the measures on screen only); a
// machine or a measure opens its details: metadata (_meta), alarms, the
// machine's state, and every topic it has, with a button to copy it.

type Live = ReadonlyMap<number, { value: unknown; timestamp: number; quality: number }>;

/** The tag ids of the measures on screen, for the WebSocket's filter. */
const VisibleTags = createContext<(ids: number[]) => () => void>(() => () => undefined);
const LiveValues = createContext<Live>(new Map());

const KIND_ICON: Record<UNSKind, typeof Factory> = {
    site: Factory, area: MapPin, line: GitBranch, machine: Cog, measure: Gauge,
};

function formatValue(v: unknown, unit?: string): string {
    if (v === undefined || v === null) return '—';
    if (typeof v === 'number') return `${Number.isInteger(v) ? v : v.toFixed(3).replace(/\.?0+$/, '')}${unit ? ` ${unit}` : ''}`;
    if (typeof v === 'boolean') return v ? 'true' : 'false';
    return `${String(v)}${unit ? ` ${unit}` : ''}`;
}

function qualityTone(q?: number): 'success' | 'warning' | 'destructive' | 'secondary' {
    if (q === undefined) return 'secondary';
    return q === 0 ? 'success' : q === 1 ? 'warning' : 'destructive';
}

function useCopy() {
    const { t } = useTranslation();
    return useCallback((text: string) => {
        void navigator.clipboard?.writeText(text).then(
            () => toast.success(t('uns.copied')),
            () => toast.error(t('uns.copy_failed')),
        );
    }, [t]);
}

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
        setCounts(prev => {
            const next = new Map(prev);
            for (const id of ids) next.set(id, (next.get(id) ?? 0) + 1);
            return next;
        });
        return () => setCounts(prev => {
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

    const search = useQuery({
        queryKey: ['uns-search', orgId, debounced],
        queryFn: () => unsApi.search(debounced),
        enabled: !!orgId && debounced.length >= 2,
    });

    if (!orgId) {
        return <EmptyState icon={FolderTree} title={t('uns.title')} description={t('uns.no_org')} />;
    }

    return (
        <VisibleTags.Provider value={register}>
            <LiveValues.Provider value={live}>
                <div className="space-y-4 md:p-6">
                    <PageHeader
                        title={t('uns.title')}
                        icon={FolderTree}
                        description={<>{t('uns.subtitle', { root: `uns/${orgId}/` })}</>}
                        actions={<>
                        <div className="flex items-center gap-3">
                            <Badge variant={connected ? 'success' : 'secondary'}>{connected ? t('uns.live') : t('uns.not_live')}</Badge>
                            <div className="relative w-full md:w-80">
                                <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
                                <Input value={query} onChange={e => setQuery(e.target.value)} placeholder={t('uns.search_placeholder')} className="pl-9" aria-label={t('uns.search_placeholder')} />
                            </div>
                        </div>
                        </>}
                    />
                    <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
                        <Card className="min-w-0">
                            <CardHeader className="pb-2"><CardTitle className="text-base">{debounced.length >= 2 ? t('uns.results') : t('uns.tree')}</CardTitle></CardHeader>
                            <CardContent className="max-h-[70vh] overflow-y-auto">
                                {debounced.length >= 2 ? (
                                    <SearchResults loading={search.isLoading} nodes={search.data?.children ?? []} truncated={!!search.data?.truncated}
                                        selected={selected} onSelect={setSelected} />
                                ) : (
                                    <Level orgId={orgId} path="" depth={0} selected={selected} onSelect={setSelected} />
                                )}
                            </CardContent>
                        </Card>
                        <Details orgId={orgId} node={selected} />
                    </div>
                </div>
            </LiveValues.Provider>
        </VisibleTags.Provider>
    );
}

function useRegisterMeasures(nodes: UNSNode[] | undefined) {
    const register = useContext(VisibleTags);
    const ids = useMemo(() => (nodes ?? []).filter(n => n.kind === 'measure' && n.tag_id).map(n => n.tag_id as number), [nodes]);
    const key = ids.join(',');
    useEffect(() => (ids.length > 0 ? register(ids) : undefined),
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [key, register]);
}

function Level({ orgId, path, depth, selected, onSelect }: {
    orgId: number; path: string; depth: number; selected: UNSNode | null; onSelect: (n: UNSNode) => void;
}) {
    const { t } = useTranslation();
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['uns-tree', orgId, path],
        queryFn: () => unsApi.tree(path),
    });
    useRegisterMeasures(data?.children);
    if (isLoading) {
        return (
            <div className="space-y-2 py-1" style={{ paddingLeft: depth * 16 }} aria-busy="true">
                <span className="sr-only">{t('uns.loading')}</span>
                {Array.from({ length: depth === 0 ? 4 : 2 }).map((_, i) => <Skeleton key={i} className="h-5 w-3/4" />)}
            </div>
        );
    }
    if (error) {
        return depth === 0
            ? <ErrorState title={t('uns.load_failed')} error={error} onRetry={() => void refetch()} />
            : <div className="py-1 text-sm text-destructive" style={{ paddingLeft: depth * 16 }}>{t('uns.load_failed')}</div>;
    }
    if (!data || data.children.length === 0) {
        return depth === 0
            ? <EmptyState icon={FolderTree} title={t('uns.empty_title')} description={t('uns.empty')} />
            : <div className="py-1 text-sm text-muted-foreground" style={{ paddingLeft: depth * 16 }}>{t('uns.nothing_here')}</div>;
    }
    return (
        <ul role={depth === 0 ? 'tree' : 'group'} className="space-y-0.5">
            {data.children.map(n => <TreeNode key={n.path} orgId={orgId} node={n} depth={depth} selected={selected} onSelect={onSelect} />)}
            {data.truncated && <li className="py-1 text-xs text-muted-foreground" style={{ paddingLeft: depth * 16 }}>{t('uns.truncated')}</li>}
        </ul>
    );
}

function TreeNode({ orgId, node, depth, selected, onSelect }: {
    orgId: number; node: UNSNode; depth: number; selected: UNSNode | null; onSelect: (n: UNSNode) => void;
}) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    const live = useContext(LiveValues);
    const Icon = KIND_ICON[node.kind];
    const leaf = node.kind === 'measure';
    const selectable = node.kind === 'machine' || leaf;
    const v = leaf && node.tag_id ? live.get(node.tag_id) : undefined;
    const value = v ? v.value : node.value;
    const quality = v ? v.quality : node.quality;
    const isSelected = selected?.path === node.path;
    const click = () => {
        if (!leaf) setOpen(o => !o);
        if (selectable) onSelect(node);
    };
    return (
        <li role="treeitem" aria-expanded={leaf ? undefined : open} aria-selected={isSelected}>
            <div className={cn('group flex min-h-11 min-w-0 items-center gap-1.5 rounded px-1 py-1 text-sm hover:bg-muted/60 md:min-h-0', isSelected && 'bg-muted')}
                style={{ paddingLeft: depth * 16 + 4 }}>
                <button type="button" className="flex min-h-11 min-w-0 flex-1 items-center gap-1.5 text-left md:min-h-0" onClick={click}>
                    {leaf ? <span className="size-4 shrink-0" /> : open ? <ChevronDown className="size-4 shrink-0" /> : <ChevronRight className="size-4 shrink-0" />}
                    <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                    <span className="truncate font-medium">{node.name}</span>
                    {node.label && node.label !== node.name && <span className="hidden truncate text-xs text-muted-foreground sm:inline">{node.label}</span>}
                    {!leaf && <span className="ml-1 shrink-0 text-xs text-muted-foreground">{t('uns.measures_count', { count: node.count })}</span>}
                    {node.kind === 'machine' && node.type && <Badge variant="outline" className="ml-1 shrink-0 text-[10px]">{node.type}</Badge>}
                </button>
                {leaf && (
                    <span className="flex shrink-0 items-center gap-1.5 font-mono text-xs">
                        <span className={cn('size-2 rounded-full', quality === 0 ? 'bg-emerald-500' : quality === 1 ? 'bg-amber-500' : quality === undefined ? 'bg-muted-foreground/40' : 'bg-red-500')} aria-hidden />
                        {formatValue(value, node.unit)}
                    </span>
                )}
                <CopyButton text={node.topic} className="hidden md:inline-flex md:opacity-0 md:group-hover:opacity-100 md:focus:opacity-100" />
            </div>
            {open && !leaf && <Level orgId={orgId} path={node.path} depth={depth + 1} selected={selected} onSelect={onSelect} />}
        </li>
    );
}

function CopyButton({ text, className }: { text: string; className?: string }) {
    const { t } = useTranslation();
    const copy = useCopy();
    return (
        <Button type="button" variant="ghost" size="icon" className={cn('size-7 shrink-0', className)}
            onClick={e => { e.stopPropagation(); copy(text); }} title={t('uns.copy_topic')} aria-label={t('uns.copy_topic')}>
            <Copy className="size-3.5" />
        </Button>
    );
}

function SearchResults({ loading, nodes, truncated, selected, onSelect }: {
    loading: boolean; nodes: UNSNode[]; truncated: boolean; selected: UNSNode | null; onSelect: (n: UNSNode) => void;
}) {
    const { t } = useTranslation();
    const live = useContext(LiveValues);
    useRegisterMeasures(nodes);
    if (loading) return <div className="space-y-2" aria-busy="true"><span className="sr-only">{t('uns.loading')}</span>{[0, 1, 2].map((i) => <Skeleton key={i} className="h-5 w-full" />)}</div>;
    if (nodes.length === 0) return <p className="text-sm text-muted-foreground">{t('uns.no_results')}</p>;
    return (
        <ul className="space-y-0.5">
            {nodes.map(n => {
                const v = n.tag_id ? live.get(n.tag_id) : undefined;
                return (
                    <li key={n.path} className={cn('group flex min-h-11 min-w-0 items-center gap-2 rounded px-2 py-1 text-sm hover:bg-muted/60 md:min-h-0', selected?.path === n.path && 'bg-muted')}>
                        <button type="button" className="min-w-0 flex-1 text-left" onClick={() => onSelect(n)}>
                            <span className="block truncate font-medium">{n.label}</span>
                            <span className="block truncate font-mono text-xs text-muted-foreground">{n.path}</span>
                        </button>
                        <span className="shrink-0 font-mono text-xs">{formatValue(v ? v.value : n.value, n.unit)}</span>
                        <CopyButton text={n.topic} />
                    </li>
                );
            })}
            {truncated && <li className="px-2 py-1 text-xs text-muted-foreground">{t('uns.truncated')}</li>}
        </ul>
    );
}

function Details({ orgId, node }: { orgId: number; node: UNSNode | null }) {
    const { t } = useTranslation();
    const live = useContext(LiveValues);
    const { data, isLoading, error } = useQuery({
        queryKey: ['uns-node', orgId, node?.path],
        queryFn: () => unsApi.node(node?.path ?? ''),
        enabled: !!node,
        refetchInterval: 30_000,
    });
    useRegisterMeasures(data?.value ? [data.value] : undefined);
    if (!node) {
        return <Card><CardContent className="py-10"><EmptyState icon={Cog} title={t('uns.details')} description={t('uns.select_hint')} /></CardContent></Card>;
    }
    return (
        <Card className="min-w-0 scroll-mt-4" id="uns-details">
            <CardHeader className="space-y-1 pb-2">
                <CardTitle className="flex min-w-0 items-center gap-2 text-base">
                    {node.kind === 'machine' ? <Cog className="size-4 shrink-0" /> : <Gauge className="size-4 shrink-0" />}
                    <span className="truncate">{node.label || node.name}</span>
                    <Badge variant="outline">{t(`uns.kind.${node.kind}`)}</Badge>
                    <span className="ml-auto" />
                    {node.kind === 'machine'
                        ? <FavoriteStar machinePath={node.path} />
                        : (node.tag_id ?? data?.meta?.tag_id) ? <FavoriteStar tagId={node.tag_id ?? data?.meta?.tag_id} /> : null}
                </CardTitle>
                <div className="flex min-w-0 items-center gap-1">
                    <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 text-xs">{node.topic}</code>
                    <CopyButton text={node.topic} />
                </div>
            </CardHeader>
            <CardContent className="space-y-5">
                {isLoading && <div className="space-y-2" aria-busy="true"><span className="sr-only">{t('uns.loading')}</span><Skeleton className="h-6 w-1/2" /><Skeleton className="h-16 w-full" /></div>}
                {error && <p className="text-sm text-destructive">{t('uns.load_failed')}</p>}
                {data?.kind === 'measure' && <MeasureDetails data={data} live={live} />}
                {data?.kind === 'machine' && <MachineDetails data={data} />}
                {data && <TopicList topics={data.topics} />}
                {data && <AlarmList data={data} />}
            </CardContent>
        </Card>
    );
}

function Row({ label, children }: { label: string; children: React.ReactNode }) {
    return (
        <TableRow>
            <TableCell className="w-40 py-1.5 text-muted-foreground">{label}</TableCell>
            <TableCell className="py-1.5">{children}</TableCell>
        </TableRow>
    );
}

function MeasureDetails({ data, live }: { data: UNSDetails; live: Live }) {
    const { t } = useTranslation();
    const m = data.meta;
    const v = data.value?.tag_id ? live.get(data.value.tag_id) : undefined;
    const value = v ? v.value : data.value?.value;
    const quality = v ? v.quality : data.value?.quality;
    const ts = v ? v.timestamp : data.value?.ts;
    if (!m) return null;
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-baseline gap-3">
                <span className="font-mono text-3xl font-semibold">{formatValue(value)}</span>
                {m.unit && <span className="text-muted-foreground">{m.unit}</span>}
                <Badge variant={qualityTone(quality)}>{quality === undefined ? t('uns.no_value') : t(`uns.quality_${quality === 0 ? 'good' : quality === 1 ? 'uncertain' : 'bad'}`)}</Badge>
            </div>
            <p className="text-xs text-muted-foreground">{t('uns.last_update')}: {ts ? new Date(ts).toLocaleString() : '—'}</p>
            <Table>
                <TableBody>
                    <Row label={t('uns.meta.name')}>{m.name}</Row>
                    {m.description && <Row label={t('uns.meta.description')}>{m.description}</Row>}
                    <Row label={t('uns.meta.tag_id')}><span className="font-mono">{m.tag_id}</span></Row>
                    <Row label={t('uns.meta.data_type')}>{m.data_type}</Row>
                    <Row label={t('uns.meta.unit')}>{m.unit || '—'}</Row>
                    {(m.min !== undefined || m.max !== undefined) && <Row label={t('uns.meta.range')}>{m.min ?? '—'} … {m.max ?? '—'}</Row>}
                    <Row label={t('uns.meta.limits')}>
                        {(m.limits ?? []).length === 0 ? '—' : (
                            <div className="flex flex-wrap gap-1">
                                {(m.limits ?? []).map((l, i) => <Badge key={i} variant="outline">{l.type}{l.threshold !== undefined ? ` ${l.threshold}` : ''}{l.severity ? ` · ${l.severity}` : ''}</Badge>)}
                            </div>
                        )}
                    </Row>
                    <Row label={t('uns.meta.protocol')}>{m.protocol}</Row>
                    <Row label={t('uns.meta.address')}><span className="font-mono">{m.address}</span></Row>
                    <Row label={t('uns.meta.historized')}>{m.historized ? t('uns.yes') : t('uns.no')}</Row>
                </TableBody>
            </Table>
        </div>
    );
}

function MachineDetails({ data }: { data: UNSDetails }) {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const qc = useQueryClient();
    const m = data.machine;
    const s = data.state;
    const [state, setState] = useState('');
    const [reason, setReason] = useState('');
    const [busy, setBusy] = useState(false);
    if (!m) return null;
    const canSet = isAdmin() && !!m.asset_id && s?.source !== 'state_tag';
    const save = async () => {
        if (!m.asset_id) return;
        setBusy(true);
        try {
            await unsApi.setMachineState(m.asset_id, state.trim(), reason.trim());
            toast.success(t('uns.state_saved'));
            setState('');
            setReason('');
            await qc.invalidateQueries({ queryKey: ['uns-node'] });
        } catch (e) { showApiError(e, t('uns.state_failed')); } finally { setBusy(false); }
    };
    return (
        <div className="space-y-3">
            {s && (
                <div className="flex flex-wrap items-center gap-2">
                    <Badge variant={s.state === 'running' ? 'success' : s.state === 'stopped' ? 'secondary' : s.state === 'unknown' ? 'outline' : 'warning'} className="text-sm">
                        {t(`uns.state.${s.state}`, { defaultValue: s.state })}
                    </Badge>
                    <span className="text-xs text-muted-foreground">
                        {t(`uns.state_source.${s.source}`, { defaultValue: s.source })}
                        {s.since ? ` · ${t('uns.since')} ${new Date(s.since).toLocaleString()}` : ''}
                        {s.reason ? ` · ${s.reason}` : ''}
                        {s.shift ? ` · ${t('uns.shift')}: ${s.shift.name}` : ''}
                    </span>
                </div>
            )}
            <Table>
                <TableBody>
                    <Row label={t('uns.meta.name')}>{m.name}</Row>
                    {m.description && <Row label={t('uns.meta.description')}>{m.description}</Row>}
                    <Row label={t('uns.meta.type')}>{m.type}</Row>
                    {m.asset_id ? <Row label={t('uns.meta.asset_id')}><span className="font-mono">{m.asset_id}</span></Row> : null}
                    {m.gateway_id ? <Row label={t('uns.meta.gateway_id')}><span className="font-mono">{m.gateway_id}</span></Row> : null}
                    <Row label={t('uns.meta.points')}>{m.points.length}</Row>
                </TableBody>
            </Table>
            {canSet && (
                <div className="grid gap-2 rounded-md border p-3 sm:grid-cols-[1fr_2fr_auto] sm:items-end">
                    <div className="grid gap-1">
                        <Label htmlFor="uns-state">{t('uns.set_state')}</Label>
                        <Input id="uns-state" list="uns-states" value={state} onChange={e => setState(e.target.value)} placeholder="running" maxLength={32} />
                        <datalist id="uns-states">
                            {['running', 'stopped', 'idle', 'setup', 'fault', 'maintenance'].map(x => <option key={x} value={x} />)}
                        </datalist>
                    </div>
                    <div className="grid gap-1">
                        <Label htmlFor="uns-reason">{t('uns.state_reason')}</Label>
                        <Input id="uns-reason" value={reason} onChange={e => setReason(e.target.value)} maxLength={200} />
                    </div>
                    <Button onClick={() => void save()} disabled={busy || state.trim().length < 2}>{t('uns.save')}</Button>
                </div>
            )}
        </div>
    );
}

function TopicList({ topics }: { topics: Record<string, string> }) {
    const { t } = useTranslation();
    const entries = Object.entries(topics).sort(([a], [b]) => a.localeCompare(b));
    return (
        <div className="space-y-1.5">
            <h3 className="text-sm font-medium">{t('uns.topics')}</h3>
            <ul className="space-y-1">
                {entries.map(([k, v]) => (
                    <li key={k} className="flex min-w-0 items-center gap-2 text-xs">
                        <span className="w-24 shrink-0 text-muted-foreground">{t(`uns.topic.${k}`, { defaultValue: k })}</span>
                        <code className="min-w-0 flex-1 truncate">{v}</code>
                        <CopyButton text={v} />
                    </li>
                ))}
            </ul>
        </div>
    );
}

function AlarmList({ data }: { data: UNSDetails }) {
    const { t } = useTranslation();
    return (
        <div className="space-y-1.5">
            <h3 className="text-sm font-medium">{t('uns.alarms')}</h3>
            {data.alarms.length === 0 ? <p className="text-sm text-muted-foreground">{t('uns.no_alarms')}</p> : (
                <ul className="space-y-1">
                    {data.alarms.map(a => (
                        <li key={a.id} className="flex flex-wrap items-center gap-2 text-sm">
                            <Badge variant={a.status === 'ACTIVE' ? 'destructive' : 'secondary'}>{a.status}</Badge>
                            <span className="font-medium">{a.measure}</span>
                            <span className="text-muted-foreground">{a.alarm_type} · {a.severity}</span>
                            {a.message && <span className="truncate">{a.message}</span>}
                            <span className="ml-auto text-xs text-muted-foreground">{new Date(a.triggered_at).toLocaleString()}</span>
                        </li>
                    ))}
                </ul>
            )}
        </div>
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
