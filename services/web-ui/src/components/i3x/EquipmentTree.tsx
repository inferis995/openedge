import { useTranslation } from 'react-i18next';
import { ChevronDown, ChevronRight } from '@/components/icons';
import { driverLabel } from '@/lib/gatewayDrivers';
import { cn } from '@/lib/utils';
import type { TreeNode } from './format';

/** The hierarchy as the API gives it: the arrow opens a node, its name shows it. */
export function EquipmentTree({ nodes, selected, expanded, onSelect, onToggle, depth = 0 }: {
    nodes: TreeNode[];
    selected?: string;
    expanded: Set<string>;
    onSelect: (node: TreeNode) => void;
    onToggle: (id: string) => void;
    depth?: number;
}) {
    const { t } = useTranslation();
    return (
        <ul>
            {nodes.map((node) => {
                const open = expanded.has(node.id);
                const driver = node.attributes?.driver_type;
                const off = node.attributes?.enabled === false;
                const Arrow = open ? ChevronDown : ChevronRight;
                return (
                    <li key={node.id}>
                        <div style={{ paddingLeft: depth * 16 }}
                            className={cn('flex items-start rounded-md', selected === node.id ? 'bg-accent text-accent-foreground' : 'hover:bg-muted')}>
                            {node.children.length > 0 ? (
                                <button type="button" aria-expanded={open} aria-label={t(open ? 'i3xPage.close_node' : 'i3xPage.open_node', { name: node.name })}
                                    onClick={() => onToggle(node.id)} className="flex size-9 shrink-0 items-center justify-center text-muted-foreground sm:size-8">
                                    <Arrow size={16} aria-hidden />
                                </button>
                            ) : <span className="size-9 shrink-0 sm:size-8" />}
                            <button type="button" aria-current={selected === node.id || undefined} onClick={() => onSelect(node)}
                                className="min-w-0 flex-1 py-1.5 pr-3 text-left text-sm">
                                <span className={cn('block break-words', selected === node.id && 'font-medium')}>{node.name}</span>
                                {(driver || off) && (
                                    <span className="block text-xs text-muted-foreground">
                                        {[driver && driverLabel(driver), off && t('i3xPage.node_off')].filter(Boolean).join(', ')}
                                    </span>
                                )}
                            </button>
                        </div>
                        {open && node.children.length > 0 && (
                            <EquipmentTree nodes={node.children} selected={selected} expanded={expanded} onSelect={onSelect} onToggle={onToggle} depth={depth + 1} />
                        )}
                    </li>
                );
            })}
        </ul>
    );
}
