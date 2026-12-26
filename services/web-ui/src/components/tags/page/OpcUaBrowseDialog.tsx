import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ChevronRight, Folder, Tag as TagIcon } from '@/components/icons';
import { useQuery } from '@tanstack/react-query';
import { gatewaysApi } from '@/api/gateways';
import { NumberInput } from '@/components/gateways/formParts';
import { Button } from '@/components/ui/button';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription } from '@/components/ui/dialog';
import type { CreateTagDto, OpcUaNode, TagDataType } from '@/types';

/** The tag's type for each type of OPC UA; every other one is read as text, and a structure is not read. */
const TAG_TYPES: Record<string, TagDataType> = {
    Boolean: 'BOOL', SByte: 'INT', Byte: 'UINT', Int16: 'INT', UInt16: 'UINT', Int32: 'DINT', UInt32: 'UDINT', Int64: 'LINT', UInt64: 'ULINT',
    Float: 'REAL', Double: 'LREAL', StatusCode: 'UDINT', '': 'REAL',
};
const tagType = (type: string): TagDataType => TAG_TYPES[type] ?? 'STRING';
const canOpen = (n: OpcUaNode) => n.node_class !== 'Method' && n.children_count > 0;

/**
 * The OPC UA server's address space, browsed folder by folder; a variable
 * picked becomes a new tag's address, name and type. Mounted by its caller
 * when it opens, starting from the Objects folder.
 */
export function OpcUaBrowseDialog({ open, onOpenChange, gatewayId, onPick }: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    gatewayId: number;
    onPick: (prefill: Partial<CreateTagDto>) => void;
}) {
    const { t: tr } = useTranslation();
    const [browsePath, setBrowsePath] = useState<{ nodeId: string; name: string }[]>([{ nodeId: 'i=84', name: 'Root' }]);
    const nodeId = browsePath[browsePath.length - 1].nodeId;
    // The folder shown: the last of the path, read from the server.
    const { data, isFetching: isBrowsing, error, refetch } = useQuery({
        queryKey: ['opcua-browse', gatewayId, nodeId],
        queryFn: () => gatewaysApi.browseNodes(gatewayId, nodeId),
        enabled: open,
        retry: false,
        staleTime: 30_000,
    });
    const browseNodes: OpcUaNode[] = data?.nodes ?? [];
    // The server answers 200 with its reason when the PLC does not let itself be read.
    const browseError = error ?? (data?.error ? new Error(data.error) : null);

    const handleBrowseNavigate = (node: OpcUaNode) => {
        setBrowsePath(prev => [...prev, { nodeId: node.node_id, name: node.display_name || node.name }]);
    };

    const handleBrowseBack = (index: number) => {
        const newPath = browsePath.slice(0, index + 1);
        setBrowsePath(newPath);
    };

    /** element is the one of an array, which a tag reads one at a time. */
    const handleAddNodeAsTag = (node: OpcUaNode, type: string, element?: number) => {
        const at = element === undefined ? '' : `[${element}]`;
        onPick({ code: node.node_id + at, alias: (node.display_name || node.name) + at, data_type: tagType(type), gateway_id: gatewayId });
    };

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-3xl content-start">
                <DialogHeader>
                    <DialogTitle>{tr('tagsPage.browse_title')}</DialogTitle>
                    <DialogDescription>{tr('tagsPage.browse_desc')}</DialogDescription>
                </DialogHeader>

                <nav aria-label={tr('tagsPage.browse_path')} className="flex flex-wrap items-center gap-x-1 text-sm">
                    {browsePath.map((item, index) => {
                        const here = index === browsePath.length - 1;
                        return (
                            <span key={index} className="inline-flex min-w-0 items-center gap-1">
                                {index > 0 && <ChevronRight size={16} aria-hidden className="shrink-0 text-muted-foreground" />}
                                <button type="button" onClick={() => handleBrowseBack(index)} disabled={isBrowsing || here} aria-current={here ? 'location' : undefined}
                                    className={here ? 'min-h-8 font-semibold' : 'min-h-8 text-primary hover:underline disabled:opacity-60'}>
                                    {item.name}
                                </button>
                            </span>
                        );
                    })}
                </nav>

                {isBrowsing ? (
                    <div className="min-h-72 divide-y rounded-md border" aria-busy="true">
                        <span className="sr-only">{tr('tagsPage.browsing')}</span>
                        {Array.from({ length: 5 }).map((_, i) => (
                            <div key={i} className="flex h-14 items-center gap-3 px-4"><Skeleton className="h-4 w-48" /><Skeleton className="ml-auto h-4 w-20" /></div>
                        ))}
                    </div>
                ) : browseError ? (
                    <ErrorState title={tr('tagsPage.browse_failed')} error={browseError} onRetry={() => void refetch()} className="min-h-72" />
                ) : browseNodes.length === 0 ? (
                    <p className="min-h-72 rounded-md border py-12 text-center text-sm text-muted-foreground">{tr('tagsPage.browse_empty')}</p>
                ) : (
                    <div className="min-h-72 rounded-md border">
                        <ul className="divide-y border-b">
                            {browseNodes.map((node) => <NodeRow key={node.node_id} node={node} onOpen={handleBrowseNavigate} onAdd={handleAddNodeAsTag} />)}
                        </ul>
                    </div>
                )}
            </DialogContent>
        </Dialog>
    );
}

/** What has something inside opens where it is touched; a variable has the button that makes it a tag, of an array the element is chosen first. */
function NodeRow({ node, onOpen, onAdd }: { node: OpcUaNode; onOpen: (n: OpcUaNode) => void; onAdd: (n: OpcUaNode, type: string, element?: number) => void }) {
    const { t } = useTranslation();
    const [element, setElement] = useState<number | ''>(0);
    const opens = canOpen(node);
    const variable = node.node_class === 'Variable';
    const [, type, length] = /^(.*?)(?:\[(\d+)\])?$/.exec(node.data_type) as RegExpExecArray;
    const count = length === undefined ? undefined : Number(length);
    const readable = variable && type !== 'Structure' && count !== 0;
    const badElement = count !== undefined && (element === '' || !Number.isInteger(element) || element < 0 || element >= count);
    const Icon = variable ? TagIcon : Folder;
    const text = (
        <>
            <Icon size={16} aria-hidden className="shrink-0 text-muted-foreground" />
            <span className="min-w-0 flex-1">
                <span className="block break-words text-sm font-medium">{node.display_name || node.name}</span>
                <span className="block break-all font-mono text-xs text-muted-foreground">{node.node_id}</span>
            </span>
        </>
    );
    const inside = opens && (
        <>
            <span className="shrink-0 text-xs text-muted-foreground">{t('tagsPage.children', { count: node.children_count })}</span>
            <ChevronRight size={16} aria-hidden className="shrink-0 text-muted-foreground" />
        </>
    );
    return (
        <li className="flex flex-wrap items-stretch">
            {opens ? (
                <button type="button" onClick={() => onOpen(node)} className="flex min-h-14 min-w-0 flex-1 items-center gap-3 px-4 py-2 text-left hover:bg-muted/60 focus-visible:-outline-offset-2">
                    {text}
                    {inside}
                </button>
            ) : (
                <div className="flex min-h-14 min-w-0 flex-1 items-center gap-3 px-4 py-2">{text}</div>
            )}
            {variable && (
                <div className="flex items-center gap-3 py-2 pr-4 max-sm:w-full max-sm:justify-end max-sm:pl-4">
                    <span className="text-xs text-muted-foreground">{node.data_type}</span>
                    {readable && count !== undefined && (
                        <span className="flex items-center gap-2 text-xs text-muted-foreground">
                            {t('opcuaBrowse.element_short')}
                            <NumberInput value={element} onChange={(e) => setElement(e.target.value === '' ? '' : Number(e.target.value))} min={0} max={count - 1}
                                aria-label={t('opcuaBrowse.element', { max: count - 1 })} aria-invalid={badElement} className="h-8 w-20" />
                        </span>
                    )}
                    {readable && <Button size="sm" variant="outline" disabled={badElement} onClick={() => onAdd(node, type, count === undefined ? undefined : Number(element))}>{t('tagsPage.add_as_tag')}</Button>}
                </div>
            )}
        </li>
    );
}
