import { useMemo, useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { synopticsApi, type SynopticWidget } from '@/api/synoptics';
import { tagsApi } from '@/api/tags';
import { SynopticWidgetView, type LiveValue } from './SynopticWidget';
import { useRealtime } from '@/hooks/useRealtime';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { cn } from '@/lib/utils';
import { plantScreen } from './plantColors';
import { currentWidget } from './widgetCatalog';

// Every tag id a canvas reads: main tags, secondary bindings, html props.
export function synopticTagIds(layout: SynopticWidget[] | undefined): Set<number> {
    const ids = new Set<number>();
    for (const w of layout ?? []) {
        if (w.tagId != null) ids.add(w.tagId);
        const cfg = w.config;
        if (!cfg) continue;
        for (const key of ['tagSecondary', 'tagFlow', 'tagPosition', 'tagBinding'] as const) {
            const v = cfg[key];
            if (typeof v === 'number') ids.add(v);
        }
        if (w.type === 'html' && Array.isArray(cfg.bindings)) {
            for (const b of cfg.bindings as Array<{ tagId?: unknown }>) {
                if (typeof b?.tagId === 'number') ids.add(b.tagId);
            }
        }
    }
    return ids;
}

// One pinned synoptic, live, scaled to fit. Click opens it big.
export default function PinnedSynopticCard({
    synopticId,
    height = 220,
    maxWidth,
    onOpen,
    showTitle = true,
    fitContent = false,
}: {
    synopticId: number;
    height?: number;
    maxWidth?: number;
    onOpen?: () => void;
    showTitle?: boolean;
    // fitContent: shrink the frame to the scaled canvas instead of keeping
    // the full height (avoids a big empty band under wide/short mimics).
    fitContent?: boolean;
}) {
    const { selectedOrgId } = useNavigationStore();
    const { data: synoptic } = useQuery({
        queryKey: ['synoptic', synopticId],
        queryFn: () => synopticsApi.get(synopticId),
        staleTime: 60_000,
    });

    const tagIds = useMemo(() => synopticTagIds(synoptic?.layout), [synoptic]);
    const { values: liveValues } = useRealtime(
        selectedOrgId ?? undefined,
        tagIds.size > 0 ? tagIds : undefined,
    );

    // Initial snapshot: the socket only pushes new samples, so without this
    // a pinned card showed no value until the next transmission. Last-known
    // values fill in immediately; live updates override afterwards.
    const [shadows, setShadows] = useState<Map<number, LiveValue>>(new Map());
    useEffect(() => {
        if (tagIds.size === 0) return;
        let ignore = false;
        tagsApi.getShadowBatch().then(list => {
            if (ignore) return;
            const m = new Map<number, LiveValue>();
            for (const s of list) {
                m.set(s.tag_id, { value: s.value, quality: s.quality, timestamp: s.ts });
            }
            setShadows(m);
        }).catch(() => { /* live only */ });
        return () => { ignore = true; };
    }, [synopticId, tagIds]);

    const liveMap = useMemo(() => {
        const m = new Map<number, LiveValue>();
        for (const [id, v] of shadows) m.set(id, v);
        for (const [id, v] of liveValues) {
            m.set(id, { value: v.value, quality: v.quality, timestamp: v.timestamp });
        }
        // Bound but silent: BAD-quality null, so widgets show no value, never a
        // stale number that looks live.
        for (const id of tagIds) {
            if (!m.has(id)) m.set(id, { value: null, quality: 2 });
        }
        return m;
    }, [liveValues, shadows, tagIds]);

    if (!synoptic) return null;
    const scale = Math.min(
        height / synoptic.canvas_h,
        maxWidth ? maxWidth / synoptic.canvas_w : 3,
        3,
    );
    const w = synoptic.canvas_w * scale;
    const h = fitContent ? Math.min(height, synoptic.canvas_h * scale) : height;

    const liveOf = (tagId?: number | null): LiveValue | undefined =>
        tagId == null ? undefined : liveMap.get(tagId);

    return (
        <div
            className={onOpen ? 'cursor-pointer group' : undefined}
            onClick={onOpen}
            style={{ width: w }}
        >
            {showTitle && (
                <div className="flex items-center justify-between mb-1 gap-2">
                    <span className="text-xs font-semibold truncate">{synoptic.name}</span>
                </div>
            )}
            <div
                className={cn('relative overflow-hidden rounded-md border transition-colors group-hover:border-primary/60', plantScreen(synoptic.background_color))}
                style={{ width: w, height: h, background: synoptic.background_color }}
            >
                <div style={{
                    width: synoptic.canvas_w, height: synoptic.canvas_h,
                    transform: `scale(${scale})`, transformOrigin: 'top left',
                    pointerEvents: 'none',
                }}>
                    {(synoptic.layout || []).map(currentWidget).map(wdg => (
                        <div key={wdg.id} className="absolute" style={{
                            left: wdg.x, top: wdg.y, width: wdg.w, height: wdg.h,
                            transform: wdg.rotation ? `rotate(${wdg.rotation}deg)` : undefined,
                        }}>
                            <SynopticWidgetView widget={wdg} live={liveOf(wdg.tagId)} liveMap={liveMap} preview={false}
                                liveSecondary={liveOf(wdg.config?.tagSecondary ?? wdg.config?.tagFlow ?? wdg.config?.tagPosition ?? wdg.config?.tagBinding)} />
                        </div>
                    ))}
                </div>
            </div>
        </div>
    );
}
