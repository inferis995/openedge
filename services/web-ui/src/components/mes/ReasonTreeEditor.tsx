import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { GripVertical } from '@/components/icons';
import type { Reason } from '@/api/mes';
import { RowActions } from '@/components/table/RowActions';
import { flattenTree, reasonTree } from '@/lib/mes';
import { moveReason, nudgeReason, type DropPosition } from '@/lib/reasonTree';
import { cn } from '@/lib/utils';

/**
 * The stop reasons as a tree to rearrange: drag a reason onto another to
 * put it inside, or onto its top or bottom edge to put it before or after.
 * The menu of the row does the same without a mouse (tablet, keyboard).
 */
export default function ReasonTreeEditor({ reasons, canEdit, busy, onMove, onEdit, onDelete, onAddChild }: {
    reasons: Reason[];
    canEdit: boolean;
    busy?: boolean;
    /** The reasons whose parent or order changed. */
    onMove: (changes: Reason[]) => void;
    onEdit: (r: Reason) => void;
    onDelete: (r: Reason) => void;
    onAddChild: (parent: Reason) => void;
}) {
    const { t } = useTranslation();
    const rows = useMemo(() => flattenTree(reasonTree(reasons)), [reasons]);
    const [dragId, setDragId] = useState<number | null>(null);
    const [over, setOver] = useState<{ id: number; pos: DropPosition } | null>(null);

    const position = (e: React.DragEvent<HTMLElement>): DropPosition => {
        const box = e.currentTarget.getBoundingClientRect();
        const y = e.clientY - box.top;
        if (box.height <= 0) return 'inside';
        if (y < box.height * 0.28) return 'before';
        if (y > box.height * 0.72) return 'after';
        return 'inside';
    };
    const drop = (targetId: number, pos: DropPosition, id: number | null) => {
        setOver(null);
        setDragId(null);
        if (id === null) return;
        const changes = moveReason(reasons, id, targetId, pos);
        if (changes.length) onMove(changes);
    };
    const nudge = (id: number, dir: 'up' | 'down' | 'outdent' | 'indent') => {
        const changes = nudgeReason(reasons, id, dir);
        if (changes.length) onMove(changes);
    };

    return (
        <ul role="tree" aria-label={t('mes.downtime.tab_reasons')} aria-busy={busy} className="divide-y overflow-hidden rounded-lg border bg-card" data-testid="reason-tree">
            {rows.map((r) => {
                const isOver = over?.id === r.id && dragId !== null && dragId !== r.id;
                return (
                    <li key={r.id} role="treeitem" aria-level={r.depth + 1} aria-expanded={r.children.length ? true : undefined}
                        data-reason={r.id}
                        draggable={canEdit && !busy}
                        onDragStart={(e) => { setDragId(r.id); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', String(r.id)); }}
                        onDragEnd={() => { setDragId(null); setOver(null); }}
                        onDragOver={(e) => { if (dragId === null) return; e.preventDefault(); setOver({ id: r.id, pos: position(e) }); }}
                        onDragLeave={() => setOver((o) => (o?.id === r.id ? null : o))}
                        onDrop={(e) => { e.preventDefault(); drop(r.id, position(e), dragId ?? (Number(e.dataTransfer.getData('text/plain')) || null)); }}
                        className={cn('relative flex min-h-12 items-center gap-2 py-1.5 pr-2 text-sm hover:bg-accent', dragId === r.id && 'opacity-40',
                            isOver && over?.pos === 'inside' && 'bg-primary/10 ring-2 ring-inset ring-primary')}
                        style={{ paddingLeft: 12 + r.depth * 24 }}>
                        {isOver && over?.pos === 'before' && <span aria-hidden className="absolute inset-x-0 top-0 h-0.5 bg-primary" />}
                        {isOver && over?.pos === 'after' && <span aria-hidden className="absolute inset-x-0 bottom-0 h-0.5 bg-primary" />}
                        {canEdit && <GripVertical className="size-4 shrink-0 cursor-grab text-muted-foreground" aria-hidden />}
                        {r.color && <span className="size-3 shrink-0 rounded-[2px]" style={{ background: r.color }} aria-hidden />}
                        <div className={cn('min-w-0 flex-1', !r.active && 'text-muted-foreground')}>
                            <span className="flex flex-wrap items-baseline gap-x-2">
                                <span className={r.children.length ? 'font-semibold' : 'font-medium'}>{r.name}</span>
                                <span className="font-mono text-xs text-muted-foreground">{r.code}</span>
                                {!r.active && <span className="text-xs">({t('vx.reasons.inactive')})</span>}
                            </span>
                        </div>
                        <span className="w-60 shrink-0 truncate text-muted-foreground max-md:hidden">{r.oee_loss && t(`mes.loss.${r.oee_loss}`)}</span>
                        <span className="w-28 shrink-0 text-muted-foreground max-sm:hidden">{t(`mes.category.${r.category}`)}</span>
                        {canEdit && (
                            <RowActions label={r.name} actions={[
                                { id: 'edit', label: t('common.edit'), onSelect: () => onEdit(r) },
                                { id: 'child', label: t('vx.reasons.add_child'), onSelect: () => onAddChild(r) },
                                { id: 'up', label: t('vx.reasons.up'), disabled: busy, separatorBefore: true, onSelect: () => nudge(r.id, 'up') },
                                { id: 'down', label: t('vx.reasons.down'), disabled: busy, onSelect: () => nudge(r.id, 'down') },
                                { id: 'indent', label: t('vx.reasons.indent'), disabled: busy, onSelect: () => nudge(r.id, 'indent') },
                                { id: 'outdent', label: t('vx.reasons.outdent'), disabled: busy || r.depth === 0, onSelect: () => nudge(r.id, 'outdent') },
                                { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => onDelete(r) },
                            ]} />
                        )}
                    </li>
                );
            })}
        </ul>
    );
}
