import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronRight, Search } from '@/components/icons';
import { unsApi, type UNSNode } from '@/api/uns';
import { cn } from '@/lib/utils';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { CopyTopic, TopicText } from './CopyTopic';
import { asSegment, formatUnsValue, useMeasureValue, useRegisterMeasures, useUnsLevel } from './live';

// The organization's Unified Namespace as a tree: site → area → line →
// machine → measure, each level read when it is opened. Measures show their
// live value (the realtime WebSocket, for the measures on screen only).

interface TreeProps {
    orgId: number;
    selected: UNSNode | null;
    onSelect: (n: UNSNode) => void;
}

/** A plant this small is shown open down to its machines. */
const SMALL_PLANT = 80;

const RowLines = ({ rows }: { rows: number }) => (
    <div className="space-y-2.5 px-4 py-2" aria-busy="true">
        {Array.from({ length: rows }).map((_, i) => <Skeleton key={i} className={cn('h-4', i % 2 ? 'w-1/2' : 'w-2/3')} />)}
    </div>
);

/** What a measure reads now. Only a value that cannot be trusted gets a lamp. */
export function MeasureValue({ node }: { node: UNSNode }) {
    const { t } = useTranslation();
    const { value, quality } = useMeasureValue(node);
    const missing = value === undefined || value === null;
    const doubt = quality !== undefined && quality !== 0 ? t(quality === 1 ? 'uns.quality_uncertain' : 'uns.quality_bad') : null;
    return (
        <span className="flex shrink-0 items-baseline gap-1 whitespace-nowrap">
            {doubt && (
                <span title={doubt} className={cn('mr-0.5 size-2 self-center rounded-full', quality === 1 ? 'bg-signal-warning' : 'bg-signal-critical')}>
                    <span className="sr-only">{doubt}</span>
                </span>
            )}
            <span className={missing ? 'text-muted-foreground' : 'font-medium'}>{formatUnsValue(value)}</span>
            {!missing && node.unit && <span className="text-xs text-muted-foreground">{node.unit}</span>}
        </span>
    );
}

/** One line of the tree or of the results: its press area, and the button that copies the topic. */
function Row({ node, selected, before, onClick, children }: {
    node: UNSNode; selected: boolean; before?: ReactNode; onClick: () => void; children: ReactNode;
}) {
    return (
        <div className={cn('group flex items-stretch border-l-[3px] pl-2 pr-1 text-sm max-md:pr-4', selected ? 'border-l-primary bg-primary/8' : 'border-l-transparent hover:bg-accent')}>
            {before}
            <button type="button" className="flex min-h-11 min-w-0 flex-1 items-center gap-1.5 text-left focus-visible:-outline-offset-2 md:min-h-8" onClick={onClick}>
                {children}
            </button>
            <CopyTopic topic={node.topic} className="ml-1 self-center max-md:hidden md:opacity-0 md:focus:opacity-100 md:group-hover:opacity-100" />
        </div>
    );
}

export function UnsTree(props: TreeProps) {
    return <Level {...props} path="" depth={0} spread={false} />;
}

function Level({ path, depth, spread, ...tree }: TreeProps & { path: string; depth: number; spread: boolean }) {
    const { t } = useTranslation();
    const { data, isLoading, error, refetch } = useUnsLevel(tree.orgId, path);
    useRegisterMeasures(data?.children);
    const indent = { paddingLeft: depth * 20 + 32 };
    if (isLoading) return <div style={{ paddingLeft: depth * 20 }}><span className="sr-only">{t('uns.loading')}</span><RowLines rows={depth === 0 ? 6 : 2} /></div>;
    if (error) {
        return depth === 0
            ? <div className="p-4"><ErrorState title={t('uns.load_failed')} error={error} onRetry={() => void refetch()} /></div>
            : (
                <p className="py-1 text-sm text-status-critical" style={indent}>
                    {t('uns.load_failed')}. <button type="button" className="font-medium underline underline-offset-4" onClick={() => void refetch()}>{t('common.retry')}</button>
                </p>
            );
    }
    if (!data || data.children.length === 0) {
        return <p className="py-1 text-sm text-muted-foreground" style={indent}>{t('uns.nothing_here')}</p>;
    }
    const small = depth === 0 ? data.children.reduce((n, c) => n + c.count, 0) <= SMALL_PLANT : spread;
    return (
        <ul role={depth === 0 ? 'tree' : 'group'}>
            {data.children.map((n) => <TreeNode key={n.path} {...tree} node={n} depth={depth} spread={small} only={data.children.length === 1} />)}
            {data.truncated && <li className="py-1 text-xs text-muted-foreground" style={indent}>{t('uns.truncated')}</li>}
        </ul>
    );
}

function TreeNode({ node, depth, spread, only, ...tree }: TreeProps & { node: UNSNode; depth: number; spread: boolean; only: boolean }) {
    const { t } = useTranslation();
    const { selected, onSelect } = tree;
    const leaf = node.kind === 'measure';
    // Open from the start: the way to what is selected, a small plant, a level with nothing else in it.
    const [open, setOpen] = useState(() => !leaf && (!!selected?.path.startsWith(`${node.path}/`) || (node.kind !== 'machine' && (spread || only))));
    const isSelected = selected?.path === node.path;
    const label = node.name === '_unassigned' ? t('uns.unassigned')
        : node.name === 'calculated' ? t('gatewaysPage.calculated_name')
            : node.label !== node.name && asSegment(node.label) !== node.name ? node.label : '';
    const click = () => {
        if (!leaf) setOpen((o) => !o);
        if (node.kind === 'machine' || leaf) onSelect(node);
    };
    return (
        <li role="treeitem" aria-expanded={leaf ? undefined : open} aria-selected={isSelected}>
            <Row node={node} selected={isSelected} onClick={click}
                before={Array.from({ length: depth }).map((_, i) => <span key={i} aria-hidden className="ml-2 w-3 shrink-0 border-l" />)}>
                {leaf ? <span className="w-4 shrink-0" /> : <ChevronRight className={cn('size-4 shrink-0 text-muted-foreground', open && 'rotate-90')} aria-hidden />}
                <span className={cn('font-mono max-md:[overflow-wrap:anywhere] max-md:py-1 md:truncate', node.kind === 'machine' && 'font-medium')}>{node.name}</span>
                {label && <span className="ml-1 hidden min-w-0 truncate text-xs text-muted-foreground sm:inline">{label}</span>}
                <span className="ml-auto shrink-0 pl-3">
                    {leaf ? <MeasureValue node={node} /> : <span className="text-xs text-muted-foreground">{t('uns.measures_count', { count: node.count })}</span>}
                </span>
            </Row>
            {open && !leaf && <Level {...tree} path={node.path} depth={depth + 1} spread={spread} />}
        </li>
    );
}

export function UnsResults({ query, orgId, selected, onSelect }: TreeProps & { query: string }) {
    const { t } = useTranslation();
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['uns-search', orgId, query],
        queryFn: () => unsApi.search(query),
    });
    const nodes = data?.children ?? [];
    useRegisterMeasures(data?.children);
    if (isLoading) return <><span className="sr-only">{t('uns.loading')}</span><RowLines rows={5} /></>;
    if (error) return <div className="p-4"><ErrorState title={t('uns.search_failed')} error={error} onRetry={() => void refetch()} /></div>;
    if (nodes.length === 0) return <EmptyState icon={Search} title={t('uns.no_results')} />;
    return (
        <ul className="divide-y" aria-label={t('uns.results')}>
            {nodes.map((n) => (
                <li key={n.path}>
                    <Row node={n} selected={selected?.path === n.path} onClick={() => onSelect(n)}>
                        <span className="min-w-0 flex-1 py-1.5 pl-1">
                            <span className="block truncate font-medium">{n.label}</span>
                            <TopicText topic={n.path} className="block text-xs text-muted-foreground" />
                        </span>
                        <span className="shrink-0 pl-3"><MeasureValue node={n} /></span>
                    </Row>
                </li>
            ))}
            {data?.truncated && <li className="px-4 py-2 text-xs text-muted-foreground">{t('uns.truncated')}</li>}
        </ul>
    );
}
