import 'maplibre-gl/dist/maplibre-gl.css';
import { startTransition, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router-dom';
import { Map as MapGL, Marker, Popup, NavigationControl, Source, Layer, type MapRef } from 'react-map-gl/maplibre';
import { setWorkerUrl, type MapGeoJSONFeature } from 'maplibre-gl';
import mapWorkerUrl from 'maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url';
import type { LineLayerSpecification, FillLayerSpecification, StyleSpecification } from 'maplibre-gl';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { agoParts, shortTagNames } from '@/lib/format';
import { formatTagValue } from '@/components/tags/page/tagValue';
import { predictPositions } from '@/lib/predictPosition';
import { useThemeStore } from '@/stores/useThemeStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { useGateways } from '@/hooks/useGateways';
import { useAreas } from '@/hooks/useAreas';
import { useSites } from '@/hooks/useSites';
import { past, useNotLive } from '@/hooks/useNotLive';
import { useRealtime } from '@/hooks/useRealtime';
import { tagsApi } from '@/api/tags';
import type { TagShadow, TagValue } from '@/api/tags';
import type { Tag, Gateway, Area } from '@/types';
import { gatewaysApi } from '@/api/gateways';
import { areasApi } from '@/api/areas';
import { parseCoords, formatCoord, searchPlace, type PlaceResult } from '@/lib/coords';
import { AlertTriangle, ArrowDown, ArrowUp, Hand } from '@/components/icons';
import { HistoryChart } from '@/components/trend/HistoryChart';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';
import { useChartTheme } from '@/hooks/useChartTheme';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { gatewayName } from '@/lib/gatewayDrivers';
import { qualityHint } from '@/lib/quality';
import type { StatusTone } from '@/lib/status';
import { trendUrl } from '@/lib/trendView';
import { cn } from '@/lib/utils';

// The library looks for its worker beside its own file, by a name the build
// changes: without this no line or area is drawn on the map.
setWorkerUrl(mapWorkerUrl);

// Basemap Esri in versione raster: le tile PNG si vedono ovunque
// (mobile incluso). Chiara col tema chiaro, scura col tema scuro.
function basemapStyle(dark: boolean): StyleSpecification {
    const base = dark ? 'World_Dark_Gray_Base' : 'World_Light_Gray_Base';
    return {
        version: 8,
        sources: {
            cartobase: {
                type: 'raster',
                tiles: [
                    `https://server.arcgisonline.com/ArcGIS/rest/services/Canvas/${base}/MapServer/tile/{z}/{y}/{x}`,
                ],
                tileSize: 256,
                maxzoom: 16,
                attribution: '© Esri, HERE, Garmin, © OpenStreetMap contributors',
            },
        },
        layers: [{ id: 'basemap', type: 'raster', source: 'cartobase' }],
    };
}
// Centro iniziale: Calabria.
const CALABRIA_CENTER: [number, number] = [16.6, 39.3];
// Oltre questo zoom il gateway apre la vista dettaglio con le pill dei tag.
const DETAIL_ZOOM = 13;
// Framing the pins stops just before their values open: a compact plant is as large
// as it can be without the tables covering one another.
const CLOSEST_FIT = DETAIL_ZOOM - 0.1;
// Pill visibili prima del «+N altri».
const MAX_PILLS = 7;

// Stato vivo di un tag nella vista dettaglio: valore corrente (ombre + realtime)
// e ultimi valori visti, per la micro-freccia di tendenza.
interface TagLive {
    value: TagValue;
    quality: number;
    reason?: string;
    ts: number;
    history: TagValue[];
}

/** What to say beside a value: why it is not good, or that a person put it there. */
const noteOf = (t: TFunction, live: TagLive | undefined): string | undefined =>
    live && (live.quality !== 0 || live.reason === 'manual') ? qualityHint(t, live.quality, live.reason) : undefined;

type PinState = 'online' | 'offline' | 'alarm' | 'never';
/** A gateway switched off on purpose is not one that stopped answering. */
const pinState = ({ enabled, connection_status: status }: Pick<Gateway, 'enabled' | 'connection_status'>): PinState => {
    if (enabled === false) return 'never';
    if (status === 'error') return 'offline'; // its driver runs, and its device does not answer
    return status === 'online' || status === 'offline' || status === 'alarm' ? status : 'never';
};
const STATE_TONE: Record<PinState, StatusTone> = { online: 'good', offline: 'critical', alarm: 'critical', never: 'neutral' };
const STATES: PinState[] = ['online', 'offline', 'alarm', 'never'];

function extractBattery(cfg: Record<string, unknown> | undefined): number | null {
    if (!cfg) return null;
    const v = cfg.battery ?? cfg.battery_level;
    if (typeof v === 'number' && Number.isFinite(v)) return v;
    return null;
}

// Up or down since the value before, from the last numbers seen.
function trend(history: TagValue[]): 'up' | 'down' | null {
    const nums = history.filter((v): v is number => typeof v === 'number' && Number.isFinite(v));
    if (nums.length < 2) return null;
    const d = nums[nums.length - 1] - nums[nums.length - 2];
    return d > 0 ? 'up' : d < 0 ? 'down' : null;
}

const tagName = (tag: Tag) => tag.alias || tag.code || `#${tag.id}`;

// Estrae le coordinate di un poligono GeoJSON per calcolare un centro
// approssimativo (media dei vertici del primo anello). Basta per flyTo.
function firstRingCoords(boundary: Record<string, unknown> | null | undefined): [number, number][] {
    if (!boundary) return [];
    const geom = (boundary.type === 'Feature' ? boundary.geometry : boundary) as
        | { type?: string; coordinates?: unknown }
        | undefined;
    if (!geom?.coordinates) return [];
    let ring: unknown = geom.coordinates;
    // Polygon → array di anelli; MultiPolygon → array di array di anelli.
    if (geom.type === 'MultiPolygon' && Array.isArray(ring)) ring = ring[0];
    if (!Array.isArray(ring)) return [];
    const first = (ring as unknown[])[0];
    if (!Array.isArray(first)) return [];
    return first.filter(
        (c): c is [number, number] => Array.isArray(c) && typeof c[0] === 'number' && typeof c[1] === 'number',
    );
}

// Normalizza il boundary salvato (geometry O Feature) in una geometry per la Source.
function toGeometry(boundary: Record<string, unknown> | null | undefined): Record<string, unknown> | null {
    if (!boundary) return null;
    if (boundary.type === 'Feature' && boundary.geometry) return boundary.geometry as Record<string, unknown>;
    if (typeof boundary.type === 'string' && boundary.type !== 'FeatureCollection') return boundary;
    return null;
}

// Areas are told apart by their name, so one colour does for all of them.
const fillLayer = (color: string): Omit<FillLayerSpecification, 'source'> => ({
    id: 'area-fill', type: 'fill', paint: { 'fill-color': color, 'fill-opacity': 0.1 },
});
const lineLayer = (color: string): Omit<LineLayerSpecification, 'source'> => ({
    id: 'area-outline', type: 'line', paint: { 'line-color': color, 'line-width': 1.5, 'line-opacity': 0.9 },
});

interface MapPageProps {
    // Solo per i test: inietta i dati senza rete.
    gatewaysOverride?: ReturnType<typeof useGateways>['gateways'];
    areasOverride?: ReturnType<typeof useAreas>['areas'];
}

const MapPage = ({ gatewaysOverride, areasOverride }: MapPageProps) => {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { isAdmin, isGlobalAdmin, isOrgAdmin } = useAuthStore();
    // Vedo-modifica: global admin o admin della propria org. L'utente normale
    // vede la mappa in sola lettura, senza pannelli di editing.
    const canEdit = (isGlobalAdmin() || isOrgAdmin()) && isAdmin();

    // Dati in funzione dell'org selezionata nell'header dal global admin
    // (o della propria org per gli org-user): cambiando org, mappa, aree,
    // siti e pin seguono. Il filtro sito restringe ulteriormente.
    const { selectedOrgId } = useNavigationStore();
    const [isWide] = useState(() => typeof window === 'undefined' || window.matchMedia('(min-width: 640px)').matches);
    const sitesHook = useSites(selectedOrgId);
    const sites = sitesHook.sites ?? [];
    // Aree di tutti i siti dell'org (l'hook è per-sito): le uniamo qui,
    // cambiando org o sito la lista segue.
    const areaSiteIds = sites.map((st) => st.id);
    const [areas, setAreas] = useState<Area[]>([]);
    // Until the areas are known no gateway can be told to be of this organization:
    // the page waits, it does not say "no gateways".
    const [areasReady, setAreasReady] = useState(false);
    const [areasError, setAreasError] = useState<unknown>(null);
    const [attempt, setAttempt] = useState(0);
    const sitesLoading = sitesHook.isLoading;
    useEffect(() => {
        let cancelled = false;
        if (areasOverride) { (async () => { if (!cancelled) { setAreas(areasOverride); setAreasReady(true); } })(); return; }
        if (sitesLoading) return;
        (async () => {
            try {
                const lists = await Promise.all(areaSiteIds.map((sid) => areasApi.getAll(sid)));
                if (!cancelled) { setAreas(lists.flat()); setAreasError(null); }
            } catch (e) {
                if (!cancelled) { setAreas([]); setAreasError(e); }
            } finally { if (!cancelled) setAreasReady(true); }
        })();
        return () => { cancelled = true; };
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [JSON.stringify(areaSiteIds), areasOverride, sitesLoading, attempt]);

    // Gateway: recuperati per area via query diretta quando servono (l'hook
    // useGateways richiede un area_id); il canale principale resta uno.
    const [gateways, setGateways] = useState<Gateway[]>([]);
    const [isLoadingGateways, setIsLoadingGateways] = useState(true);
    const [loadError, setLoadError] = useState<unknown>(null);
    useEffect(() => {
        let cancelled = false;
        if (gatewaysOverride) { (async () => { if (!cancelled) setGateways(gatewaysOverride); })(); return; }
        if (!areasReady) return;
        (async () => {
            try {
                const all = await gatewaysApi.getAll();
                if (cancelled) return;
                // scoping: solo i gateway le cui aree appartengono ai siti dell'org
                const areaIds = new Set(areas.map((a) => a.id));
                setGateways(all.filter((g) => areaIds.has(g.area_id)));
                setLoadError(null);
            } catch (e) {
                if (!cancelled) setLoadError(e);
            } finally { if (!cancelled) setIsLoadingGateways(false); }
        })();
        return () => { cancelled = true; };
    }, [areas, areasReady, gatewaysOverride, attempt]);

    // Catalogo tag dell'organizzazione: per associare gateway → tag (nome, unità).
    const [allTags, setAllTags] = useState<Tag[]>([]);
    useEffect(() => {
        let cancelled = false;
        tagsApi.getAllTags().then((tags) => {
            if (!cancelled) setAllTags(tags);
        }).catch(() => { /* nessun tag: nessuna pill */ });
        return () => { cancelled = true; };
    }, [selectedOrgId]);

    // tag_id → Tag (alias, unità, gateway di appartenenza).
    const tagsById = useMemo(() => {
        const m = new Map<number, Tag>();
        for (const tg of allTags) m.set(tg.id, tg);
        return m;
    }, [allTags]);

    // Vista live per tag: ombra iniziale, poi il realtime la sovrascrive.
    // history tiene gli ultimi 5 valori per la freccia di tendenza.
    const tagLive = useRef<Map<number, TagLive>>(new Map());
    const [liveVersion, bumpVersion] = useState(0);

    const mapRef = useRef<MapRef | null>(null);
    // The map answers as soon as it is made: its load event waits for the background
    // tiles, which on a plant's closed network never come.
    const [mapReady, setMapReady] = useState(false);
    const attachMap = useCallback((m: MapRef | null) => { mapRef.current = m; setMapReady(!!m); }, []);
    const [zoom, setZoom] = useState(DETAIL_ZOOM - 1);
    // Filtro impianto: area selezionata (null = tutte). I gateway di fuori
    // spariscono dalla mappa e dai conteggi — la vista resta quella dell'org.
    const [areaFilter, setAreaFilter] = useState<number | null>(null);
    // La mappa parte già dove ci sono i gateway dell'utente, non su un centro
    // geografico fisso: il centro del bounding box (lo zoom lo fa fitBounds
    // al load, con i dati definitivi).
    const theme = useThemeStore((s) => s.theme);
    const mapStyle = useMemo(() => basemapStyle(theme === 'dark'), [theme]);
    const areaColor = useChartTheme().series[0];

    const initialView = useMemo(
        () => ({ longitude: CALABRIA_CENTER[0], latitude: CALABRIA_CENTER[1], zoom: 9 }),
        [],
    );
    const [selectedGwId, setSelectedGwId] = useState<number | null>(null);
    const selectedGwBase = gateways.find((g) => g.id === selectedGwId) ?? null;
    // Popup di dettaglio di un tag (dal click su una pill).
    const [openTagId, setOpenTagId] = useState<number | null>(null);
    // Popup gateway completo (dal «+N altri»).
    const [listGwId, setListGwId] = useState<number | null>(null);
    // tagLive è un ref (mutato dal realtime): il re-render lo legge solo qui,
    // dentro un tick successivo al bump di versione.
    // Snapshot del ref mutabile: copia in state quando la versione cambia,
    // così il render non legge mai .current.
    const [liveSnapshot, setLiveSnapshot] = useState<Map<number, TagLive>>(() => new Map());
    useEffect(() => {
        setLiveSnapshot(new Map(tagLive.current));
    }, [liveVersion]);
    const detailMode = zoom >= DETAIL_ZOOM;
    const openTag = openTagId !== null ? tagsById.get(openTagId) ?? null : null;
    const [openTagLive, setOpenTagLive] = useState<TagLive | null>(null);
    useEffect(() => {
        setOpenTagLive(openTagId !== null ? tagLive.current.get(openTagId) ?? null : null);
    }, [openTagId, liveVersion]);
    const listGw = gateways.find((g) => g.id === listGwId) ?? null;

    const placedGateways = useMemo(
        () => gateways.filter((g) => typeof g.latitude === 'number' && typeof g.longitude === 'number'),
        [gateways],
    );

    const geojsonAreas = useMemo(
        () => ({
            type: 'FeatureCollection' as const,
            features: areas.flatMap((area) => {
                const geom = toGeometry(area.boundary);
                if (!geom) return [];
                const ring = firstRingCoords(area.boundary);
                if (ring.length === 0) return [];
                const center: [number, number] = [ring.reduce((s, c) => s + c[0], 0) / ring.length, ring.reduce((s, c) => s + c[1], 0) / ring.length];
                return [{
                    type: 'Feature' as const,
                    geometry: geom as unknown as GeoJSON.Geometry,
                    properties: {
                        id: area.id,
                        name: area.name,
                        center_lon: center[0],
                        center_lat: center[1],
                        top_lat: Math.max(...ring.map((c) => c[1])),
                    },
                }];
            }),
        }),
        [areas],
    );

    // Gateway senza coordinate: mostrati dove probabilmente sono (centro
    // dell'area, o tra i gateway già posizionati della stessa area), con un
    // pin «da confermare». Prima restavano fuori dalla mappa finché qualcuno
    // non li posizionava a mano.
    const predicted = useMemo(() => {
        const centers = new Map<number, [number, number]>();
        for (const f of geojsonAreas.features) {
            const { id, center_lon, center_lat } = f.properties;
            centers.set(id, [center_lon, center_lat]);
        }
        return predictPositions(gateways, centers);
    }, [gateways, geojsonAreas]);
    const shownGateways = useMemo(
        () => [
            ...placedGateways.map((g) => ({ ...g, predicted: false })),
            ...gateways.flatMap((g) => { const p = predicted.get(g.id); return p ? [{ ...g, ...p, predicted: true }] : []; }),
        ],
        [placedGateways, gateways, predicted],
    );
    // Gateway dopo il filtro area: la mappa mostra solo questi.
    const visibleGateways = useMemo(
        () => (areaFilter === null ? shownGateways : shownGateways.filter((g) => g.area_id === areaFilter)),
        [shownGateways, areaFilter],
    );
    // The selected gateway where it is drawn: a provisional one has no coordinates of its own.
    const selectedGw = selectedGwBase ? (shownGateways.find((g) => g.id === selectedGwBase.id) ?? null) : null;

    // I tag di cui la mappa mostra il valore: le pill dei gateway in vista
    // quando si è vicini, e quelli del gateway aperto.
    const shownTagIds = useMemo(() => {
        const shown = new Set([selectedGwId, listGwId, ...(detailMode ? visibleGateways.map((g) => g.id) : [])]);
        return new Set(allTags.filter((tg) => shown.has(tg.gateway_id) || tg.id === openTagId).map((tg) => tg.id));
    }, [allTags, selectedGwId, listGwId, openTagId, detailMode, visibleGateways]);
    // L'ultimo valore noto, poi il websocket.
    const [shadows, setShadows] = useState<TagShadow[]>([]);
    useEffect(() => {
        if (shownTagIds.size === 0) return;
        let cancelled = false;
        tagsApi.getShadows([...shownTagIds]).then((s) => {
            if (!cancelled) setShadows(s);
        }).catch(() => { /* nessun valore: le pill mostrano '–' */ });
        return () => { cancelled = true; };
    }, [shownTagIds]);
    const { values: rtValues, connected } = useRealtime(shownTagIds.size > 0 ? selectedOrgId ?? undefined : undefined, shownTagIds);
    // With the socket down the last values are the past: they stay, marked as uncertain.
    const notLive = useNotLive(connected);
    const shownLive = useMemo(() => (notLive ? new Map([...liveSnapshot].map(([id, v]) => [id, past(v)])) : liveSnapshot), [notLive, liveSnapshot]);
    useEffect(() => {
        let changed = false;
        // Ombre dal REST: base iniziale.
        for (const s of shadows) {
            const cur = tagLive.current.get(s.tag_id);
            if (!cur) {
                tagLive.current.set(s.tag_id, { value: s.value, quality: s.quality, reason: s.reason, ts: s.ts, history: [s.value] });
                changed = true;
            }
        }
        // Realtime: sempre più fresco delle ombre.
        for (const [tagId, v] of rtValues) {
            const history = [...(tagLive.current.get(tagId)?.history ?? []), v.value].slice(-5);
            tagLive.current.set(tagId, { value: v.value, quality: v.quality, reason: v.reason, ts: v.timestamp, history });
            changed = true;
        }
        if (changed) startTransition(() => bumpVersion((n) => n + 1));
    }, [shadows, rtValues]);

    // Tag di un gateway con vista live, in ordine di id.
    const liveTagsFor = (gatewayId: number, snap: Map<number, TagLive>): { tag: Tag; live: TagLive }[] => {
        const out: { tag: Tag; live: TagLive }[] = [];
        for (const tg of allTags) {
            if (tg.gateway_id !== gatewayId) continue;
            const live = snap.get(tg.id);
            if (live) out.push({ tag: tg, live });
        }
        return out;
    };

    // Editing posizione gateway (solo admin): selezione + modalità posiziona.
    const [placingForId, setPlacingForId] = useState<number | null>(null);
    const [editGwId, setEditGwId] = useState<number | null>(null);
    const editGw = gateways.find((g) => g.id === editGwId) ?? null;

    // Ricerca luogo (Nominatim) con debounce 600ms.
    const [placeQuery, setPlaceQuery] = useState('');
    const [places, setPlaces] = useState<PlaceResult[]>([]);
    const [searchingPlaces, setSearchingPlaces] = useState(false);
    useEffect(() => {
        const q = placeQuery.trim();
        if (q.length < 3) { startTransition(() => setPlaces([])); return; }
        const controller = new AbortController();
        const timer = setTimeout(() => {
            setSearchingPlaces(true);
            searchPlace(q, controller.signal)
                .then(setPlaces)
                .catch(() => setPlaces([]))
                .finally(() => setSearchingPlaces(false));
        }, 600);
        return () => { controller.abort(); clearTimeout(timer); };
    }, [placeQuery]);

    // Appena arrivano i gateway, inquadra i loro pin: la mappa si apre già
    // "sulle cose dell'utente". Se nessuno è posizionato, quelli previsti.
    const fitTo = (pts: { latitude?: number | null; longitude?: number | null }[], padding: number, maxZoom: number, duration: number) => {
        const map = mapRef.current;
        if (!map || pts.length === 0) return false;
        const lons = pts.map((g) => g.longitude as number);
        const lats = pts.map((g) => g.latitude as number);
        map.fitBounds([[Math.min(...lons), Math.min(...lats)], [Math.max(...lons), Math.max(...lats)]], { padding, maxZoom, duration });
        return true;
    };
    const homePoints = placedGateways.length > 0 ? placedGateways : shownGateways;
    const fittedRef = useRef(false);
    useEffect(() => {
        if (!fittedRef.current) fittedRef.current = fitTo(homePoints, 60, CLOSEST_FIT, 0);
    }, [homePoints, mapReady]);

    const flyTo = (lon: number, lat: number, zoom?: number, below = 0) => {
        const map = mapRef.current;
        if (!map) return;
        map.flyTo({
            center: [lon, lat],
            zoom: zoom ?? Math.max(map.getZoom(), 12),
            offset: [0, below],
            duration: 800,
        });
    };

    const handleSelectGateway = (id: number, lon: number, lat: number) => {
        setOpenTagId(null); // un popup alla volta: il pin apre il gateway, la pill il tag
        setSelectedGwId(id);
        if (placingForId !== null) {
            setPlacingForId(id);
            return;
        }
        // Zoom oltre la soglia dettaglio: il flyTo apre anche le pill.
        const curZoom = mapRef.current?.getZoom() ?? 9;
        // The pin lands under the centre: its popup opens above and must fit.
        const height = mapRef.current?.getContainer().clientHeight ?? 0;
        flyTo(lon, lat, Math.max(curZoom, DETAIL_ZOOM + 0.5), Math.min(160, Math.max(0, height / 2 - 70)));
    };

    const handleSelectArea = (feature: MapGeoJSONFeature) => {
        const lon = feature.properties?.center_lon;
        const lat = feature.properties?.center_lat;
        if (typeof lon === 'number' && typeof lat === 'number') {
            flyTo(lon, lat, Math.max(mapRef.current?.getZoom() ?? 9, 11));
        }
    };

    // Click sulla mappa in modalità posiziona: scrive le coordinate del
    // gateway selezionato e apre il pannello coi valori pronti da salvare.
    const handleMapClick = (e: { lngLat: { lng: number; lat: number } }) => {
        if (!canEdit || placingForId === null) return;
        const id = placingForId;
        setPlacingForId(null);
        setEditGwId(id);
        setEditLat(formatCoord(e.lngLat.lat));
        setEditLon(formatCoord(e.lngLat.lng));
    };

    // Campi del pannello di editing: chi lo apre (clic sulla mappa, trascinamento)
    // ci scrive il punto indicato.
    const [editLat, setEditLat] = useState('');
    const [editLon, setEditLon] = useState('');
    const [savingPos, setSavingPos] = useState(false);

    const saveGatewayPos = async (id: number, lat: number, lon: number) => {
        setSavingPos(true);
        try {
            await gatewaysApi.update(id, { latitude: lat, longitude: lon });
            // The pin moves (and stops being provisional) without a reload.
            setGateways((prev) => prev.map((g) => (g.id === id ? { ...g, latitude: lat, longitude: lon } : g)));
            showApiSuccess(t('map.saved'));
        } catch (e) {
            showApiError(e);
        } finally {
            setSavingPos(false);
        }
    };

    const handleSavePosFields = async () => {
        if (!editGw) return;
        const parsed = parseCoords(`${editLat}, ${editLon}`);
        if (!parsed) return;
        await saveGatewayPos(editGw.id, parsed.latitude, parsed.longitude);
    };

    // Drag di un marker (solo admin): aggiorna i campi del pannello e salva.
    const handleMarkerDragEnd = (gw: { id: number }, e: { lngLat: { lng: number; lat: number } }) => {
        if (!canEdit) return;
        setEditGwId(gw.id);
        setEditLat(formatCoord(e.lngLat.lat));
        setEditLon(formatCoord(e.lngLat.lng));
        // The id travels as an argument: editGwId has not updated yet here,
        // so reading it inside the save silently skipped every drag.
        void saveGatewayPos(gw.id, e.lngLat.lat, e.lngLat.lng);
    };

    if (isLoadingGateways) return <PageSkeleton variant="cards" rows={2} />;

    const failure = loadError ?? areasError ?? sitesHook.error;
    const placingGw = gateways.find((g) => g.id === placingForId) ?? null;
    const stateLabel: Record<PinState, string> = {
        online: t('map.legend_online'), offline: t('map.legend_offline'), alarm: t('map.legend_alarm'), never: t('map.legend_never'),
    };
    const stateText = (gw: Gateway) => (gw.enabled === false ? t('mobile.home.gw_disabled') : stateLabel[pinState(gw)]);
    const countOf = (st: PinState) => visibleGateways.filter((g) => pinState(g) === st).length;
    const predictedCount = visibleGateways.filter((g) => g.predicted).length;
    // The tag's gateway where it is drawn: a provisional one has no coordinates of its own.
    const openTagGw = openTag ? shownGateways.find((g) => g.id === openTag.gateway_id) ?? null : null;
    const openTagDetail = (id: number) => { setSelectedGwId(null); setOpenTagId(id); };

    return (
        <div className="space-y-4">
            <PageHeader title={t('nav.map')} description={t('map.subtitle')} />

            {/* Which area, which gateway, which place; on the right, where a gateway goes. */}
            <Toolbar className="max-sm:grid max-sm:grid-cols-2">
                <NativeSelect
                    className="sm:w-44"
                    value={areaFilter ?? ''}
                    aria-label={t('common.area')}
                    onChange={(e) => {
                        const v = e.target.value ? parseInt(e.target.value) : null;
                        setAreaFilter(v);
                        // Selezionando un'area, la mappa ci vola sopra.
                        const inArea = <T extends { area_id: number }>(l: T[]) => (v === null ? l : l.filter((g) => g.area_id === v));
                        const placed = inArea(placedGateways);
                        fitTo(placed.length > 0 ? placed : inArea(shownGateways), 80, DETAIL_ZOOM, 900);
                    }}
                >
                    <option value="">{t('map.all_areas')}</option>
                    {areas.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                </NativeSelect>

                <NativeSelect
                    className="min-w-0 sm:w-56"
                    value={selectedGwId ?? ''}
                    aria-label={t('map.pick_gateway')}
                    onChange={(e) => {
                        const id = e.target.value ? parseInt(e.target.value) : null;
                        if (id === null) { setSelectedGwId(null); return; }
                        const gw = visibleGateways.find((g) => g.id === id);
                        if (gw) handleSelectGateway(id, gw.longitude as number, gw.latitude as number);
                    }}
                >
                    <option value="">{t('map.pick_gateway')}</option>
                    {visibleGateways.map((gw) => {
                        const st = pinState(gw);
                        return <option key={gw.id} value={gw.id}>{gatewayName(gw)}{st === 'online' ? '' : ` (${stateText(gw).toLowerCase()})`}</option>;
                    })}
                </NativeSelect>

                {/* Ricerca luogo (Nominatim) */}
                <div className="relative col-span-2 sm:w-64">
                    <SearchInput className="sm:w-full" value={placeQuery} onValueChange={setPlaceQuery} placeholder={t('map.search_placeholder')} />
                    {(places.length > 0 || searchingPlaces) && (
                        <ul className="absolute z-20 mt-1 max-h-60 w-full overflow-y-auto rounded-md border bg-popover py-1 text-popover-foreground shadow-md">
                            {places.length === 0 && <li className="px-3 py-2 text-sm text-muted-foreground">{t('map.searching')}</li>}
                            {places.map((p) => (
                                <li key={`${p.latitude},${p.longitude}`}>
                                    <button
                                        type="button"
                                        className="w-full truncate px-3 py-2 text-left text-sm hover:bg-accent"
                                        title={p.displayName}
                                        onClick={() => {
                                            setPlaces([]);
                                            setPlaceQuery('');
                                            flyTo(p.longitude, p.latitude, 14);
                                        }}
                                    >
                                        {p.displayName}
                                    </button>
                                </li>
                            ))}
                        </ul>
                    )}
                </div>

                {canEdit && gateways.length > 0 && (
                    <NativeSelect
                        className="col-span-2 sm:ml-auto sm:w-56"
                        value=""
                        aria-label={t('map.place_select')}
                        disabled={placingForId !== null}
                        onChange={(e) => {
                            if (!e.target.value) return;
                            setSelectedGwId(null);
                            setOpenTagId(null);
                            setPlacingForId(parseInt(e.target.value));
                        }}
                    >
                        <option value="">{t('map.place_select')}</option>
                        {gateways.map((gw) => <option key={gw.id} value={gw.id}>{gatewayName(gw)}</option>)}
                    </NativeSelect>
                )}
            </Toolbar>

            {failure && gateways.length === 0 ? (
                <ErrorState title={t('map.load_failed')} error={failure} onRetry={() => { if (sitesHook.isError) void sitesHook.refetch(); setAttempt((n) => n + 1); }} />
            ) : (
            <div className="overflow-hidden rounded-lg border bg-card">
                {/* What each mark means and how many there are: above the map, where no popup covers it. */}
                <ul className="flex flex-wrap items-center gap-x-5 gap-y-1.5 border-b px-4 py-2 text-sm" aria-label={t('map.legend')}>
                    {STATES.filter((st) => st !== 'alarm' || countOf(st) > 0).map((st) => (
                        <li key={st} className="flex items-center gap-1.5">
                            <Pin state={st} className="h-5" />
                            {stateLabel[st]}
                            <span className="font-semibold">{countOf(st)}</span>
                        </li>
                    ))}
                    {predictedCount > 0 && (
                        <li className="flex items-center gap-1.5">
                            <Pin state="never" predicted className="h-5" />
                            {t('map.legend_predicted')}
                            <span className="font-semibold">{predictedCount}</span>
                        </li>
                    )}
                    <li className="ml-auto text-muted-foreground max-sm:hidden">{t('map.placed', { placed: placedGateways.length, total: gateways.length })}</li>
                </ul>

                <div className="oe-map relative">
                    <MapGL
                        ref={attachMap}
                        initialViewState={initialView}
                        mapStyle={mapStyle}
                        style={{ width: '100%', height: `calc(100dvh - ${isWide ? 17 : 25}rem)`, minHeight: isWide ? 420 : 340 }}
                        attributionControl={{ compact: true }}
                        locale={{
                            'Popup.Close': t('common.close'), 'NavigationControl.ZoomIn': t('map.zoom_in'),
                            'NavigationControl.ZoomOut': t('map.zoom_out'), 'NavigationControl.ResetBearing': t('map.reset_north'),
                        }}
                        onClick={handleMapClick}
                        onZoom={(e) => setZoom(e.viewState.zoom)}
                        cursor={placingForId !== null ? 'crosshair' : undefined}
                        // Al primo load inquadra esattamente i pin dell'utente.
                        onLoad={() => { if (!fittedRef.current) fittedRef.current = fitTo(homePoints, 60, CLOSEST_FIT, 0); }}
                    >
                        {/* One control: a wrapping div does not hide a map control, so
                            the two (desktop and phone) were both drawn. */}
                        <NavigationControl position={isWide ? 'top-right' : 'bottom-right'} visualizePitch />

                        <Source id="areas" type="geojson" data={geojsonAreas}>
                            <Layer {...fillLayer(areaColor)} />
                            <Layer {...lineLayer(areaColor)} />
                        </Source>

                        {geojsonAreas.features.map((f) => (
                            <Marker
                                key={`area-label-${f.properties.id}`}
                                longitude={f.properties.center_lon}
                                // Along the top edge: in the middle it lay under the pins.
                                latitude={f.properties.top_lat}
                                anchor="top"
                                offset={[0, 4]}
                            >
                                <button
                                    type="button"
                                    className="rounded-sm bg-card/85 px-1.5 text-xs font-semibold text-muted-foreground hover:bg-card hover:text-foreground"
                                    onClick={(e) => {
                                        e.stopPropagation();
                                        handleSelectArea({ properties: f.properties } as unknown as MapGeoJSONFeature);
                                    }}
                                >
                                    {f.properties.name}
                                </button>
                            </Marker>
                        ))}

                        {visibleGateways.map((gw) => {
                            // An open popup needs the room, and already has the values.
                            const gwDetail = detailMode && selectedGwId === null && openTagId === null;
                            const gwTags = gwDetail ? liveTagsFor(gw.id, shownLive) : [];
                            const visibleTags = gwTags.slice(0, MAX_PILLS);
                            const pillNames = shortTagNames(gwTags.map(({ tag }) => ({ id: tag.id, name: tagName(tag) })));
                            const extra = gwTags.length - visibleTags.length;
                            const name = gatewayName(gw);
                            const state = pinState(gw);
                            return (
                                <Marker
                                    key={`gw-${gw.id}-${placingForId === gw.id ? 'live' : 'static'}`}
                                    longitude={gw.longitude as number}
                                    latitude={gw.latitude as number}
                                    anchor="bottom"
                                    draggable={canEdit}
                                    onDragEnd={(e) => handleMarkerDragEnd(gw, e)}
                                    onClick={(e) => {
                                        e.originalEvent.stopPropagation();
                                        handleSelectGateway(gw.id, gw.longitude as number, gw.latitude as number);
                                    }}
                                >
                                    <div className="group relative flex flex-col items-center">
                                        {visibleTags.length > 0 && (
                                            <ul className="mb-1 divide-y rounded-md border bg-card text-card-foreground shadow-md">
                                                {visibleTags.map(({ tag, live }) => (
                                                    <li key={tag.id}>
                                                        <button
                                                            type="button"
                                                            className="flex w-full items-center gap-3 whitespace-nowrap px-2 py-0.5 text-xs hover:bg-accent"
                                                            title={tagName(tag)}
                                                            onClick={(ev) => { ev.stopPropagation(); openTagDetail(tag.id); }}
                                                        >
                                                            <span className="text-muted-foreground">{pillNames.get(tag.id)}</span>
                                                            <span className="ml-auto flex items-center gap-1">
                                                                <Reading tag={tag} live={live} />
                                                                <TrendMark history={live.history} />
                                                            </span>
                                                        </button>
                                                    </li>
                                                ))}
                                                {extra > 0 && (
                                                    <li>
                                                        <button
                                                            type="button"
                                                            className="w-full px-2 py-0.5 text-left text-xs font-medium text-primary hover:bg-accent"
                                                            onClick={(ev) => { ev.stopPropagation(); setListGwId(gw.id); }}
                                                        >
                                                            {t('map.more_tags', { count: extra })}
                                                        </button>
                                                    </li>
                                                )}
                                            </ul>
                                        )}
                                        <button
                                            type="button"
                                            aria-label={`${name}, ${stateText(gw).toLowerCase()}`}
                                            className="relative block cursor-pointer rounded-md before:absolute before:-inset-2 focus-visible:outline-2 focus-visible:outline-ring"
                                        >
                                            <Pin state={state} predicted={gw.predicted} active={placingForId === gw.id || editGwId === gw.id || selectedGwId === gw.id} className="h-9" />
                                        </button>
                                        <span className={cn(
                                            'pointer-events-none absolute top-full mt-0.5 whitespace-nowrap rounded-sm border bg-card px-1.5 text-xs font-medium text-card-foreground',
                                            !detailMode && selectedGwId !== gw.id && 'hidden group-hover:block group-focus-within:block',
                                        )}>
                                            {name}
                                        </span>
                                    </div>
                                </Marker>
                            );
                        })}

                        {selectedGw && (
                            <Popup
                                longitude={selectedGw.longitude as number}
                                latitude={selectedGw.latitude as number}
                                offset={42}
                                closeOnClick={false}
                                onClose={() => setSelectedGwId(null)}
                                maxWidth="min(340px, calc(100vw - 2.5rem))"
                            >
                                <GatewayPopup
                                    gateway={selectedGw}
                                    status={stateText(selectedGw)}
                                    tagsById={tagsById}
                                    tagLive={shownLive}
                                    onClose={() => setSelectedGwId(null)}
                                    onOpenTag={openTagDetail}
                                    onOpenTrend={(ids) => navigate(trendUrl({ pens: ids }))}
                                    canEdit={canEdit}
                                    predicted={selectedGw.predicted}
                                    onConfirm={() => {
                                        void saveGatewayPos(selectedGw.id, selectedGw.latitude as number, selectedGw.longitude as number);
                                    }}
                                    onPlace={() => {
                                        setPlacingForId(selectedGw.id);
                                        setSelectedGwId(null);
                                    }}
                                />
                            </Popup>
                        )}

                        {openTag && openTagLive && openTagGw && (
                            <Popup
                                longitude={openTagGw.longitude as number}
                                latitude={openTagGw.latitude as number}
                                offset={42}
                                closeOnClick={false}
                                onClose={() => setOpenTagId(null)}
                                maxWidth="min(340px, calc(100vw - 2.5rem))"
                            >
                                <TagDetailPopup
                                    tag={openTag}
                                    gateway={gatewayName(openTagGw)}
                                    live={notLive ? past(openTagLive) : openTagLive}
                                    onClose={() => setOpenTagId(null)}
                                    onOpenTrend={(ids) => navigate(trendUrl({ pens: ids }))}
                                />
                            </Popup>
                        )}
                    </MapGL>

                    {shownGateways.length === 0 && placingForId === null && (
                        <div className="pointer-events-none absolute inset-0 grid place-items-center p-4">
                            <div className="pointer-events-auto max-w-sm rounded-lg border bg-card p-4 text-center shadow-md">
                                <p className="font-semibold">{t(!selectedOrgId ? 'utility.select_org' : gateways.length === 0 ? 'map.empty_title' : 'map.unplaced_title')}</p>
                                <p className="mt-1 text-sm text-muted-foreground">
                                    {t(gateways.length === 0 ? 'map.empty_desc' : canEdit ? 'map.unplaced_desc' : 'map.unplaced_desc_viewer')}
                                </p>
                                {!!selectedOrgId && gateways.length === 0 && canEdit && (
                                    <Button asChild variant="outline" className="mt-3"><Link to="/gateways">{t('map.go_gateways')}</Link></Button>
                                )}
                            </div>
                        </div>
                    )}

                    {placingForId !== null && (
                        <div role="status" className="absolute inset-x-3 top-3 z-10 mx-auto flex w-fit max-w-[calc(100%-5rem)] items-center gap-3 rounded-md border bg-card py-1.5 pl-3 pr-1.5 text-sm font-medium shadow-md max-sm:max-w-none">
                            {t('map.placing_hint', { name: placingGw ? gatewayName(placingGw) : '' })}
                            <Button variant="outline" size="sm" onClick={() => setPlacingForId(null)}>{t('common.cancel')}</Button>
                        </div>
                    )}

                    {/* Editing posizione gateway: solo admin */}
                    {canEdit && editGw && (
                        <form
                            className="space-y-3 border-t bg-card p-4 sm:absolute sm:bottom-3 sm:left-3 sm:z-10 sm:w-80 sm:rounded-lg sm:border sm:shadow-md"
                            onSubmit={(e) => { e.preventDefault(); void handleSavePosFields(); }}
                        >
                            <div>
                                <p className="font-semibold">{gatewayName(editGw)}</p>
                                <p className="text-xs text-muted-foreground">{t('map.coords_hint')}</p>
                            </div>
                            <div className="grid grid-cols-2 gap-3">
                                <Field label={t('map.latitude')} htmlFor="map-lat">
                                    <Input id="map-lat" value={editLat} onChange={(e) => setEditLat(e.target.value)} placeholder="39.3592" />
                                </Field>
                                <Field label={t('map.longitude')} htmlFor="map-lon">
                                    <Input id="map-lon" value={editLon} onChange={(e) => setEditLon(e.target.value)} placeholder="16.5142" />
                                </Field>
                            </div>
                            <div className="flex justify-end gap-2">
                                <Button type="button" variant="outline" onClick={() => setEditGwId(null)}>{t('common.close')}</Button>
                                <Button type="submit" disabled={savingPos || !parseCoords(`${editLat}, ${editLon}`)}>
                                    {savingPos ? t('map.saving') : t('map.save_position')}
                                </Button>
                            </div>
                        </form>
                    )}
                </div>
            </div>
            )}

            {/* Tutti i tag del gateway (da «Altri N tag») */}
            {listGw && (
                <GatewayListDialog
                    gateway={listGw}
                    tagsById={tagsById}
                    tagLive={shownLive}
                    onClose={() => setListGwId(null)}
                    onOpenTrend={(ids) => navigate(trendUrl({ pens: ids }))}
                />
            )}

            {/* The library's own controls and popups, in the colours of the theme. */}
            <style>{`
                .oe-map .maplibregl-popup-content {
                    background: hsl(var(--popover)); color: hsl(var(--popover-foreground));
                    border: 1px solid hsl(var(--border)); border-radius: 6px; padding: 0;
                    box-shadow: var(--shadow-md); font: inherit;
                }
                .oe-map .maplibregl-map { font: inherit; }
                .oe-map [class*='anchor-bottom'] .maplibregl-popup-tip { border-top-color: hsl(var(--popover)); }
                .oe-map [class*='anchor-top'] .maplibregl-popup-tip { border-bottom-color: hsl(var(--popover)); }
                .oe-map .maplibregl-popup-anchor-left .maplibregl-popup-tip { border-right-color: hsl(var(--popover)); }
                .oe-map .maplibregl-popup-anchor-right .maplibregl-popup-tip { border-left-color: hsl(var(--popover)); }
                .oe-map .maplibregl-popup-close-button {
                    width: 36px; height: 36px; font-size: 20px; line-height: 1; color: hsl(var(--muted-foreground)); border-radius: 4px;
                }
                .oe-map .maplibregl-popup-close-button:hover { background: hsl(var(--accent)); color: hsl(var(--foreground)); }
                .oe-map .maplibregl-ctrl-group { background: hsl(var(--card)); border: 1px solid hsl(var(--border)); box-shadow: none; border-radius: 4px; }
                .oe-map .maplibregl-ctrl-group button + button { border-top-color: hsl(var(--border)); }
                .oe-map .maplibregl-ctrl-group button:hover { background: hsl(var(--accent)); }
                .oe-map .maplibregl-ctrl-attrib { background: hsl(var(--card) / 0.85); color: hsl(var(--muted-foreground)); }
                .oe-map .maplibregl-ctrl-attrib a { color: inherit; }
                .dark .oe-map .maplibregl-ctrl-icon, .dark .oe-map .maplibregl-ctrl-attrib-button { filter: invert(0.85); }
            `}</style>
        </div>
    );
};

const PIN_FILL: Record<PinState, string> = {
    online: 'fill-signal-good', offline: 'fill-signal-critical', alarm: 'fill-signal-critical', never: 'fill-card',
};
const PIN_LINE: Record<PinState, string> = {
    online: 'stroke-signal-good', offline: 'stroke-signal-critical', alarm: 'stroke-signal-critical', never: 'stroke-signal-neutral',
};

/**
 * A gateway on the map. The state is said by the mark inside as well as by the
 * colour: a lamp that is on, a cross (offline), an exclamation mark (alarm), an
 * empty ring (never seen). A dashed outline is a position nobody confirmed.
 */
function Pin({ state, predicted, active, className }: { state: PinState; predicted?: boolean; active?: boolean; className?: string }) {
    const hollow = predicted || state === 'never';
    const mark = hollow ? PIN_LINE[state] : 'stroke-white';
    return (
        <svg viewBox="0 0 32 40" className={cn('w-auto shrink-0', className)} aria-hidden>
            <path d="M16 2C8.3 2 2 8.2 2 15.9 2 25.8 16 38 16 38s14-12.2 14-22.1C30 8.2 23.7 2 16 2Z"
                className={hollow ? cn('fill-card', PIN_LINE[state]) : cn(PIN_FILL[state], 'stroke-card')}
                strokeWidth={hollow ? 3 : 2} strokeDasharray={predicted ? '5 3' : undefined} />
            {state === 'online' && <circle cx="16" cy="16" r="5" className={hollow ? 'fill-signal-good' : 'fill-white'} />}
            {state === 'offline' && <path d="M11.5 11.5l9 9m0-9l-9 9" className={mark} strokeWidth="3" strokeLinecap="round" fill="none" />}
            {state === 'alarm' && <path d="M16 8.5v9m0 5v.2" className={mark} strokeWidth="3.6" strokeLinecap="round" fill="none" />}
            {state === 'never' && <circle cx="16" cy="16" r="4.5" className={mark} strokeWidth="2.5" fill="none" />}
            {active && <path d="M16 1C7.7 1 1 7.7 1 15.9 1 26.4 16 39.4 16 39.4s15-13 15-23.5C31 7.7 24.3 1 16 1Z" className="fill-none stroke-primary" strokeWidth="2" />}
        </svg>
    );
}

/** A value with its unit; when it is not to be trusted it goes grey, with the sign that says so. A hand is a value a person put there. */
function Reading({ tag, live, className }: { tag: Tag; live?: TagLive; className?: string }) {
    const { t } = useTranslation();
    const note = noteOf(t, live);
    const Mark = live?.reason === 'manual' ? Hand : AlertTriangle;
    return (
        <span className={cn('inline-flex shrink-0 items-center gap-1 whitespace-nowrap font-semibold', live && live.quality !== 0 && 'text-muted-foreground', className)}
            title={note}>
            {note && <Mark className="size-3.5 text-status-warning" aria-label={note} />}
            {formatTagValue(tag, live?.value)}
            {tag.eu_unit && live?.value != null && <span className="font-normal text-muted-foreground">{tag.eu_unit}</span>}
        </span>
    );
}

function TrendMark({ history }: { history: TagValue[] }) {
    const dir = trend(history);
    const Icon = dir === 'down' ? ArrowDown : ArrowUp;
    return <Icon className={cn('size-3 text-muted-foreground', !dir && 'invisible')} aria-hidden />;
}

interface GatewayPopupProps {
    gateway: Gateway;
    status: string;
    tagsById: Map<number, Tag>;
    tagLive: Map<number, TagLive>;
    onClose: () => void;
    onOpenTag: (tagId: number) => void;
    onOpenTrend: (tagIds: number[]) => void;
    canEdit: boolean;
    onPlace: () => void;
    /** Shown where it probably is, not where someone put it. */
    predicted?: boolean;
    onConfirm?: () => void;
}

// Popup del gateway cliccato: nome, stato, batteria, valori live dei tag.
function GatewayPopup({ gateway, status, tagsById, tagLive, onClose, onOpenTag, onOpenTrend, canEdit, onPlace, predicted, onConfirm }: GatewayPopupProps) {
    const { t } = useTranslation();
    const battery = extractBattery(gateway.connection_config);
    const tags = [...tagsById.values()].filter((tg) => tg.gateway_id === gateway.id);
    const popupNames = shortTagNames(tags.map((tg) => ({ id: tg.id, name: tagName(tg) })));

    return (
        <div className="w-[min(320px,calc(100vw-3.5rem))] text-sm">
            <div className="py-3 pl-4 pr-11">
                <p className="truncate text-base font-semibold leading-6">{gatewayName(gateway)}</p>
                <div className="flex items-center gap-3 text-xs text-muted-foreground">
                    <StatusBadge tone={STATE_TONE[pinState(gateway)]}>{status}</StatusBadge>
                    {battery !== null && <span>{t('map.battery')} {battery}%</span>}
                </div>
            </div>
            {predicted && (
                <div className="space-y-2 border-t px-4 py-3">
                    <p className="text-xs text-muted-foreground">{t('map.predicted_note')}</p>
                    {canEdit && (
                        <div className="flex gap-2">
                            <Button size="sm" onClick={onConfirm}>{t('map.confirm_here')}</Button>
                            <Button size="sm" variant="outline" onClick={onPlace}>{t('map.move')}</Button>
                        </div>
                    )}
                </div>
            )}
            {tags.length === 0 ? (
                <p className="border-t px-4 py-3 text-muted-foreground">{t('map.no_tags')}</p>
            ) : (
                <ul className="max-h-44 divide-y overflow-y-auto border-y" aria-label={t('map.live_values')}>
                    {tags.map((tg) => {
                        const live = tagLive.get(tg.id);
                        const row = <>
                            <span className="min-w-0 truncate text-muted-foreground" title={tagName(tg)}>{popupNames.get(tg.id)}</span>
                            <Reading tag={tg} live={live} />
                        </>;
                        return (
                            <li key={tg.id}>
                                {live
                                    ? <button type="button" className="flex w-full items-baseline justify-between gap-3 px-4 py-1 text-left hover:bg-accent focus-visible:-outline-offset-2" onClick={() => onOpenTag(tg.id)}>{row}</button>
                                    : <span className="flex items-baseline justify-between gap-3 px-4 py-1">{row}</span>}
                            </li>
                        );
                    })}
                </ul>
            )}
            <div className="flex flex-wrap gap-2 px-4 py-3">
                <Button
                    size="sm"
                    variant={predicted ? 'outline' : 'default'}
                    onClick={() => {
                        // With its tags, as many of them as a trend can hold.
                        onOpenTrend(tags.map((tg) => tg.id));
                        onClose();
                    }}
                >
                    {t('map.open_trend')}
                </Button>
                {canEdit && !predicted && (
                    <Button size="sm" variant="outline" onClick={() => { onPlace(); onClose(); }}>{t('map.move')}</Button>
                )}
            </div>
        </div>
    );
}

interface TagDetailProps {
    tag: Tag;
    gateway: string;
    live: TagLive;
    onClose: () => void;
    onOpenTrend: (tagIds: number[]) => void;
}

// Dettaglio di un tag: valore grande, unità, aggiornamento.
function TagDetailPopup({ tag, gateway, live, onClose, onOpenTrend }: TagDetailProps) {
    const { t } = useTranslation();
    const [now, setNow] = useState(() => Date.now());
    useEffect(() => { const id = setInterval(() => setNow(Date.now()), 5000); return () => clearInterval(id); }, []);
    // The same history as in the tag list: a popup on the map has no room for it.
    const [showHistory, setShowHistory] = useState(false);
    const ago = live.ts > 0 ? Math.max(0, Math.round((now - live.ts) / 1000)) : null;
    const agoText = (() => {
        if (ago === null) return t('map.never_updated');
        const { n, unit } = agoParts(ago);
        if (unit === 'now') return t('map.updated_now');
        if (unit === 's') return t('map.updated_ago', { s: n });
        if (unit === 'm') return t('map.updated_min_ago', { n });
        if (unit === 'h') return t('map.updated_h_ago', { n });
        return t('map.updated_d_ago', { n });
    })();
    const note = noteOf(t, live);
    return (
        <div className="w-[min(320px,calc(100vw-3.5rem))] space-y-3 px-4 py-3 text-sm">
            <div className="pr-8">
                <p className="break-words font-semibold leading-5">{tagName(tag)}</p>
                <p className="truncate text-xs text-muted-foreground">{gateway}</p>
            </div>
            <div>
                <p className={cn('text-3xl font-semibold leading-tight', live.quality !== 0 && 'text-muted-foreground')}>
                    {formatTagValue(tag, live.value)}
                    {tag.eu_unit && <span className="ml-1 text-base font-normal text-muted-foreground">{tag.eu_unit}</span>}
                </p>
                <p className="text-xs text-muted-foreground">{agoText}</p>
                {note && <p className="mt-1 text-xs font-medium text-status-warning">{note}</p>}
            </div>
            <div className="flex flex-wrap gap-2">
                <Button size="sm" onClick={() => { onOpenTrend([tag.id]); onClose(); }}>{t('map.open_trend')}</Button>
                <Button size="sm" variant="outline" onClick={() => setShowHistory(true)}>{t('map.history')}</Button>
            </div>
            <Dialog open={showHistory} onOpenChange={setShowHistory}>
                <DialogContent className="max-w-3xl" aria-describedby={undefined}>
                    <DialogHeader><DialogTitle>{tagName(tag)}</DialogTitle></DialogHeader>
                    <HistoryChart tagId={tag.id} name={tagName(tag)} height={280} />
                </DialogContent>
            </Dialog>
        </div>
    );
}

interface GatewayListProps {
    gateway: Gateway;
    tagsById: Map<number, Tag>;
    tagLive: Map<number, TagLive>;
    onClose: () => void;
    onOpenTrend: (tagIds: number[]) => void;
}

// Tutti i tag del gateway, quando sulla mappa non ci stanno.
function GatewayListDialog({ gateway, tagsById, tagLive, onClose, onOpenTrend }: GatewayListProps) {
    const { t } = useTranslation();
    const tags = [...tagsById.values()].filter((tg) => tg.gateway_id === gateway.id);
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{gatewayName(gateway)}</DialogTitle>
                    <DialogDescription>{t('map.tag_count', { count: tags.length })}</DialogDescription>
                </DialogHeader>
                {tags.length === 0 ? (
                    <p className="py-6 text-center text-sm text-muted-foreground">{t('map.no_tags')}</p>
                ) : (
                    <ul className="-mx-6 divide-y border-t max-sm:-mx-5">
                        {tags.map((tg) => (
                            <li key={tg.id} className="flex items-center gap-3 px-6 py-1.5 text-sm max-sm:px-5">
                                <span className="min-w-0 flex-1 truncate" title={tagName(tg)}>{tagName(tg)}</span>
                                <Reading tag={tg} live={tagLive.get(tg.id)} />
                                <Button size="sm" variant="ghost" className="text-primary"
                                    aria-label={`${t('map.open_trend')}: ${tagName(tg)}`}
                                    onClick={() => { onOpenTrend([tg.id]); onClose(); }}>
                                    {t('map.trend_short')}
                                </Button>
                            </li>
                        ))}
                    </ul>
                )}
            </DialogContent>
        </Dialog>
    );
}

export default MapPage;
