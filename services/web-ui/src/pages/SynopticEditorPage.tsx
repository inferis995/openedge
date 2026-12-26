import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useParams, useNavigate } from 'react-router-dom';
import {
    AlertTriangle, ArrowLeft, Check, Loader2, Maximize2, Monitor, Pencil, Pin, PinOff, Redo, Save, Undo,
} from '@/components/icons';
import { synopticsApi, Synoptic, SynopticWidget } from '@/api/synoptics';
import { tagsApi } from '@/api/tags';
import { alarmsApi } from '@/api/alarms';
import { TagWithHierarchy } from '@/types/trend';
import { valueLabel } from '@/lib/format';
import { type HtmlBinding, type HtmlCommand, type HtmlCommandResult, type HtmlRequest } from '@/components/synoptics/HtmlWidget';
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
import { IconButton } from '@/components/ui/icon-button';
import { MoreActions } from '@/components/ui/more-actions';
import { StatusBadge } from '@/components/ui/status-badge';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { cn } from '@/lib/utils';
import { SynopticWidgetView, LiveValue } from '@/components/synoptics/SynopticWidget';
import { currentWidget, WIDGET_CATALOG } from '@/components/synoptics/widgetCatalog';
import { plantScreen } from '@/components/synoptics/plantColors';
import { ReadingList } from '@/components/synoptics/ReadingList';
import { PageProperties } from '@/components/synoptics/editor/PageProperties';
import { SelectionTools } from '@/components/synoptics/editor/SelectionTools';
import { WidgetPalette } from '@/components/synoptics/editor/WidgetPalette';
import { WidgetProperties } from '@/components/synoptics/editor/WidgetProperties';
import { toast } from 'sonner';
import { useTranslation } from 'react-i18next';
import i18n from '@/i18n';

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

// What a save writes: the drawing and the page it is on.
const contentOf = (s: Synoptic | null, widgets: SynopticWidget[]) =>
    JSON.stringify([s?.name, s?.background_color, s?.canvas_w, s?.canvas_h, widgets]);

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
    const [conflict, setConflict] = useState<'conflict' | 'name_taken' | null>(null);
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

    // Whether there is a step back or forward: the refs above cannot say it to
    // the two buttons.
    const [steps, setSteps] = useState({ undo: false, redo: false });
    const showSteps = useCallback(() => setSteps({
        undo: historyIdxRef.current > 0,
        redo: historyIdxRef.current < historyRef.current.length - 1,
    }), []);

    const pushHistory = useCallback((state: SynopticWidget[]) => {
        historyRef.current = historyRef.current.slice(0, historyIdxRef.current + 1);
        historyRef.current.push(JSON.parse(JSON.stringify(state)));
        if (historyRef.current.length > 50) historyRef.current.shift();
        else historyIdxRef.current++;
        showSteps();
    }, [showSteps]);
    // Set while undo/redo applies a snapshot, so applying it is not recorded.
    const replayingRef = useRef(false);

    const stepTo = useCallback((offset: -1 | 1) => {
        const to = historyIdxRef.current + offset;
        if (to < 0 || to >= historyRef.current.length) return;
        historyIdxRef.current = to;
        replayingRef.current = true;
        setWidgets(JSON.parse(JSON.stringify(historyRef.current[to])));
        setSelectedIds([]);
        showSteps();
    }, [showSteps]);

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
    const [savedJson, setSavedJson] = useState('');
    // The preview shows the drawing as it is, saved or not.
    const dirty = useMemo(() => synoptic != null && savedJson !== '' && contentOf(synoptic, widgets) !== savedJson, [widgets, synoptic, savedJson]);
    const askLeave = useCallback(() => confirmAction({
        title: tr('synopticEditor.leave_title'), description: tr('synopticEditor.leave_desc'),
        confirmLabel: tr('synopticEditor.leave'), destructive: true,
    }), [tr]);
    useEffect(() => {
        if (!dirty) return;
        const onBeforeUnload = (e: BeforeUnloadEvent) => { e.preventDefault(); e.returnValue = ''; };
        // Links elsewhere in the app (sidebar, breadcrumb): asked before the
        // router acts, in the capture phase.
        let leaving = false;
        const onClick = (e: MouseEvent) => {
            const a = (e.target as HTMLElement | null)?.closest?.('a[href]') as HTMLAnchorElement | null;
            if (leaving || !a || a.target === '_blank' || e.defaultPrevented) return;
            e.preventDefault();
            e.stopPropagation();
            void askLeave().then(ok => {
                if (!ok) return;
                leaving = true;
                // The click again, with all it does. A menu that closed for the
                // question took its link away: only the address is left.
                if (a.isConnected) a.click();
                else navigate(a.pathname + a.search + a.hash);
                leaving = false;
            });
        };
        window.addEventListener('beforeunload', onBeforeUnload);
        window.addEventListener('click', onClick, true);
        return () => {
            window.removeEventListener('beforeunload', onBeforeUnload);
            window.removeEventListener('click', onClick, true);
        };
    }, [dirty, askLeave, navigate]);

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
    // widget bound to a tag with no live update yet showed "–" even when the
    // server holds a last-known value. One batch call fills them in; live
    // updates override afterwards.
    const [shadowValues, setShadowValues] = useState<Map<number, LiveValue>>(new Map());
    useEffect(() => {
        if (isEdit || canvasTagIds.size === 0) return;
        let ignore = false;
        tagsApi.getShadows([...canvasTagIds]).then(shadows => {
            if (ignore) return;
            const m = new Map<number, LiveValue>();
            shadows.forEach(s => { m.set(s.tag_id, { value: s.value, quality: s.quality, reason: s.reason, timestamp: s.ts }); });
            setShadowValues(m);
        }).catch(() => { /* live only */ });
        return () => { ignore = true; };
    }, [isEdit, canvasTagIds]);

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
        setConflict(null);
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
                const initial = Array.isArray(s.layout) ? s.layout.map(currentWidget) : [];
                setWidgets(initial);
                setSavedJson(contentOf(s, initial));
                historyRef.current = [JSON.parse(JSON.stringify(initial))];
                historyIdxRef.current = 0;
                replayingRef.current = true;
                showSteps();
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
    }, [id, showSteps]);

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
            // The editor leaves the drawing some room around it.
            const availW = box.clientWidth - (isEdit ? 34 : 4);
            // What is left of the viewport under the canvas's own top edge,
            // with room for the toolbar and page padding.
            const availH = Math.max(240, window.innerHeight - box.getBoundingClientRect().top - (isEdit ? 88 : 24));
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
        // return BAD-quality null so widgets show "–" / grey / off state.
        if (!v) return { value: null, quality: 2 };
        // With the socket down the last values stay on screen; they are no
        // longer live, and showing them as good made a frozen page look fine.
        const quality = wsConnected ? v.quality : Math.max(v.quality, 1);
        return { ...v, quality };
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
    const onWrite = useCallback(async (tagId: number, value: number): Promise<boolean> => {
        if (mode !== 'view') return false;
        const { confirmed } = await tagsApi.writeTag(tagId, value);
        if (!confirmed) toast.warning(tr('tagWrite.unconfirmed_title'), { description: tr('tagWrite.unconfirmed_text') });
        return confirmed;
    }, [mode, tr]);

    // BACnet tags: their commands stay in the point's priority array until
    // released, so their setpoints offer Release.
    const bacnetTagIds = useMemo(() => new Set(tags.filter(t => t.driver_type === 'BACNET_IP').map(t => t.id)), [tags]);
    const onRelease = useCallback(async (tagId: number): Promise<boolean> => {
        if (mode !== 'view') return false;
        const tag = tags.find(t => t.id === tagId);
        const name = tag?.alias || tag?.code || `#${tagId}`;
        const ok = await confirmAction({ title: tr('synopticEditor.html_cmd_release_title', { name }), description: tr('synopticEditor.html_cmd_release_desc'), confirmLabel: tr('synopticEditor.html_cmd_confirm') });
        if (!ok) throw new Error(tr('common.cancel'));
        const { confirmed } = await tagsApi.releaseTag(tagId);
        if (!confirmed) toast.warning(tr('tagWrite.unconfirmed_title'), { description: tr('tagWrite.unconfirmed_text') });
        return confirmed;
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
            const { confirmed } = command.kind === 'write'
                ? await tagsApi.writeTag(binding.tagId, value as number | boolean | string) : await tagsApi.releaseTag(binding.tagId);
            return { ok: true, message: confirmed ? 'confirmed' : 'sent, not confirmed' };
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
        // Beside the one added before, not exactly on top of it.
        let at = 40;
        while (widgets.some(o => o.x === at && o.y === at) && at < 400) at += SNAP * 2;
        const w: SynopticWidget = {
            id: uid(), type, x: at, y: at, w: meta.defaultW, h: meta.defaultH,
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
        // A number still being typed is passed on when its field is left, and
        // selecting a widget takes the field away before that.
        (document.activeElement as HTMLElement | null)?.blur();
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
                'input,textarea,select,[contenteditable="true"],[role="listbox"],[role="option"],[role="combobox"],[role="menu"],[role="dialog"]')) return;
            // On a button only those with Ctrl, which it has no use for.
            if (target?.closest?.('button') && !(e.ctrlKey || e.metaKey)) return;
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
                stepTo(-1);
            } else if ((e.ctrlKey || e.metaKey) && (e.key === 'y' || (e.key === 'z' && e.shiftKey))) {
                e.preventDefault();
                stepTo(1);
            }
        };
        window.addEventListener('keydown', handler);
        return () => window.removeEventListener('keydown', handler);
    }, [isEdit, selectedIds, widgets, stepTo]);

    const handleSave = async () => {
        if (!synoptic) return;
        setIsSaving(true);
        setSaveStatus('idle');
        setConflict(null);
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
            setSavedJson(contentOf(synoptic, widgets));
            setSaveStatus('ok');
            clearTimeout(saveTimer.current);
            saveTimer.current = setTimeout(() => setSaveStatus('idle'), 2500);
        } catch (e) {
            const status = (e as { response?: { status?: number; data?: { error?: string } } })?.response?.status;
            if (status === 409) {
                // Deliberately sticky: no auto-dismiss, and the layout stays on
                // screen so the work can be copied out before reloading.
                // The other 409 is a name in use: reloading would only lose the work.
                const reason = (e as { response?: { data?: { error?: string } } }).response?.data?.error ?? '';
                setConflict(reason.includes('already exists') ? 'name_taken' : 'conflict');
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

    const patchPage = (patch: Partial<Synoptic>) => setSynoptic(s => (s ? { ...s, ...patch } : s));
    const leave = async () => { if (!dirty || await askLeave()) navigate('/synoptics'); };
    // One place up or down among the widgets: the later one is drawn over.
    const move = (wid: string, by: -1 | 1) => setWidgets(prev => {
        const from = prev.findIndex(w => w.id === wid);
        const to = from + by;
        if (from < 0 || to < 0 || to >= prev.length) return prev;
        const next = [...prev];
        [next[from], next[to]] = [next[to], next[from]];
        return next;
    });
    const duplicate = (w: SynopticWidget) => {
        const copy = { ...w, id: uid(), x: w.x + SNAP * 2, y: w.y + SNAP * 2 };
        setWidgets(prev => [...prev, copy]);
        setSelectedIds([copy.id]);
    };
    const toggleFullscreen = () => {
        if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
        else document.documentElement.requestFullscreen().catch(() => {});
    };

    // The dots of the grid stay as big, and about as far apart, at any scale.
    const dot = 0.8 / scale, grid = SNAP * (scale < 0.4 ? 4 : 2);
    const canvas = (
        <div ref={canvasWrapRef}
            className={cn('overflow-auto', isEdit
                ? 'flex min-h-0 flex-1 bg-secondary p-4'
                : ['rounded-lg border bg-card p-0.5', mobileList && 'hidden sm:block'])}>
            <div className={cn('relative shrink-0', isEdit ? 'm-auto' : 'mx-auto')}
                style={{ width: synoptic.canvas_w * scale, height: synoptic.canvas_h * scale }}
                onClick={() => isEdit && setSelectedIds([])}>
                <div
                    className={cn('absolute top-0 left-0 origin-top-left', isEdit && 'outline outline-border', plantScreen(synoptic.background_color))}
                    style={{
                        width: synoptic.canvas_w, height: synoptic.canvas_h, transform: `scale(${scale})`,
                        background: synoptic.background_color,
                        backgroundImage: isEdit ? `radial-gradient(circle, hsl(var(--plant-idle) / 0.6) ${dot}px, transparent ${dot}px)` : undefined,
                        backgroundSize: isEdit ? `${grid}px ${grid}px` : undefined,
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
                                    title={tr('synopticEditor.alarm_badge')}
                                    aria-label={tr('synopticEditor.alarm_badge')}
                                    className="absolute -top-1 -right-1 z-10 flex size-6 items-center justify-center rounded-sm bg-destructive text-destructive-foreground"
                                ><AlertTriangle size={16} /></button>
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
                                    background: 'hsl(var(--card))',
                                    border: '1.5px solid hsl(var(--primary))',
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
    );

    if (!isEdit) {
        return (
            <div className="space-y-4">
                <div className="flex items-center gap-2 sm:gap-3">
                    <IconButton icon={ArrowLeft} label={tr('synopticEditor.back_to_list')} className="-ml-2 shrink-0" onClick={leave} />
                    <h1 className="min-w-0 flex-1 text-xl font-semibold sm:truncate sm:text-2xl">{synoptic.name}</h1>
                    <StatusBadge tone={wsConnected ? 'good' : 'warning'} className="max-sm:hidden">
                        {tr(wsConnected ? 'synopticEditor.live' : 'synopticEditor.offline')}
                    </StatusBadge>
                    <MoreActions actions={[
                        { id: 'pin', label: tr(isPinned ? 'synopticEditor.unpin' : 'synopticEditor.pin'), icon: isPinned ? PinOff : Pin, onSelect: () => togglePin(synoptic.id) },
                        { id: 'fullscreen', label: tr('synopticEditor.fullscreen'), icon: Maximize2, onSelect: toggleFullscreen },
                    ]} />
                    {isAdmin() && (
                        <Button variant="outline" className="max-sm:w-10 max-sm:px-0" aria-label={tr('common.edit')} onClick={() => navigate(`/synoptics/${synoptic.id}/edit`)}>
                            <Pencil size={16} aria-hidden /> <span className="max-sm:hidden">{tr('common.edit')}</span>
                        </Button>
                    )}
                </div>
                {/* The drawing fits a phone at a quarter of its size, too small
                    to be read: the same data as a list is one tap away. */}
                <div className="flex items-center gap-3 sm:hidden">
                    <Tabs value={mobileList ? 'list' : 'drawing'} onValueChange={v => setMobileList(v === 'list')} className="min-w-0 flex-1">
                        <TabsList>
                            <TabsTrigger value="drawing">{tr('synopticEditor.show_diagram')}</TabsTrigger>
                            <TabsTrigger value="list">{tr('synopticEditor.show_values')}</TabsTrigger>
                        </TabsList>
                    </Tabs>
                    <StatusBadge tone={wsConnected ? 'good' : 'warning'}>{tr(wsConnected ? 'synopticEditor.live' : 'synopticEditor.offline')}</StatusBadge>
                </div>
                {mobileList && <ReadingList className="sm:hidden" widgets={widgets} tags={tags} valueOf={tagValue} />}
                {canvas}
            </div>
        );
    }

    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <div className="flex min-w-0 flex-1 basis-60 items-center gap-2">
                    <IconButton icon={ArrowLeft} label={tr('synopticEditor.back_to_list')} className="-ml-2 shrink-0" onClick={leave} />
                    <h1 className="min-w-0 truncate text-xl font-semibold">{synoptic.name}</h1>
                </div>
                <span role="status" className="text-sm text-muted-foreground">
                    {saveStatus === 'ok' && <span className="flex items-center gap-1 text-foreground"><Check size={16} aria-hidden /> {tr('common.saved')}</span>}
                    {saveStatus === 'error' && <span className="flex items-center gap-1 font-medium text-status-critical"><AlertTriangle size={16} aria-hidden /> {tr('synopticEditor.save_failed')}</span>}
                    {saveStatus === 'idle' && dirty && tr('synopticEditor.unsaved')}
                </span>
                <div className="flex items-center">
                    <IconButton icon={Undo} label={tr('synopticEditor.undo')} disabled={!steps.undo} onClick={() => stepTo(-1)} />
                    <IconButton icon={Redo} label={tr('synopticEditor.redo')} disabled={!steps.redo} onClick={() => stepTo(1)} />
                </div>
                <div className="flex items-center gap-2">
                    <Button variant="outline" onClick={() => navigate(`/synoptics/${synoptic.id}`)}>
                        <Monitor size={16} aria-hidden /> {tr('synopticEditor.preview')}
                    </Button>
                    <Button onClick={handleSave} disabled={isSaving}>
                        {isSaving ? <Loader2 size={16} className="animate-spin" aria-hidden /> : <Save size={16} aria-hidden />} {tr('common.save')}
                    </Button>
                </div>
            </div>

            {/* Stays until it is acted on: the drawing on screen has not been saved. */}
            {conflict && (
                <div role="alert" className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-status-warning/40 bg-status-warning/10 px-4 py-2 text-sm">
                    <span className="flex items-center gap-2"><AlertTriangle size={18} className="shrink-0 text-status-warning" aria-hidden /> {tr(`synopticEditor.${conflict}`)}</span>
                    {conflict === 'conflict' && <Button variant="outline" size="sm" onClick={() => window.location.reload()}>{tr('synopticEditor.reload')}</Button>}
                </div>
            )}

            {/* A drawing table: what can be put on the page, the page, what is
                selected. On a desktop it takes the height there is and each
                part scrolls by itself, so the drawing never leaves the screen. */}
            <div className="flex flex-col overflow-hidden rounded-lg border bg-card lg:h-[calc(100dvh-9.75rem)] lg:flex-row">
                <aside aria-label={tr('synopticEditor.palette')} className="order-2 shrink-0 border-t lg:order-none lg:w-56 lg:overflow-y-auto lg:border-r lg:border-t-0">
                    <WidgetPalette onAdd={addWidget} />
                </aside>
                <div className="order-1 flex min-h-0 min-w-0 flex-1 flex-col lg:order-none">
                    {canvas}
                    <p className="flex flex-wrap items-center gap-x-4 border-t px-3 py-1.5 text-xs text-muted-foreground">
                        <span className="tabular-nums">{synoptic.canvas_w} x {synoptic.canvas_h}</span>
                        <span className="tabular-nums">{Math.round(scale * 100)}%</span>
                        <span className="ml-auto max-lg:hidden">{tr('synopticEditor.shortcuts')}</span>
                    </p>
                </div>
                <aside aria-label={tr('synopticEditor.properties')} className="order-3 shrink-0 border-t lg:order-none lg:w-76 lg:overflow-y-auto lg:border-l lg:border-t-0">
                    {selectedIds.length > 1 ? (
                        <SelectionTools selected={widgets.filter(w => selectedIds.includes(w.id))}
                            onRemove={() => removeWidgets(selectedIds)}
                            onArrange={moved => {
                                const byId = new Map(moved.map(w => [w.id, w]));
                                setWidgets(prev => prev.map(w => byId.get(w.id) ?? w));
                            }} />
                    ) : selected ? (
                        <WidgetProperties key={selected.id} widget={selected} tags={tags} areaId={synoptic.area_id ?? null} gridStep={SNAP}
                            pages={synopticList.filter(s => s.id !== Number(id))}
                            onBind={v => handleTagBind(selected.id, v)}
                            onPatch={patch => patchWidget(selected.id, patch)}
                            onConfig={patch => patchConfig(selected.id, patch)}
                            onDuplicate={() => duplicate(selected)}
                            onLock={() => patchWidget(selected.id, { locked: !selected.locked })}
                            onRemove={() => removeWidget(selected.id)}
                            onBackward={() => move(selected.id, -1)}
                            onForward={() => move(selected.id, 1)} />
                    ) : (
                        <PageProperties synoptic={synoptic} onChange={patchPage} />
                    )}
                </aside>
            </div>
        </div>
    );
};

export default SynopticEditorPage;
