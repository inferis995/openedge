import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp, GripVertical, MoveVertical, Pencil, Plus, Trash2 } from '@/components/icons';
import type { Reason } from '@/api/mes';
import { Button } from '@/components/ui/button';
import { StatusBadge } from '@/components/ui/status-badge';
import {
    DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { flattenTree, reasonTree } from '@/lib/mes';
import { moveReason, nudgeReason, type DropPosition } from '@/lib/reasonTree';
import { cn } from '@/lib/utils';

/**
 * The stop reasons as a tree to rearrange: drag a reason onto another to
 * put it inside, or onto its top or bottom edge to put it before or after.
 * The "Sposta" menu does the same without a mouse (tablet, keyboard).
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
        <ul role="tree" aria-label={t('mes.downtime.tab_reasons')} aria-busy={busy} className="divide-y rounded-md border bg-card" data-testid="reason-tree">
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
                        className={cn('relative flex min-h-12 items-center gap-2 py-1.5 pr-2', !r.active && 'opacity-60', dragId === r.id && 'opacity-40',
                            isOver && over?.pos === 'inside' && 'bg-primary/10 ring-2 ring-inset ring-primary')}
                        style={{ paddingLeft: 8 + r.depth * 24 }}>
                        {isOver && over?.pos === 'before' && <span aria-hidden className="absolute inset-x-0 top-0 h-0.5 bg-primary" />}
                        {isOver && over?.pos === 'after' && <span aria-hidden className="absolute inset-x-0 bottom-0 h-0.5 bg-primary" />}
                        {canEdit && <GripVertical className="size-4 shrink-0 cursor-grab text-muted-foreground" aria-hidden />}
                        <span className="size-3 shrink-0 rounded-sm border" style={{ background: r.color || 'transparent' }} aria-hidden />
                        <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-2">
                                <span className={cn('truncate', r.children.length ? 'font-semibold' : 'font-medium')}>{r.name}</span>
                                <span className="font-mono text-xs text-muted-foreground">{r.code}</span>
                                {!r.active && <StatusBadge tone="neutral" dot={false}>{t('vx.reasons.inactive')}</StatusBadge>}
                            </div>
                            <div className="text-xs text-muted-foreground">
                                {r.children.length ? t('vx.reasons.group', { count: r.children.length }) : t('vx.reasons.leaf')}
                                {r.oee_loss && <> · {t(`mes.loss.${r.oee_loss}`)}</>}
                            </div>
                        </div>
                        <StatusBadge tone={r.category === 'planned' ? 'info' : 'warning'}>{t(`mes.category.${r.category}`)}</StatusBadge>
                        {canEdit && (
                            <div className="flex shrink-0 items-center">
                                <DropdownMenu>
                                    <DropdownMenuTrigger asChild>
                                        <Button size="icon" variant="ghost" aria-label={t('vx.reasons.move', { name: r.name })} disabled={busy}><MoveVertical size={16} /></Button>
                                    </DropdownMenuTrigger>
                                    <DropdownMenuContent align="end">
                                        <DropdownMenuItem onSelect={() => nudge(r.id, 'up')}><ArrowUp size={16} /> {t('vx.reasons.up')}</DropdownMenuItem>
                                        <DropdownMenuItem onSelect={() => nudge(r.id, 'down')}><ArrowDown size={16} /> {t('vx.reasons.down')}</DropdownMenuItem>
                                        <DropdownMenuItem onSelect={() => nudge(r.id, 'indent')}><ArrowRight size={16} /> {t('vx.reasons.indent')}</DropdownMenuItem>
                                        <DropdownMenuItem onSelect={() => nudge(r.id, 'outdent')} disabled={r.depth === 0}><ArrowLeft size={16} /> {t('vx.reasons.outdent')}</DropdownMenuItem>
                                    </DropdownMenuContent>
                                </DropdownMenu>
                                <Button size="icon" variant="ghost" onClick={() => onAddChild(r)} aria-label={t('vx.reasons.add_child', { name: r.name })}><Plus size={16} /></Button>
                                <Button size="icon" variant="ghost" onClick={() => onEdit(r)} aria-label={t('common.edit')}><Pencil size={16} /></Button>
                                <Button size="icon" variant="ghost" onClick={() => onDelete(r)} aria-label={t('common.delete')}><Trash2 size={16} /></Button>
                            </div>
                        )}
                    </li>
                );
            })}
        </ul>
    );
}
