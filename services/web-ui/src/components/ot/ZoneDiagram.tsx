// The zone and conduit drawing (IEC 62443-3-2, docs/modules/OT_ASSETS.md): the
// zones by Purdue level, each with the security level wanted and reached and
// its assets on their network, the conduits as lines, dashed in red the flows
// no conduit allows. A writer drags an asset into another zone (or out to the
// tray), moves and resizes a zone; the layout is saved when a drag ends.
// Colours come from the theme and are written into the exported file.
import { useMemo, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Download, Maximize, Minus, Plus } from '@/components/icons';
import type { Diagram, DiagramAsset, Layout } from '@/api/otAssets';
import { fitText, levelBands, levelLayout, pathOf, routes, textWidth, zoneLevel, type Level, type LinkSpec } from '@/components/ot/zoneDrawing';
import type { Reached } from '@/components/ot/useSlReached';
import { InfoTip } from '@/components/verticals/kit';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { MoreActions } from '@/components/ui/more-actions';
import {
    assetsOf, CHIP_H, CHIP_W, chipCapacity, chipPosition, connectedOrder, diagramBoxes, download, extent, rulesText, svgDocument, svgToPng, zoneAt,
} from '@/lib/otAssets';
import { cn } from '@/lib/utils';

type Drag =
    | { kind: 'asset'; id: number; from: number | null; x: number; y: number; moved?: boolean }
    | { kind: 'move'; id: number; dx: number; dy: number; moved?: boolean }
    | { kind: 'resize'; id: number; moved?: boolean };

export interface Selection { zone?: number; conduit?: number }

const LEVEL_COL = 158;

/** The zones by level when nobody arranged them, else where they were put. */
function startBoxes(d: Diagram): Record<number, Layout> {
    return d.zones.some((z) => z.layout && z.layout.w > 0) ? diagramBoxes(d) : arranged(d);
}

function arranged(d: Diagram): Record<number, Layout> {
    return levelLayout(connectedOrder(d.zones, d.conduits).map((z) => {
        const list = assetsOf(d.assets, z.id);
        return { id: z.id, assets: list.length, level: zoneLevel(z.name, list) };
    }));
}

/** Four steps: full up to the level reached, outlined up to the one wanted. */
function SlSteps({ x, y, target, reached }: { x: number; y: number; target: number; reached?: number }) {
    return (
        <g className="pointer-events-none" aria-hidden>
            {[1, 2, 3, 4].map((n) => (
                <rect key={n} x={x + (n - 1) * 12} y={y} width={9} height={6} strokeWidth={1}
                    className={cn(n <= (reached ?? 0) ? 'fill-foreground stroke-foreground' : n <= target ? 'fill-card stroke-foreground' : 'fill-card stroke-border')} />
            ))}
        </g>
    );
}

/** What is wrong with an asset, by shape and colour: a square is exploited out there, a triangle is only vulnerable. */
function AssetMark({ x, y, kev }: { x: number; y: number; kev: boolean }) {
    return kev
        ? <rect x={x} y={y} width={9} height={9} rx={1.5} className="fill-signal-critical" />
        : <path d={`M${x + 4.5},${y - 0.5} l5,9.5 h-10 z`} className="fill-signal-warning" />;
}

function LegendItem({ children, label }: { children: ReactNode; label: string }) {
    return (
        <li className="inline-flex items-center gap-2">
            <svg width={34} height={12} viewBox="0 0 34 12" aria-hidden className="shrink-0">{children}</svg>
            {label}
        </li>
    );
}

export function ZoneDiagram({ diagram, writer, selected, reached, onSelect, onMoveAsset, onSaveLayout }: {
    diagram: Diagram;
    writer: boolean;
    selected: Selection;
    reached: Record<number, Reached>;
    onSelect: (s: Selection) => void;
    onMoveAsset: (asset: number, zone: number) => void;
    onSaveLayout: (boxes: Record<number, Layout>) => void;
}) {
    const { t } = useTranslation();
    const svgRef = useRef<SVGSVGElement>(null);
    const [boxes, setBoxes] = useState<Record<number, Layout>>(() => startBoxes(diagram));
    const [drag, setDrag] = useState<Drag | null>(null);
    // null: as wide as there is room for, never larger than life.
    const [zoom, setZoom] = useState<number | null>(null);
    const sig = diagram.zones.map((z) => `${z.id}:${z.layout ? `${z.layout.x},${z.layout.y},${z.layout.w},${z.layout.h}` : '-'}`).join('|')
        + `#${diagram.zones.map((z) => assetsOf(diagram.assets, z.id).length).join(',')}`;
    const [boxSig, setBoxSig] = useState(sig);
    if (boxSig !== sig) {
        // The diagram changed on the server (another layout, a zone more): its boxes again.
        setBoxSig(sig);
        setBoxes(startBoxes(diagram));
    }
    const any = t('ota.any');
    const levels = useMemo(() => Object.fromEntries(diagram.zones.map((z) => [z.id, zoneLevel(z.name, assetsOf(diagram.assets, z.id))])) as Record<number, Level>, [diagram]);
    const bands = useMemo(() => levelBands(boxes, levels), [boxes, levels]);
    const orphans = useMemo(() => diagram.findings.filter((f) => (f.kinds.no_conduit ?? 0) > 0), [diagram.findings]);
    const lines = useMemo(() => {
        const links: LinkSpec[] = [
            ...diagram.conduits.map((c) => ({ key: `c${c.id}`, a: c.zone_a, b: c.zone_b, label: fitText(c.name || rulesText(c.rules, any), 190) })),
            ...orphans.map((f) => ({
                key: `f${f.src_zone_id}-${f.dst_zone_id}`, a: f.src_zone_id, b: f.dst_zone_id,
                label: `${fitText(f.services.join(', '), 130)} (${f.kinds.no_conduit})`, short: String(f.kinds.no_conduit),
            })),
        ];
        return new Map(routes(boxes, links).map((r) => [r.key, r]));
    }, [boxes, diagram.conduits, orphans, any]);
    const ext = useMemo(() => {
        const e = extent([...Object.values(boxes), ...[...lines.values()].flatMap((r) => [r.labelBox, ...r.points.map((p) => ({ x: p.x, y: p.y, w: 0, h: 0 }))])], 24);
        return bands.length > 0 ? { ...e, x: e.x - LEVEL_COL, w: e.w + LEVEL_COL } : e;
    }, [boxes, lines, bands]);

    const toSvg = (e: { clientX: number; clientY: number }) => {
        const m = svgRef.current?.getScreenCTM();
        if (!m) return { x: 0, y: 0 };
        const p = new DOMPoint(e.clientX, e.clientY).matrixTransform(m.inverse());
        return { x: p.x, y: p.y };
    };
    const onPointerMove = (e: PointerEvent) => {
        if (!drag) return;
        const p = toSvg(e);
        if (drag.kind === 'asset') {
            // A click on an asset picks its zone: it lifts only once it moves.
            const moved = drag.moved || Math.hypot(p.x - drag.x, p.y - drag.y) > 4;
            if (moved) setDrag({ ...drag, x: p.x, y: p.y, moved });
            return;
        }
        if (!drag.moved) setDrag({ ...drag, moved: true });
        if (drag.kind === 'move') setBoxes((b) => ({ ...b, [drag.id]: { ...b[drag.id], x: Math.round(p.x - drag.dx), y: Math.round(p.y - drag.dy) } }));
        else setBoxes((b) => ({ ...b, [drag.id]: { ...b[drag.id], w: Math.max(180, Math.round(p.x - b[drag.id].x)), h: Math.max(90, Math.round(p.y - b[drag.id].y)) } }));
    };
    const onPointerUp = (e: PointerEvent) => {
        if (!drag) return;
        if (drag.kind === 'asset') {
            const p = toSvg(e);
            const z = zoneAt(boxes, p.x, p.y);
            if (drag.moved && z !== drag.from) onMoveAsset(drag.id, z ?? 0);
        } else if (drag.moved) onSaveLayout(boxes);
        setDrag(null);
    };
    const grab = (e: PointerEvent, d: Drag) => {
        e.stopPropagation();
        (e.target as Element).setPointerCapture?.(e.pointerId);
        setDrag(d);
    };
    const arrange = () => {
        const next = arranged(diagram);
        setBoxes(next);
        onSaveLayout(next);
    };
    const step = (by: number) => {
        const now = zoom ?? (svgRef.current ? svgRef.current.getBoundingClientRect().width / ext.w : 1);
        setZoom(Math.min(2, Math.max(0.4, Math.round((now + by) * 5) / 5)));
    };
    const exportSvg = () => {
        if (svgRef.current) download(new Blob([svgDocument(svgRef.current)], { type: 'image/svg+xml' }), 'zones-conduits.svg');
    };
    const exportPng = async () => {
        if (!svgRef.current) return;
        const bg = getComputedStyle(svgRef.current).backgroundColor || 'white';
        download(await svgToPng(svgDocument(svgRef.current), ext.w, ext.h, bg), 'zones-conduits.png');
    };
    const pick = (s: Selection) => ({
        role: 'button', tabIndex: 0, 'aria-pressed': s.zone ? selected.zone === s.zone : selected.conduit === s.conduit,
        onClick: (e: { stopPropagation: () => void }) => { e.stopPropagation(); onSelect(s); },
        onKeyDown: (e: KeyboardEvent) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onSelect(s); } },
    });

    const chip = (a: DiagramAsset, x: number, y: number, ghost = false) => {
        const role = t(`ota.role_short.${a.role}`, { defaultValue: '' });
        const mark = a.kev || a.vulnerabilities > 0;
        const right = CHIP_W - 8 - (mark ? 15 : 0);
        return (
            <g key={`${a.id}${ghost ? 'g' : ''}`} transform={`translate(${x},${y})`} className={cn(writer && !ghost && 'cursor-grab', ghost && 'pointer-events-none opacity-80')}
                onPointerDown={writer && !ghost ? (e) => {
                    const p = toSvg(e);
                    grab(e, { kind: 'asset', id: a.id, from: a.zone_id, x: p.x, y: p.y });
                } : undefined}>
                <title>{[a.name, t(`ota.role.${a.role}`, { defaultValue: '' }), a.ip, a.vulnerabilities > 0 && t('ota.diagram.vulns', { count: a.vulnerabilities }), a.kev && t('ota.kev_help')].filter(Boolean).join(', ')}</title>
                <rect width={CHIP_W} height={CHIP_H} rx={2} className="fill-card stroke-input" strokeWidth={1} />
                <text x={8} y={17} className="fill-foreground" fontSize={12}>{fitText(a.name, right - 12 - textWidth(role, 11))}</text>
                {role && <text x={right} y={17} textAnchor="end" fontSize={11} className="fill-muted-foreground">{role}</text>}
                {mark && <AssetMark x={CHIP_W - 17} y={CHIP_H / 2 - 4.5} kev={a.kev} />}
            </g>
        );
    };

    return (
        <div className="flex min-h-0 min-w-0 flex-col">
            <div className="flex flex-wrap items-center gap-2 border-b px-4 py-2">
                {writer && <Button size="sm" variant="outline" onClick={arrange}>{t('ota.diagram.auto')}</Button>}
                <InfoTip label={t('ota.diagram.levels_help_label')}>{t('ota.diagram.levels_help')}</InfoTip>
                <div className="ml-auto flex items-center gap-1">
                    <IconButton size="sm" icon={Minus} label={t('ota.diagram.zoom_out')} onClick={() => step(-0.2)} />
                    <IconButton size="sm" icon={Plus} label={t('ota.diagram.zoom_in')} onClick={() => step(0.2)} />
                    <IconButton size="sm" icon={Maximize} label={t('ota.diagram.fit')} onClick={() => setZoom(null)} disabled={zoom === null} />
                    <MoreActions size="sm" label={t('ota.diagram.export')} actions={[
                        { id: 'png', label: t('ota.diagram.export_png'), icon: Download, onSelect: () => void exportPng() },
                        { id: 'svg', label: t('ota.diagram.export_svg'), icon: Download, onSelect: exportSvg },
                    ]} />
                </div>
            </div>
            <div className="grow overflow-auto" style={{ maxHeight: '75vh' }}
                onDragOver={(e) => { if (writer) e.preventDefault(); }}
                onDrop={(e) => {
                    const id = Number(e.dataTransfer.getData('text/ot-asset'));
                    const p = toSvg(e);
                    const z = zoneAt(boxes, p.x, p.y);
                    if (id && z) onMoveAsset(id, z);
                }}>
                <svg ref={svgRef} role="group" aria-label={t('ota.diagram.aria')} viewBox={`${ext.x} ${ext.y} ${ext.w} ${ext.h}`}
                    className="mx-auto block bg-card font-sans"
                    style={{ touchAction: 'none', ...(zoom === null ? { width: '100%', maxWidth: ext.w, minWidth: ext.w * 0.75 } : { width: ext.w * zoom, height: ext.h * zoom }) }}
                    onPointerMove={onPointerMove} onPointerUp={onPointerUp} onPointerLeave={() => drag?.kind === 'asset' && setDrag(null)}
                    onClick={() => onSelect({})}>
                    <defs>
                        {(['ota-arrow', 'ota-arrow-sel', 'ota-arrow-bad'] as const).map((id) => (
                            <marker key={id} id={id} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto-start-reverse">
                                <path d="M0,1 L10,5 L0,9 z" className={id === 'ota-arrow-bad' ? 'fill-signal-critical' : id === 'ota-arrow-sel' ? 'fill-primary' : 'fill-muted-foreground'} />
                            </marker>
                        ))}
                    </defs>
                    {bands.map((b) => (
                        <g key={b.level} className="pointer-events-none">
                            <rect x={ext.x} y={b.top - 12} width={ext.w} height={b.bottom - b.top + 24} className="fill-muted" />
                            <text x={ext.x + 14} y={b.top + 16} fontSize={13} fontWeight={600} className="fill-foreground">
                                {t(b.level === 'none' ? 'ota.level.unknown' : 'ota.level.n', { level: b.level })}
                            </text>
                            <text x={ext.x + 14} y={b.top + 33} fontSize={12} className="fill-muted-foreground">{t(`ota.level.${b.level.replace('.', '_')}`)}</text>
                        </g>
                    ))}
                    {diagram.zones.map((z) => {
                        const b = boxes[z.id];
                        if (!b) return null;
                        const list = assetsOf(diagram.assets, z.id);
                        const cap = chipCapacity(b);
                        const shown = list.slice(0, Math.max(cap - (list.length > cap ? 1 : 0), 0));
                        const sel = selected.zone === z.id;
                        const got = reached[z.id]?.level;
                        const short = got !== undefined && got < z.sl_target;
                        const sl = got === undefined ? t('ota.sl.wanted_short', { target: z.sl_target }) : t('ota.sl.of', { reached: got, target: z.sl_target });
                        // One wire per column of assets, as they hang from their switch.
                        const columns = new Map<number, number[]>();
                        shown.forEach((_, i) => {
                            const p = chipPosition(b, i);
                            columns.set(p.x, [...(columns.get(p.x) ?? []), b.y + p.y + CHIP_H / 2]);
                        });
                        const level = levels[z.id];
                        const sub = [t('ota.diagram.assets', { count: list.length }), bands.length === 0 && level !== 'none' && t('ota.level.in_box', { level })].filter(Boolean).join(', ');
                        return (
                            <g key={z.id} {...pick({ zone: z.id })} aria-label={`${z.name}, ${sl}, ${sub}`} className="group cursor-pointer outline-none!">
                                <rect x={b.x} y={b.y} width={b.w} height={b.h} rx={4} strokeWidth={sel ? 2 : 1} className={cn('fill-card group-focus-visible:stroke-ring group-focus-visible:stroke-[3px]', sel ? 'stroke-primary' : 'stroke-muted-foreground')} />
                                <rect x={b.x + 1} y={b.y + 1} width={b.w - 2} height={38} className={cn('fill-card', writer && 'cursor-move')}
                                    onPointerDown={writer ? (e) => {
                                        const p = toSvg(e);
                                        grab(e, { kind: 'move', id: z.id, dx: p.x - b.x, dy: p.y - b.y });
                                    } : undefined} />
                                <text x={b.x + 12} y={b.y + 18} fontSize={14} fontWeight={600} className="pointer-events-none fill-foreground">{fitText(z.name, b.w - 36 - textWidth(sl, 13), 14)}</text>
                                <text x={b.x + 12} y={b.y + 33} fontSize={12} className="pointer-events-none fill-muted-foreground">{fitText(sub, b.w - 78)}</text>
                                <text x={b.x + b.w - 12} y={b.y + 18} textAnchor="end" fontSize={13} fontWeight={600} className={cn('pointer-events-none', short ? 'fill-status-warning' : 'fill-foreground')}>{sl}</text>
                                <SlSteps x={b.x + b.w - 57} y={b.y + 26} target={z.sl_target} reached={got} />
                                {[...columns].map(([x, ys]) => (
                                    <path key={x} fill="none" className="pointer-events-none stroke-muted-foreground" strokeWidth={1}
                                        d={`M${b.x + x - 6},${b.y + 40} V${ys[ys.length - 1]} ${ys.map((y) => `M${b.x + x - 6},${y} h6`).join(' ')}`} />
                                ))}
                                {columns.size > 0 && <path className="pointer-events-none stroke-muted-foreground" strokeWidth={1} d={`M${b.x + 6},${b.y + 40} H${b.x + Math.max(...columns.keys()) - 6}`} />}
                                {shown.map((a, i) => {
                                    const p = chipPosition(b, i);
                                    if (drag?.kind === 'asset' && drag.moved && drag.id === a.id) return null;
                                    return chip(a, b.x + p.x, b.y + p.y);
                                })}
                                {list.length > cap && cap > 0 && (() => {
                                    const p = chipPosition(b, cap - 1);
                                    return <text x={b.x + p.x + 6} y={b.y + p.y + 17} fontSize={12} className="pointer-events-none fill-muted-foreground">{t('ota.diagram.more', { count: list.length - cap + 1 })}</text>;
                                })()}
                                {writer && (
                                    <g className="cursor-nwse-resize" onPointerDown={(e) => grab(e, { kind: 'resize', id: z.id })}>
                                        <rect x={b.x + b.w - 16} y={b.y + b.h - 16} width={15} height={15} className="fill-transparent" />
                                        <path d={`M${b.x + b.w - 4},${b.y + b.h - 10} l-6,6 M${b.x + b.w - 4},${b.y + b.h - 6} l-2,2`} className="stroke-muted-foreground" strokeWidth={1} />
                                    </g>
                                )}
                            </g>
                        );
                    })}
                    {diagram.conduits.map((c) => {
                        const r = lines.get(`c${c.id}`);
                        if (!r) return null;
                        const sel = selected.conduit === c.id;
                        const bad = c.findings > 0;
                        const arrow = `url(#${bad ? 'ota-arrow-bad' : sel ? 'ota-arrow-sel' : 'ota-arrow'})`;
                        const d = pathOf(r.points);
                        const mid = r.points[Math.floor((r.points.length - 1) / 2)];
                        const after = r.points[Math.floor((r.points.length - 1) / 2) + 1];
                        const gate = { x: (mid.x + after.x) / 2, y: (mid.y + after.y) / 2 };
                        const name = `${c.zone_a_name}, ${c.zone_b_name}: ${rulesText(c.rules, any)}`;
                        return (
                            <g key={c.id} {...pick({ conduit: c.id })} aria-label={name} className="group cursor-pointer outline-none!">
                                <title>{name}{c.enforced_by_name ? `, ${t('ota.conduit.enforced_by')} ${c.enforced_by_name}` : ''}</title>
                                <path d={d} fill="none" strokeWidth={14} className="stroke-transparent" />
                                <path d={d} fill="none" strokeWidth={sel ? 2.5 : 1.5}
                                    className={cn('group-focus-visible:stroke-[4px]', bad ? 'stroke-signal-critical' : sel ? 'stroke-primary' : 'stroke-muted-foreground')}
                                    markerEnd={c.direction !== 'b_to_a' ? arrow : undefined} markerStart={c.direction !== 'a_to_b' ? arrow : undefined} />
                                {c.enforced_by_asset_id && <rect x={gate.x - 5} y={gate.y - 5} width={10} height={10} strokeWidth={1.5} className={cn('fill-card', bad ? 'stroke-signal-critical' : sel ? 'stroke-primary' : 'stroke-muted-foreground')} />}
                                <text x={r.label.x} y={r.label.y} textAnchor={r.label.anchor} fontSize={12} paintOrder="stroke" strokeWidth={4} strokeLinejoin="round"
                                    className={cn('stroke-card', bad ? 'fill-status-critical' : 'fill-foreground')}>
                                    {r.text}
                                </text>
                            </g>
                        );
                    })}
                    {orphans.map((f) => {
                        const r = lines.get(`f${f.src_zone_id}-${f.dst_zone_id}`);
                        if (!r) return null;
                        const name = (id: number) => diagram.zones.find((z) => z.id === id)?.name ?? '';
                        return (
                            <g key={`${f.src_zone_id}-${f.dst_zone_id}`}>
                                <title>{t('ota.diagram.no_conduit', { from: name(f.src_zone_id), to: name(f.dst_zone_id), services: f.services.join(', ') })}</title>
                                <path d={pathOf(r.points)} fill="none" strokeWidth={12} className="stroke-transparent" />
                                <path d={pathOf(r.points)} fill="none" strokeWidth={1.5} strokeDasharray="6 4" className="stroke-signal-critical" markerEnd="url(#ota-arrow-bad)" />
                                <text x={r.label.x} y={r.label.y} textAnchor={r.label.anchor} fontSize={12} paintOrder="stroke" strokeWidth={4} strokeLinejoin="round" className="fill-status-critical stroke-card">
                                    {r.text}
                                </text>
                            </g>
                        );
                    })}
                    {drag?.kind === 'asset' && drag.moved && (() => {
                        const a = diagram.assets.find((x) => x.id === drag.id);
                        return a ? chip(a, drag.x - CHIP_W / 2, drag.y - CHIP_H / 2, true) : null;
                    })()}
                </svg>
            </div>
            <ul className="flex flex-wrap gap-x-5 gap-y-1 border-t px-4 py-2 text-xs text-muted-foreground" aria-label={t('ota.diagram.legend')}>
                <LegendItem label={t('ota.legend.conduit')}><path d="M1,6 H25" className="stroke-muted-foreground" strokeWidth={1.5} /><path d="M24,2 L33,6 L24,10 z" className="fill-muted-foreground" /></LegendItem>
                <LegendItem label={t('ota.legend.gate')}><path d="M1,6 H33" className="stroke-muted-foreground" strokeWidth={1.5} /><rect x={12} y={1} width={10} height={10} strokeWidth={1.5} className="fill-card stroke-muted-foreground" /></LegendItem>
                <LegendItem label={t('ota.legend.no_conduit')}><path d="M1,6 H25" className="stroke-signal-critical" strokeWidth={1.5} strokeDasharray="6 4" /><path d="M24,2 L33,6 L24,10 z" className="fill-signal-critical" /></LegendItem>
                <LegendItem label={t('ota.legend.sl')}><rect x={1} y={3} width={9} height={6} className="fill-foreground stroke-foreground" /><rect x={13} y={3} width={9} height={6} className="fill-card stroke-foreground" /></LegendItem>
                <LegendItem label={t('ota.legend.kev')}><AssetMark x={12} y={1.5} kev /></LegendItem>
                <LegendItem label={t('ota.legend.vulnerable')}><AssetMark x={12} y={1.5} kev={false} /></LegendItem>
            </ul>
        </div>
    );
}
