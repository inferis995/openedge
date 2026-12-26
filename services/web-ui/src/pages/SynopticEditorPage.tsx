import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useParams, useNavigate } from 'react-router-dom';
import {
    ArrowLeft, Save, Trash2, Loader2, Pencil, Monitor, Check, AlertTriangle, Copy,
    Lock, Unlock, AlignLeft, AlignCenterHorizontal, AlignRight,
    AlignStartVertical, AlignCenterVertical, AlignEndVertical,
    AlignHorizontalDistributeCenter, AlignVerticalDistributeCenter,
    Maximize2, LayoutTemplate, List as ListIcon, Upload, X, Pin, PinOff,
} from 'lucide-react';
import { synopticsApi, Synoptic, SynopticWidget } from '@/api/synoptics';
import { tagsApi } from '@/api/tags';
import { alarmsApi } from '@/api/alarms';
import { TagWithHierarchy } from '@/types/trend';
import { sanitizeImportedHtml, extractProps, valueLabel, type HtmlBinding, type HtmlCommand, type HtmlCommandResult, type HtmlRequest } from '@/components/synoptics/HtmlWidget';
import { makeHtmlRequestHandler } from '@/components/synoptics/htmlRequests';
import { alarmWorkflowApi, isAlarmEvent } from '@/api/alarmWorkflow';
import { historyApi } from '@/api/history';
import { confirmAction } from '@/lib/confirm';
import { useRealtime } from '@/hooks/useRealtime';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { usePinnedSynoptics } from '@/hooks/usePinnedSynoptics';
import { useAuthStore } from '@/stores/useAuthStore';
import { PageSkeleton } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
    Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import { cn } from '@/lib/utils';
import { SynopticWidgetView, LiveValue } from '@/components/synoptics/SynopticWidget';
import { WIDGET_CATALOG } from '@/components/synoptics/widgetCatalog';
import { useTranslation } from 'react-i18next';
import i18n from '@/i18n';

// Symbols that show a running/stopped state, like the pump and the motor.
const BINARY_SYMBOLS: string[] = ['fan', 'conveyor', 'mixer', 'compressor', 'heater', 'lighting'];

// Numbers separated by commas. It keeps the text as typed: a comma just typed
// is not a value yet. Nothing typed gives undefined, the symbol's own default.
function NumberListInput({ value, placeholder, onChange }: { value: unknown; placeholder: string; onChange: (values?: number[]) => void }) {
    const [text, setText] = useState(Array.isArray(value) ? value.join(', ') : '');
    return (
        <Input className="h-10 sm:h-8 text-xs" value={text} placeholder={placeholder} onChange={e => {
            setText(e.target.value);
            const values = e.target.value.split(/[\s,;]+/).filter(Boolean).map(Number).filter(Number.isFinite);
            onChange(values.length ? values : undefined);
        }} />
    );
}

// Tag picker for the properties panel: a filter box plus a native select.
// The previous Popover+Command combobox often swallowed taps on touch
// screens (the popover closed without selecting), so tags could not be
// picked from a phone. A native select works with mouse, touch and keyboard.
function TagCombobox({
    tags,
    value,
    onChange,
    areaId,
    extraOptions,
}: {
    tags: TagWithHierarchy[];
    value: string;
    onChange: (val: string) => void;
    areaId?: number | null;
    extraOptions?: Array<{ value: string; label: string }>;
}) {
    const { t: tr } = useTranslation();
    const [filter, setFilter] = useState('');
    const labelOf = (t: TagWithHierarchy) =>
        (t.alias || t.code) + (t.scaling_enabled && t.eu_unit ? ` [${t.eu_unit}]` : '');
    const hit = (t: TagWithHierarchy, f: string) =>
        `${t.alias || ''} ${t.code || ''} ${t.gateway_name || ''} ${t.area_name || ''} #${t.id}`.toLowerCase().includes(f);

    // Tags of this synoptic's area first, then the rest — with 198 tags a
    // flat list is unusable. While filtering, one flat result list instead.
    const groups = useMemo(() => {
        const f = filter.trim().toLowerCase();
        const pool = f ? tags.filter(t => hit(t, f)) : tags;
        if (f || areaId == null) return [{ label: null as string | null, items: pool }];
        const mine = pool.filter(t => t.area_id === areaId);
        const rest = pool.filter(t => t.area_id !== areaId);
        const areaName = mine[0]?.area_name || '';
        return [
            { label: areaName ? `⬤ ${areaName}` : null, items: mine },
            { label: tr('synopticEditor.other_tags'), items: rest },
        ].filter(g => g.items.length > 0);
    }, [tags, filter, areaId, tr]);
    const total = groups.reduce((n, g) => n + g.items.length, 0);

    return (
        <div className="grid gap-1">
            <Input
                placeholder={tr('synopticEditor.search_tag')}
                className="h-10 sm:h-8 text-xs"
                value={filter}
                onChange={e => setFilter(e.target.value)}
            />
            <select
                className="h-10 sm:h-8 text-xs w-full rounded-md border border-input bg-background px-2 font-normal"
                value={value}
                onChange={e => onChange(e.target.value)}
            >
                <option value="none">{tr('synopticEditor.no_tag')}</option>
                {(extraOptions ?? []).map(o => (
                    <option key={o.value} value={o.value}>{o.label}</option>
                ))}
                {groups.map((g, gi) => g.label ? (
                    <optgroup key={gi} label={g.label}>
                        {g.items.map(t => (
                            <option key={t.id} value={String(t.id)}>{labelOf(t)}</option>
                        ))}
                    </optgroup>
                ) : (
                    g.items.map(t => (
                        <option key={t.id} value={String(t.id)}>{labelOf(t)}</option>
                    ))
                ))}
            </select>
            {filter.trim() !== '' && total === 0 && (
                <span className="text-xs text-muted-foreground">{tr('synopticEditor.no_tag_found')}</span>
            )}
        </div>
    );
}

const uid = () => Math.random().toString(36).slice(2, 10);
const SNAP = 8; // grid snap size in canvas-pixels

const snap = (v: number) => Math.round(v / SNAP) * SNAP;

interface DragState {
    startX: number;
    startY: number;
    origPositions: Map<string, { x: number; y: number }>;
}

interface ResizeState {
    handleId: string;
    startX: number;
    startY: number;
    origX: number;
    origY: number;
    origW: number;
    origH: number;
    widgetId: string;
}

const RESIZE_HANDLES: { id: string; xF: number; yF: number; cursor: string }[] = [
    { id: 'nw', xF: 0,   yF: 0,   cursor: 'nw-resize' },
    { id: 'n',  xF: 0.5, yF: 0,   cursor: 'n-resize'  },
    { id: 'ne', xF: 1,   yF: 0,   cursor: 'ne-resize' },
    { id: 'e',  xF: 1,   yF: 0.5, cursor: 'e-resize'  },
    { id: 'se', xF: 1,   yF: 1,   cursor: 'se-resize' },
    { id: 's',  xF: 0.5, yF: 1,   cursor: 's-resize'  },
    { id: 'sw', xF: 0,   yF: 1,   cursor: 'sw-resize' },
    { id: 'w',  xF: 0,   yF: 0.5, cursor: 'w-resize'  },
];

// A number typed in a field, or `fallback` while it is empty or not a number.
// `parseFloat(x) || d` turned a typed 0 into the default (a range could never
// end at 0, an onValue of 0 meant 'everything is on').
const numOr = (raw: string, fallback: number): number => {
    const n = parseFloat(raw);
    return Number.isFinite(n) ? n : fallback;
};
// The canvas bounds the API enforces.
const clampCanvas = (raw: string, current: number): number => Math.min(10000, Math.max(100, Math.round(numOr(raw, current))));

const SynopticEditorPage = ({ mode }: { mode: 'view' | 'edit' }) => {
    const { t: tr } = useTranslation();
    const { id } = useParams<{ id: string }>();
    const navigate = useNavigate();
    const { isAdmin } = useAuthStore();
    const { selectedOrgId } = useNavigationStore();
    const [synoptic, setSynoptic] = useState<Synoptic | null>(null);
    const [widgets, setWidgets] = useState<SynopticWidget[]>([]);
    const [tags, setTags] = useState<TagWithHierarchy[]>([]);
    const [synopticList, setSynopticList] = useState<Array<{id: number; name: string}>>([]);
    const { isPinned: isPinnedFn, toggle: togglePinFn } = usePinnedSynoptics();
    const isPinned = synoptic ? isPinnedFn(synoptic.id) : false;
    const togglePin = (id: number) => togglePinFn(id);
    const [selectedIds, setSelectedIds] = useState<string[]>([]);
    const [isLoading, setIsLoading] = useState(true);
    const [isSaving, setIsSaving] = useState(false);
    const [saveStatus, setSaveStatus] = useState<'idle' | 'ok' | 'error'>('idle');
    // Held separately from saveStatus: a conflict must stay on screen until the
    // user acts on it, while the ok/error toasts auto-dismiss.
    const [conflictMsg, setConflictMsg] = useState<string | null>(null);
    // One "saved" notice at a time: the timer of an earlier save hid the
    // notice of the next one.
    const saveTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    const [loadError, setLoadError] = useState<string | null>(null);
    // On a phone a 1280px canvas fits at about 0.27x, which means a 14px
    // readout renders at four pixels. It is on screen and it is unreadable, so
    // the viewer offers the same data as a list — which is what somebody
    // checking a plant from their phone actually needs. The diagram is one tap
    // away, and pinch-zoom still works there.
    const [mobileList, setMobileList] = useState(false);
    const [scale, setScale] = useState(1);
    const scaleRef = useRef(scale);

    const isEdit = mode === 'edit';
    const canvasWrapRef = useRef<HTMLDivElement>(null);
    const dragRef = useRef<DragState | null>(null);
    const resizeRef = useRef<ResizeState | null>(null);

    // Keep scaleRef in sync so pinch-zoom closure can read the current value
    useEffect(() => { scaleRef.current = scale; }, [scale]);

    // Undo/Redo history
    const historyRef = useRef<SynopticWidget[][]>([]);
    const historyIdxRef = useRef<number>(-1);

    const pushHistory = useCallback((state: SynopticWidget[]) => {
        historyRef.current = historyRef.current.slice(0, historyIdxRef.current + 1);
        historyRef.current.push(JSON.parse(JSON.stringify(state)));
        if (historyRef.current.length > 50) historyRef.current.shift();
        else historyIdxRef.current++;
    }, []);
    // Set while undo/redo applies a snapshot, so applying it is not recorded.
    const replayingRef = useRef(false);

    // single selected widget (null when 0 or 2+ selected)
    const selected = useMemo(
        () => selectedIds.length === 1 ? (widgets.find(w => w.id === selectedIds[0]) ?? null) : null,
        [widgets, selectedIds],
    );

    // Undo history, taken from the drawing itself.
    //
    // Each editing action used to record its own step, and half of them did
    // not: a label typed, a size entered, an arrow-key nudge were never
    // recorded (Ctrl+Z after typing a label removed the whole widget), while a
    // plain click recorded a step and so wiped the redo stack. Now a step is
    // taken whenever the drawing has changed and stayed still for a moment —
    // one step per gesture or per burst of typing — and never mid-drag.
    useEffect(() => {
        if (!isEdit) return;
        if (replayingRef.current) { replayingRef.current = false; return; }
        const timer = setTimeout(() => {
            if (dragRef.current || resizeRef.current) return;
            const head = historyRef.current[historyIdxRef.current];
            if (head && JSON.stringify(head) === JSON.stringify(widgets)) return;
            pushHistory(widgets);
        }, 350);
        return () => clearTimeout(timer);
    }, [widgets, isEdit, pushHistory]);

    // Unsaved changes. Leaving the editor — the back arrow, the menu, a
    // refresh, closing the tab — dropped them without a word.
    const [savedJson, setSavedJson] = useState('[]');
    const dirty = useMemo(() => isEdit && JSON.stringify(widgets) !== savedJson, [widgets, isEdit, savedJson]);
    const confirmLeave = useCallback(
        () => !dirty || window.confirm(tr('synopticEditor.unsaved_confirm')),
        [dirty, tr],
    );
    useEffect(() => {
        if (!dirty) return;
        const onBeforeUnload = (e: BeforeUnloadEvent) => { e.preventDefault(); e.returnValue = ''; };
        // Links elsewhere in the app (sidebar, breadcrumb): asked before the
        // router acts, in the capture phase.
        const onClick = (e: MouseEvent) => {
            const a = (e.target as HTMLElement | null)?.closest?.('a[href]') as HTMLAnchorElement | null;
            if (!a || a.target === '_blank' || e.defaultPrevented) return;
            if (!window.confirm(tr('synopticEditor.unsaved_confirm'))) { e.preventDefault(); e.stopPropagation(); }
        };
        window.addEventListener('beforeunload', onBeforeUnload);
        window.addEventListener('click', onClick, true);
        return () => {
            window.removeEventListener('beforeunload', onBeforeUnload);
            window.removeEventListener('click', onClick, true);
        };
    }, [dirty, tr]);

    const canvasTagIds = useMemo(() => {
        const ids = new Set<number>();
        for (const w of widgets) {
            if (w.tagId != null) ids.add(w.tagId);
            const cfg = w.config;
            if (!cfg) continue;
            for (const key of ['tagSecondary', 'tagFlow', 'tagPosition', 'tagBinding'] as const) {
                const v = cfg[key];
                if (typeof v === 'number') ids.add(v);
            }
            // html widgets bind several tags through custom properties.
            if (w.type === 'html' && Array.isArray(cfg.bindings)) {
                for (const b of cfg.bindings as Array<{ tagId?: unknown }>) {
                    if (typeof b?.tagId === 'number') ids.add(b.tagId);
                }
            }
        }
        return ids;
    }, [widgets]);

    // Only the viewer shows live values; the editor draws previews. A page
    // with no bound tag subscribes to nothing (an empty set means "every
    // tag" to the hook, which re-rendered the page on each one).
    // An alarm transition of a tag on this page (raised, acknowledged here or
    // on the Alarms page, cleared, shelved) reloads the alarms at once rather
    // than at the next 30 s poll, and tells html pages (cwidget.on('alarms')).
    const [alarmRevision, setAlarmRevision] = useState(0);
    const alarmReloadTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    const bumpAlarms = useCallback(() => {
        if (alarmReloadTimer.current) return;
        alarmReloadTimer.current = setTimeout(() => {
            alarmReloadTimer.current = undefined;
            setAlarmRevision(r => r + 1);
        }, 300);
    }, []);
    useEffect(() => () => { if (alarmReloadTimer.current) clearTimeout(alarmReloadTimer.current); }, []);
    const canvasTagIdsRef = useRef(canvasTagIds);
    useEffect(() => { canvasTagIdsRef.current = canvasTagIds; });
    const onRealtimeEvent = useCallback((ev: { kind: string }) => {
        if (isAlarmEvent(ev) && canvasTagIdsRef.current.has(ev.tag_id)) bumpAlarms();
    }, [bumpAlarms]);

    const { values: liveValues, connected: wsConnected } = useRealtime(
        !isEdit && canvasTagIds.size > 0 ? (selectedOrgId ?? undefined) : undefined, canvasTagIds, undefined, onRealtimeEvent);

    // Initial values for the viewer: the socket only pushes new samples, so a
    // widget bound to a tag with no live update yet showed "—" even when the
    // server holds a last-known value. One batch call fills them in; live
    // updates override afterwards.
    const [shadowValues, setShadowValues] = useState<Map<number, LiveValue>>(new Map());
    useEffect(() => {
        if (isEdit || canvasTagIds.size === 0) return;
        let ignore = false;
        tagsApi.getShadowBatch().then(shadows => {
            if (ignore) return;
            const m = new Map<number, LiveValue>();
            shadows.forEach(s => { m.set(s.tag_id, { value: s.value, quality: s.quality, timestamp: s.ts }); });
            setShadowValues(m);
        }).catch(() => { /* old server without org-wide batch: live only */ });
        return () => { ignore = true; };
    }, [isEdit, id, canvasTagIds.size]);

    // Fetch active alarms for tags on this canvas (view mode only)
    const [activeAlarmTagIds, setAlarmTagIds] = useState<Set<number>>(new Set());
    // ACTIVE or ACKNOWLEDGED by tag, for html pages (an active alarm wins).
    const [alarmStatesRaw, setAlarmStates] = useState<Map<number, string>>(new Map());
    const alarmStates = useMemo(() => (mode === 'view' ? alarmStatesRaw : new Map<number, string>()), [mode, alarmStatesRaw]);
    // The editor shows no alarm styling: the set fetched by the viewer used to
    // stay when switching to the editor.
    const alarmTagIds = useMemo(() => (mode === 'view' ? activeAlarmTagIds : new Set<number>()), [mode, activeAlarmTagIds]);

    useEffect(() => {
        if (mode !== 'view' || canvasTagIds.size === 0) return;
        // Use the shared API client: it attaches the JWT via its interceptor.
        // This used to be a raw fetch reading localStorage['token'] — a key that
        // does not exist (the store persists under 'auth-storage'), so every
        // request went out unauthenticated, 401'd, and was swallowed. The result
        // was a mimic page where alarm borders and badges NEVER lit up: an active
        // alarm on the plant showed as a normal green screen to the operator.
        const fetchAlarms = async () => {
            try {
                const data = await alarmsApi.getActiveAlarms();
                const ids = new Set<number>();
                const states = new Map<number, string>();
                for (const a of data) {
                    if (a.tag_id == null) continue;
                    ids.add(a.tag_id);
                    if (states.get(a.tag_id) !== 'ACTIVE') states.set(a.tag_id, a.status);
                }
                setAlarmTagIds(ids);
                setAlarmStates(states);
            } catch (err) {
                // Surface the failure instead of hiding it — a silent catch here
                // is what let the broken auth go unnoticed.
                console.error('[synoptic] failed to load active alarms', err);
            }
        };
        void fetchAlarms();
        const interval = setInterval(() => void fetchAlarms(), 30_000);
        return () => clearInterval(interval);
    }, [mode, canvasTagIds, alarmRevision]);

    // Redirect non-admin users who land directly on the /edit URL to view mode.
    useEffect(() => {
        if (mode === 'edit' && !isAdmin() && id) {
            navigate(`/synoptics/${id}`, { replace: true });
        }
    // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [mode, id]);

    // Load synoptic + tags.
    //
    // The same component instance serves /synoptics/1 and /synoptics/2: a
    // button that jumps between pages does not remount it. State is reset per
    // page, and a response that arrives after the next page was asked for is
    // dropped — otherwise an error stuck across pages, and quick jumps could
    // show page 2 under the address of page 3.
    const [pageId, setPageId] = useState(id);
    if (pageId !== id) {
        setPageId(id);
        setIsLoading(true);
        setLoadError(null);
        setConflictMsg(null);
        setSelectedIds([]);
    }
    useEffect(() => {
        if (!id) return;
        let ignore = false;
        (async () => {
            try {
                const [s, tagList, synRes] = await Promise.all([
                    synopticsApi.get(Number(id)),
                    tagsApi.getAllWithHierarchy().catch(() => []),
                    synopticsApi.list().catch(() => ({ items: [] })),
                ]);
                if (ignore) return;
                setSynoptic(s);
                const initial = Array.isArray(s.layout) ? s.layout : [];
                setWidgets(initial);
                setSavedJson(JSON.stringify(initial));
                historyRef.current = [JSON.parse(JSON.stringify(initial))];
                historyIdxRef.current = 0;
                replayingRef.current = true;
                setTags(tagList);
                setSynopticList(synRes.items.map(x => ({ id: x.id, name: x.name })));
            } catch (e) {
                if (ignore) return;
                console.error('Failed to load synoptic', e);
                setLoadError(i18n.t('synopticEditor.load_error'));
            } finally {
                if (!ignore) setIsLoading(false);
            }
        })();
        return () => { ignore = true; };
    }, [id]);

    // Fit the canvas to the space there actually is — both directions.
    //
    // Fitting width alone is right on a desktop, where height is plentiful, and
    // wrong everywhere else: in landscape on a phone the width fits at a scale
    // the height cannot hold, so the diagram runs under the fold and you scroll
    // a fixed drawing. Fitting the box keeps the whole page visible at once,
    // which is the point of a mimic.
    //
    // The viewer may also grow past 1:1 when the screen is bigger than the
    // canvas — a 600px page on a desktop was rendered at a sixth of the
    // available area for no reason. The editor stays capped at 1:1, because
    // drawing is done in canvas coordinates and a magnified grid makes every
    // placement land somewhere other than where it looked.
    useEffect(() => {
        const recompute = () => {
            if (!canvasWrapRef.current || !synoptic) return;
            const box = canvasWrapRef.current;
            const availW = box.clientWidth - 4;
            // What is left of the viewport under the canvas's own top edge,
            // with room for the toolbar and page padding.
            const availH = Math.max(240, window.innerHeight - box.getBoundingClientRect().top - 24);
            const fit = Math.min(availW / synoptic.canvas_w, availH / synoptic.canvas_h);
            setScale(Math.min(isEdit ? 1 : 2.5, fit));
        };
        recompute();
        window.addEventListener('resize', recompute);
        window.addEventListener('orientationchange', recompute);
        return () => {
            window.removeEventListener('resize', recompute);
            window.removeEventListener('orientationchange', recompute);
        };
    }, [synoptic, isEdit, mobileList]);

    // Pinch-to-zoom for the viewer on mobile/tablet (view mode only).
    useEffect(() => {
        if (isEdit) return;
        const wrapper = canvasWrapRef.current;
        if (!wrapper) return;
        let startDist = 0;
        let startScale = 1;
        const onTouchStart = (e: TouchEvent) => {
            if (e.touches.length === 2) {
                startDist = Math.hypot(
                    e.touches[0].clientX - e.touches[1].clientX,
                    e.touches[0].clientY - e.touches[1].clientY,
                );
                startScale = scaleRef.current;
            }
        };
        const onTouchMove = (e: TouchEvent) => {
            if (e.touches.length !== 2 || startDist === 0) return;
            e.preventDefault();
            const dist = Math.hypot(
                e.touches[0].clientX - e.touches[1].clientX,
                e.touches[0].clientY - e.touches[1].clientY,
            );
            setScale(Math.max(0.15, Math.min(4, startScale * (dist / startDist))));
        };
        wrapper.addEventListener('touchstart', onTouchStart, { passive: true });
        wrapper.addEventListener('touchmove', onTouchMove, { passive: false });
        return () => {
            wrapper.removeEventListener('touchstart', onTouchStart);
            wrapper.removeEventListener('touchmove', onTouchMove);
        };
    }, [isEdit]);

    const tagValue = useCallback((tagId?: number | null): LiveValue | undefined => {
        if (tagId == null) return undefined; // unbound widget → always preview
        if (mode !== 'view') return undefined; // edit mode → preview
        const v = liveValues.get(tagId) ?? shadowValues.get(tagId);
        // Tag is bound but no data at all (never sent / edge offline) →
        // return BAD-quality null so widgets show "—" / grey / off state.
        if (!v) return { value: null, quality: 2 };
        // With the socket down the last values stay on screen; they are no
        // longer live, and showing them as good made a frozen page look fine.
        const quality = wsConnected ? v.quality : Math.max(v.quality, 1);
        return { value: v.value, quality, timestamp: v.timestamp };
    }, [liveValues, shadowValues, mode, wsConnected]);

    // Multi-tag live map for html widgets: every bound id resolved through
    // the same quality/frozen-socket rules as single-tag widgets.
    const liveMap = useMemo(() => {
        if (isEdit) return undefined;
        const m = new Map<number, LiveValue>();
        for (const id of canvasTagIds) {
            const v = tagValue(id);
            if (v) m.set(id, v);
        }
        return m;
    }, [isEdit, canvasTagIds, tagValue]);

    // Phone readings list: native widgets carry tagId, html widgets carry
    // their tags in config.bindings — both become rows here.
    const readingRows = useMemo(() => {
        const rows: Array<{ key: string; tagId: number; label: string; unit: string; dec: number }> = [];
        for (const w of widgets) {
            if (w.type === 'html') {
                const bindings = (w.config?.bindings as Array<{ prop: string; tagId: number | null }> | undefined) ?? [];
                for (const b of bindings) {
                    if (b.tagId == null) continue;
                    rows.push({
                        key: `${w.id}:${b.prop}`,
                        tagId: b.tagId,
                        label: w.label ? `${w.label} · ${b.prop}` : (tags.find(t => t.id === b.tagId)?.alias || `Tag ${b.tagId} · ${b.prop}`),
                        unit: '',
                        dec: 2,
                    });
                }
            } else if (w.tagId != null) {
                rows.push({
                    key: w.id,
                    tagId: w.tagId,
                    label: w.label || tags.find(t => t.id === w.tagId)?.alias || `Tag ${w.tagId}`,
                    unit: (w.config?.unit as string | undefined) ?? '',
                    dec: (w.config?.decimals as number | undefined) ?? 1,
                });
            }
        }
        return rows;
    }, [widgets, tags]);

    // onWrite: called by button and setpoint widgets in view mode. The value is
    // in engineering units, as the widget shows it, and goes to the same
    // endpoint as every other write (POST /api/tags/{id}/write): the server
    // converts it to the device's raw value, checks the write permission and
    // audits it.
    //
    // This used to convert to raw here and send it through i3X, which converts
    // again: 50 bar on a 0..27648 ↔ 0..100 tag left as 13824 "bar" and was
    // refused as out of range. And i3X wants the i3x_write flag, not the write
    // permission an operator is given.
    const onWrite = useCallback(async (tagId: number, value: number): Promise<void> => {
        if (mode !== 'view') return;
        await tagsApi.writeTag(tagId, { value });
    }, [mode]);

    // BACnet tags: their commands stay in the point's priority array until
    // released, so their setpoints offer Release.
    const bacnetTagIds = useMemo(() => new Set(tags.filter(t => t.driver_type === 'BACNET_IP').map(t => t.id)), [tags]);
    const onRelease = useCallback(async (tagId: number): Promise<void> => {
        if (mode !== 'view') return;
        const tag = tags.find(t => t.id === tagId);
        const name = tag?.alias || tag?.code || `#${tagId}`;
        const ok = await confirmAction({ title: tr('synopticEditor.html_cmd_release_title', { name }), description: tr('synopticEditor.html_cmd_release_desc'), confirmLabel: tr('synopticEditor.html_cmd_confirm') });
        if (!ok) throw new Error(tr('common.cancel'));
        await tagsApi.releaseTag(tagId);
    }, [mode, tags, tr]);

    // Value labels by tag, for html pages (cwidget.text).
    const valueLabelsByTag = useMemo(() => {
        const m = new Map<number, Record<string, string> | undefined>();
        for (const t of tags) if (t.value_labels) m.set(t.id, t.value_labels);
        return m;
    }, [tags]);

    // A command from an html page (cwidget.write / release, or assigning a
    // writable property): the operator confirms it in the platform's dialog,
    // naming the tag and the value, before anything reaches the plant.
    const onHtmlCommand = useCallback(async (binding: HtmlBinding, command: HtmlCommand): Promise<HtmlCommandResult> => {
        if (mode !== 'view' || binding.tagId == null) return { ok: false, message: 'not in view mode' };
        const tag = tags.find(t => t.id === binding.tagId);
        const name = tag?.alias || tag?.code || `#${binding.tagId}`;
        let value: number | boolean | string | undefined;
        if (command.kind === 'write') {
            const v = command.value;
            if (tag?.data_type === 'BOOL') {
                if (v === true || v === 1 || v === '1' || v === 'true') value = true;
                else if (v === false || v === 0 || v === '0' || v === 'false') value = false;
                else return { ok: false, message: `${String(v)} is not a true/false value` };
            } else if (tag?.data_type === 'STRING') {
                value = String(v);
            } else {
                value = typeof v === 'number' ? v : Number(v);
                if (typeof value !== 'number' || !Number.isFinite(value)) return { ok: false, message: `${String(v)} is not a number` };
            }
        }
        const label = command.kind === 'write' ? (valueLabel(tag?.value_labels, value) ?? String(value)) : '';
        const ok = await confirmAction(command.kind === 'write'
            ? { title: tr('synopticEditor.html_cmd_write_title', { name }), description: tr('synopticEditor.html_cmd_write_desc', { value: label, unit: tag?.eu_unit ?? '' }), confirmLabel: tr('synopticEditor.html_cmd_confirm') }
            : { title: tr('synopticEditor.html_cmd_release_title', { name }), description: tr('synopticEditor.html_cmd_release_desc'), confirmLabel: tr('synopticEditor.html_cmd_confirm') });
        if (!ok) return { ok: false, message: 'cancelled by the operator' };
        try {
            if (command.kind === 'write') await tagsApi.writeTag(binding.tagId, { value: value as number | boolean | string });
            else await tagsApi.releaseTag(binding.tagId);
            return { ok: true, message: command.kind === 'write' ? 'sent' : 'release sent' };
        } catch (err) {
            const msg = (err as { response?: { data?: { error?: string } } })?.response?.data?.error ?? String(err);
            return { ok: false, message: msg };
        }
    }, [mode, tags, tr]);

    // A page's cwidget.history / alarms / ack (docs/modules/HTML_WIDGETS.md). The
    // acknowledgement is the platform's own: the same occurrence as on the
    // Alarms page, the user's permission, the audit trail; the operator
    // confirms it in the platform's dialog, which the page cannot skip.
    const onHtmlRequest = useCallback((req: HtmlRequest) => makeHtmlRequestHandler({
        history: historyApi.query,
        console: (tagId) => alarmWorkflowApi.console({ tag_id: tagId }),
        alarm: alarmWorkflowApi.get,
        ack: alarmWorkflowApi.ack,
        confirmAck: (tagId, message) => {
            const tag = tags.find(t => t.id === tagId);
            const name = tag?.alias || tag?.code || `#${tagId}`;
            return confirmAction({ title: tr('synopticEditor.html_ack_title', { name }), description: message, confirmLabel: tr('synopticEditor.html_ack_confirm') });
        },
        acked: bumpAlarms,
    })(req), [tags, tr, bumpAlarms]);

    // ── Editing actions ────────────────────────────────────────────────────
    const addWidget = (type: SynopticWidget['type']) => {
        const meta = WIDGET_CATALOG.find(w => w.type === type) ?? WIDGET_CATALOG[0];
        const w: SynopticWidget = {
            id: uid(), type, x: 40, y: 40, w: meta.defaultW, h: meta.defaultH,
            label: type === 'label' ? tr('synopticWidget.label_default') : '',
            config: type === 'gauge' || type === 'tank' || type === 'silo' ? { min: 0, max: 100 } : {},
        };
        setWidgets(prev => {
            const next = [...prev, w];
            return next;
        });
        setSelectedIds([w.id]);
    };

    const patchWidget = (wid: string, patch: Partial<SynopticWidget>) => {
        setWidgets(prev => prev.map(w => w.id === wid ? { ...w, ...patch } : w));
    };
    const patchConfig = (wid: string, patch: Record<string, unknown>) => {
        setWidgets(prev => {
            const next = prev.map(w => w.id === wid ? { ...w, config: { ...w.config, ...patch } } : w);
            return next;
        });
    };
    const removeWidget = (wid: string) => {
        setWidgets(prev => {
            const next = prev.filter(w => w.id !== wid);
            return next;
        });
        setSelectedIds(prev => prev.filter(i => i !== wid));
    };
    const removeWidgets = (wids: string[]) => {
        const set = new Set(wids);
        setWidgets(prev => {
            const next = prev.filter(w => !set.has(w.id));
            return next;
        });
        setSelectedIds([]);
    };

    // Tag binding with auto-fill from scaling metadata
    const handleTagBind = useCallback((widgetId: string, rawValue: string) => {
        const tagId = rawValue === 'none' ? null : Number(rawValue);
        const w = widgets.find(x => x.id === widgetId);
        if (!w) return;

        const configPatch: Record<string, unknown> = {};
        if (tagId != null) {
            const tag = tags.find(t => t.id === tagId);
            if (tag?.scaling_enabled) {
                if (w.type === 'value' || w.type === 'gauge') {
                    if (tag.eu_unit) configPatch.unit = tag.eu_unit;
                    if (tag.eu_decimals != null) configPatch.decimals = tag.eu_decimals;
                }
                if (w.type === 'gauge' || w.type === 'tank' || w.type === 'silo' || w.type === 'bargraph') {
                    if (tag.scaling_eu_min != null) configPatch.min = tag.scaling_eu_min;
                    if (tag.scaling_eu_max != null) configPatch.max = tag.scaling_eu_max;
                }
            }
        }

        const updated: SynopticWidget = Object.keys(configPatch).length > 0
            ? { ...w, tagId: tagId ?? undefined, config: { ...w.config, ...configPatch } }
            : { ...w, tagId: tagId ?? undefined };

        setWidgets(prev => {
            const next = prev.map(x => x.id === widgetId ? updated : x);
            return next;
        });
    }, [widgets, tags]);

    // Drag-to-move (pointer events, scale-aware).
    // Capture is set on the widget div (currentTarget) so events follow the pointer
    // even when it moves outside the widget's bounds. Move/Up handlers live on the
    // canvas div to avoid losing them during fast drags.
    const onWidgetPointerDown = (e: React.PointerEvent, w: SynopticWidget) => {
        if (!isEdit) return;
        if (w.locked) {
            e.stopPropagation();
            setSelectedIds([w.id]);
            return;
        }
        e.stopPropagation();

        if (e.shiftKey) {
            // Shift-click: toggle widget in selection (no drag)
            setSelectedIds(prev =>
                prev.includes(w.id) ? prev.filter(i => i !== w.id) : [...prev, w.id]
            );
            return;
        }

        // If clicking a widget not in selection, replace selection
        if (!selectedIds.includes(w.id)) {
            setSelectedIds([w.id]);
        }

        // Start drag for all currently selected (or just the clicked one if it's now selected)
        const currentSelected = selectedIds.includes(w.id) ? selectedIds : [w.id];
        const origPositions = new Map<string, { x: number; y: number }>();
        widgets.forEach(widget => {
            if (currentSelected.includes(widget.id)) {
                origPositions.set(widget.id, { x: widget.x, y: widget.y });
            }
        });
        // Ensure current widget is included
        if (!origPositions.has(w.id)) {
            origPositions.set(w.id, { x: w.x, y: w.y });
        }

        dragRef.current = { startX: e.clientX, startY: e.clientY, origPositions };
        (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    };
    const onCanvasPointerMove = (e: React.PointerEvent) => {
        const r = resizeRef.current;
        if (r) {
            const dx = (e.clientX - r.startX) / scale;
            const dy = (e.clientY - r.startY) / scale;
            let nx = r.origX, ny = r.origY, nw = r.origW, nh = r.origH;
            if (r.handleId.includes('e')) {
                nw = Math.max(SNAP, snap(r.origW + dx));
            }
            if (r.handleId.includes('s')) {
                nh = Math.max(SNAP, snap(r.origH + dy));
            }
            if (r.handleId.includes('w')) {
                // Clamped: once the width bottomed out, x kept moving and the
                // widget slid away under the handle.
                const sdx = Math.min(snap(dx), r.origW - SNAP);
                nx = r.origX + sdx;
                nw = Math.max(SNAP, r.origW - sdx);
            }
            if (r.handleId.includes('n')) {
                const sdy = Math.min(snap(dy), r.origH - SNAP);
                ny = r.origY + sdy;
                nh = Math.max(SNAP, r.origH - sdy);
            }
            setWidgets(prev => prev.map(w => w.id === r.widgetId ? { ...w, x: nx, y: ny, w: nw, h: nh } : w));
            return;
        }
        const d = dragRef.current;
        if (!d) return;
        const dx = (e.clientX - d.startX) / scale;
        const dy = (e.clientY - d.startY) / scale;
        setWidgets(prev => prev.map(w => {
            const orig = d.origPositions.get(w.id);
            if (!orig) return w;
            // Kept on the canvas: dragged past the top or left edge, a widget
            // ended up where no scrolling could reach it.
            const maxX = Math.max(0, (synoptic?.canvas_w ?? 10000) - w.w);
            const maxY = Math.max(0, (synoptic?.canvas_h ?? 10000) - w.h);
            return { ...w, x: Math.min(maxX, Math.max(0, snap(orig.x + dx))), y: Math.min(maxY, Math.max(0, snap(orig.y + dy))) };
        }));
    };
    const onCanvasPointerUp = () => {
        resizeRef.current = null;
        dragRef.current = null;
    };

    // Clipboard ref (module-level copy/paste without serialisation overhead).
    const clipboard = useRef<SynopticWidget | null>(null);

    // Keyboard shortcuts: Delete/Backspace remove, Ctrl+D duplicate, Ctrl+C copy,
    // Ctrl+V paste, Arrow nudge (Shift+Arrow = 8px), Escape deselect, Ctrl+A select all,
    // Ctrl+Z undo, Ctrl+Y / Ctrl+Shift+Z redo.
    useEffect(() => {
        if (!isEdit) return;
        const handler = (e: KeyboardEvent) => {
            // Shortcuts belong to the canvas. In a field, an open select or a
            // focused button of the properties panel, Delete deleted the
            // widget and the arrows moved it while choosing an option.
            const target = e.target as HTMLElement | null;
            if (e.defaultPrevented || target?.closest?.(
                'input,textarea,select,button,[contenteditable="true"],[role="listbox"],[role="option"],[role="combobox"],[role="menu"],[role="dialog"]')) return;
            // Locked widgets are not deleted or nudged.
            const movable = selectedIds.filter(i => !widgets.find(w => w.id === i)?.locked);
            if (e.key === 'Delete' || e.key === 'Backspace') {
                if (movable.length > 0) {
                    removeWidgets(movable);
                }
            } else if (e.key === 'Escape') {
                setSelectedIds([]);
            } else if ((e.ctrlKey || e.metaKey) && e.key === 'a') {
                e.preventDefault();
                setSelectedIds(widgets.map(w => w.id));
            } else if ((e.ctrlKey || e.metaKey) && e.key === 'd' && selectedIds.length === 1) {
                e.preventDefault();
                const src = widgets.find(w => w.id === selectedIds[0]);
                if (src) {
                    const copy = { ...src, id: uid(), x: src.x + SNAP * 2, y: src.y + SNAP * 2, locked: false };
                    clipboard.current = copy;
                    setWidgets(prev => [...prev, copy]);
                    setSelectedIds([copy.id]);
                }
            } else if ((e.ctrlKey || e.metaKey) && e.key === 'c' && selectedIds.length === 1) {
                setWidgets(prev => {
                    const src = prev.find(w => w.id === selectedIds[0]);
                    if (src) clipboard.current = src;
                    return prev;
                });
            } else if ((e.ctrlKey || e.metaKey) && e.key === 'v' && clipboard.current) {
                e.preventDefault();
                const copy = { ...clipboard.current, id: uid(), x: clipboard.current.x + SNAP * 2, y: clipboard.current.y + SNAP * 2 };
                clipboard.current = copy;
                setWidgets(prev => {
                    const next = [...prev, copy];
                    return next;
                });
                setSelectedIds([copy.id]);
            } else if (e.key.startsWith('Arrow') && movable.length > 0) {
                e.preventDefault();
                const step = e.shiftKey ? SNAP : 1;
                setWidgets(prev => prev.map(w => {
                    if (!movable.includes(w.id)) return w;
                    const dx = e.key === 'ArrowLeft' ? -step : e.key === 'ArrowRight' ? step : 0;
                    const dy = e.key === 'ArrowUp' ? -step : e.key === 'ArrowDown' ? step : 0;
                    return { ...w, x: w.x + dx, y: w.y + dy };
                }));
            } else if ((e.ctrlKey || e.metaKey) && e.key === 'z' && !e.shiftKey) {
                e.preventDefault();
                if (historyIdxRef.current > 0) {
                    historyIdxRef.current--;
                    replayingRef.current = true;
                    setWidgets(JSON.parse(JSON.stringify(historyRef.current[historyIdxRef.current])));
                    setSelectedIds([]);
                }
            } else if ((e.ctrlKey || e.metaKey) && (e.key === 'y' || (e.key === 'z' && e.shiftKey))) {
                e.preventDefault();
                if (historyIdxRef.current < historyRef.current.length - 1) {
                    historyIdxRef.current++;
                    replayingRef.current = true;
                    setWidgets(JSON.parse(JSON.stringify(historyRef.current[historyIdxRef.current])));
                    setSelectedIds([]);
                }
            }
        };
        window.addEventListener('keydown', handler);
        return () => window.removeEventListener('keydown', handler);
    }, [isEdit, selectedIds, widgets]);

    const handleSave = async () => {
        if (!synoptic) return;
        setIsSaving(true);
        setSaveStatus('idle');
        setConflictMsg(null);
        try {
            const res = await synopticsApi.update(synoptic.id, {
                name: synoptic.name, description: synoptic.description,
                site_id: synoptic.site_id, area_id: synoptic.area_id,
                background_color: synoptic.background_color,
                canvas_w: synoptic.canvas_w, canvas_h: synoptic.canvas_h,
                layout: widgets,
                // Echo what we loaded. The API refuses the save if somebody
                // else has saved since — nothing versions synoptics, so a
                // silent overwrite destroys their work with no way back.
                expected_updated_at: synoptic.updated_at,
            });
            // The next save must echo the version this one produced, or it is
            // refused as a conflict with nobody else involved.
            const savedAt = res?.updated_at;
            if (savedAt) setSynoptic(s => (s ? { ...s, updated_at: savedAt } : s));
            setSavedJson(JSON.stringify(widgets));
            setSaveStatus('ok');
            clearTimeout(saveTimer.current);
            saveTimer.current = setTimeout(() => setSaveStatus('idle'), 2500);
        } catch (e) {
            const status = (e as { response?: { status?: number; data?: { error?: string } } })?.response?.status;
            if (status === 409) {
                // Deliberately sticky: no auto-dismiss, and the layout stays on
                // screen so the work can be copied out before reloading.
                setConflictMsg(
                    (e as { response?: { data?: { error?: string } } })?.response?.data?.error ??
                    tr('synopticEditor.conflict')
                );
                setSaveStatus('idle');
                return;
            }
            console.error('Failed to save synoptic', e);
            setSaveStatus('error');
            setTimeout(() => setSaveStatus('idle'), 4000);
        } finally {
            setIsSaving(false);
        }
    };

    if (isLoading) {
        return <PageSkeleton variant="cards" rows={3} />;
    }
    if (loadError || !synoptic) {
        return (
            <EmptyState icon={AlertTriangle} title={tr('synopticEditor.not_found')} description={loadError || undefined}
                action={<Button variant="outline" onClick={() => navigate('/synoptics')}>{tr('synopticEditor.back_to_list')}</Button>} />
        );
    }

    return (
        <div className="space-y-4">
            {/* Toolbar */}
            {/* Wraps below sm: five controls and a title do not fit across 390px,
                and the title was the thing squeezed out — on the page whose
                whole purpose is telling you which plant you are looking at. */}
            <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-center gap-3 min-w-0 flex-1">
                    <Button variant="ghost" size="icon" className="shrink-0" aria-label={tr('synopticEditor.back_to_list')} title={tr('synopticEditor.back_to_list')}
                        onClick={() => { if (confirmLeave()) navigate('/synoptics'); }}><ArrowLeft size={18} /></Button>
                    <div className="min-w-0">
                        {/* Where the page sits; the way back asks first when there are unsaved changes. */}
                        <nav aria-label={tr('shell.breadcrumb')} className="flex items-center gap-1 text-xs text-muted-foreground">
                            <button type="button" className="hover:text-foreground hover:underline" onClick={() => { if (confirmLeave()) navigate('/synoptics'); }}>{tr('nav.synoptics')}</button>
                            <span aria-hidden>›</span>
                            <span className="truncate">{synoptic.name}</span>
                        </nav>
                        <h1 className="text-2xl font-semibold tracking-tight truncate">{synoptic.name}</h1>
                        <p className="hidden sm:block text-xs text-muted-foreground">{isEdit ? tr('synopticEditor.mode_edit') : tr('synopticEditor.mode_view')}</p>
                    </div>
                </div>
                <div className="flex items-center gap-2">
                    {isEdit ? (
                        <>
                            <Button variant="outline" size="sm" className="gap-1" onClick={() => navigate(`/synoptics/${synoptic.id}`)}>
                                <Monitor size={15} /> {tr('synopticEditor.preview')}
                            </Button>
                            {saveStatus === 'ok' && (
                                <span role="status" className="flex items-center gap-1 text-xs text-status-good"><Check size={14} aria-hidden /> {tr('common.saved')}</span>
                            )}
                            {saveStatus === 'error' && (
                                <span className="flex items-center gap-1 text-xs text-destructive"><AlertTriangle size={14} /> {tr('synopticEditor.save_failed')}</span>
                            )}
                            {conflictMsg && (
                                <div role="alert" className="flex items-center gap-2 text-xs text-status-warning border border-status-warning/40 bg-status-warning/10 rounded px-2 py-1 max-w-md">
                                    <AlertTriangle size={14} className="shrink-0" />
                                    <span className="leading-snug">{conflictMsg}</span>
                                    <button
                                        className="underline shrink-0 font-medium"
                                        onClick={() => window.location.reload()}
                                    >{tr('synopticEditor.reload')}</button>
                                </div>
                            )}
                            <Button size="sm" className="gap-1" onClick={handleSave} disabled={isSaving}>
                                {isSaving ? <Loader2 size={15} className="animate-spin" /> : <Save size={15} />} {tr('common.save')}
                            </Button>
                        </>
                    ) : (
                        <>
                            <span className={cn(
                                'flex items-center gap-1.5 text-xs font-medium px-2 py-1 rounded-full border',
                                wsConnected
                                    ? 'text-status-good border-status-good/30 bg-status-good/10'
                                    : 'text-muted-foreground border-border bg-muted'
                            )}>
                                <span aria-hidden className={cn('w-1.5 h-1.5 rounded-full', wsConnected ? 'bg-status-good animate-pulse' : 'bg-status-neutral')} />
                                {wsConnected ? tr('synopticEditor.live') : tr('synopticEditor.offline')}
                            </span>
                            <Button variant="outline" size="sm"
                                className="sm:hidden gap-1"
                                onClick={() => setMobileList(v => !v)}>
                                {mobileList ? <LayoutTemplate size={14} /> : <ListIcon size={14} />}
                                {mobileList ? tr('synopticEditor.show_diagram') : tr('synopticEditor.show_values')}
                            </Button>
                            <Button variant="outline" size="icon" className="h-10 sm:h-8 w-10 sm:w-8"
                                title={tr(isPinned ? 'synopticEditor.unpin' : 'synopticEditor.pin')}
                                onClick={() => togglePin(synoptic.id)}>
                                {isPinned ? <PinOff size={14} className="text-primary" /> : <Pin size={14} />}
                            </Button>
                            <Button variant="outline" size="icon" className="h-10 sm:h-8 w-10 sm:w-8"
                                title={tr('synopticEditor.fullscreen')}
                                onClick={() => {
                                    if (!document.fullscreenElement) {
                                        document.documentElement.requestFullscreen().catch(() => {});
                                    } else {
                                        document.exitFullscreen().catch(() => {});
                                    }
                                }}>
                                <Maximize2 size={14} />
                            </Button>
                            {isAdmin() && (
                                <Button variant="outline" size="sm" className="gap-1" onClick={() => navigate(`/synoptics/${synoptic.id}/edit`)}>
                                    <Pencil size={15} /> {tr('common.edit')}
                                </Button>
                            )}
                        </>
                    )}
                </div>
            </div>

            <div className={cn('grid gap-4',
                isEdit ? 'grid-cols-1 lg:grid-cols-[160px_1fr_280px]' : 'grid-cols-1')}>
                {/* Palette (edit only) */}
                {isEdit && (
                    <div className="order-2 lg:order-0 space-y-2">
                        <p className="text-xs font-semibold text-muted-foreground">{tr('synopticEditor.palette')}</p>
                        <div className="flex gap-2 overflow-x-auto pb-1 lg:grid lg:grid-cols-2 lg:overflow-visible
                                        [&>button]:shrink-0 [&>button]:w-20 lg:[&>button]:w-auto">
                            {WIDGET_CATALOG.map(c => (
                                <button key={c.type} onClick={() => addWidget(c.type)}
                                    className="flex flex-col items-center justify-center gap-1 p-2 rounded-md border bg-card hover:bg-muted/50 hover:border-primary/40 transition-colors h-16">
                                    {/* pointer-events-none: the button and setpoint previews are
                                        (disabled) controls inside this button; a click on them
                                        was swallowed and the tile added nothing. */}
                                    <div className="w-9 sm:w-7 h-9 sm:h-7 flex items-center justify-center pointer-events-none">
                                        <SynopticWidgetView preview widget={{ id: 'preview', type: c.type, x: 0, y: 0, w: 28, h: 28, config: { min: 0, max: 100 } }} />
                                    </div>
                                    <span className="text-[10px]">{tr(c.label)}</span>
                                </button>
                            ))}
                        </div>
                    </div>
                )}

                {/* The same page as a list of readings, for a phone. Only the
                    widgets bound to a tag appear: pipes, labels and decoration
                    carry no value and would be noise in a list. Html widgets
                    expose their tags through bindings, so each bound prop gets
                    its own row (otherwise an all-html page showed "empty"). */}
                {!isEdit && mobileList && (
                    <div className="sm:hidden space-y-2">
                        {readingRows.length === 0 && (
                            <p className="text-sm text-muted-foreground py-8 text-center">
                                {tr('synopticEditor.list_empty')}
                            </p>
                        )}
                        {readingRows.map(r => {
                            const live = tagValue(r.tagId);
                            const unit = r.unit;
                            const dec = r.dec;
                            const v = live?.value;
                            const text = v === undefined || v === null
                                ? '—'
                                : typeof v === 'number' ? v.toFixed(dec) : String(v);
                            return (
                                <div key={r.key}
                                    className="flex items-center justify-between gap-3 rounded-lg border bg-card px-3 py-3">
                                    <span className="text-sm text-muted-foreground truncate">
                                        {r.label}
                                    </span>
                                    <span className={cn('text-lg font-semibold tabular-nums shrink-0',
                                        live?.quality === 0 ? '' : 'text-muted-foreground')}>
                                        {text}{unit && <span className="text-xs font-normal ml-1">{unit}</span>}
                                    </span>
                                </div>
                            );
                        })}
                    </div>
                )}

                {/* Canvas. order-first below lg: with the palette above it, the
                    thing being edited started off-screen. */}
                <div ref={canvasWrapRef}
                    className={cn('order-first lg:order-0 overflow-auto rounded-md border bg-muted/20 p-0.5',
                        !isEdit && mobileList && 'hidden sm:block')}>
                    <div
                        className="relative mx-auto"
                        style={{
                            width: synoptic.canvas_w * scale,
                            height: synoptic.canvas_h * scale,
                        }}
                        onClick={() => isEdit && setSelectedIds([])}
                    >
                        <div
                            className="absolute top-0 left-0 origin-top-left"
                            style={{
                                width: synoptic.canvas_w, height: synoptic.canvas_h, transform: `scale(${scale})`,
                                background: synoptic.background_color,
                                backgroundImage: isEdit ? `radial-gradient(circle, rgba(148,163,184,0.25) 1px, transparent 1px)` : undefined,
                                backgroundSize: isEdit ? `${SNAP * 2}px ${SNAP * 2}px` : undefined,
                            }}
                            onPointerMove={onCanvasPointerMove}
                            onPointerUp={onCanvasPointerUp}
                            onPointerCancel={onCanvasPointerUp}
                        >
                            {widgets.map(w => (
                                <div
                                    key={w.id}
                                    onPointerDown={(e) => onWidgetPointerDown(e, w)}
                                    onClick={(e) => { if (isEdit) { e.stopPropagation(); } }}
                                    className={cn('absolute select-none',
                                        // touch-none: on a tablet a drag became a scroll of the canvas.
                                        isEdit && 'touch-none',
                                        isEdit && (w.locked ? 'cursor-default' : 'cursor-move'),
                                        isEdit && selectedIds.includes(w.id) && 'outline-solid outline-2 outline-primary outline-offset-2',
                                        isEdit && w.locked && 'opacity-80')}
                                    style={{ left: w.x, top: w.y, width: w.w, height: w.h, transform: w.rotation ? `rotate(${w.rotation}deg)` : undefined }}
                                >
                                    {/* In the editor the widget is only a drawing: its own
                                        controls (buttons, inputs) took the pointer and a
                                        button could not be selected or dragged. */}
                                    <div className="w-full h-full" style={isEdit ? { pointerEvents: 'none' } : undefined}>
                                    <SynopticWidgetView widget={w} live={tagValue(w.tagId)} preview={isEdit}
                                        liveMap={liveMap}
                                        liveSecondary={tagValue(
                                            (w.config?.tagSecondary as number | null | undefined) ??
                                            (w.config?.tagFlow as number | null | undefined) ??
                                            (w.config?.tagPosition as number | null | undefined) ??
                                            (w.config?.tagBinding as number | null | undefined)
                                        )}
                                        inAlarm={alarmTagIds.has(w.tagId ?? -1)}
                                        alarmStates={alarmStates}
                                        valueLabels={valueLabelsByTag}
                                        onHtmlCommand={isEdit ? undefined : onHtmlCommand}
                                        onHtmlRequest={isEdit ? undefined : onHtmlRequest}
                                        alarmRevision={alarmRevision}
                                        onRelease={!isEdit && w.type === 'setpoint' && w.tagId != null && bacnetTagIds.has(w.tagId) ? () => onRelease(w.tagId as number) : undefined}
                                        onWrite={w.tagId != null && w.config?.navigateSynopticId == null ? (v) => onWrite(w.tagId as number, v) : undefined}
                                        onNavigate={!isEdit && w.config?.navigateSynopticId != null
                                            ? () => navigate(`/synoptics/${w.config?.navigateSynopticId}`)
                                            : undefined} />
                                    </div>
                                    {!isEdit && alarmTagIds.has(w.tagId ?? -1) && (
                                        <button
                                            onClick={e => { e.stopPropagation(); navigate('/alarms'); }}
                                            style={{ position: 'absolute', top: 2, right: 2, zIndex: 10, cursor: 'pointer', border: 'none', padding: '1px 4px', borderRadius: 3, fontSize: 8, fontWeight: 700, lineHeight: 1.4, background: 'rgba(239,68,68,0.9)', color: 'white' }}
                                            title={tr('synopticEditor.alarm_badge')}
                                            className="animate-pulse"
                                        >⚠ ALM</button>
                                    )}
                                </div>
                            ))}
                            {isEdit && selected && !selected.locked && selectedIds.length === 1 && RESIZE_HANDLES.map(h => {
                                const hs = 8 / scale; // handle size in canvas-px so it's always 8 screen-px
                                const hoff = 4 / scale;
                                return (
                                    <div
                                        key={h.id}
                                        style={{
                                            position: 'absolute',
                                            left: selected.x + h.xF * selected.w - hoff,
                                            top: selected.y + h.yF * selected.h - hoff,
                                            width: hs,
                                            height: hs,
                                            cursor: h.cursor,
                                            background: 'white',
                                            border: '1.5px solid #3b82f6',
                                            borderRadius: 2,
                                            zIndex: 50,
                                            pointerEvents: isEdit ? 'auto' : 'none',
                                        }}
                                        onPointerDown={(e) => {
                                            e.stopPropagation();
                                            (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
                                            resizeRef.current = {
                                                handleId: h.id,
                                                startX: e.clientX,
                                                startY: e.clientY,
                                                origX: selected.x,
                                                origY: selected.y,
                                                origW: selected.w,
                                                origH: selected.h,
                                                widgetId: selected.id,
                                            };
                                        }}
                                    />
                                );
                            })}
                        </div>
                    </div>
                </div>

                {/* Properties panel (edit only) */}
                {isEdit && (
                    <div className="order-3 lg:order-0 space-y-3">
                        <p className="text-xs font-semibold text-muted-foreground">{tr('synopticEditor.properties')}</p>
                        {selectedIds.length > 1 ? (
                            <div className="space-y-3">
                                <p className="text-xs text-muted-foreground">{tr('synopticEditor.selected_count', { count: selectedIds.length })}</p>
                                {/* Align tools */}
                                <div className="space-y-1">
                                    <p className="text-xs text-muted-foreground font-semibold">{tr('synopticEditor.align')}</p>
                                    <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-1">
                                        {[
                                            { icon: <AlignLeft size={13}/>, title: tr('synopticEditor.align_left'), align: (ws: SynopticWidget[]) => { const min = Math.min(...ws.map(w => w.x)); return ws.map(w => ({ ...w, x: min })); } },
                                            { icon: <AlignCenterHorizontal size={13}/>, title: tr('synopticEditor.align_center_h'), align: (ws: SynopticWidget[]) => { const cx = (Math.min(...ws.map(w => w.x)) + Math.max(...ws.map(w => w.x + w.w))) / 2; return ws.map(w => ({ ...w, x: Math.round(cx - w.w / 2) })); } },
                                            { icon: <AlignRight size={13}/>, title: tr('synopticEditor.align_right'), align: (ws: SynopticWidget[]) => { const max = Math.max(...ws.map(w => w.x + w.w)); return ws.map(w => ({ ...w, x: max - w.w })); } },
                                            { icon: <AlignStartVertical size={13}/>, title: tr('synopticEditor.align_top'), align: (ws: SynopticWidget[]) => { const min = Math.min(...ws.map(w => w.y)); return ws.map(w => ({ ...w, y: min })); } },
                                            { icon: <AlignCenterVertical size={13}/>, title: tr('synopticEditor.align_center_v'), align: (ws: SynopticWidget[]) => { const cy = (Math.min(...ws.map(w => w.y)) + Math.max(...ws.map(w => w.y + w.h))) / 2; return ws.map(w => ({ ...w, y: Math.round(cy - w.h / 2) })); } },
                                            { icon: <AlignEndVertical size={13}/>, title: tr('synopticEditor.align_bottom'), align: (ws: SynopticWidget[]) => { const max = Math.max(...ws.map(w => w.y + w.h)); return ws.map(w => ({ ...w, y: max - w.h })); } },
                                        ].map(({ icon, title, align }) => (
                                            <Button key={title} variant="outline" size="icon" className="h-9 sm:h-7 w-full" title={title}
                                                onClick={() => {
                                                    const sel = widgets.filter(w => selectedIds.includes(w.id));
                                                    const aligned = align(sel);
                                                    const alignedMap = new Map(aligned.map(w => [w.id, w]));
                                                    setWidgets(prev => {
                                                        const next = prev.map(w => alignedMap.get(w.id) ?? w);
                                                        return next;
                                                    });
                                                }}>
                                                {icon}
                                            </Button>
                                        ))}
                                    </div>
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-1 mt-1">
                                        {[
                                            { icon: <AlignHorizontalDistributeCenter size={13}/>, title: tr('synopticEditor.distribute_h'), distribute: (ws: SynopticWidget[]) => {
                                                const sorted = [...ws].sort((a, b) => a.x - b.x);
                                                const minX = sorted[0].x; const maxX = sorted[sorted.length-1].x + sorted[sorted.length-1].w;
                                                const totalW = sorted.reduce((s, w) => s + w.w, 0);
                                                const gap = (maxX - minX - totalW) / (sorted.length - 1);
                                                let cur = minX;
                                                return sorted.map(w => { const r = { ...w, x: Math.round(cur) }; cur += w.w + gap; return r; });
                                            }},
                                            { icon: <AlignVerticalDistributeCenter size={13}/>, title: tr('synopticEditor.distribute_v'), distribute: (ws: SynopticWidget[]) => {
                                                const sorted = [...ws].sort((a, b) => a.y - b.y);
                                                const minY = sorted[0].y; const maxY = sorted[sorted.length-1].y + sorted[sorted.length-1].h;
                                                const totalH = sorted.reduce((s, w) => s + w.h, 0);
                                                const gap = (maxY - minY - totalH) / (sorted.length - 1);
                                                let cur = minY;
                                                return sorted.map(w => { const r = { ...w, y: Math.round(cur) }; cur += w.h + gap; return r; });
                                            }},
                                        ].map(({ icon, title, distribute }) => (
                                            <Button key={title} variant="outline" size="sm" className="h-9 sm:h-7 text-xs gap-1 w-full" title={title}
                                                disabled={selectedIds.length < 3}
                                                onClick={() => {
                                                    const sel = widgets.filter(w => selectedIds.includes(w.id));
                                                    if (sel.length < 3) return;
                                                    const distributed = distribute(sel);
                                                    const distMap = new Map(distributed.map(w => [w.id, w]));
                                                    setWidgets(prev => {
                                                        const next = prev.map(w => distMap.get(w.id) ?? w);
                                                        return next;
                                                    });
                                                }}>
                                                {icon} {title}
                                            </Button>
                                        ))}
                                    </div>
                                </div>
                                <Button variant="destructive" size="sm" className="w-full gap-1"
                                    onClick={() => removeWidgets(selectedIds)}>
                                    <Trash2 size={13} /> {tr('synopticEditor.delete_selected')}
                                </Button>
                            </div>
                        ) : !selected ? (
                            <div className="space-y-3">
                                <p className="text-xs text-muted-foreground">{tr('synopticEditor.select_hint')}</p>
                                <div className="grid gap-2">
                                    <Label className="text-xs">{tr('synopticEditor.page_name')}</Label>
                                    <Input className="h-10 sm:h-8 text-xs" value={synoptic.name}
                                        onChange={e => setSynoptic({ ...synoptic, name: e.target.value })} />
                                </div>
                                <div className="grid gap-2">
                                    <Label className="text-xs">{tr('synopticEditor.background')}</Label>
                                    <input type="color" value={synoptic.background_color}
                                        onChange={e => setSynoptic({ ...synoptic, background_color: e.target.value })}
                                        className="h-10 sm:h-8 w-full rounded border bg-transparent" />
                                </div>
                                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.width')}</Label>
                                        <Input type="number" value={synoptic.canvas_w} onChange={e => setSynoptic({ ...synoptic, canvas_w: clampCanvas(e.target.value, synoptic.canvas_w) })} />
                                    </div>
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.height')}</Label>
                                        <Input type="number" value={synoptic.canvas_h} onChange={e => setSynoptic({ ...synoptic, canvas_h: clampCanvas(e.target.value, synoptic.canvas_h) })} />
                                    </div>
                                </div>
                            </div>
                        ) : (
                            <div className="space-y-3">
                                <div className="flex items-center justify-between">
                                    <span className="text-sm font-medium capitalize">{tr(`synopticWidget.type_${selected.type}`)}</span>
                                    <div className="flex gap-0.5">
                                        <Button variant="ghost" size="icon" className="h-9 sm:h-7 w-9 sm:w-7" title={tr('synopticEditor.duplicate')}
                                            onClick={() => {
                                                const copy = { ...selected, id: uid(), x: selected.x + SNAP * 2, y: selected.y + SNAP * 2 };
                                                setWidgets(prev => {
                                                    const next = [...prev, copy];
                                                    return next;
                                                });
                                                setSelectedIds([copy.id]);
                                            }}><Copy size={13} /></Button>
                                        <Button variant="ghost" size="icon" className="h-9 sm:h-7 w-9 sm:w-7"
                                            title={selected.locked ? tr('synopticEditor.unlock') : tr('synopticEditor.lock')}
                                            onClick={() => {
                                                setWidgets(prev => {
                                                    const next = prev.map(w => w.id === selected.id ? { ...w, locked: !w.locked } : w);
                                                    return next;
                                                });
                                            }}>
                                            {selected.locked ? <Unlock size={13} /> : <Lock size={13} />}
                                        </Button>
                                        <Button variant="ghost" size="icon" className="h-9 sm:h-7 w-9 sm:w-7 text-destructive" title={tr('common.delete')} onClick={() => removeWidget(selected.id)}><Trash2 size={15} /></Button>
                                    </div>
                                </div>

                                {WIDGET_CATALOG.find(c => c.type === selected.type)?.needsTag && (
                                    <div className="grid gap-1">
                                        <Label className="text-xs">Tag</Label>
                                        <TagCombobox
                                            tags={tags}
                                            value={selected.tagId != null ? String(selected.tagId) : 'none'}
                                            onChange={v => handleTagBind(selected.id, v)}
                                            areaId={synoptic?.area_id ?? null}
                                        />
                                    </div>
                                )}

                                {selected.type === 'html' && (
                                    <div className="grid gap-2 rounded-md border border-border p-2">
                                        <Label className="text-xs">{tr('synopticEditor.html_source')}</Label>
                                        <label className="inline-flex items-center justify-center gap-2 h-10 sm:h-8 px-3 rounded-md border border-border text-xs cursor-pointer hover:bg-muted">
                                            <Upload size={13} />
                                            {tr('synopticEditor.html_import')}
                                            <input
                                                type="file"
                                                accept=".html,.htm,text/html"
                                                className="hidden"
                                                onChange={async (e) => {
                                                    const f = e.target.files?.[0];
                                                    e.target.value = '';
                                                    if (!f) return;
                                                    const raw = await f.text();
                                                    const clean = sanitizeImportedHtml(raw);
                                                    const found = extractProps(clean);
                                                    const prev = (selected.config?.bindings as Array<{ prop: string; tagId: number | null }> | undefined) ?? [];
                                                    const prevMap = new Map(prev.map(b => [b.prop, b.tagId]));
                                                    const bindings = found.map(prop => ({ prop, tagId: prevMap.get(prop) ?? null }));
                                                    for (const b of prev) {
                                                        if (!bindings.some(x => x.prop === b.prop)) bindings.push(b);
                                                    }
                                                    patchConfig(selected.id, {
                                                        htmlSource: clean,
                                                        bindings,
                                                        tsProp: found.includes('ts') ? 'ts' : (selected.config?.tsProp ?? ''),
                                                    });
                                                }}
                                            />
                                        </label>
                                        {selected.config?.htmlSource ? (
                                            <span className="text-[11px] text-muted-foreground tabular-nums">
                                                {tr('synopticEditor.html_loaded', { kb: Math.round(String(selected.config.htmlSource).length / 1024) })}
                                            </span>
                                        ) : (
                                            <span className="text-[11px] text-muted-foreground">{tr('synopticEditor.html_empty')}</span>
                                        )}
                                        <Label className="text-xs pt-1">{tr('synopticEditor.html_props')}</Label>
                                        <div className="grid gap-2">
                                            {((selected.config?.bindings as Array<{ prop: string; tagId: number | null }> | undefined) ?? []).map((b) => (
                                                <div key={b.prop} className="grid gap-1 rounded border border-border p-1.5">
                                                    <div className="flex items-center justify-between gap-1">
                                                        <span className="text-xs font-mono font-medium truncate" title={b.prop}>{b.prop}</span>
                                                        <button
                                                            type="button"
                                                            className="p-1 text-muted-foreground hover:text-destructive"
                                                            title={tr('common.delete')}
                                                            onClick={() => patchConfig(selected.id, {
                                                                bindings: ((selected.config?.bindings as Array<{ prop: string; tagId: number | null }>) ?? [])
                                                                    .filter(x => x.prop !== b.prop),
                                                                ...(selected.config?.tsProp === b.prop ? { tsProp: '' } : {}),
                                                            })}
                                                        >
                                                            <X size={12} />
                                                        </button>
                                                    </div>
                                                    <TagCombobox
                                                        tags={tags}
                                                        value={selected.config?.tsProp === b.prop ? '__ts' : (b.tagId != null ? String(b.tagId) : 'none')}
                                                        extraOptions={[{ value: '__ts', label: `⏱ ${tr('synopticEditor.html_ts')}` }]}
                                                        onChange={v => {
                                                            if (v === '__ts') {
                                                                patchConfig(selected.id, { tsProp: b.prop });
                                                            } else {
                                                                const next = ((selected.config?.bindings as Array<{ prop: string; tagId: number | null }>) ?? [])
                                                                    .map(x => x.prop === b.prop ? { ...x, tagId: v === 'none' ? null : Number(v) } : x);
                                                                patchConfig(selected.id, {
                                                                    bindings: next,
                                                                    ...(selected.config?.tsProp === b.prop ? { tsProp: '' } : {}),
                                                                });
                                                            }
                                                        }}
                                                        areaId={synoptic?.area_id ?? null}
                                                    />
                                                    {selected.config?.tsProp === b.prop && (
                                                        <span className="text-[10px] text-muted-foreground">⏱ {tr('synopticEditor.html_ts')}</span>
                                                    )}
                                                    {b.tagId != null && selected.config?.tsProp !== b.prop && (
                                                        <label className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
                                                            <input
                                                                type="checkbox"
                                                                checked={(b as HtmlBinding).writable === true}
                                                                onChange={e => patchConfig(selected.id, {
                                                                    bindings: ((selected.config?.bindings as HtmlBinding[]) ?? [])
                                                                        .map(x => x.prop === b.prop ? { ...x, writable: e.target.checked } : x),
                                                                })}
                                                            />
                                                            {tr('synopticEditor.html_writable')}
                                                        </label>
                                                    )}
                                                </div>
                                            ))}
                                        </div>
                                        <Input
                                            className="h-10 sm:h-8 text-xs"
                                            placeholder={tr('synopticEditor.html_new_prop')}
                                            onKeyDown={e => {
                                                if (e.key !== 'Enter') return;
                                                const name = (e.target as HTMLInputElement).value.trim();
                                                if (!name) return;
                                                const cur = ((selected.config?.bindings as Array<{ prop: string; tagId: number | null }>) ?? []);
                                                if (!cur.some(x => x.prop === name)) {
                                                    patchConfig(selected.id, { bindings: [...cur, { prop: name, tagId: null }] });
                                                }
                                                (e.target as HTMLInputElement).value = '';
                                            }}
                                        />
                                        <span className="text-[10px] text-muted-foreground">{tr('synopticEditor.html_ts_hint')}</span>
                                    </div>
                                )}

                                <div className="grid gap-1">
                                    <Label className="text-xs">{tr('synopticEditor.label')}</Label>
                                    <Input className="h-10 sm:h-8 text-xs" value={selected.label || ''} onChange={e => patchWidget(selected.id, { label: e.target.value })} />
                                </div>

                                {(selected.type === 'value') && (
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.unit')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" value={String(selected.config?.unit ?? '')} onChange={e => patchConfig(selected.id, { unit: e.target.value })} />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.decimals')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.decimals ?? 1} onChange={e => patchConfig(selected.id, { decimals: Math.min(10, Math.max(0, Math.trunc(numOr(e.target.value, 0)))) })} />
                                        </div>
                                    </div>
                                )}

                                {selected.type === 'value' && (
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.font_size_px')}</Label>
                                        <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.fontSize ?? 22}
                                            onChange={e => patchConfig(selected.id, { fontSize: parseInt(e.target.value) || 22 })} />
                                    </div>
                                )}

                                {(selected.type === 'gauge' || selected.type === 'tank' || selected.type === 'silo' || selected.type === 'bargraph') && (
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">Min</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.min ?? 0} onChange={e => patchConfig(selected.id, { min: numOr(e.target.value, 0) })} />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">Max</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.max ?? 100} onChange={e => patchConfig(selected.id, { max: numOr(e.target.value, 100) })} />
                                        </div>
                                    </div>
                                )}

                                {selected.type === 'bargraph' && (
                                    <div className="flex items-center gap-2">
                                        <input type="checkbox" id="bar-vert" checked={!!selected.config?.vertical}
                                            onChange={e => patchConfig(selected.id, { vertical: e.target.checked })} />
                                        <Label htmlFor="bar-vert" className="text-xs cursor-pointer">{tr('synopticEditor.vertical')}</Label>
                                    </div>
                                )}

                                {selected.type === 'pipe' && (
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.shape')}</Label>
                                        <Select value={String(selected.config?.pipeShape ?? 'straight')}
                                            onValueChange={v => patchConfig(selected.id, { pipeShape: v })}>
                                            <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="straight">{tr('synopticEditor.pipe_straight')}</SelectItem>
                                                <SelectItem value="corner">{tr('synopticEditor.pipe_corner')}</SelectItem>
                                                <SelectItem value="tee">{tr('synopticEditor.pipe_tee')}</SelectItem>
                                                <SelectItem value="cross">{tr('synopticEditor.pipe_cross')}</SelectItem>
                                            </SelectContent>
                                        </Select>
                                    </div>
                                )}

                                {selected.type === 'button' && (
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.value_on')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.writeValue ?? 1} onChange={e => patchConfig(selected.id, { writeValue: parseFloat(e.target.value) })} />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.value_off')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.writeOffValue ?? 0} onChange={e => patchConfig(selected.id, { writeOffValue: parseFloat(e.target.value) })} />
                                        </div>
                                    </div>
                                )}

                                {selected.type === 'button' && (
                                    <div className="flex items-center gap-2 col-span-2">
                                        <input type="checkbox" id="btn-momentary" checked={!!selected.config?.momentary}
                                            onChange={e => patchConfig(selected.id, { momentary: e.target.checked })} />
                                        <Label htmlFor="btn-momentary" className="text-xs cursor-pointer">{tr('synopticEditor.momentary')}</Label>
                                    </div>
                                )}

                                {selected.type === 'button' && (
                                    <div className="flex items-center gap-2 col-span-2">
                                        <input type="checkbox" id="btn-confirm" checked={!!selected.config?.requireConfirm}
                                            onChange={e => patchConfig(selected.id, { requireConfirm: e.target.checked })} />
                                        <Label htmlFor="btn-confirm" className="text-xs cursor-pointer">{tr('synopticEditor.require_confirm')}</Label>
                                    </div>
                                )}

                                {(selected.type === 'value' || selected.type === 'indicator' || selected.type === 'gauge') && (
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.warn_above')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.warnAbove ?? ''} onChange={e => patchConfig(selected.id, { warnAbove: e.target.value === '' ? undefined : parseFloat(e.target.value) })} />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.crit_above')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.critAbove ?? ''} onChange={e => patchConfig(selected.id, { critAbove: e.target.value === '' ? undefined : parseFloat(e.target.value) })} />
                                        </div>
                                    </div>
                                )}

                                {(selected.type === 'indicator' || selected.type === 'pump' || selected.type === 'valve' || selected.type === 'motor' || selected.type === 'button' || BINARY_SYMBOLS.includes(selected.type)) && (
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.on_value')}</Label>
                                        <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.onValue ?? 1} onChange={e => patchConfig(selected.id, { onValue: numOr(e.target.value, 1) })} />
                                    </div>
                                )}

                                {(selected.type === 'lighting' || selected.type === 'conveyor') && (
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                        {([['warnValues', 'warn_values', '2'], ['faultValues', 'fault_values', '3']] as const).map(([key, label, usual]) => (
                                            <div key={key} className="grid gap-1">
                                                <Label className="text-xs">{tr(`synopticEditor.${label}`)}</Label>
                                                <NumberListInput key={selected.id} value={selected.config?.[key]}
                                                    placeholder={selected.type === 'lighting' ? usual : ''}
                                                    onChange={values => patchConfig(selected.id, { [key]: values })} />
                                            </div>
                                        ))}
                                    </div>
                                )}

                                {(selected.type === 'label' || selected.type === 'pipe' || selected.type === 'indicator' || selected.type === 'pump' || selected.type === 'valve' || selected.type === 'motor' || selected.type === 'button' || BINARY_SYMBOLS.includes(selected.type) || selected.type === 'bargraph') && (
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.color')}</Label>
                                        <input type="color" value={String(selected.config?.color ?? '#10b981')} onChange={e => patchConfig(selected.id, { color: e.target.value })} className="h-10 sm:h-8 w-full rounded border bg-transparent" />
                                    </div>
                                )}

                                {selected.type === 'label' && (
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.font_size')}</Label>
                                        <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.fontSize ?? 16} onChange={e => patchConfig(selected.id, { fontSize: parseInt(e.target.value) || 16 })} />
                                    </div>
                                )}

                                {/* ── colorOn / colorOff for binary widgets ── */}
                                {(selected.type === 'indicator' || selected.type === 'pump' || selected.type === 'valve' || selected.type === 'motor' || selected.type === 'button' || BINARY_SYMBOLS.includes(selected.type)) && (
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 pt-1 border-t">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.color_on')}</Label>
                                            <input type="color" value={String(selected.config?.colorOn ?? '#10b981')} onChange={e => patchConfig(selected.id, { colorOn: e.target.value })} className="h-10 sm:h-8 w-full rounded border bg-transparent" />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.color_off')}</Label>
                                            <input type="color" value={String(selected.config?.colorOff ?? '#475569')} onChange={e => patchConfig(selected.id, { colorOff: e.target.value })} className="h-10 sm:h-8 w-full rounded border bg-transparent" />
                                        </div>
                                    </div>
                                )}

                                {/* ── colorBands for numeric widgets ── */}
                                {(selected.type === 'value' || selected.type === 'gauge' || selected.type === 'bargraph' || selected.type === 'tank' || selected.type === 'silo') && (
                                    <div className="space-y-1 pt-1 border-t">
                                        <div className="flex items-center justify-between">
                                            <Label className="text-xs">{tr('synopticEditor.color_bands')}</Label>
                                            <Button variant="ghost" size="sm" className="h-9 sm:h-6 px-1 text-xs"
                                                onClick={() => {
                                                    const bands = [...((selected.config?.colorBands as Array<{above:number;color:string}>) ?? []), { above: 0, color: '#10b981' }];
                                                    patchConfig(selected.id, { colorBands: bands });
                                                }}>+ {tr('common.add')}</Button>
                                        </div>
                                        <p className="text-[10px] text-muted-foreground">{tr('synopticEditor.red_reserved')}</p>
                                        {((selected.config?.colorBands as Array<{above:number;color:string}>) ?? []).map((band, i) => (
                                            <div key={i} className="flex items-center gap-1">
                                                <input type="color" value={band.color} className="h-9 sm:h-6 w-8 rounded cursor-pointer border"
                                                    onChange={e => {
                                                        const bands = [...((selected.config?.colorBands as Array<{above:number;color:string}>) ?? [])];
                                                        bands[i] = { ...bands[i], color: e.target.value };
                                                        patchConfig(selected.id, { colorBands: bands });
                                                    }} />
                                                <span className="text-[10px] text-muted-foreground">≥</span>
                                                <Input type="number" className="h-9 sm:h-6 text-xs flex-1" value={band.above}
                                                    onChange={e => {
                                                        const bands = [...((selected.config?.colorBands as Array<{above:number;color:string}>) ?? [])];
                                                        bands[i] = { ...bands[i], above: parseFloat(e.target.value) || 0 };
                                                        patchConfig(selected.id, { colorBands: bands });
                                                    }} />
                                                <Button variant="ghost" size="icon" className="h-9 sm:h-6 w-9 sm:w-6 text-destructive"
                                                    onClick={() => {
                                                        const bands = ((selected.config?.colorBands as Array<{above:number;color:string}>) ?? []).filter((_, j) => j !== i);
                                                        patchConfig(selected.id, { colorBands: bands });
                                                    }}>×</Button>
                                            </div>
                                        ))}
                                    </div>
                                )}

                                {/* ── Value extras ── */}
                                {selected.type === 'value' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                            <div className="grid gap-1">
                                                <Label className="text-xs">{tr('synopticEditor.prefix')}</Label>
                                                <Input className="h-10 sm:h-8 text-xs" value={String(selected.config?.prefix ?? '')} onChange={e => patchConfig(selected.id, { prefix: e.target.value || undefined })} />
                                            </div>
                                            <div className="grid gap-1">
                                                <Label className="text-xs">{tr('synopticEditor.no_data_text')}</Label>
                                                <Input className="h-10 sm:h-8 text-xs" value={String(selected.config?.noDataText ?? '')} placeholder="—" onChange={e => patchConfig(selected.id, { noDataText: e.target.value || undefined })} />
                                            </div>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.background')}</Label>
                                            <input type="color" value={String(selected.config?.bgColor ?? '#0f172a')} onChange={e => patchConfig(selected.id, { bgColor: e.target.value })} className="h-10 sm:h-8 w-full rounded border bg-transparent" />
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-ts" checked={!!selected.config?.showTimestamp} onChange={e => patchConfig(selected.id, { showTimestamp: e.target.checked })} />
                                            <Label htmlFor="show-ts" className="text-xs cursor-pointer">{tr('synopticEditor.show_timestamp')}</Label>
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="blink-alarm" checked={!!selected.config?.blinkOnAlarm} onChange={e => patchConfig(selected.id, { blinkOnAlarm: e.target.checked })} />
                                            <Label htmlFor="blink-alarm" className="text-xs cursor-pointer">{tr('synopticEditor.blink_alarm')}</Label>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.secondary_tag')}</Label>
                                            <TagCombobox tags={tags} value={selected.config?.tagSecondary != null ? String(selected.config.tagSecondary) : 'none'} onChange={v => patchConfig(selected.id, { tagSecondary: v === 'none' ? undefined : Number(v) })} />
                                        </div>
                                    </div>
                                )}

                                {/* ── Gauge extras ── */}
                                {selected.type === 'gauge' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.arc_width')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.arcWidth ?? 9} onChange={e => patchConfig(selected.id, { arcWidth: parseInt(e.target.value) || 9 })} />
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-ticks" checked={!!selected.config?.showTicks} onChange={e => patchConfig(selected.id, { showTicks: e.target.checked })} />
                                            <Label htmlFor="show-ticks" className="text-xs cursor-pointer">{tr('synopticEditor.show_ticks')}</Label>
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-minmax" checked={!!selected.config?.showMinMax} onChange={e => patchConfig(selected.id, { showMinMax: e.target.checked })} />
                                            <Label htmlFor="show-minmax" className="text-xs cursor-pointer">{tr('synopticEditor.show_minmax')}</Label>
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-unit-g" checked={!!selected.config?.showUnit} onChange={e => patchConfig(selected.id, { showUnit: e.target.checked })} />
                                            <Label htmlFor="show-unit-g" className="text-xs cursor-pointer">{tr('synopticEditor.show_unit')}</Label>
                                        </div>
                                    </div>
                                )}

                                {/* ── Tank extras ── */}
                                {selected.type === 'tank' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.orientation')}</Label>
                                            <Select value={String(selected.config?.tankOrientation ?? 'vertical')} onValueChange={v => patchConfig(selected.id, { tankOrientation: v })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="vertical">{tr('synopticEditor.vertical')}</SelectItem>
                                                    <SelectItem value="horizontal">{tr('synopticEditor.horizontal')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-pct" checked={!!selected.config?.showPercentage} onChange={e => patchConfig(selected.id, { showPercentage: e.target.checked })} />
                                            <Label htmlFor="show-pct" className="text-xs cursor-pointer">{tr('synopticEditor.show_pct')}</Label>
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-val-t" checked={!!selected.config?.showValue} onChange={e => patchConfig(selected.id, { showValue: e.target.checked })} />
                                            <Label htmlFor="show-val-t" className="text-xs cursor-pointer">{tr('synopticEditor.show_eu_value')}</Label>
                                        </div>
                                    </div>
                                )}

                                {/* ── Pump/Motor extras ── */}
                                {(selected.type === 'pump' || selected.type === 'motor') && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-status" checked={!!selected.config?.showStatus} onChange={e => patchConfig(selected.id, { showStatus: e.target.checked })} />
                                            <Label htmlFor="show-status" className="text-xs cursor-pointer">{tr('synopticEditor.show_status')}</Label>
                                        </div>
                                        {selected.type === 'pump' && (
                                            <div className="grid gap-1">
                                                <Label className="text-xs">{tr('synopticEditor.spin_speed')}</Label>
                                                <Select value={String(selected.config?.spinSpeed ?? 'normal')} onValueChange={v => patchConfig(selected.id, { spinSpeed: v })}>
                                                    <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                    <SelectContent>
                                                        <SelectItem value="slow">{tr('synopticEditor.speed_slow')}</SelectItem>
                                                        <SelectItem value="normal">{tr('synopticEditor.speed_normal')}</SelectItem>
                                                        <SelectItem value="fast">{tr('synopticEditor.speed_fast')}</SelectItem>
                                                    </SelectContent>
                                                </Select>
                                            </div>
                                        )}
                                    </div>
                                )}

                                {/* ── Valve extras ── */}
                                {selected.type === 'valve' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.valve_type')}</Label>
                                            <Select value={String(selected.config?.valveType ?? 'butterfly')} onValueChange={v => patchConfig(selected.id, { valveType: v })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="butterfly">{tr('synopticEditor.valve_butterfly')}</SelectItem>
                                                    <SelectItem value="gate">{tr('synopticEditor.valve_gate')}</SelectItem>
                                                    <SelectItem value="ball">{tr('synopticEditor.valve_ball')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.position_tag')}</Label>
                                            <TagCombobox tags={tags} value={selected.config?.tagPosition != null ? String(selected.config.tagPosition) : 'none'} onChange={v => patchConfig(selected.id, { tagPosition: v === 'none' ? undefined : Number(v) })} />
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-pos" checked={!!selected.config?.showPosition} onChange={e => patchConfig(selected.id, { showPosition: e.target.checked })} />
                                            <Label htmlFor="show-pos" className="text-xs cursor-pointer">{tr('synopticEditor.show_position')}</Label>
                                        </div>
                                    </div>
                                )}

                                {/* ── Building services extras ── */}
                                {(selected.type === 'damper' || selected.type === 'coil') && (
                                    <div className="space-y-2 pt-1 border-t">
                                        {selected.type === 'coil' && (
                                            <div className="grid gap-1">
                                                <Label className="text-xs">{tr('synopticEditor.coil_type')}</Label>
                                                <Select value={String(selected.config?.coilType ?? 'heating')} onValueChange={v => patchConfig(selected.id, { coilType: v })}>
                                                    <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                    <SelectContent>
                                                        <SelectItem value="heating">{tr('synopticEditor.coil_heating')}</SelectItem>
                                                        <SelectItem value="cooling">{tr('synopticEditor.coil_cooling')}</SelectItem>
                                                    </SelectContent>
                                                </Select>
                                            </div>
                                        )}
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.position_tag')}</Label>
                                            <TagCombobox tags={tags} value={selected.config?.tagPosition != null ? String(selected.config.tagPosition) : 'none'} onChange={v => patchConfig(selected.id, { tagPosition: v === 'none' ? undefined : Number(v) })} />
                                            <span className="text-[10px] text-muted-foreground">{tr('synopticEditor.position_hint')}</span>
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-pos-hvac" checked={!!selected.config?.showPosition} onChange={e => patchConfig(selected.id, { showPosition: e.target.checked })} />
                                            <Label htmlFor="show-pos-hvac" className="text-xs cursor-pointer">{tr('synopticEditor.show_position')}</Label>
                                        </div>
                                    </div>
                                )}
                                {selected.type === 'duct' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.duct_type')}</Label>
                                            <Select value={String(selected.config?.ductType ?? 'supply')} onValueChange={v => patchConfig(selected.id, { ductType: v })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="supply">{tr('synopticEditor.duct_supply')}</SelectItem>
                                                    <SelectItem value="extract">{tr('synopticEditor.duct_extract')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.flow_tag')}</Label>
                                            <TagCombobox tags={tags} value={selected.config?.tagFlow != null ? String(selected.config.tagFlow) : 'none'} onChange={v => patchConfig(selected.id, { tagFlow: v === 'none' ? undefined : Number(v) })} />
                                        </div>
                                    </div>
                                )}

                                {/* ── Bargraph extras ── */}
                                {selected.type === 'bargraph' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="show-bar-val" checked={!!selected.config?.showBarValue} onChange={e => patchConfig(selected.id, { showBarValue: e.target.checked })} />
                                            <Label htmlFor="show-bar-val" className="text-xs cursor-pointer">{tr('synopticEditor.show_bar_value')}</Label>
                                        </div>
                                    </div>
                                )}

                                {/* ── Button extras ── */}
                                {selected.type === 'button' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.shape')}</Label>
                                            <Select value={String(selected.config?.buttonShape ?? 'rounded')} onValueChange={v => patchConfig(selected.id, { buttonShape: v })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="rounded">{tr('synopticEditor.shape_rounded')}</SelectItem>
                                                    <SelectItem value="rect">{tr('synopticEditor.shape_rect')}</SelectItem>
                                                    <SelectItem value="circle">{tr('synopticEditor.shape_circle')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.icon')}</Label>
                                            <Select value={String(selected.config?.buttonIcon ?? '')} onValueChange={v => patchConfig(selected.id, { buttonIcon: v || undefined })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue placeholder={tr('synopticEditor.icon_none')} /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="">{tr('synopticEditor.icon_none')}</SelectItem>
                                                    <SelectItem value="play">{tr('synopticEditor.icon_play')}</SelectItem>
                                                    <SelectItem value="stop">{tr('synopticEditor.icon_stop')}</SelectItem>
                                                    <SelectItem value="power">{tr('synopticEditor.icon_power')}</SelectItem>
                                                    <SelectItem value="reset">{tr('synopticEditor.icon_reset')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.confirm_text')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" value={String(selected.config?.confirmText ?? '')} placeholder={tr('synopticWidget.confirm_default')} onChange={e => patchConfig(selected.id, { confirmText: e.target.value || undefined })} />
                                        </div>
                                        <div className="grid gap-1 pt-1 border-t">
                                            <Label className="text-xs">{tr('synopticEditor.navigate_to')}</Label>
                                            <Select value={String(selected.config?.navigateSynopticId ?? 'none')}
                                                onValueChange={v => patchConfig(selected.id, { navigateSynopticId: v === 'none' ? undefined : Number(v) })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue placeholder={tr('synopticEditor.navigate_none')} /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="none">{tr('synopticEditor.navigate_none')}</SelectItem>
                                                    {synopticList.filter(s => s.id !== Number(id)).map(s => (
                                                        <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>
                                                    ))}
                                                </SelectContent>
                                            </Select>
                                        </div>
                                    </div>
                                )}

                                {/* ── Label extras ── */}
                                {selected.type === 'label' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.text_align')}</Label>
                                            <Select value={String(selected.config?.textAlign ?? 'center')} onValueChange={v => patchConfig(selected.id, { textAlign: v })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="left">{tr('synopticEditor.align_left')}</SelectItem>
                                                    <SelectItem value="center">{tr('synopticEditor.text_center')}</SelectItem>
                                                    <SelectItem value="right">{tr('synopticEditor.align_right')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                            <div className="flex items-center gap-2">
                                                <input type="checkbox" id="label-bold" checked={!!selected.config?.bold} onChange={e => patchConfig(selected.id, { bold: e.target.checked })} />
                                                <Label htmlFor="label-bold" className="text-xs cursor-pointer">{tr('synopticEditor.bold')}</Label>
                                            </div>
                                            <div className="flex items-center gap-2">
                                                <input type="checkbox" id="label-italic" checked={!!selected.config?.italic} onChange={e => patchConfig(selected.id, { italic: e.target.checked })} />
                                                <Label htmlFor="label-italic" className="text-xs cursor-pointer">{tr('synopticEditor.italic')}</Label>
                                            </div>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.background')}</Label>
                                            <input type="color" value={String(selected.config?.labelBgColor ?? '#00000000')} onChange={e => patchConfig(selected.id, { labelBgColor: e.target.value })} className="h-10 sm:h-8 w-full rounded border bg-transparent" />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.label_tag', { placeholder: '{{value}}' })}</Label>
                                            <TagCombobox tags={tags} value={selected.config?.tagBinding != null ? String(selected.config.tagBinding) : 'none'} onChange={v => patchConfig(selected.id, { tagBinding: v === 'none' ? undefined : Number(v) })} />
                                        </div>
                                    </div>
                                )}

                                {/* ── Pipe extras ── */}
                                {selected.type === 'pipe' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="flow-enabled" checked={!!selected.config?.flowEnabled} onChange={e => patchConfig(selected.id, { flowEnabled: e.target.checked })} />
                                            <Label htmlFor="flow-enabled" className="text-xs cursor-pointer">{tr('synopticEditor.flow_enabled')}</Label>
                                        </div>
                                        {selected.config?.flowEnabled && (
                                            <>
                                                <div className="grid gap-1">
                                                    <Label className="text-xs">{tr('synopticEditor.flow_tag')}</Label>
                                                    <TagCombobox tags={tags} value={selected.config?.tagFlow != null ? String(selected.config.tagFlow) : 'none'} onChange={v => patchConfig(selected.id, { tagFlow: v === 'none' ? undefined : Number(v) })} />
                                                </div>
                                                <div className="grid gap-1">
                                                    <Label className="text-xs">{tr('synopticEditor.flow_direction')}</Label>
                                                    <Select value={String(selected.config?.flowDirection ?? 'right')} onValueChange={v => patchConfig(selected.id, { flowDirection: v })}>
                                                        <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                        <SelectContent>
                                                            <SelectItem value="right">{tr('synopticEditor.dir_right')}</SelectItem>
                                                            <SelectItem value="left">{tr('synopticEditor.dir_left')}</SelectItem>
                                                            <SelectItem value="down">{tr('synopticEditor.dir_down')}</SelectItem>
                                                            <SelectItem value="up">{tr('synopticEditor.dir_up')}</SelectItem>
                                                        </SelectContent>
                                                    </Select>
                                                </div>
                                                <div className="grid gap-1">
                                                    <Label className="text-xs">{tr('synopticEditor.flow_color')}</Label>
                                                    <input type="color" value={String(selected.config?.flowColor ?? '#ffffff')} onChange={e => patchConfig(selected.id, { flowColor: e.target.value })} className="h-10 sm:h-8 w-full rounded border bg-transparent" />
                                                </div>
                                            </>
                                        )}
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.pipe_width')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.strokeWidth ?? 20} onChange={e => patchConfig(selected.id, { strokeWidth: parseInt(e.target.value) || 20 })} />
                                        </div>
                                    </div>
                                )}

                                {/* ── Image extras ── */}
                                {selected.type === 'image' && (
                                    <div className="space-y-2 pt-1 border-t">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.image')}</Label>
                                            <input type="file" accept="image/*" className="text-xs text-muted-foreground"
                                                onChange={(e) => {
                                                    const file = e.target.files?.[0];
                                                    if (!file) return;
                                                    const reader = new FileReader();
                                                    reader.onload = (ev) => { patchConfig(selected.id, { imageUrl: ev.target?.result as string }); };
                                                    reader.readAsDataURL(file);
                                                }} />
                                            {selected.config?.imageUrl && <span className="text-[10px] text-emerald-400">✓ {tr('synopticEditor.image_loaded')}</span>}
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.image_url')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" placeholder="https://..." value={String(selected.config?.imageUrl ?? '')} onChange={e => patchConfig(selected.id, { imageUrl: e.target.value || undefined })} />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.image_fit')}</Label>
                                            <Select value={String(selected.config?.imageObjectFit ?? 'fill')} onValueChange={v => patchConfig(selected.id, { imageObjectFit: v })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="fill">{tr('synopticEditor.fit_fill')}</SelectItem>
                                                    <SelectItem value="contain">{tr('synopticEditor.fit_contain')}</SelectItem>
                                                    <SelectItem value="cover">{tr('synopticEditor.fit_cover')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.opacity')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" min={0} max={100} value={selected.config?.opacity ?? 100} onChange={e => patchConfig(selected.id, { opacity: parseInt(e.target.value) || 100 })} />
                                        </div>
                                    </div>
                                )}

                                {/* ── Clock config ── */}
                                {selected.type === 'clock' && (
                                    <div className="grid gap-2">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.font_size_px')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.fontSize ?? 22} onChange={e => patchConfig(selected.id, { fontSize: parseInt(e.target.value) || 22 })} />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.clock_format')}</Label>
                                            <Select value={selected.config?.clockFormat ?? '24h'} onValueChange={v => patchConfig(selected.id, { clockFormat: v })}>
                                                <SelectTrigger className="h-10 sm:h-8 text-xs"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="24h">{tr('synopticEditor.clock_24h')}</SelectItem>
                                                    <SelectItem value="12h">{tr('synopticEditor.clock_12h')}</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="clock-show-date" checked={selected.config?.showDate !== false} onChange={e => patchConfig(selected.id, { showDate: e.target.checked })} />
                                            <Label htmlFor="clock-show-date" className="text-xs cursor-pointer">{tr('synopticEditor.show_date')}</Label>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.text_color')}</Label>
                                            <div className="flex gap-2 items-center">
                                                <input type="color" value={selected.config?.color ?? '#e2e8f0'} onChange={e => patchConfig(selected.id, { color: e.target.value })} className="h-10 sm:h-8 w-10 rounded border border-input cursor-pointer" />
                                                <Input className="h-10 sm:h-8 text-xs flex-1" value={selected.config?.color ?? '#e2e8f0'} onChange={e => patchConfig(selected.id, { color: e.target.value })} />
                                            </div>
                                        </div>
                                    </div>
                                )}

                                {/* ── Setpoint config ── */}
                                {selected.type === 'setpoint' && (
                                    <div className="grid gap-2">
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.font_size_px')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.config?.fontSize ?? 22} onChange={e => patchConfig(selected.id, { fontSize: parseInt(e.target.value) || 22 })} />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.unit_long')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" placeholder={tr('synopticEditor.unit_placeholder')} value={selected.config?.unit ?? ''} onChange={e => patchConfig(selected.id, { unit: e.target.value })} />
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.decimals')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" min={0} max={6} value={selected.config?.decimals ?? 2} onChange={e => { const d = parseInt(e.target.value, 10); patchConfig(selected.id, { decimals: Number.isNaN(d) ? 2 : Math.min(6, Math.max(0, d)) }); }} />
                                        </div>
                                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                            <div className="grid gap-1">
                                                <Label className="text-xs">Min</Label>
                                                <Input className="h-10 sm:h-8 text-xs" type="number" placeholder="—" value={selected.config?.spMin ?? ''} onChange={e => patchConfig(selected.id, { spMin: e.target.value === '' ? undefined : parseFloat(e.target.value) })} />
                                            </div>
                                            <div className="grid gap-1">
                                                <Label className="text-xs">Max</Label>
                                                <Input className="h-10 sm:h-8 text-xs" type="number" placeholder="—" value={selected.config?.spMax ?? ''} onChange={e => patchConfig(selected.id, { spMax: e.target.value === '' ? undefined : parseFloat(e.target.value) })} />
                                            </div>
                                        </div>
                                        <div className="grid gap-1">
                                            <Label className="text-xs">{tr('synopticEditor.sp_step')}</Label>
                                            <Input className="h-10 sm:h-8 text-xs" type="number" min={0} step="any" placeholder="1" value={selected.config?.spStep ?? ''} onChange={e => patchConfig(selected.id, { spStep: e.target.value === '' ? undefined : parseFloat(e.target.value) })} />
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <input type="checkbox" id="sp-confirm-write" checked={!!selected.config?.confirmWrite} onChange={e => patchConfig(selected.id, { confirmWrite: e.target.checked })} />
                                            <Label htmlFor="sp-confirm-write" className="text-xs cursor-pointer">{tr('synopticEditor.confirm_write')}</Label>
                                        </div>
                                    </div>
                                )}

                                {/* ── Alarm blink for all tag-bound widgets ── */}
                                {WIDGET_CATALOG.find(c => c.type === selected.type)?.needsTag && (
                                    <div className="flex items-center gap-2 pt-1 border-t">
                                        <input type="checkbox" id="blink-alarm-all" checked={!!selected.config?.blinkOnAlarm} onChange={e => patchConfig(selected.id, { blinkOnAlarm: e.target.checked })} />
                                        <Label htmlFor="blink-alarm-all" className="text-xs cursor-pointer">{tr('synopticEditor.blink_alarm')}</Label>
                                    </div>
                                )}

                                {/* Z-order */}
                                <div className="flex gap-1 pt-1 border-t">
                                    <Button variant="outline" size="sm" className="flex-1 h-9 sm:h-7 text-xs"
                                        onClick={() => setWidgets(prev => {
                                            const idx = prev.findIndex(w => w.id === selected.id);
                                            if (idx <= 0) return prev;
                                            const next = [...prev];
                                            [next[idx - 1], next[idx]] = [next[idx], next[idx - 1]];
                                            // Undoable, like every other edit.
                                            return next;
                                        })}>↓ {tr('synopticEditor.send_backward')}</Button>
                                    <Button variant="outline" size="sm" className="flex-1 h-9 sm:h-7 text-xs"
                                        onClick={() => setWidgets(prev => {
                                            const idx = prev.findIndex(w => w.id === selected.id);
                                            if (idx >= prev.length - 1) return prev;
                                            const next = [...prev];
                                            [next[idx], next[idx + 1]] = [next[idx + 1], next[idx]];
                                            return next;
                                        })}>↑ {tr('synopticEditor.bring_forward')}</Button>
                                </div>

                                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.width')}</Label>
                                        <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.w} onChange={e => patchWidget(selected.id, { w: Math.max(SNAP, Math.round(numOr(e.target.value, selected.w))) })} />
                                    </div>
                                    <div className="grid gap-1">
                                        <Label className="text-xs">{tr('synopticEditor.height')}</Label>
                                        <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.h} onChange={e => patchWidget(selected.id, { h: Math.max(SNAP, Math.round(numOr(e.target.value, selected.h))) })} />
                                    </div>
                                    <div className="grid gap-1">
                                        <Label className="text-xs">X</Label>
                                        <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.x} onChange={e => patchWidget(selected.id, { x: parseInt(e.target.value) || 0 })} />
                                    </div>
                                    <div className="grid gap-1">
                                        <Label className="text-xs">Y</Label>
                                        <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.y} onChange={e => patchWidget(selected.id, { y: parseInt(e.target.value) || 0 })} />
                                    </div>
                                    <div className="grid gap-1 col-span-2">
                                        <Label className="text-xs">{tr('synopticEditor.rotation')}</Label>
                                        <Input className="h-10 sm:h-8 text-xs" type="number" value={selected.rotation ?? 0} onChange={e => patchWidget(selected.id, { rotation: parseInt(e.target.value) || 0 })} />
                                    </div>
                                </div>
                            </div>
                        )}
                    </div>
                )}
            </div>
        </div>
    );
};

export default SynopticEditorPage;
