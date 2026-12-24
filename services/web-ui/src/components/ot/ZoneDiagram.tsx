// The zone and conduit diagram (IEC 62443-3-2, docs/modules/OT_ASSETS.md): zones as
// boxes holding their assets, conduits as lines, the flows the conduits do
// not allow as dashed red lines. A writer drags an asset into another zone
// (or out to the tray), moves and resizes a zone; the layout is saved when
// a drag ends. Export to SVG and PNG. Colours come from the theme (light or
// dark) and are written into the exported file.
import { useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Download, LayoutGrid, Minus, Plus } from '@/components/icons';
import type { Diagram, DiagramAsset, Layout } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import {
    assetsOf, autoLayout, CHIP_H, CHIP_W, chipCapacity, chipPosition, connectedOrder, diagramBoxes, download, extent, link, rulesText,
    svgDocument, svgToPng, zoneAt,
} from '@/lib/otAssets';
import { cn } from '@/lib/utils';

type Drag =
    | { kind: 'asset'; id: number; from: number | null; x: number; y: number }
    | { kind: 'move'; id: number; dx: number; dy: number }
    | { kind: 'resize'; id: number };

const TONE_RISK = 'stroke-red-600 dark:stroke-red-400';

export function ZoneDiagram({ diagram, writer, selected, onSelect, onMoveAsset, onSaveLayout }: {
    diagram: Diagram;
    writer: boolean;
    selected: { zone?: number; conduit?: number };
    onSelect: (s: { zone?: number; conduit?: number }) => void;
    onMoveAsset: (asset: number, zone: number) => void;
    onSaveLayout: (boxes: Record<number, Layout>) => void;
}) {
    const { t } = useTranslation();
    const svgRef = useRef<SVGSVGElement>(null);
    const [boxes, setBoxes] = useState<Record<number, Layout>>(() => diagramBoxes(diagram));
    const [drag, setDrag] = useState<Drag | null>(null);
    const [zoom, setZoom] = useState(1);
    const sig = diagram.zones.map((z) => `${z.id}:${z.layout ? `${z.layout.x},${z.layout.y},${z.layout.w},${z.layout.h}` : '-'}`).join('|')
        + `#${diagram.zones.map((z) => assetsOf(diagram.assets, z.id).length).join(',')}`;
    const [boxSig, setBoxSig] = useState(sig);
    if (boxSig !== sig) {
        // The diagram changed on the server (another layout, a zone more): its boxes again.
        setBoxSig(sig);
        setBoxes(diagramBoxes(diagram));
    }
    const ext = useMemo(() => extent(Object.values(boxes)), [boxes]);
    const zoneName = (id: number) => diagram.zones.find((z) => z.id === id)?.name ?? '';
    const unzoned = assetsOf(diagram.assets, null);

    const toSvg = (e: { clientX: number; clientY: number }) => {
        const svg = svgRef.current;
        const m = svg?.getScreenCTM();
        if (!svg || !m) return { x: 0, y: 0 };
        const p = new DOMPoint(e.clientX, e.clientY).matrixTransform(m.inverse());
        return { x: p.x, y: p.y };
    };
    const onPointerMove = (e: React.PointerEvent) => {
        if (!drag) return;
        const p = toSvg(e);
        if (drag.kind === 'asset') setDrag({ ...drag, x: p.x, y: p.y });
        else if (drag.kind === 'move') setBoxes((b) => ({ ...b, [drag.id]: { ...b[drag.id], x: Math.round(p.x - drag.dx), y: Math.round(p.y - drag.dy) } }));
        else setBoxes((b) => ({ ...b, [drag.id]: { ...b[drag.id], w: Math.max(180, Math.round(p.x - b[drag.id].x)), h: Math.max(90, Math.round(p.y - b[drag.id].y)) } }));
    };
    const onPointerUp = (e: React.PointerEvent) => {
        if (!drag) return;
        if (drag.kind === 'asset') {
            const p = toSvg(e);
            const z = zoneAt(boxes, p.x, p.y);
            if (z !== drag.from) onMoveAsset(drag.id, z ?? 0);
        } else onSaveLayout(boxes);
        setDrag(null);
    };
    const auto = () => {
        const order = connectedOrder(diagram.zones, diagram.conduits);
        const next = autoLayout(order.map((z) => ({ id: z.id, assets: assetsOf(diagram.assets, z.id).length })));
        setBoxes(next);
        onSaveLayout(next);
    };
    const exportSvg = () => {
        if (svgRef.current) download(new Blob([svgDocument(svgRef.current)], { type: 'image/svg+xml' }), 'zones-conduits.svg');
    };
    const exportPng = async () => {
        if (!svgRef.current) return;
        const bg = getComputedStyle(svgRef.current).backgroundColor || '#ffffff';
        download(await svgToPng(svgDocument(svgRef.current), ext.w, ext.h, bg), 'zones-conduits.png');
    };

    const chip = (a: DiagramAsset, x: number, y: number, ghost = false) => (
        <g key={`${a.id}${ghost ? 'g' : ''}`} transform={`translate(${x},${y})`} className={cn(writer && !ghost && 'cursor-grab', ghost && 'pointer-events-none opacity-70')}
            onPointerDown={writer && !ghost ? (e) => {
                e.stopPropagation();
                (e.target as Element).setPointerCapture?.(e.pointerId);
                const p = toSvg(e);
                setDrag({ kind: 'asset', id: a.id, from: a.zone_id, x: p.x, y: p.y });
            } : undefined}>
            <title>{`${a.name}${a.ip ? ` · ${a.ip}` : ''}${a.vulnerabilities ? ` · ${t('ota.diagram.vulns', { count: a.vulnerabilities })}` : ''}`}</title>
            <rect width={CHIP_W} height={CHIP_H} rx={5} className={cn('fill-background stroke-border', a.kev && TONE_RISK)} strokeWidth={1} />
            <text x={8} y={17} className="fill-foreground" fontSize={11}>{a.name.length > 18 ? `${a.name.slice(0, 17)}…` : a.name}</text>
            <text x={CHIP_W - 6} y={17} textAnchor="end" fontSize={9} className="fill-muted-foreground">{t(`ota.role_short.${a.role}`, { defaultValue: '' })}</text>
            {a.vulnerabilities > 0 && <circle cx={CHIP_W - 2} cy={2} r={5} className="fill-red-600 dark:fill-red-400" />}
        </g>
    );

    return (
        <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
                {writer && <Button size="sm" variant="outline" onClick={auto}><LayoutGrid className="mr-1 size-4" aria-hidden />{t('ota.diagram.auto')}</Button>}
                <Button size="sm" variant="outline" onClick={exportSvg}><Download className="mr-1 size-4" aria-hidden />SVG</Button>
                <Button size="sm" variant="outline" onClick={() => void exportPng()}><Download className="mr-1 size-4" aria-hidden />PNG</Button>
                <div className="ml-auto flex items-center gap-1">
                    <Button size="icon" variant="ghost" aria-label={t('ota.diagram.zoom_out')} onClick={() => setZoom((z) => Math.max(0.4, z - 0.2))}><Minus className="size-4" /></Button>
                    <span className="w-12 text-center text-xs tabular-nums">{Math.round(zoom * 100)} %</span>
                    <Button size="icon" variant="ghost" aria-label={t('ota.diagram.zoom_in')} onClick={() => setZoom((z) => Math.min(2, z + 0.2))}><Plus className="size-4" /></Button>
                </div>
            </div>
            <div className="flex gap-3">
                <div className="min-w-0 flex-1 overflow-auto rounded-md border bg-muted/20" style={{ maxHeight: '70vh' }}
                    onDragOver={(e) => { if (writer) e.preventDefault(); }}
                    onDrop={(e) => {
                        const id = Number(e.dataTransfer.getData('text/ot-asset'));
                        const p = toSvg(e);
                        const z = zoneAt(boxes, p.x, p.y);
                        if (id && z) onMoveAsset(id, z);
                    }}>
                    <svg ref={svgRef} role="img" aria-label={t('ota.diagram.aria')} viewBox={`${ext.x} ${ext.y} ${ext.w} ${ext.h}`}
                        width={ext.w * zoom} height={ext.h * zoom} className="block bg-background font-sans" style={{ touchAction: 'none' }}
                        onPointerMove={onPointerMove} onPointerUp={onPointerUp} onPointerLeave={() => drag?.kind === 'asset' && setDrag(null)}
                        onClick={() => onSelect({})}>
                        <defs>
                            <marker id="ota-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                                <path d="M0,0 L10,5 L0,10 z" className="fill-muted-foreground" />
                            </marker>
                            <marker id="ota-arrow-red" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                                <path d="M0,0 L10,5 L0,10 z" className="fill-red-600 dark:fill-red-400" />
                            </marker>
                        </defs>
                        {diagram.zones.map((z) => {
                            const b = boxes[z.id];
                            if (!b) return null;
                            const list = assetsOf(diagram.assets, z.id);
                            const cap = chipCapacity(b);
                            const risky = z.findings > 0;
                            const sel = selected.zone === z.id;
                            return (
                                <g key={z.id} onClick={(e) => { e.stopPropagation(); onSelect({ zone: z.id }); }}>
                                    <rect x={b.x} y={b.y} width={b.w} height={b.h} rx={8} strokeWidth={sel ? 2.5 : 1.5}
                                        className={cn('fill-card', risky ? TONE_RISK : sel ? 'stroke-primary' : 'stroke-border')} />
                                    <rect x={b.x} y={b.y} width={b.w} height={36} rx={8} className={cn('fill-muted', writer && 'cursor-move')}
                                        onPointerDown={writer ? (e) => {
                                            e.stopPropagation();
                                            (e.target as Element).setPointerCapture?.(e.pointerId);
                                            const p = toSvg(e);
                                            setDrag({ kind: 'move', id: z.id, dx: p.x - b.x, dy: p.y - b.y });
                                        } : undefined} />
                                    <text x={b.x + 10} y={b.y + 16} fontSize={13} fontWeight={600} className="pointer-events-none fill-foreground">{z.name}</text>
                                    <text x={b.x + 10} y={b.y + 30} fontSize={10} className="pointer-events-none fill-muted-foreground">
                                        {`SL-T ${z.sl_target} · ${t('ota.diagram.assets', { count: list.length })}${z.findings ? ` · ${t('ota.diagram.findings', { count: z.findings })}` : ''}`}
                                    </text>
                                    {list.slice(0, Math.max(cap - (list.length > cap ? 1 : 0), 0)).map((a, i) => {
                                        const p = chipPosition(b, i);
                                        if (drag?.kind === 'asset' && drag.id === a.id) return null;
                                        return chip(a, b.x + p.x, b.y + p.y);
                                    })}
                                    {list.length > cap && cap > 0 && (() => {
                                        const p = chipPosition(b, cap - 1);
                                        return <text x={b.x + p.x + 6} y={b.y + p.y + 17} fontSize={11} className="fill-muted-foreground">{t('ota.diagram.more', { count: list.length - cap + 1 })}</text>;
                                    })()}
                                    {writer && <rect x={b.x + b.w - 12} y={b.y + b.h - 12} width={10} height={10} className="cursor-nwse-resize fill-border"
                                        onPointerDown={(e) => { e.stopPropagation(); (e.target as Element).setPointerCapture?.(e.pointerId); setDrag({ kind: 'resize', id: z.id }); }} />}
                                </g>
                            );
                        })}
                        {diagram.conduits.map((c) => {
                            const a = boxes[c.zone_a];
                            const b = boxes[c.zone_b];
                            if (!a || !b) return null;
                            const l = link(a, b);
                            const risky = c.findings > 0;
                            const sel = selected.conduit === c.id;
                            const label = c.name || rulesText(c.rules, t('ota.any'));
                            return (
                                <g key={`c${c.id}`} className="cursor-pointer" onClick={(e) => { e.stopPropagation(); onSelect({ conduit: c.id }); }}>
                                    <title>{`${c.zone_a_name} – ${c.zone_b_name}: ${rulesText(c.rules, t('ota.any'))}`}</title>
                                    <line {...l} strokeWidth={12} className="stroke-transparent" />
                                    <line {...l} strokeWidth={sel ? 3.5 : 2.5} className={risky ? TONE_RISK : 'stroke-muted-foreground'}
                                        markerEnd={c.direction !== 'b_to_a' ? `url(#${risky ? 'ota-arrow-red' : 'ota-arrow'})` : undefined}
                                        markerStart={c.direction !== 'a_to_b' ? `url(#${risky ? 'ota-arrow-red' : 'ota-arrow'})` : undefined} />
                                    <rect x={(l.x1 + l.x2) / 2 - Math.min(label.length * 3.4 + 8, 110)} y={(l.y1 + l.y2) / 2 - 10} rx={4}
                                        width={Math.min(label.length * 6.8 + 16, 220)} height={20} className="fill-background stroke-border" />
                                    <text x={(l.x1 + l.x2) / 2} y={(l.y1 + l.y2) / 2 + 4} textAnchor="middle" fontSize={10} className={risky ? 'fill-red-700 dark:fill-red-300' : 'fill-foreground'}>
                                        {label.length > 30 ? `${label.slice(0, 29)}…` : label}
                                    </text>
                                </g>
                            );
                        })}
                        {diagram.findings.filter((f) => (f.kinds.no_conduit ?? 0) > 0).map((f) => {
                            const a = boxes[f.src_zone_id];
                            const b = boxes[f.dst_zone_id];
                            if (!a || !b) return null;
                            const l = link(a, b);
                            return (
                                <g key={`f${f.src_zone_id}-${f.dst_zone_id}`}>
                                    <title>{t('ota.diagram.no_conduit', { from: zoneName(f.src_zone_id), to: zoneName(f.dst_zone_id), services: f.services.join(', ') })}</title>
                                    <line {...l} strokeWidth={2} strokeDasharray="6 4" className={TONE_RISK} markerEnd="url(#ota-arrow-red)" />
                                    <text x={(l.x1 + l.x2) / 2} y={(l.y1 + l.y2) / 2 - 6} textAnchor="middle" fontSize={10} className="fill-red-700 dark:fill-red-300">
                                        {t('ota.diagram.no_conduit_short', { count: f.kinds.no_conduit })}
                                    </text>
                                </g>
                            );
                        })}
                        {drag?.kind === 'asset' && (() => {
                            const a = diagram.assets.find((x) => x.id === drag.id);
                            return a ? chip(a, drag.x - CHIP_W / 2, drag.y - CHIP_H / 2, true) : null;
                        })()}
                    </svg>
                </div>
                <aside className="hidden w-56 shrink-0 md:block" aria-label={t('ota.diagram.tray')}>
                    <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{t('ota.diagram.tray')}</h3>
                    <p className="mb-2 text-xs text-muted-foreground">{writer ? t('ota.diagram.tray_help') : t('ota.diagram.tray_help_ro')}</p>
                    <ul className="max-h-[60vh] space-y-1 overflow-y-auto">
                        {unzoned.map((a) => (
                            <li key={a.id} draggable={writer} onDragStart={(e) => e.dataTransfer.setData('text/ot-asset', String(a.id))}
                                className={cn('rounded border bg-background px-2 py-1 text-xs', writer && 'cursor-grab')} title={a.ip}>
                                {a.name}<span className="ml-1 text-muted-foreground">{t(`ota.role_short.${a.role}`, { defaultValue: '' })}</span>
                            </li>
                        ))}
                        {unzoned.length === 0 && <li className="text-xs text-muted-foreground">{t('ota.diagram.tray_empty')}</li>}
                    </ul>
                </aside>
            </div>
            <p className="text-xs text-muted-foreground">{t('ota.diagram.legend')}</p>
        </div>
    );
}
