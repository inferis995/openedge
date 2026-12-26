// The production Gantt: machines (or orders) down, time across. Built for
// thousands of bars: only the rows and the stretch of time on screen are
// drawn. A bar is dragged to another time or machine with the conflicts
// shown while it moves (the server checks it again on drop), and the same
// is done from the keyboard. Colours from the design tokens, both themes.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Lock, Pin } from '@/components/icons';

import type { Band, Conflict, PlanView, SchedOp } from '@/api/scheduling';
import { checkMove, makeScale, ms, snap, ticks, MINUTE, ZOOMS, type LiveCheck, type PlanIndex, type Zoom } from '@/lib/scheduling/gantt';
import { cn } from '@/lib/utils';
import { barStyle, hatch, setupStyle } from '@/components/scheduling/colors';

const ROW_H = 40;
const HEADER_H = 44;
const LABEL_WIDE = 208;
const LABEL_NARROW = 124;
const BAR_H = 28;
const OVERSCAN_PX = 400;

export type GanttMode = 'resource' | 'order';

interface Row {
    id: string;
    resource?: number;
    orderId?: number;
    label: string;
    sub: string;
    ops: SchedOp[];
    late?: boolean;
    stopped?: boolean;
    due?: number;
}

export interface GanttProps {
    view: PlanView;
    idx: PlanIndex;
    mode: GanttMode;
    zoom: Zoom;
    colorOf: (op: SchedOp) => string;
    canEdit: boolean;
    selected: string | null;
    onSelect: (key: string | null) => void;
    /** Resolves true when the server accepted the move. */
    onMove: (key: string, resource: number, startIso: string) => Promise<boolean>;
    onTogglePin: (key: string) => void;
    describe: (c: Conflict) => string;
    /** Changes when the page asks to show now. */
    nowSignal?: number;
    height?: number;
}

interface Preview { key: string; resource: number; start: number; check: LiveCheck; via: 'pointer' | 'keyboard' }

const tint = (token: string, alpha: number) => `hsl(var(--${token}) / ${alpha})`;
const MAINTENANCE = { cls: 'bg-status-warning/10', hatch: tint('status-warning', 0.3) };
const BAND_STYLE: Record<Band['kind'], { cls: string; hatch: string }> = {
    holiday: { cls: 'bg-muted-foreground/10', hatch: tint('muted-foreground', 0.2) },
    maintenance: MAINTENANCE,
    block_maintenance: MAINTENANCE,
    cmms: MAINTENANCE,
    block: { cls: 'bg-status-neutral/10', hatch: tint('status-neutral', 0.3) },
    downtime: { cls: 'bg-status-critical/10', hatch: tint('status-critical', 0.35) },
};

export function Gantt({ view, idx, mode, zoom, colorOf, canEdit, selected, onSelect, onMove, onTogglePin, describe, nowSignal, height = 560 }: GanttProps) {
    const { t, i18n } = useTranslation();
    const scrollRef = useRef<HTMLDivElement>(null);
    const [port, setPort] = useState({ top: 0, left: 0, w: 1200, h: height });
    const [preview, setPreviewState] = useState<Preview | null>(null);
    // The preview as of the last event: what a drop commits.
    const previewRef = useRef<Preview | null>(null);
    const setPreview = useCallback((p: Preview | null) => {
        previewRef.current = p;
        setPreviewState(p);
    }, []);
    const [busy, setBusy] = useState(false);
    const [focusKey, setFocusKey] = useState<string | null>(null);
    const drag = useRef<{ key: string; x0: number; y0: number; start0: number; row0: number; moved: boolean; pointer: number } | null>(null);
    const now = Date.parse(view.now);
    const from = Date.parse(view.from);
    const to = Date.parse(view.to);
    const scale = useMemo(() => makeScale(from, to, zoom), [from, to, zoom]);

    const rows: Row[] = useMemo(() => {
        if (mode === 'resource') {
            return view.resources.map((r) => ({
                id: `r${r.id}`, resource: r.id, label: r.name, sub: [r.line, r.work_center].filter(Boolean).join(', '),
                ops: idx.byResource.get(r.id) ?? [], stopped: !!r.stopped_since,
            }));
        }
        const byOrder = new Map<number, SchedOp[]>();
        for (const o of view.ops) {
            if (!o.placed) continue;
            byOrder.set(o.order_id, [...(byOrder.get(o.order_id) ?? []), o]);
        }
        const list: Row[] = [];
        for (const [id, ops] of byOrder) {
            const order = idx.orders.get(id);
            ops.sort((a, b) => ms(a.start) - ms(b.start));
            list.push({
                id: `o${id}`, orderId: id, label: order?.code ?? String(id), sub: order?.item ?? '', ops,
                late: ops.some((o) => o.late), due: order?.due_at ? Date.parse(order.due_at) : undefined,
            });
        }
        list.sort((a, b) => ms(a.ops[0].start) - ms(b.ops[0].start) || a.label.localeCompare(b.label));
        return list;
    }, [mode, view, idx]);

    // On a phone the names leave more room to the time.
    const labelW = port.w < 640 ? LABEL_NARROW : LABEL_WIDE;
    const rowOfResource = useMemo(() => new Map(rows.map((r, i) => [r.resource ?? -1, i])), [rows]);

    // The viewport, read on scroll and resize.
    const readPort = useCallback(() => {
        const el = scrollRef.current;
        if (!el) return;
        setPort({ top: el.scrollTop, left: el.scrollLeft, w: el.clientWidth, h: el.clientHeight });
    }, []);
    useLayoutEffect(() => {
        readPort();
        const el = scrollRef.current;
        if (!el || typeof ResizeObserver === 'undefined') return;
        const ro = new ResizeObserver(readPort);
        ro.observe(el);
        return () => ro.disconnect();
    }, [readPort]);
    const raf = useRef(0);
    const onScroll = () => {
        cancelAnimationFrame(raf.current);
        raf.current = requestAnimationFrame(readPort);
    };

    // Show now (a little before it) when asked and when the zoom changes.
    useEffect(() => {
        const el = scrollRef.current;
        if (!el) return;
        el.scrollLeft = Math.max(0, scale.x(now) - Math.min(240, el.clientWidth / 4));
        readPort();
    }, [nowSignal, zoom, scale, now, readPort]);

    const visFrom = scale.t(Math.max(0, port.left - labelW - OVERSCAN_PX));
    const visTo = scale.t(port.left + port.w + OVERSCAN_PX);
    const firstRow = Math.max(0, Math.floor((port.top - HEADER_H) / ROW_H) - 3);
    const lastRow = Math.min(rows.length - 1, Math.ceil((port.top + port.h) / ROW_H) + 3);
    const visibleTicks = useMemo(() => ticks(visFrom, visTo, zoom, i18n.language || 'it'), [visFrom, visTo, zoom, i18n.language]);
    // The days (or weeks) on screen, from the one it starts in: its name stays in sight while it scrolls.
    const spans = useMemo(() => {
        const major = ticks(Math.max(from, visFrom - (zoom === 'week' ? 7 : 1) * 24 * 60 * MINUTE), visTo, zoom, i18n.language || 'it').filter((k) => k.major);
        return major.map((k, i) => ({ ...k, end: major[i + 1]?.t ?? visTo }));
    }, [from, visFrom, visTo, zoom, i18n.language]);
    const minorLabel = (tk: { t: number; label: string }) => (zoom === 'day' ? String(new Date(tk.t).getHours()).padStart(2, '0') : tk.label);

    const check = useCallback((key: string, resource: number, start: number) => checkMove(view, idx, key, resource, start), [view, idx]);

    // ---- moving -------------------------------------------------------------

    const commit = useCallback(async (p: Preview) => {
        setPreview(null);
        const op = idx.ops.get(p.key);
        if (!op || (op.resource === p.resource && op.start && Date.parse(op.start) === p.start)) return;
        setBusy(true);
        try {
            await onMove(p.key, p.resource, new Date(p.start).toISOString());
        } finally {
            setBusy(false);
        }
    }, [idx, onMove, setPreview]);

    const onPointerDown = (e: PointerEvent<HTMLDivElement>, op: SchedOp, rowIndex: number) => {
        if (e.button !== 0) return;
        onSelect(op.key);
        setFocusKey(op.key);
        if (!canEdit || op.locked || busy || !op.start) return;
        try {
            e.currentTarget.setPointerCapture?.(e.pointerId);
        } catch {
            // A synthetic event has no pointer to capture: the drag still follows it.
        }
        drag.current = { key: op.key, x0: e.clientX, y0: e.clientY, start0: Date.parse(op.start), row0: rowIndex, moved: false, pointer: e.pointerId };
    };
    const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
        const d = drag.current;
        if (!d) return;
        const dx = e.clientX - d.x0;
        const dy = e.clientY - d.y0;
        if (!d.moved && Math.abs(dx) < 4 && Math.abs(dy) < 4) return;
        d.moved = true;
        const op = idx.ops.get(d.key);
        if (!op || op.resource === undefined) return;
        const start = snap(d.start0 + dx / scale.pxPerMs, zoom);
        let resource = op.resource;
        if (mode === 'resource') {
            const r = Math.min(rows.length - 1, Math.max(0, d.row0 + Math.round(dy / ROW_H)));
            resource = rows[r].resource ?? resource;
        }
        setPreview({ key: d.key, resource, start, check: check(d.key, resource, start), via: 'pointer' });
    };
    const onPointerUp = () => {
        const d = drag.current;
        drag.current = null;
        const p = previewRef.current;
        if (!d?.moved || !p || p.via !== 'pointer') return;
        void commit(p);
    };

    // ---- keyboard -----------------------------------------------------------

    const ordered = useMemo(() => rows.map((r) => r.ops.filter((o) => o.start)), [rows]);
    const locate = useCallback((key: string) => {
        for (let r = 0; r < ordered.length; r++) {
            const i = ordered[r].findIndex((o) => o.key === key);
            if (i >= 0) return { r, i };
        }
        return null;
    }, [ordered]);

    const reveal = useCallback((key: string) => {
        const pos = locate(key);
        const el = scrollRef.current;
        const op = idx.ops.get(key);
        if (!pos || !el || !op?.start) return;
        const x = scale.x(Date.parse(op.start)) + labelW;
        const y = HEADER_H + pos.r * ROW_H;
        if (x < el.scrollLeft + labelW || x > el.scrollLeft + el.clientWidth - 80) el.scrollLeft = Math.max(0, x - labelW - 120);
        if (y < el.scrollTop + HEADER_H || y + ROW_H > el.scrollTop + el.clientHeight) el.scrollTop = Math.max(0, y - HEADER_H - ROW_H * 2);
        readPort();
    }, [locate, idx, scale, readPort, labelW]);

    const focusBar = useCallback((key: string) => {
        setFocusKey(key);
        onSelect(key);
        reveal(key);
        const sel = typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(key) : key.replace(/["\\]/g, '\\$&');
        requestAnimationFrame(() => scrollRef.current?.querySelector<HTMLElement>(`[data-key="${sel}"]`)?.focus());
    }, [onSelect, reveal]);

    const onBarKey = (e: KeyboardEvent<HTMLDivElement>, op: SchedOp) => {
        const pos = locate(op.key);
        if (!pos) return;
        const step = ZOOMS[zoom].snapMin * MINUTE;
        const kb = preview?.via === 'keyboard' && preview.key === op.key ? preview : null;
        const startKb = (resource: number, start: number) => setPreview({ key: op.key, resource, start, check: check(op.key, resource, start), via: 'keyboard' });
        if (e.key === 'Escape') {
            if (kb) { e.preventDefault(); setPreview(null); }
            return;
        }
        if (e.key === 'Enter') {
            e.preventDefault();
            if (kb) void commit(kb);
            else onSelect(op.key);
            return;
        }
        if ((e.key === 'p' || e.key === 'P') && canEdit && !op.locked) {
            e.preventDefault();
            onTogglePin(op.key);
            return;
        }
        const arrows = ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'];
        if (!arrows.includes(e.key)) return;
        e.preventDefault();
        if (e.shiftKey && canEdit && !op.locked && op.start && op.resource !== undefined) {
            const cur = kb ?? { resource: op.resource, start: Date.parse(op.start) };
            if (e.key === 'ArrowLeft') startKb(cur.resource, cur.start - step);
            else if (e.key === 'ArrowRight') startKb(cur.resource, cur.start + step);
            else if (mode === 'resource') {
                // The previous or next machine that can do it.
                const cands = rows.flatMap((r) => (r.resource !== undefined && op.candidates.includes(r.resource) ? [r.resource] : []));
                const i = cands.indexOf(cur.resource);
                const next = cands[Math.min(cands.length - 1, Math.max(0, i + (e.key === 'ArrowUp' ? -1 : 1)))];
                if (next !== undefined) startKb(next, cur.start);
            }
            return;
        }
        if (kb) setPreview(null);
        if (e.key === 'ArrowLeft' && pos.i > 0) focusBar(ordered[pos.r][pos.i - 1].key);
        else if (e.key === 'ArrowRight' && pos.i < ordered[pos.r].length - 1) focusBar(ordered[pos.r][pos.i + 1].key);
        else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
            const t0 = ms(op.start);
            for (let r = pos.r + (e.key === 'ArrowUp' ? -1 : 1); r >= 0 && r < ordered.length; r += e.key === 'ArrowUp' ? -1 : 1) {
                if (ordered[r].length === 0) continue;
                let best = ordered[r][0];
                for (const o of ordered[r]) if (Math.abs(ms(o.start) - t0) < Math.abs(ms(best.start) - t0)) best = o;
                focusBar(best.key);
                break;
            }
        }
    };

    // The bar that takes the focus when the Gantt is tabbed into.
    const tabKey = focusKey && idx.ops.get(focusKey)?.placed ? focusKey : (selected ?? ordered.find((r) => r.length)?.[0]?.key ?? null);

    // ---- drawing ------------------------------------------------------------

    const fmt = useMemo(() => new Intl.DateTimeFormat(i18n.language || 'it', { weekday: 'short', day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }), [i18n.language]);
    // What fits: the order and the operation, the order, the end of its code.
    const barLabel = (op: SchedOp, width: number) => {
        if (mode === 'order') return width > 44 ? op.name : '';
        const code = idx.orders.get(op.order_id)?.code ?? '';
        if (width > 170) return `${code} ${op.name}`;
        if (width > 110) return code;
        return width > 40 ? code.split(/[-_/ ]/).pop() : '';
    };
    const ariaOf = (op: SchedOp) => {
        const order = idx.orders.get(op.order_id);
        const machine = view.resources.find((r) => r.id === op.resource)?.name ?? '';
        const parts = [`${order?.code ?? ''} ${op.name}`, machine, `${fmt.format(ms(op.start))} – ${fmt.format(ms(op.end))}`,
            t(`sched.op_status.${op.status}`, op.status)];
        if (op.pinned) parts.push(t('sched.pinned'));
        if (op.late) parts.push(t('sched.late'));
        return parts.join(', ');
    };

    const renderBar = (op: SchedOp, rowIndex: number) => {
        if (!op.start || !op.end) return null;
        const a = Date.parse(op.start);
        const b = Date.parse(op.end);
        if (b < visFrom || a > visTo) return null;
        const left = scale.x(a);
        const width = Math.max(4, scale.x(b) - left);
        const dur = Math.max(1, b - a);
        const setupW = op.plan_setup_s > 0 ? Math.min(width, (op.plan_setup_s * 1000 / dur) * width) : 0;
        const isSel = selected === op.key;
        const moving = preview?.key === op.key;
        const color = colorOf(op);
        const progress = op.status === 'running' || op.status === 'paused' ? Math.min(100, op.progress) : 0;
        return (
            <div
                key={op.key}
                data-key={op.key}
                role="button"
                tabIndex={op.key === tabKey ? 0 : -1}
                aria-pressed={isSel}
                aria-label={ariaOf(op)}
                title={ariaOf(op)}
                className={cn(
                    'absolute flex items-center gap-1 overflow-hidden rounded-sm border border-l-4 px-1 text-xs font-medium leading-none text-foreground select-none',
                    'focus-visible:z-10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                    canEdit && !op.locked ? 'cursor-grab active:cursor-grabbing' : 'cursor-pointer',
                    isSel && 'z-10 ring-2 ring-foreground',
                    op.status === 'completed' && 'opacity-60',
                    moving && 'opacity-40',
                )}
                style={{ left, width, top: (ROW_H - BAR_H) / 2, height: BAR_H, ...barStyle(color, op.late), touchAction: 'none' }}
                onPointerDown={(e) => onPointerDown(e, op, rowIndex)}
                onPointerMove={onPointerMove}
                onPointerUp={onPointerUp}
                onPointerCancel={() => { drag.current = null; setPreview(null); }}
                onKeyDown={(e) => onBarKey(e, op)}
                onFocus={() => setFocusKey(op.key)}
            >
                {setupW > 2 && (
                    <span aria-hidden className="absolute inset-y-0 left-0" style={{ width: setupW, ...setupStyle(color) }} />
                )}
                {progress > 0 && <span aria-hidden className="absolute bottom-0 left-0 h-1" style={{ width: `${progress}%`, background: color }} />}
                {op.locked && width > 28 && <Lock aria-hidden className="relative size-3 shrink-0" />}
                {op.pinned && !op.locked && width > 28 && <Pin aria-hidden className="relative size-3 shrink-0" />}
                {op.late && width > 28 && <AlertTriangle aria-hidden className="relative size-3.5 shrink-0 text-status-critical" />}
                <span className="relative truncate">{barLabel(op, width)}</span>
            </div>
        );
    };

    const renderBands = (row: Row) => {
        if (row.resource === undefined) return null;
        const cal = idx.calendars.get(row.resource);
        const res = view.resources.find((r) => r.id === row.resource);
        const out = [];
        for (const [a, b] of cal?.offIn(visFrom, visTo) ?? []) {
            out.push(<div key={`off${a}`} aria-hidden className="absolute inset-y-0 bg-muted" style={{ left: scale.x(a), width: scale.x(b) - scale.x(a) }} />);
        }
        for (const band of res?.bands ?? []) {
            const a = Date.parse(band.from);
            const b = Date.parse(band.to);
            if (b < visFrom || a > visTo) continue;
            const st = BAND_STYLE[band.kind] ?? BAND_STYLE.block;
            out.push(
                <div key={`${band.kind}${band.id ?? ''}${a}`} className={cn('absolute inset-y-0', st.cls)} title={`${t(`sched.band.${band.kind}`)}${band.title ? `: ${band.title}` : ''}`}
                    style={{ left: scale.x(a), width: Math.max(2, scale.x(b) - scale.x(a)), backgroundImage: hatch(st.hatch) }} />,
            );
        }
        return out;
    };

    const ghost = (() => {
        if (!preview) return null;
        const op = idx.ops.get(preview.key);
        const r = mode === 'resource' ? rowOfResource.get(preview.resource) : rows.findIndex((x) => x.orderId === op?.order_id);
        if (!op || r === undefined || r < 0) return null;
        const left = labelW + scale.x(preview.check.start);
        const width = Math.max(4, scale.x(preview.check.end) - scale.x(preview.check.start));
        const top = HEADER_H + r * ROW_H + (ROW_H - BAR_H) / 2;
        const errors = preview.check.conflicts.filter((c) => c.severity === 'error');
        const warns = preview.check.conflicts.filter((c) => c.severity === 'warning');
        return (
            <>
                <div aria-hidden className={cn('pointer-events-none absolute z-30 rounded-sm border-2 border-dashed',
                    preview.check.ok ? 'border-status-good bg-status-good/25' : 'border-status-critical bg-status-critical/25')}
                    style={{ left, width, top, height: BAR_H }} />
                <div className="pointer-events-none absolute z-40 max-w-xs rounded-md border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md"
                    style={{ left: Math.max(labelW, left), top: top + BAR_H + 6 }}>
                    <div className="font-semibold">{fmt.format(preview.check.start)} – {fmt.format(preview.check.end)}</div>
                    {mode === 'resource' && <div className="text-muted-foreground">{view.resources.find((x) => x.id === preview.resource)?.name}</div>}
                    {errors.map((c, i) => <div key={`e${i}`} className="mt-1 text-status-critical">{describe(c)}</div>)}
                    {warns.map((c, i) => <div key={`w${i}`} className="mt-1 text-status-warning">{describe(c)}</div>)}
                    {preview.check.ok && errors.length === 0 && <div className="mt-1 text-status-good">{t('sched.move_ok')}</div>}
                    {preview.check.ok && preview.via === 'keyboard' && <div className="text-muted-foreground">{t('sched.kb_commit')}</div>}
                </div>
            </>
        );
    })();

    const live = preview?.via === 'keyboard'
        ? (preview.check.ok ? t('sched.move_ok') : preview.check.conflicts.filter((c) => c.severity === 'error').map(describe).join('. '))
        : '';
    const totalH = HEADER_H + rows.length * ROW_H;
    const nowX = scale.x(now);

    return (
        <div className="relative bg-card">
            <p id="gantt-help" className="sr-only">{t('sched.kb_help')}</p>
            <div aria-live="polite" className="sr-only">{live}</div>
            <div
                ref={scrollRef}
                className="relative overflow-auto overscroll-contain"
                style={{ height }}
                onScroll={onScroll}
                role="region"
                aria-label={t('sched.gantt_label')}
                aria-describedby="gantt-help"
                aria-busy={busy}
            >
                <div className="relative" style={{ width: labelW + scale.width, height: totalH }}>
                    {/* The time scale. */}
                    <div className="sticky top-0 z-30 flex" style={{ height: HEADER_H, width: labelW + scale.width }}>
                        <div className="sticky left-0 z-20 flex items-end border-b border-r bg-card px-3 pb-1.5 text-xs font-medium text-muted-foreground" style={{ width: labelW, minWidth: labelW }}>
                            {mode === 'resource' ? t('sched.col_machine') : t('sched.col_order')}
                        </div>
                        <div className="relative border-b bg-card" style={{ width: scale.width }}>
                            {spans.map((d) => (
                                <div key={d.t} className="absolute top-0 border-l border-border" style={{ left: scale.x(d.t), width: scale.x(d.end) - scale.x(d.t), height: HEADER_H }}>
                                    <span className="sticky inline-block max-w-full truncate px-2 pt-1 text-xs font-semibold" style={{ left: labelW }}>{d.label}</span>
                                </div>
                            ))}
                            {visibleTicks.filter((tk) => !tk.major).map((tk) => (
                                <div key={tk.t} className="absolute bottom-0 top-6 whitespace-nowrap border-l border-border/60 pl-1 text-xs text-muted-foreground" style={{ left: scale.x(tk.t) }}>
                                    {minorLabel(tk)}
                                </div>
                            ))}
                            {nowX >= 0 && nowX <= scale.width && (
                                <span className="absolute bottom-0.5 z-10 -translate-x-1/2 rounded-[2px] bg-primary px-1 text-xs font-medium leading-4 text-primary-foreground" style={{ left: nowX }}>{t('sched.legend.now')}</span>
                            )}
                        </div>
                    </div>
                    {/* Grid lines of the major ticks. */}
                    <div aria-hidden className="pointer-events-none absolute" style={{ left: labelW, top: HEADER_H, height: rows.length * ROW_H, width: scale.width }}>
                        {visibleTicks.map((tk) => (
                            <div key={tk.t} className={cn('absolute inset-y-0 border-l', tk.major ? 'border-border' : 'border-border/30')} style={{ left: scale.x(tk.t) }} />
                        ))}
                    </div>
                    {rows.slice(firstRow, lastRow + 1).map((row, k) => {
                        const i = firstRow + k;
                        return (
                            <div key={row.id} className="group absolute left-0 flex border-b border-border/70" style={{ top: HEADER_H + i * ROW_H, height: ROW_H, width: labelW + scale.width }}>
                                <div className="sticky left-0 z-20 flex flex-col justify-center border-r bg-card px-3 group-hover:bg-accent" style={{ width: labelW, minWidth: labelW }}>
                                    <span className="flex items-center gap-1.5 text-sm font-medium leading-tight">
                                        {row.stopped && <span className="size-2 shrink-0 rounded-full bg-status-critical" title={t('sched.stopped')} />}
                                                                                <span className="truncate" title={row.label}>{row.label}</span>
                                        {row.late && <AlertTriangle aria-label={t('sched.late')} className="size-3.5 shrink-0 text-status-critical" />}
                                    </span>
                                    {row.sub && <span className="truncate text-xs leading-tight text-muted-foreground">{row.sub}</span>}
                                </div>
                                <div className="relative" style={{ width: scale.width }}>
                                    {renderBands(row)}
                                    {row.due !== undefined && row.due > visFrom && row.due < visTo && (
                                        <div className={cn('absolute inset-y-0 border-l-2 border-dashed', row.late ? 'border-status-critical' : 'border-muted-foreground')} style={{ left: scale.x(row.due) }} title={t('sched.due')} />
                                    )}
                                    {row.ops.map((op) => renderBar(op, i))}
                                </div>
                            </div>
                        );
                    })}
                    {/* Now. */}
                    {nowX >= 0 && nowX <= scale.width && (
                        <div aria-hidden className="pointer-events-none absolute z-10 w-0.5 -translate-x-1/2 bg-primary" style={{ left: labelW + nowX, top: HEADER_H, height: rows.length * ROW_H }} />
                    )}
                    {ghost}
                </div>
            </div>
        </div>
    );
}

/** The legend under the Gantt. */
export function GanttLegend() {
    const { t } = useTranslation();
    const item = (mark: ReactNode, label: string) => <li className="inline-flex items-center gap-1.5">{mark}{t(label)}</li>;
    const band = (cls: string, style?: CSSProperties) => <span aria-hidden className={cn('inline-block h-3 w-5 rounded-[2px] border', cls)} style={style} />;
    return (
        <ul className="flex flex-wrap items-center gap-x-5 gap-y-1 border-t px-3 py-2 text-xs text-muted-foreground">
            {item(<AlertTriangle aria-hidden className="size-3.5 text-status-critical" />, 'sched.late')}
            {item(<Lock aria-hidden className="size-3.5" />, 'sched.legend.running')}
            {item(<Pin aria-hidden className="size-3.5" />, 'sched.pinned')}
            {item(band('', setupStyle('hsl(var(--foreground))')), 'sched.legend.setup')}
            {item(band('bg-muted'), 'sched.legend.off')}
            {item(band(MAINTENANCE.cls, { backgroundImage: hatch(MAINTENANCE.hatch) }), 'sched.legend.maintenance')}
            {item(band(BAND_STYLE.holiday.cls, { backgroundImage: hatch(BAND_STYLE.holiday.hatch) }), 'sched.legend.holiday')}
            {item(band(BAND_STYLE.downtime.cls, { backgroundImage: hatch(BAND_STYLE.downtime.hatch) }), 'sched.legend.stopped')}
        </ul>
    );
}
