import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ChevronRight, Folder, Tag as TagIcon } from '@/components/icons';
import { useQuery } from '@tanstack/react-query';
import { gatewaysApi } from '@/api/gateways';
import { Button } from '@/components/ui/button';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription } from '@/components/ui/dialog';
import type { CreateTagDto, OpcUaNode } from '@/types';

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
        if (node.node_class === 'Object' && node.children_count > 0) {
            setBrowsePath(prev => [...prev, { nodeId: node.node_id, name: node.display_name || node.name }]);
        }
    };

    const handleBrowseBack = (index: number) => {
        const newPath = browsePath.slice(0, index + 1);
        setBrowsePath(newPath);
    };

    const mapOpcUaDataType = (opcuaType: string): 'BOOL' | 'INT' | 'REAL' | 'DINT' | 'STRING' => {
        switch (opcuaType) {
            case 'Boolean': return 'BOOL';
            case 'Int16': case 'UInt16': case 'SByte': case 'Byte': return 'INT';
            case 'Int32': case 'UInt32': return 'DINT';
            case 'Float': return 'REAL';
            case 'Double': return 'REAL';
            case 'String': case 'ByteString': case 'DateTime': return 'STRING';
            default: return 'REAL';
        }
    };

    const handleAddNodeAsTag = (node: OpcUaNode) => {
        onPick({
            code: node.node_id,
            alias: node.display_name || node.name,
            data_type: mapOpcUaDataType(node.data_type),
            historize: false,
            deadband_value: 0.1,
            json_path: '',
            gateway_id: gatewayId,
        });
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
                            {browseNodes.map((node, index) => <NodeRow key={index} node={node} onOpen={handleBrowseNavigate} onAdd={handleAddNodeAsTag} />)}
                        </ul>
                    </div>
                )}
            </DialogContent>
        </Dialog>
    );
}

/** A folder opens where it is touched; a variable has the button that makes it a tag. */
function NodeRow({ node, onOpen, onAdd }: { node: OpcUaNode; onOpen: (n: OpcUaNode) => void; onAdd: (n: OpcUaNode) => void }) {
    const { t } = useTranslation();
    const opens = node.node_class === 'Object' && node.children_count > 0;
    const variable = node.node_class === 'Variable';
    const Icon = variable ? TagIcon : Folder;
    const text = (
        <>
            <Icon size={16} aria-hidden className="shrink-0 text-muted-foreground" />
            <span className="min-w-0 flex-1">
                <span className="block truncate text-sm font-medium">{node.display_name || node.name}</span>
                <span className="block truncate font-mono text-xs text-muted-foreground">{node.node_id}</span>
            </span>
        </>
    );
    if (opens) {
        return (
            <li>
                <button type="button" onClick={() => onOpen(node)} className="flex min-h-14 w-full items-center gap-3 px-4 py-2 text-left hover:bg-muted/60 focus-visible:-outline-offset-2">
                    {text}
                    <span className="shrink-0 text-xs text-muted-foreground">{t('tagsPage.children', { count: node.children_count })}</span>
                    <ChevronRight size={16} aria-hidden className="shrink-0 text-muted-foreground" />
                </button>
            </li>
        );
    }
    return (
        <li className="flex min-h-14 items-center gap-3 px-4 py-2">
            {text}
            {variable && (
                <>
                    <span className="shrink-0 text-xs text-muted-foreground">{node.data_type}</span>
                    <Button size="sm" variant="outline" onClick={() => onAdd(node)}>{t('tagsPage.add_as_tag')}</Button>
                </>
            )}
        </li>
    );
}
