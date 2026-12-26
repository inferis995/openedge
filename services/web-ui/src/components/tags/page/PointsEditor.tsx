import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Plus, X } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { readNumber } from '@/lib/numbers';
import type { Tag } from '@/types';
import { NumberInput } from './NumberInput';

/** Rows of two fields each, added at the end and removed one by one. */
export function PairRows({ heads, rows, onAdd, addLabel, onRemove, removeLabel, id }: {
    heads: [ReactNode, ReactNode];
    rows: [ReactNode, ReactNode][];
    /** Absent when there are as many as there can be. */
    onAdd?: () => void;
    addLabel: string;
    onRemove: (i: number) => void;
    removeLabel: (i: number) => string;
    id?: string;
}) {
    const grid = 'grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_2.25rem] items-center gap-2 px-2';
    return (
        <div id={id} className="divide-y rounded-md border">
            {rows.length > 0 && (
                <div>
                    <div className={`${grid} rounded-t-md bg-muted/70 py-2 text-xs font-semibold text-muted-foreground`}>
                        <span className="px-1">{heads[0]}</span><span className="px-1">{heads[1]}</span>
                    </div>
                    <ol className="max-h-72 overflow-y-auto py-1.5">
                        {rows.map(([a, b], i) => (
                            <li key={i} className={`${grid} py-1`}>
                                {a}{b}
                                <IconButton size="sm" icon={X} label={removeLabel(i)} onClick={() => onRemove(i)} />
                            </li>
                        ))}
                    </ol>
                </div>
            )}
            {onAdd && (
                <div className="p-2">
                    <Button type="button" variant="outline" size="sm" onClick={onAdd}><Plus size={16} aria-hidden /> {addLabel}</Button>
                </div>
            )}
        </div>
    );
}

type Points = NonNullable<Tag['scaling_table']>;
const MAX_POINTS = 100;

/** Two columns copied from a sheet, or null when the text is something else. */
function pastedPoints(text: string): Points | null {
    const rows = text.trim().split(/\r?\n/).map((line) => line.split(/[\t;]/));
    if (!rows.every((r) => r.length >= 2)) return null;
    return rows.map(([raw, eu]) => [readNumber(raw) ?? NaN, readNumber(eu) ?? NaN]);
}

/** The points of a conversion table. Two columns copied from a sheet fill it from the row they are pasted in. */
export function PointsEditor({ points, onChange, unit, invalid, id }: {
    points: Points;
    onChange: (p: Points) => void;
    unit?: string;
    /** Something is wrong with the table: the cells to put right are marked. */
    invalid?: boolean;
    id?: string;
}) {
    const { t } = useTranslation();
    const wrong = (i: number, column: 0 | 1) => !Number.isFinite(points[i][column]) || (column === 0 && i > 0 && points[i][0] <= points[i - 1][0]);
    const cell = (i: number, column: 0 | 1) => (
        <NumberInput value={points[i][column]} className="text-right" aria-invalid={invalid && wrong(i, column)}
            aria-label={t(column === 0 ? 'tagForm.point_raw' : 'tagForm.point_value', { n: i + 1 })}
            onValueChange={(v) => onChange(points.map((p, k) => (k !== i ? p : column === 0 ? [v ?? NaN, p[1]] : [p[0], v ?? NaN])))}
            onPaste={(e) => {
                const pasted = pastedPoints(e.clipboardData.getData('text'));
                if (!pasted) return;
                e.preventDefault();
                onChange([...points.slice(0, i), ...pasted].slice(0, MAX_POINTS));
            }} />
    );
    return (
        <PairRows id={id}
            heads={[t('tagForm.raw_value'), `${t('tagForm.converted')}${unit ? ` (${unit})` : ''}`]}
            rows={points.map((_, i) => [cell(i, 0), cell(i, 1)])}
            onAdd={points.length < MAX_POINTS ? () => onChange([...points, [NaN, NaN]]) : undefined} addLabel={t('tagForm.point_add')}
            onRemove={(i) => onChange(points.filter((_, k) => k !== i))} removeLabel={(i) => t('tagForm.point_remove', { n: i + 1 })} />
    );
}
