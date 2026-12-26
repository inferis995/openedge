// The genealogy of a lot as a map: lots and orders in columns, a line where
// one went into the other, material on the left and product on the right
// whichever way it is read. On a phone the same steps are a list.
import { useEffect, useMemo, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';

import type { Lot, LotLink, TraceNode } from '@/api/mes';
import { traceLevels } from '@/lib/mes';
import { fmtDay, fmtNum } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';
import { StatusBadge } from '@/components/mes/common';

const WIDTH = 208;
const HEIGHT = 84;
const GAP_X = 40;
const GAP_Y = 12;

const keyOf = (n: TraceNode) => `${n.type === 'lot' ? 'l' : 'o'}${n.id}`;

export function Genealogy({ nodes, links, direction, start, onLot }: {
    nodes: TraceNode[]; links: LotLink[]; direction: 'forward' | 'backward'; start: number; onLot: (l: Lot) => void;
}) {
    const { t } = useTranslation();
    const box = useRef<HTMLDivElement>(null);
    const { columns, at, lines, width, height } = useMemo(() => {
        const levels = traceLevels(nodes);
        const cols = direction === 'forward' ? levels : [...levels].reverse();
        const tallest = Math.max(1, ...cols.map((c) => c.length));
        const h = tallest * (HEIGHT + GAP_Y) - GAP_Y;
        const pos = new Map<string, { x: number; y: number }>();
        cols.forEach((c, i) => {
            const top = (h - (c.length * (HEIGHT + GAP_Y) - GAP_Y)) / 2;
            c.forEach((n, j) => pos.set(keyOf(n), { x: i * (WIDTH + GAP_X), y: top + j * (HEIGHT + GAP_Y) }));
        });
        const paths = links.flatMap((l) => {
            const lot = pos.get(`l${l.lot_id}`);
            const order = pos.get(`o${l.order_id}`);
            if (!lot || !order) return [];
            const [from, to] = l.kind === 'consumed' ? [lot, order] : [order, lot];
            const [x1, y1, x2, y2] = [from.x + WIDTH, from.y + HEIGHT / 2, to.x, to.y + HEIGHT / 2];
            const bend = Math.max(GAP_X / 2, Math.abs(x2 - x1) / 2);
            return [{ id: l.id, d: `M${x1},${y1} C${x1 + bend},${y1} ${x2 - bend},${y2} ${x2},${y2}` }];
        });
        return { columns: cols, at: pos, lines: paths, width: cols.length * (WIDTH + GAP_X) - GAP_X, height: h };
    }, [nodes, links, direction]);
    // Read backwards the lot asked about is on the right: it starts in sight.
    useEffect(() => {
        if (box.current) box.current.scrollLeft = direction === 'backward' ? box.current.scrollWidth : 0;
    }, [direction, start, width]);
    const card = (n: TraceNode, className?: string) => {
        const frame = cn('flex w-full min-w-0 flex-col justify-center rounded-md border px-3 text-left text-sm', className);
        if (n.type === 'lot' && n.lot) {
            const l = n.lot;
            const inside = (
                <>
                    <span className="truncate font-semibold">{l.code}</span>
                    <span className="truncate">{l.item || <span className="text-muted-foreground">–</span>}</span>
                    <span className="truncate text-xs text-muted-foreground">{t(`mes.trace.kind.${l.kind}`)}{l.quantity > 0 && `, ${fmtNum(l.quantity, 2)} ${l.uom}`}</span>
                </>
            );
            if (l.id === start) return <div className={cn(frame, 'border-2 border-primary bg-card')} aria-current="true">{inside}</div>;
            return <button type="button" onClick={() => onLot(l)} className={cn(frame, 'bg-card hover:border-primary hover:bg-accent')}>{inside}</button>;
        }
        if (!n.order) return null;
        const o = n.order;
        return (
            <div className={cn(frame, 'border-transparent bg-secondary')}>
                <Link to={`/production-orders/${o.id}`} className="truncate font-semibold text-primary hover:underline">{o.code}</Link>
                <span className="truncate">{o.item}</span>
                <span className="flex min-w-0 items-center justify-between gap-2 text-xs text-muted-foreground">
                    <StatusBadge status={o.status} />
                    <span className="truncate">{o.asset_name || (o.started_at && fmtDay(o.started_at))}</span>
                </span>
            </div>
        );
    };
    return (
        <>
            <div ref={box} className="hidden overflow-x-auto rounded-lg border bg-card p-4 sm:block">
                <div className="relative mx-auto" style={{ width, height }}>
                    <svg width={width} height={height} className="absolute inset-0 text-muted-foreground/60" fill="none" stroke="currentColor" strokeWidth={1.5} aria-hidden>
                        {lines.map((l) => <path key={l.id} d={l.d} />)}
                    </svg>
                    {columns.flat().map((n) => {
                        const p = at.get(keyOf(n));
                        return p && <div key={keyOf(n)} className="absolute flex" style={{ left: p.x, top: p.y, width: WIDTH, height: HEIGHT }}>{card(n)}</div>;
                    })}
                </div>
            </div>
            <ol className="sm:hidden">
                {columns.map((c, i) => (
                    <li key={i} className="space-y-2 before:mx-auto before:mb-2 before:block before:h-5 before:w-px before:bg-muted-foreground/60 first:before:hidden [&:not(:first-child)]:mt-2">
                        {c.map((n) => <div key={keyOf(n)} className="flex min-h-20">{card(n)}</div>)}
                    </li>
                ))}
            </ol>
        </>
    );
}
