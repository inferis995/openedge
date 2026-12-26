import { useEffect, useRef, useMemo } from 'react';
import uPlot from 'uplot';
import { laneRange } from '@/lib/trendLanes';
import 'uplot/dist/uPlot.min.css';
import i18n from '@/i18n';

export interface PenSeries {
    tagId: number;
    label: string;
    unit?: string;
    /** Decimals shown in the tooltip (the tag's eu_decimals); default 3 significant. */
    decimals?: number;
    color: string;
    visible: boolean;
    width?: number;
    /** Digital signal: drawn as steps (a BOOL is 0 until it is 1, never 0.5). */
    step?: boolean;
    /** A comparison curve (a previous period): dashed, thin, no held value. */
    ghost?: boolean;
}

interface Props {
    /** Unix seconds timestamps (uPlot native) */
    timestamps: number[];
    /**
     * One array per pen, aligned with timestamps. `undefined` = this pen has
     * no sample at that instant (the line joins across it); `null` = a real
     * gap (bad quality, or no data for a long stretch: the line breaks).
     */
    values: (number | null | undefined)[][];
    pens: PenSeries[];
    /**
     * Per pen, the min/max envelope of bucketed values (aligned with
     * timestamps), or null. Drawn as a shaded band around the curve.
     */
    bands?: ({ min: (number | undefined)[]; max: (number | undefined)[] } | null)[];
    /** Alarms to mark on the time axis. */
    events?: ChartEvent[];
    /** Fixed y ranges by scale key (see scaleKey); an axis not listed scales to its data. */
    yRanges?: Record<string, { min: number; max: number }>;
    /**
     * Lanes: each axis gets its own horizontal band, top to bottom, instead
     * of all of them sharing the full height. With overlaid axes, curves of
     * different units cross and cover each other, and flat ones (a level that
     * did not change in the window) all sit in the middle, one on the other.
     */
    stacked?: boolean;
    /** Measuring: clicks place cursors A and B (reported, in ms) instead of zooming. */
    measure?: boolean;
    marks?: { a: number | null; b: number | null };
    onMeasureClick?: (ms: number) => void;
    /** The window the user chose, in ms. The x axis always shows exactly this. */
    range: { from: number; to: number };
    /**
     * Live: the window keeps the length of `range` and its right edge is now,
     * moving continuously (a pixel at a time) rather than in steps.
     */
    live?: boolean;
    /** Called when the user selects (mouse drag, or pinch) a sub-range to zoom */
    onZoom?: (fromMs: number, toMs: number) => void;
    /**
     * Time shown after the window's right edge, in ms: room for forecasts.
     * A line marks now when there is any.
     */
    ahead?: number;
}

/** An alarm on the time axis: raised at `start`, cleared at `end` (null: still active). */
export interface ChartEvent {
    start: number;
    end: number | null;
    severity: string;
    label: string;
}

const SEVERITY_COLOR: Record<string, string> = {
    critical: '#dc2626', high: '#ea580c', medium: '#d97706', warning: '#d97706', low: '#2563eb', info: '#64748b',
};
const severityColor = (s: string) => SEVERITY_COLOR[s?.toLowerCase()] ?? '#d97706';

/**
 * Alarms on the time axis: a strip at the top of the plot for each alarm's
 * duration (to now while active), in its severity's colour, and a faint
 * shade over the curves. What happened is read where it happened.
 */
function eventsPlugin(getEvents: () => ChartEvent[]): uPlot.Plugin {
    return {
        hooks: {
            drawClear: (u) => {
                const ctx = u.ctx;
                const evs = getEvents();
                if (evs.length === 0) return;
                const { left, top, width, height } = u.bbox;
                const xMin = u.scales.x.min ?? 0, xMax = u.scales.x.max ?? 0;
                const nowSec = Date.now() / 1000;
                const strip = 5 * devicePixelRatio;
                ctx.save();
                ctx.beginPath();
                ctx.rect(left, top, width, height);
                ctx.clip();
                evs.forEach((ev, i) => {
                    const a = ev.start / 1000, b = ev.end === null ? Math.min(nowSec, xMax) : ev.end / 1000;
                    if (b < xMin || a > xMax) return;
                    const x0 = u.valToPos(Math.max(a, xMin), 'x', true);
                    const x1 = Math.max(x0 + devicePixelRatio, u.valToPos(Math.min(b, xMax), 'x', true));
                    const color = severityColor(ev.severity);
                    ctx.fillStyle = color;
                    ctx.globalAlpha = 0.07;
                    ctx.fillRect(x0, top, x1 - x0, height);
                    ctx.globalAlpha = 0.9;
                    ctx.fillRect(x0, top + (i % 3) * (strip + devicePixelRatio), x1 - x0, strip);
                });
                ctx.restore();
            },
        },
    };
}

const GRID_COLOR = 'rgba(128,128,128,0.15)';
const TICK_COLOR = 'rgba(128,128,128,0.4)';
const TEXT_COLOR = '#94a3b8';
const FONT = "11px 'Inter Variable', system-ui, sans-serif";

/** One y scale per unit, so bar, l/s and V are not squeezed onto one axis. */
function scaleKey(pen: Pick<PenSeries, 'unit' | 'tagId'>): string {
    // abs: a comparison pen (negative id) shares its original's axis.
    return 'y:' + (pen.unit?.trim() || `#${Math.abs(pen.tagId)}`);
}

function fmtValue(v: number, decimals?: number): string {
    if (decimals !== undefined && decimals >= 0 && decimals <= 10) return v.toFixed(decimals);
    return v.toFixed(3).replace(/\.?0+$/, '');
}

/** Time labels in the user's language, at a granularity that suits the span. */
function timeLabels(splits: number[], spanSec: number): string[] {
    const lang = i18n.language;
    let prevDay = '';
    return splits.map((s) => {
        const d = new Date(s * 1000);
        const day = d.toLocaleDateString(lang, { day: '2-digit', month: '2-digit' });
        if (spanSec > 3 * 86400) return day;
        const time = d.toLocaleTimeString(lang, {
            hour: '2-digit', minute: '2-digit', ...(spanSec <= 600 ? { second: '2-digit' } : {}),
        });
        // The date is written when it changes, so a 24 h window reads as a day.
        const label = day !== prevDay && spanSec > 6 * 3600 ? `${time}\n${day}` : time;
        prevDay = day;
        return label;
    });
}

/** Lanes: a separator between them and each lane's name in its corner. */
function lanesPlugin(getLanes: () => { label: string; color: string }[]): uPlot.Plugin {
    return {
        hooks: {
            draw: [(u) => {
                const lanes = getLanes();
                if (lanes.length < 2) return;
                const { ctx } = u;
                const { left, top, width, height } = u.bbox;
                const h = height / lanes.length;
                ctx.save();
                ctx.font = `${Math.round(11 * devicePixelRatio)}px 'Inter Variable', system-ui, sans-serif`;
                ctx.textBaseline = 'top';
                lanes.forEach((lane, i) => {
                    const y = top + i * h;
                    if (i > 0) {
                        ctx.strokeStyle = 'rgba(128,128,128,0.45)';
                        ctx.lineWidth = devicePixelRatio;
                        ctx.beginPath();
                        ctx.moveTo(left, Math.round(y) + 0.5);
                        ctx.lineTo(left + width, Math.round(y) + 0.5);
                        ctx.stroke();
                    }
                    ctx.fillStyle = lane.color;
                    ctx.fillText(lane.label, left + 6 * devicePixelRatio, y + 4 * devicePixelRatio);
                });
                ctx.restore();
            }],
        },
    };
}

function tooltipPlugin(pens: PenSeries[], getEvents: () => ChartEvent[] = () => []): uPlot.Plugin {
    let tooltip: HTMLDivElement;
    return {
        hooks: {
            init: (u) => {
                tooltip = document.createElement('div');
                tooltip.className = [
                    'absolute z-50 pointer-events-none hidden',
                    'bg-popover border border-border rounded-md shadow-lg',
                    'text-[11px] text-popover-foreground px-2.5 py-2 min-w-[140px] max-w-[260px]',
                ].join(' ');
                u.over.appendChild(tooltip);
            },
            setCursor: (u) => {
                const { left, top, idx } = u.cursor;
                if (idx === undefined || idx === null || left === undefined || left < 0) {
                    tooltip.classList.add('hidden');
                    return;
                }
                const ts = u.data[0][idx];
                if (ts === undefined) { tooltip.classList.add('hidden'); return; }

                // Built with the DOM API rather than innerHTML: pen labels and
                // units come from tag aliases, which are attacker-influenced
                // (an admin names a tag, and imports derive aliases from
                // device-supplied fields). Interpolating them into HTML was
                // stored XSS, and the JWT lives in localStorage.
                tooltip.replaceChildren();
                const header = document.createElement('div');
                header.className = 'font-semibold text-foreground mb-1.5 border-b border-border pb-1';
                header.textContent = new Date(ts * 1000).toLocaleString(i18n.language, {
                    day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
                });
                tooltip.appendChild(header);

                for (let i = 0; i < pens.length; i++) {
                    const pen = pens[i];
                    if (!pen.visible) continue;
                    // The value at the cursor, or this pen's nearest earlier
                    // sample: pens sampled at different instants would
                    // otherwise read "—" at most positions.
                    const col = u.data[i + 1];
                    let j = idx;
                    while (j >= 0 && col?.[j] === undefined) j--;
                    const raw = j >= 0 ? col?.[j] : undefined;
                    const val = raw === null || raw === undefined || !Number.isFinite(raw) ? '—' : fmtValue(raw, pen.decimals);

                    const row = document.createElement('div');
                    row.className = 'flex items-center gap-1.5 mt-0.5';
                    const swatch = document.createElement('span');
                    swatch.style.cssText = 'width:10px;height:10px;border-radius:2px;flex-shrink:0;display:inline-block';
                    swatch.style.background = pen.color;
                    row.appendChild(swatch);
                    const label = document.createElement('span');
                    label.className = 'text-muted-foreground truncate max-w-[120px]';
                    label.textContent = pen.label;
                    row.appendChild(label);
                    const value = document.createElement('span');
                    value.className = 'ml-auto pl-2 font-mono font-medium whitespace-nowrap';
                    value.textContent = `${val}${pen.unit && val !== '—' ? ' ' + pen.unit : ''}`;
                    row.appendChild(value);
                    tooltip.appendChild(row);
                    // A bucket's extremes, when this value stands for several samples.
                    const n = pens.length;
                    const hi = j >= 0 ? u.data[n + 1 + 2 * i]?.[j] : undefined;
                    const lo = j >= 0 ? u.data[n + 2 + 2 * i]?.[j] : undefined;
                    if (hi !== undefined && hi !== null && lo !== undefined && lo !== null) {
                        const ext = document.createElement('div');
                        ext.className = 'pl-[16px] text-[10px] text-muted-foreground font-mono';
                        ext.textContent = `min ${fmtValue(lo, pen.decimals)} · max ${fmtValue(hi, pen.decimals)}`;
                        tooltip.appendChild(ext);
                    }
                }
                // Alarms in progress at this instant.
                const atMs = ts * 1000;
                for (const ev of getEvents()) {
                    if (ev.start > atMs || (ev.end !== null && ev.end < atMs)) continue;
                    const row = document.createElement('div');
                    row.className = 'flex items-center gap-1.5 mt-1 pt-1 border-t border-border';
                    const dot = document.createElement('span');
                    dot.style.cssText = 'width:8px;height:8px;border-radius:9999px;flex-shrink:0;display:inline-block';
                    dot.style.background = severityColor(ev.severity);
                    row.appendChild(dot);
                    const text = document.createElement('span');
                    text.className = 'text-[10px]';
                    text.textContent = ev.label;
                    row.appendChild(text);
                    tooltip.appendChild(row);
                }
                tooltip.classList.remove('hidden');

                const w = u.over.clientWidth;
                const h = u.over.clientHeight;
                const ttW = tooltip.offsetWidth || 160;
                const ttH = tooltip.offsetHeight || 80;
                const x = left + 14 + ttW > w ? left - ttW - 14 : left + 14;
                tooltip.style.left = Math.max(0, x) + 'px';
                tooltip.style.top = Math.max(0, Math.min((top ?? 0) - ttH / 2, h - ttH)) + 'px';
            },
            setData: () => { tooltip?.classList.add('hidden'); },
        },
    };
}

/**
 * Touch: one finger moves the cursor (and its tooltip) along the curves, two
 * fingers pinch to zoom the time window. uPlot listens to the mouse only, so
 * on a phone a tap did nothing and a drag scrolled the page.
 */
function touchPlugin(onZoom?: (fromMs: number, toMs: number) => void): uPlot.Plugin {
    return {
        hooks: {
            init: (u) => {
                const over = u.over;
                let pinch: { d0: number; mid: number; min: number; max: number } | null = null;
                const rel = (t: Touch) => {
                    const r = over.getBoundingClientRect();
                    return { x: t.clientX - r.left, y: t.clientY - r.top };
                };
                const onStart = (e: TouchEvent) => {
                    if (e.touches.length === 2) {
                        const a = rel(e.touches[0]), b = rel(e.touches[1]);
                        pinch = {
                            d0: Math.abs(a.x - b.x) || 1,
                            mid: u.posToVal((a.x + b.x) / 2, 'x'),
                            min: u.scales.x.min ?? 0,
                            max: u.scales.x.max ?? 0,
                        };
                    } else {
                        const p = rel(e.touches[0]);
                        u.setCursor({ left: p.x, top: p.y });
                    }
                };
                const onMove = (e: TouchEvent) => {
                    e.preventDefault(); // the finger is on the chart: do not scroll the page
                    if (pinch && e.touches.length === 2) {
                        const a = rel(e.touches[0]), b = rel(e.touches[1]);
                        const k = pinch.d0 / (Math.abs(a.x - b.x) || 1);
                        const span = (pinch.max - pinch.min) * k;
                        const f = (pinch.mid - pinch.min) / (pinch.max - pinch.min || 1);
                        u.setScale('x', { min: pinch.mid - span * f, max: pinch.mid + span * (1 - f) });
                        return;
                    }
                    const p = rel(e.touches[0]);
                    u.setCursor({ left: p.x, top: p.y });
                };
                const onEnd = (e: TouchEvent) => {
                    if (pinch && e.touches.length < 2) {
                        const min = u.scales.x.min, max = u.scales.x.max;
                        pinch = null;
                        if (onZoom && min !== undefined && max !== undefined && max > min) {
                            onZoom(Math.round(min * 1000), Math.round(max * 1000));
                        }
                    }
                };
                over.addEventListener('touchstart', onStart, { passive: true });
                over.addEventListener('touchmove', onMove, { passive: false });
                over.addEventListener('touchend', onEnd, { passive: true });
                over.style.touchAction = 'none';
            },
        },
    };
}

/**
 * Last value held: from each pen's newest good sample to the right edge of the
 * window (or now, if the window reaches past it), a dashed line at that value.
 * A historian shows a value until the next one, and a logger reporting every
 * six hours, or a value that has not changed, otherwise looked like data that
 * stopped — in live mode the curve simply ended while the window moved on.
 */
function holdLastPlugin(pens: PenSeries[]): uPlot.Plugin {
    return {
        hooks: {
            draw: (u) => {
                const ctx = u.ctx;
                const xs = u.data[0];
                const xMax = Math.min(u.scales.x.max ?? 0, Date.now() / 1000);
                ctx.save();
                ctx.beginPath();
                ctx.rect(u.bbox.left, u.bbox.top, u.bbox.width, u.bbox.height);
                ctx.clip();
                for (let i = 0; i < pens.length; i++) {
                    const s = u.series[i + 1];
                    if (!s?.show || pens[i].ghost) continue;
                    const col = u.data[i + 1];
                    if (!col) continue;
                    let j = col.length - 1;
                    while (j >= 0 && col[j] === undefined) j--;
                    const v = j >= 0 ? col[j] : null;
                    if (v === null || v === undefined || xs[j] >= xMax) continue; // last cell bad, or nothing to extend
                    const y = u.valToPos(v, s.scale ?? 'y', true);
                    ctx.beginPath();
                    ctx.setLineDash([5 * devicePixelRatio, 4 * devicePixelRatio]);
                    ctx.lineWidth = Math.max(1, (pens[i].width ?? 2) - 0.5) * devicePixelRatio;
                    ctx.strokeStyle = pens[i].color;
                    ctx.globalAlpha = 0.55;
                    ctx.moveTo(u.valToPos(xs[j], 'x', true), y);
                    ctx.lineTo(u.valToPos(xMax, 'x', true), y);
                    ctx.stroke();
                }
                ctx.restore();
            },
        },
    };
}

/** Cursors A and B of a measurement: a solid and a dashed line, labelled. */
function marksPlugin(getMarks: () => { a: number | null; b: number | null } | undefined): uPlot.Plugin {
    return {
        hooks: {
            draw: (u) => {
                const m = getMarks();
                if (!m) return;
                const ctx = u.ctx;
                const { top, height } = u.bbox;
                ctx.save();
                ([['A', m.a, []], ['B', m.b, [6, 4]]] as const).forEach(([label, at, dash]) => {
                    if (at === null) return;
                    const x = u.valToPos(at / 1000, 'x', true);
                    if (x < u.bbox.left || x > u.bbox.left + u.bbox.width) return;
                    ctx.beginPath();
                    ctx.setLineDash(dash.map((d) => d * devicePixelRatio));
                    ctx.strokeStyle = '#0f172a';
                    ctx.globalAlpha = 0.8;
                    ctx.lineWidth = 1.5 * devicePixelRatio;
                    ctx.moveTo(x, top);
                    ctx.lineTo(x, top + height);
                    ctx.stroke();
                    ctx.setLineDash([]);
                    ctx.globalAlpha = 1;
                    ctx.fillStyle = '#0f172a';
                    ctx.fillRect(x - 8 * devicePixelRatio, top, 16 * devicePixelRatio, 14 * devicePixelRatio);
                    ctx.fillStyle = '#fff';
                    ctx.font = `bold ${10 * devicePixelRatio}px 'Inter Variable', system-ui, sans-serif`;
                    ctx.textAlign = 'center';
                    ctx.textBaseline = 'middle';
                    ctx.fillText(label, x, top + 7 * devicePixelRatio);
                });
                ctx.restore();
            },
        },
    };
}

/** A dashed line at now, labelled, when the chart shows time after it. */
function nowPlugin(getAhead: () => number, label: string): uPlot.Plugin {
    return {
        hooks: {
            draw: (u) => {
                if (getAhead() <= 0) return;
                const x = u.valToPos(Date.now() / 1000, 'x', true);
                const { left, top, width, height } = u.bbox;
                if (x < left || x > left + width) return;
                const ctx = u.ctx;
                ctx.save();
                ctx.beginPath();
                ctx.setLineDash([3 * devicePixelRatio, 3 * devicePixelRatio]);
                ctx.strokeStyle = TEXT_COLOR;
                ctx.globalAlpha = 0.6;
                ctx.lineWidth = devicePixelRatio;
                ctx.moveTo(x, top);
                ctx.lineTo(x, top + height);
                ctx.stroke();
                ctx.setLineDash([]);
                ctx.globalAlpha = 0.85;
                ctx.fillStyle = TEXT_COLOR;
                ctx.font = `${10 * devicePixelRatio}px 'Inter Variable', system-ui, sans-serif`;
                ctx.textAlign = 'left';
                ctx.textBaseline = 'top';
                ctx.fillText(label, x + 4 * devicePixelRatio, top + 2 * devicePixelRatio);
                ctx.restore();
            },
        },
    };
}

/**
 * The historian chart. Fills its parent: give the parent a height (flex-1,
 * h-full…) and the chart follows it, on resize and on rotation.
 */
export function UPlotChart({
    timestamps, values, pens, bands, events = [], yRanges, range, live = false, onZoom,
    measure = false, marks, onMeasureClick, stacked = false, ahead = 0,
}: Props) {
    const containerRef = useRef<HTMLDivElement>(null);
    const plotRef = useRef<uPlot | null>(null);
    // The latest window, read by uPlot's callbacks (axis labels) between renders.
    const rangeRef = useRef(range);
    const aheadRef = useRef(ahead);
    // Events and measurement cursors are read by the plugins at draw time;
    // a change only redraws.
    const eventsRef = useRef(events);
    const marksRef = useRef(marks);
    const yRangesRef = useRef(yRanges);
    // A new fixed range takes effect when the axes are ranged again.
    useEffect(() => {
        yRangesRef.current = yRanges;
        const u = plotRef.current;
        if (!u) return;
        const x = { min: u.scales.x.min, max: u.scales.x.max };
        u.setData(u.data);
        if (x.min !== undefined && x.max !== undefined) u.setScale('x', { min: x.min, max: x.max });
    }, [yRanges]);
    const onMeasureClickRef = useRef(onMeasureClick);
    useEffect(() => {
        eventsRef.current = events;
        marksRef.current = marks;
        onMeasureClickRef.current = onMeasureClick;
        plotRef.current?.redraw(false);
    }, [events, marks, onMeasureClick]);

    // One column per pen, always: pens restored from the address are there
    // before their data, and uPlot (and the plugins) read a column per series.
    const data = useMemo<uPlot.AlignedData>(() => {
        const aligned: uPlot.AlignedData = [new Float64Array(timestamps)];
        const empty = () => new Array(timestamps.length).fill(undefined);
        for (let i = 0; i < pens.length; i++) {
            aligned.push((values[i] ?? empty()) as unknown as uPlot.TypedArray);
        }
        // Two more columns per pen, max then min, after all the pens: the
        // series built for them are invisible, uPlot fills between them.
        for (let i = 0; i < pens.length; i++) {
            aligned.push((bands?.[i]?.max ?? empty()) as unknown as uPlot.TypedArray);
            aligned.push((bands?.[i]?.min ?? empty()) as unknown as uPlot.TypedArray);
        }
        return aligned;
    }, [timestamps, values, bands, pens.length]);

    // Units in display order: the first goes left, the second right, then
    // alternating, so two units read like a classic two-axis trend.
    const units = useMemo(() => {
        const seen = new Map<string, PenSeries>();
        for (const p of pens) if (!seen.has(scaleKey(p))) seen.set(scaleKey(p), p);
        return [...seen.entries()];
    }, [pens]);

    useEffect(() => {
        const el = containerRef.current;
        if (!el) return;

        const scales: uPlot.Scales = {
            // Always exactly the window the user chose — never derived from
            // the data, which put "2027 2028 2029" under a single sample.
            // (auto: false, set right after creation and on every change.)
            x: { time: true, auto: false },
        };
        // Lanes only when there is more than one axis to separate.
        const lanes = stacked && units.length > 1;
        // Per axis, the values its lane shows: ticks outside it are not drawn.
        const laneBounds: Record<string, [number, number]> = {};
        units.forEach(([key], i) => {
            scales[key] = {
                range: (_u, min, max) => {
                    let lo: number, hi: number;
                    const fixed = yRangesRef.current?.[key];
                    if (fixed && fixed.max > fixed.min) [lo, hi] = [fixed.min, fixed.max];
                    else if (min === null || max === null || !Number.isFinite(min) || !Number.isFinite(max)) [lo, hi] = [0, 1];
                    else if (min === max) { const pad = Math.abs(min) * 0.1 || 1; [lo, hi] = [min - pad, max + pad]; }
                    else { const pad = (max - min) * 0.08; [lo, hi] = [min - pad, max + pad]; }
                    if (!lanes) return [lo, hi];
                    laneBounds[key] = [lo, hi];
                    return laneRange(lo, hi, i, units.length);
                },
            };
        });

        const series: uPlot.Series[] = [
            {},
            ...pens.map((pen) => ({
                label: pen.label,
                stroke: pen.color,
                width: pen.ghost ? 1.25 : (pen.width ?? 2),
                ...(pen.ghost ? { dash: [6, 4], alpha: 0.75 } : {}),
                show: pen.visible,
                scale: scaleKey(pen),
                ...(pen.step ? { paths: uPlot.paths.stepped?.({ align: 1 }) } : {}),
                // Offline markers are state, not measurements: the line joins
                // the real samples on both sides instead of cutting at every
                // silence. (uPlot: gaps join only when spanned.)
                spanGaps: true,
                // Markers when the points are far apart — a logger reporting
                // every few hours has one or two samples in the window, and a
                // single sample drew nothing at all.
                points: {
                    show: (u: uPlot, sidx: number) => {
                        const col = u.data[sidx];
                        if (!col) return false;
                        let n = 0;
                        for (let i = 0; i < col.length; i++) if (col[i] !== undefined && col[i] !== null) n++;
                        return n > 0 && n <= Math.max(2, u.bbox.width / devicePixelRatio / 12);
                    },
                    size: 6,
                    fill: pen.color,
                },
                value: (_u: uPlot, v: number | null) => (v === null || v === undefined ? '—' : fmtValue(v, pen.decimals)),
            } as uPlot.Series)),
            ...pens.flatMap((pen) => [0, 1].map(() => ({
                scale: scaleKey(pen),
                // The envelope's edges, faint: a spike one bucket wide is
                // narrower than a pixel and its fill alone would not show.
                stroke: pen.color + '73',
                width: 1,
                show: pen.visible,
                points: { show: false },
                spanGaps: true,
            } as uPlot.Series))),
        ];
        const n = pens.length;
        const bandOpts: uPlot.Band[] = pens.map((pen, i) => ({
            series: [n + 1 + 2 * i, n + 2 + 2 * i] as [number, number],
            fill: pen.color + '2e',
        }));

        const axes: uPlot.Axis[] = [{
            stroke: TEXT_COLOR,
            ticks: { stroke: TICK_COLOR, width: 1, size: 4 },
            grid: { stroke: GRID_COLOR, width: 1 },
            font: FONT,
            space: 70,
            size: 44,
            values: (_u, splits) => timeLabels(splits, (rangeRef.current.to - rangeRef.current.from) / 1000),
        }];
        // On a narrow screen a third axis took the width the curves need:
        // two are drawn, the others' values stay in the tooltip.
        const maxAxes = el.clientWidth < 640 ? 2 : 4;
        units.forEach(([key, first], i) => {
            axes.push({
                show: i < maxAxes,
                space: 36,
                scale: key,
                side: i % 2 === 0 ? 3 : 1,
                stroke: units.length > 1 ? first.color : TEXT_COLOR,
                ticks: { stroke: TICK_COLOR, width: 1, size: 4 },
                // In lanes each axis grids its own lane; overlaid, one grid is enough.
                grid: { stroke: GRID_COLOR, width: 1, show: lanes || i === 0 },
                font: FONT,
                // The unit; with none, the pen's name, so an axis always says
                // whose values it carries. In lanes the name is in the lane.
                ...(lanes ? {} : {
                    label: first.unit || (first.label.length > 22 ? first.label.slice(0, 21) + '…' : first.label),
                    labelFont: FONT,
                    labelSize: 16,
                }),
                size: lanes ? 44 : 52,
                ...(lanes ? {
                    filter: (_u: uPlot, splits: number[]) => {
                        const b = laneBounds[key];
                        return b ? splits.map(v => (v >= b[0] && v <= b[1] ? v : null)) : splits;
                    },
                } : {}),
                // A tick outside its lane comes through as null (see filter).
                values: (_u, splits) => (splits as (number | null)[]).map((v) => {
                    if (v === null) return '';
                    const a = Math.abs(v);
                    if (a >= 10000) return (v / 1000).toFixed(0) + 'k';
                    if (a >= 1000) return (v / 1000).toFixed(1) + 'k';
                    return Number(v.toFixed(3)).toString();
                }),
            });
        });

        const opts: uPlot.Options = {
            width: el.clientWidth || 300,
            height: el.clientHeight || 300,
            scales,
            series,
            bands: bandOpts,
            axes,
            legend: { show: false },
            plugins: [
                tooltipPlugin(pens, () => eventsRef.current), touchPlugin(measure ? undefined : onZoom),
                holdLastPlugin(pens), eventsPlugin(() => eventsRef.current), marksPlugin(() => marksRef.current),
                nowPlugin(() => aheadRef.current, i18n.t('trendPage.now')),
                // A lane holding several pens of one unit is named by the unit.
                lanesPlugin(() => (lanes ? units.map(([key, first]) => ({
                    label: pens.filter(p => !p.ghost && scaleKey(p) === key).length > 1 && first.unit
                        ? first.unit
                        : first.unit ? `${first.label} (${first.unit})` : first.label,
                    color: first.color,
                })) : [])),
            ],
            // Measuring, a click places a cursor; otherwise a drag zooms.
            cursor: { sync: { key: 'historian-sync' }, drag: { x: !measure, y: false } },
            hooks: {
                setSelect: [(u) => {
                    if (u.select.width > 0 && onZoom) {
                        const min = u.posToVal(u.select.left, 'x');
                        const max = u.posToVal(u.select.left + u.select.width, 'x');
                        onZoom(Math.round(min * 1000), Math.round(max * 1000));
                        u.setSelect({ left: 0, width: 0, top: 0, height: 0 }, false);
                    }
                }],
            },
        };

        plotRef.current?.destroy();
        plotRef.current = new uPlot(opts, data, el);
        const plot = plotRef.current;
        const onClick = () => {
            const left = plot.cursor.left;
            if (!measure || left === undefined || left < 0) return;
            onMeasureClickRef.current?.(Math.round(plot.posToVal(left, 'x') * 1000));
        };
        plot.over.addEventListener('click', onClick);
        plotRef.current.setScale('x', { min: rangeRef.current.from / 1000, max: (rangeRef.current.to + aheadRef.current) / 1000 });

        // Follow the parent's size in both directions (rotation, panels opening).
        const ro = new ResizeObserver(() => {
            const w = el.clientWidth, h = el.clientHeight;
            if (plotRef.current && w > 0 && h > 0) plotRef.current.setSize({ width: w, height: h });
        });
        ro.observe(el);
        return () => {
            ro.disconnect();
            plotRef.current?.destroy();
            plotRef.current = null;
        };
        // data is pushed by the effect below; rebuilding on it would reset the cursor.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [pens, units, onZoom, measure, stacked]);

    // The window is applied again with the data: set on a chart that had no
    // data yet (pens restored from the address, before their history came),
    // it was dropped, and the chart stayed blank with no time axis.
    const liveRef = useRef(live);
    useEffect(() => { liveRef.current = live; }, [live]);
    useEffect(() => {
        const u = plotRef.current;
        if (!u) return;
        u.setData(data);
        const r = rangeRef.current;
        const span = r.to - r.from;
        const to = liveRef.current ? Date.now() : r.to;
        u.setScale('x', { min: (to - span) / 1000, max: (to + aheadRef.current) / 1000 });
    }, [data]);

    // A new window with the same data still has to move the axis.
    useEffect(() => {
        rangeRef.current = { from: range.from, to: range.to };
        aheadRef.current = ahead;
        const to = live ? Date.now() : range.to;
        plotRef.current?.setScale('x', { min: (to - (range.to - range.from)) / 1000, max: (to + ahead) / 1000 });
    }, [range.from, range.to, live, ahead]);

    // Live: slide the window with the clock. One redraw per pixel of time
    // (a 1 h window 1000 px wide moves every 3.6 s, a 5 min one every 0.3 s),
    // never faster than 20 a second, and none while the tab is hidden.
    useEffect(() => {
        if (!live) return;
        let raf = 0;
        let last = 0;
        const tick = (t: number) => {
            const u = plotRef.current;
            if (u && !document.hidden) {
                const span = rangeRef.current.to - rangeRef.current.from;
                const pxWidth = Math.max(1, u.bbox.width / devicePixelRatio);
                if (t - last >= Math.max(50, span / pxWidth)) {
                    last = t;
                    const now = Date.now();
                    u.setScale('x', { min: (now - span) / 1000, max: (now + aheadRef.current) / 1000 });
                }
            }
            raf = requestAnimationFrame(tick);
        };
        raf = requestAnimationFrame(tick);
        return () => cancelAnimationFrame(raf);
    }, [live]);

    return <div ref={containerRef} className="w-full h-full min-h-[220px] overflow-hidden relative" />;
}
