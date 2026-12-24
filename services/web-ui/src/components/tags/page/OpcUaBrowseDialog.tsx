import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Plus } from '@/components/icons';
import { useQuery } from '@tanstack/react-query';
import { gatewaysApi } from '@/api/gateways';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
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
    const { data, isFetching: isBrowsing, error } = useQuery({
        queryKey: ['opcua-browse', gatewayId, nodeId],
        queryFn: () => gatewaysApi.browseNodes(gatewayId, nodeId),
        enabled: open,
        retry: false,
        staleTime: 30_000,
    });
    const browseNodes: OpcUaNode[] = data?.nodes ?? [];
    const browseError = data?.error
        || (error ? (error instanceof Error ? error.message : tr('tagsPage.browse_failed')) : null);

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
            <DialogContent className="max-w-3xl max-h-[80vh] flex flex-col">
                <DialogHeader>
                    <DialogTitle>{tr('tagsPage.browse_title')}</DialogTitle>
                    <DialogDescription>
                        {tr('tagsPage.browse_desc')}
                    </DialogDescription>
                </DialogHeader>

                {/* Breadcrumb Navigation */}
                <div className="flex items-center gap-1 text-sm flex-wrap">
                    {browsePath.map((item, index) => (
                        <div key={index} className="flex items-center">
                            {index > 0 && <span className="mx-1 text-muted-foreground">/</span>}
                            <button
                                className={`hover:underline ${index === browsePath.length - 1 ? 'font-semibold text-[#4a5500] dark:text-[#c8e600]' : 'text-muted-foreground'}`}
                                onClick={() => handleBrowseBack(index)}
                                disabled={isBrowsing}
                            >
                                {item.name}
                            </button>
                        </div>
                    ))}
                </div>

                {/* Error message */}
                {browseError && (
                    <div className="p-3 bg-red-50 border border-red-200 rounded-md text-sm text-red-700">
                        {browseError}
                    </div>
                )}

                {/* Node List */}
                <div className="flex-1 overflow-auto border rounded-md min-h-[300px]">
                    {isBrowsing ? (
                        <div className="flex items-center justify-center h-full text-muted-foreground">
                            <div className="animate-spin rounded-full h-9 sm:h-6 w-9 sm:w-6 border-b-2 border-indigo-600 mr-2"></div>
                            {tr('tagsPage.browsing')}
                        </div>
                    ) : browseNodes.length === 0 ? (
                        <div className="flex items-center justify-center h-full text-muted-foreground">
                            {tr('tagsPage.browse_empty')}
                        </div>
                    ) : (
                        <div className="divide-y">
                            {browseNodes.map((node, index) => (
                                <div
                                    key={index}
                                    className={`flex items-center justify-between p-3 hover:bg-muted/50 ${node.node_class === 'Object' && node.children_count > 0 ? 'cursor-pointer' : ''}`}
                                    onClick={() => handleBrowseNavigate(node)}
                                >
                                    <div className="flex items-center gap-3">
                                        <div className={`w-8 h-8 rounded flex items-center justify-center text-xs font-mono ${node.node_class === 'Object'
                                            ? 'bg-[#c8e600]/20 text-[#4a5500] dark:text-[#c8e600]'
                                            : node.node_class === 'Variable'
                                                ? 'bg-emerald-100 text-emerald-700'
                                                : 'bg-muted text-muted-foreground'
                                            }`}>
                                            {node.node_class === 'Object' ? '📁' : node.node_class === 'Variable' ? '📊' : '⚡'}
                                        </div>
                                        <div>
                                            <p className="font-medium text-sm">{node.display_name || node.name}</p>
                                            <p className="text-xs text-muted-foreground font-mono">{node.node_id}</p>
                                        </div>
                                    </div>
                                    <div className="flex items-center gap-3">
                                        {node.node_class === 'Variable' && (
                                            <>
                                                <Badge variant="outline" className="text-xs">{node.data_type}</Badge>
                                                <Button
                                                    size="sm"
                                                    variant="outline"
                                                    className="text-xs border-[#c8e600]/50 text-[#4a5500] dark:text-[#c8e600] hover:bg-[#c8e600]/10"
                                                    onClick={(e) => {
                                                        e.stopPropagation();
                                                        handleAddNodeAsTag(node);
                                                    }}
                                                >
                                                    <Plus size={16} className="mr-1" /> {tr('tagsPage.add_as_tag')}
                                                </Button>
                                            </>
                                        )}
                                        {node.node_class === 'Object' && node.children_count > 0 && (
                                            <span className="text-xs text-muted-foreground">{tr('tagsPage.children', { count: node.children_count })} →</span>
                                        )}
                                    </div>
                                </div>
                            ))}
                        </div>
                    )}
                </div>
            </DialogContent>
        </Dialog>
    );
}
