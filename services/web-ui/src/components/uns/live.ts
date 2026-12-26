import { createContext, useContext, useEffect, useMemo } from 'react';
import i18n from '@/i18n';
import { useQuery } from '@tanstack/react-query';
import { unsApi, type UNSNode } from '@/api/uns';

export type Live = ReadonlyMap<number, { value: unknown; timestamp: number; quality: number }>;

/** The tag ids of the measures on screen, for the WebSocket's filter. */
export const VisibleTags = createContext<(ids: number[]) => () => void>(() => () => undefined);
export const LiveValues = createContext<Live>(new Map());

/** One level of the tree: the children of `path`, "" for the root. */
export function useUnsLevel(orgId: number | undefined, path: string) {
    return useQuery({ queryKey: ['uns-tree', orgId, path], queryFn: () => unsApi.tree(path), enabled: !!orgId });
}

/** Asks for the live values of these measures while the caller is on screen. */
export function useRegisterMeasures(nodes: UNSNode[] | undefined) {
    const register = useContext(VisibleTags);
    const ids = useMemo(() => (nodes ?? []).filter((n) => n.kind === 'measure' && n.tag_id).map((n) => n.tag_id as number), [nodes]);
    const key = ids.join(',');
    useEffect(() => (ids.length > 0 ? register(ids) : undefined),
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [key, register]);
}

/** The last value of a measure: the live one, or the one read with the tree. */
export function useMeasureValue(node: UNSNode | undefined) {
    const v = useContext(LiveValues).get(node?.tag_id ?? -1);
    return v ? { value: v.value, quality: v.quality, ts: v.timestamp } : { value: node?.value, quality: node?.quality, ts: node?.ts };
}

export function formatUnsValue(v: unknown): string {
    if (v === undefined || v === null) return '–';
    if (typeof v === 'number') return v.toLocaleString(i18n.language, { maximumFractionDigits: 3 });
    return String(v);
}

/** A name as the namespace writes it in a topic: "Energia HVAC uffici" is energia-hvac-uffici. */
export const asSegment = (name: string): string =>
    name.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
