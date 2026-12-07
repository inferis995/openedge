import { useState, useEffect, useCallback, KeyboardEvent, useMemo } from 'react';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import {
    Network,
    RefreshCw,
    ChevronRight,
    ChevronDown,
    Cpu,
    Tag,
    AlertTriangle,
    AlertCircle,
    Info,
    CheckCircle2,
    Clock,
    Zap,
    BookOpen,
    ArrowRight,
    Pencil,
    Check,
    X,
    Send,
    History,
    Search,
    Building2,
    Layers,
    MapPin,
    Bell,
    BellOff,
} from 'lucide-react';
import { cn } from '@/lib/utils';
import {
    i3xApi,
    I3XEquipment,
    I3XProperty,
    I3XAlarm,
} from '@/api/i3x';
import { useAuthStore } from '@/stores/useAuthStore';
import { toast } from 'sonner';
import { HistoryPanel, type HistoryPoint } from '@/components/TagHistoryChart';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SettingsField } from '@/components/settings/SettingsForm';
import { StatusBadge } from '@/components/ui/status-badge';
import { confirmAction } from '@/lib/confirm';
import i18n from '@/i18n';
import { startLoad } from '@/lib/startLoad';

// ─── Quality helpers ────────────────────────────────────────────────────────

function QualityBadge({ quality }: { quality?: number }) {
    const { t } = useTranslation();
    if (quality === undefined || quality === null)
        return <Badge variant="outline" className="text-muted-foreground text-xs">{t('i3xPage.no_data')}</Badge>;
    if (quality >= 192)
        return (
            <Badge className="bg-status-good/15 text-status-good border-status-good/30 text-xs font-mono">
                <span className="mr-1 inline-block w-2 h-2 rounded-full bg-status-good animate-pulse" />
                {t('i3xPage.quality_good')}
            </Badge>
        );
    if (quality >= 64)
        return (
            <Badge className="bg-status-warning/15 text-status-warning border-status-warning/30 text-xs font-mono">
                <span className="mr-1 inline-block w-2 h-2 rounded-full bg-status-warning" />
                {t('i3xPage.quality_uncertain')}
            </Badge>
        );
    return (
        <Badge className="bg-status-critical/15 text-status-critical border-status-critical/30 text-xs font-mono">
            <span className="mr-1 inline-block w-2 h-2 rounded-full bg-status-critical" />
            {t('i3xPage.quality_bad')}
        </Badge>
    );
}

function DataTypeBadge({ type }: { type: string }) {
    const map: Record<string, string> = {
        Float:   'bg-status-info/10 text-status-info border-status-info/20',
        Int32:   'bg-status-info/10 text-status-info border-status-info/20',
        Boolean: 'bg-status-warning/10 text-status-warning border-status-warning/20',
        String:  'bg-muted text-muted-foreground border-border',
    };
    return (
        <Badge variant="outline" className={cn('text-xs font-mono', map[type] ?? '')}>
            {type}
        </Badge>
    );
}

function SeverityIcon({ severity }: { severity: string }) {
    if (severity === 'Critical') return <AlertCircle size={16} className="text-status-critical" />;
    if (severity === 'Warning')  return <AlertTriangle size={16} className="text-status-warning" />;
    return <Info size={16} className="text-status-info" />;
}

function formatValue(v: unknown): string {
    if (v === null || v === undefined) return '—';
    if (typeof v === 'boolean') return v ? 'TRUE' : 'FALSE';
    if (typeof v === 'number') return v.toFixed(4).replace(/\.?0+$/, '');
    return String(v);
}

function formatTs(ts?: string): string {
    if (!ts) return '—';
    return new Date(ts).toLocaleTimeString(i18n.language);
}

function formatTsFull(ts?: string): string {
    if (!ts) return '—';
    return new Date(ts).toLocaleString(i18n.language);
}

// ─── Equipment Tree ──────────────────────────────────────────────────────────

type TreeNode = I3XEquipment & { children: TreeNode[]; depth: number };

function buildTree(items: I3XEquipment[]): TreeNode[] {
    const map = new Map<string, TreeNode>();
    for (const item of items) map.set(item.id, { ...item, children: [], depth: 0 });

    const roots: TreeNode[] = [];
    for (const node of map.values()) {
        if (node.parentId && map.has(node.parentId)) {
            map.get(node.parentId)?.children.push(node);
        } else {
            roots.push(node);
        }
    }

    const setDepth = (nodes: TreeNode[], depth: number) => {
        for (const n of nodes) { n.depth = depth; setDepth(n.children, depth + 1); }
    };
    setDepth(roots, 0);
    return roots;
}

const NODE_ICON: Record<string, React.ElementType> = {
    'org':  Building2,
    'site': MapPin,
    'area': Layers,
    'gw':   Cpu,
};

function nodeIcon(id: string): React.ElementType {
    const prefix = id.split('-')[0];
    return NODE_ICON[prefix] ?? Network;
}

function EquipmentTree({
    nodes,
    selected,
    onSelect,
    expanded,
    onToggle,
}: {
    nodes: TreeNode[];
    selected: I3XEquipment | null;
    onSelect: (eq: I3XEquipment) => void;
    expanded: Set<string>;
    onToggle: (id: string) => void;
}) {
    return (
        <>
            {nodes.map(node => {
                const Icon = nodeIcon(node.id);
                const isSelected = selected?.id === node.id;
                const isExpanded = expanded.has(node.id);
                const hasChildren = node.children.length > 0;
                const isEquipment = node.type === 'Equipment';

                return (
                    <div key={node.id}>
                        <button
                            onClick={() => {
                                onSelect(node);
                                if (hasChildren) onToggle(node.id);
                            }}
                            style={{ paddingLeft: `${node.depth * 16 + 8}px` }}
                            className={cn(
                                'w-full text-left flex items-center gap-2 py-2 pr-3 rounded-sm transition-all text-sm',
                                'hover:bg-primary/5 hover:text-primary',
                                isSelected ? 'bg-primary/10 text-primary font-semibold' : 'text-foreground',
                            )}
                        >
                            {hasChildren ? (
                                isExpanded
                                    ? <ChevronDown size={13} className="shrink-0 text-muted-foreground" />
                                    : <ChevronRight size={13} className="shrink-0 text-muted-foreground" />
                            ) : (
                                <span className="w-[13px] shrink-0" />
                            )}
                            <Icon
                                size={14}
                                className={cn(
                                    'shrink-0',
                                    isEquipment
                                        ? isSelected ? 'text-primary' : 'text-status-info'
                                        : isSelected ? 'text-primary' : 'text-muted-foreground',
                                )}
                            />
                            <span className="truncate">{node.name}</span>
                            {isEquipment && node.attributes?.driver_type && (
                                <Badge variant="outline" className="ml-auto shrink-0 text-[10px] font-mono py-0 px-1 bg-status-info/10 text-status-info border-status-info/20">
                                    {node.attributes.driver_type}
                                </Badge>
                            )}
                            {isEquipment && node.attributes?.enabled === false && (
                                <Badge variant="outline" className="ml-1 shrink-0 text-[10px] py-0 px-1 text-muted-foreground">
                                    OFF
                                </Badge>
                            )}
                        </button>
                        {hasChildren && isExpanded && (
                            <EquipmentTree
                                nodes={node.children}
                                selected={selected}
                                onSelect={onSelect}
                                expanded={expanded}
                                onToggle={onToggle}
                            />
                        )}
                    </div>
                );
            })}
        </>
    );
}


// Property history, rendered with the shared HistoryPanel: byte-for-byte the
// same chrome as the Tags table and the Map popup (header, samples, ranges,
// refresh, dots). Only the source differs — I3X property history.
function PropertyHistoryPanel({ property }: { property: I3XProperty }) {
    const fetchData = useCallback(
        async (rangeHours: number): Promise<HistoryPoint[]> => {
            const to = new Date();
            const from = new Date(to.getTime() - rangeHours * 3600_000);
            const res = await i3xApi.getPropertyHistory(
                property.id,
                from.toISOString(),
                to.toISOString(),
                500,
            );
            return (res.items ?? []).map(p => ({
                t: new Date(p.timestamp).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' }),
                v: p.value,
            }));
        },
        [property.id],
    );
    return (
        <div className="border-t bg-muted/30 p-4">
            <HistoryPanel
                title={property.name}
                fetchData={fetchData}
                chartId={`i3xHist-${property.id}`}
                height={140}
            />
        </div>
    );
}

// ─── API Reference ───────────────────────────────────────────────────────────

// desc = i18n key, resolved with t() at render.
const API_ENDPOINTS = [
    { method: 'GET',  path: '/api/i3x/v1/equipment',                            desc: 'i3xPage.ep_equipment_list' },
    { method: 'GET',  path: '/api/i3x/v1/equipment/:id',                        desc: 'i3xPage.ep_equipment_get' },
    { method: 'GET',  path: '/api/i3x/v1/equipment/:id/children',               desc: 'i3xPage.ep_equipment_children' },
    { method: 'GET',  path: '/api/i3x/v1/equipment/:id/properties',             desc: 'i3xPage.ep_equipment_properties' },
    { method: 'GET',  path: '/api/i3x/v1/equipment/:id/properties/:propId',     desc: 'i3xPage.ep_equipment_property' },
    { method: 'GET',  path: '/api/i3x/v1/properties',                           desc: 'i3xPage.ep_properties_list' },
    { method: 'GET',  path: '/api/i3x/v1/properties/:id',                       desc: 'i3xPage.ep_property_get' },
    { method: 'GET',  path: '/api/i3x/v1/properties/:id/history',               desc: 'i3xPage.ep_property_history' },
    { method: 'PUT',  path: '/api/i3x/v1/properties/:id/value',                 desc: 'i3xPage.ep_property_write' },
    { method: 'POST', path: '/api/i3x/v1/properties/values',                    desc: 'i3xPage.ep_properties_batch' },
    { method: 'GET',  path: '/api/i3x/v1/alarms',                               desc: 'i3xPage.ep_alarms_list' },
    { method: 'GET',  path: '/api/i3x/v1/alarms/history',                       desc: 'i3xPage.ep_alarms_history' },
    { method: 'POST', path: '/api/i3x/v1/alarms/:id/acknowledge',               desc: 'i3xPage.ep_alarm_ack' },
];

const METHOD_COLOR: Record<string, string> = {
    GET:  'bg-status-good/10 text-status-good border-status-good/30',
    PUT:  'bg-status-warning/10 text-status-warning border-status-warning/30',
    POST: 'bg-status-info/10 text-status-info border-status-info/30',
};

// ─── Main page ───────────────────────────────────────────────────────────────

export default function I3XPage() {
    const { t } = useTranslation();
    const { canI3xWrite } = useAuthStore();
    const writeAllowed = canI3xWrite();

    const [allEquipment, setAllEquipment]           = useState<I3XEquipment[]>([]);
    const [selectedEq, setSelectedEq]               = useState<I3XEquipment | null>(null);
    const [expanded, setExpanded]                   = useState<Set<string>>(new Set());
    const [properties, setProperties]               = useState<I3XProperty[]>([]);
    const [propSearch, setPropSearch]               = useState('');
    const [selectedProp, setSelectedProp]           = useState<I3XProperty | null>(null);
    const [alarms, setAlarms]                       = useState<I3XAlarm[]>([]);
    const [alarmHistory, setAlarmHistory]           = useState<I3XAlarm[]>([]);
    const [loadingEquipment, setLoadingEquipment]   = useState(true);
    const [loadingProps, setLoadingProps]           = useState(false);
    const [loadingAlarms, setLoadingAlarms]         = useState(true);
    const [lastRefresh, setLastRefresh]             = useState<Date>(new Date());
    const [ackingId, setAckingId]                   = useState<string | null>(null);

    // Write state
    const [editingPropId, setEditingPropId] = useState<string | null>(null);
    const [editValue, setEditValue]         = useState('');
    const [writing, setWriting]             = useState(false);

    const treeRoots = useMemo(() => buildTree(allEquipment), [allEquipment]);

    const filteredProps = useMemo(
        () =>
            propSearch.trim()
                ? properties.filter(p =>
                      p.name.toLowerCase().includes(propSearch.toLowerCase()) ||
                      p.id.toLowerCase().includes(propSearch.toLowerCase()),
                  )
                : properties,
        [properties, propSearch],
    );

    // Fetch without flipping the loading flags first: on mount they are already true.
    const fetchBase = useCallback(async () => {
        try {
            const [eqRes, alRes, histRes] = await Promise.all([
                i3xApi.listEquipment(),
                i3xApi.listAlarms(),
                i3xApi.listAlarmHistory(100),
            ]);
            const eqItems = eqRes.items ?? [];
            setAllEquipment(eqItems);
            setAlarms(alRes.items ?? []);
            setAlarmHistory(histRes.items ?? []);
            setLastRefresh(new Date());

            // Auto-expand root nodes on first load.
            setExpanded(prev => {
                if (prev.size > 0) return prev;
                const roots = new Set<string>();
                for (const eq of eqItems) if (!eq.parentId) roots.add(eq.id);
                return roots;
            });
        } catch {
            toast.error(i18n.t('i3xPage.load_error'));
        } finally {
            setLoadingEquipment(false);
            setLoadingAlarms(false);
        }
    }, []);

    const loadBase = useCallback(() => {
        setLoadingEquipment(true);
        setLoadingAlarms(true);
        return fetchBase();
    }, [fetchBase]);

    const loadProperties = useCallback(async (eq: I3XEquipment) => {
        setLoadingProps(true);
        setProperties([]);
        setSelectedProp(null);
        setPropSearch('');
        try {
            const res = await i3xApi.listEquipmentProperties(eq.id);
            setProperties(res.items ?? []);
        } catch {
            toast.error(i18n.t('i3xPage.properties_load_error'));
        } finally {
            setLoadingProps(false);
        }
    }, []);

    useEffect(() => {
        startLoad(fetchBase);
        const interval = setInterval(loadBase, 30_000);
        return () => clearInterval(interval);
    }, [fetchBase, loadBase]);

    const handleSelectEquipment = (eq: I3XEquipment) => {
        setSelectedEq(eq);
        setEditingPropId(null);
        setSelectedProp(null);
        if (eq.type === 'Equipment') {
            loadProperties(eq);
        } else {
            setProperties([]);
        }
    };

    const handleToggle = (id: string) => {
        setExpanded(prev => {
            const next = new Set(prev);
            if (next.has(id)) next.delete(id); else next.add(id);
            return next;
        });
    };

    const startEdit = (prop: I3XProperty) => {
        setEditingPropId(prop.id);
        const cur = prop.current?.value;
        setEditValue(cur !== null && cur !== undefined ? String(cur) : '');
    };

    const cancelEdit = () => { setEditingPropId(null); setEditValue(''); };

    const confirmWrite = async (prop: I3XProperty) => {
        // This writes to live industrial equipment. The field is pre-filled with
        // the current value for inspection, so a stray keystroke followed by
        // Enter — muscle memory — used to move a real actuator with no dialog,
        // no undo and no bounds, unlike the synoptic setpoint widget and the
        // recipe loader, which both confirm first.
        // The dialog focuses "Cancel" first, so the same stray Enter backs out.
        if (!(await confirmAction({
            title: i18n.t('ask.write_value', { value: editValue, name: prop.name }),
            description: i18n.t('ask.write_value_desc'),
            confirmLabel: i18n.t('ask.write'),
            destructive: true,
        }))) {
            return;
        }

        setWriting(true);
        try {
            let coerced: unknown = editValue;
            if (prop.dataType === 'Float' || prop.dataType === 'Int32') {
                const n = Number(editValue);
                if (isNaN(n)) { toast.error(t('i3xPage.invalid_value', { type: prop.dataType })); return; }
                coerced = n;
            } else if (prop.dataType === 'Boolean') {
                const lower = editValue.trim().toLowerCase();
                if (!['true','false','1','0'].includes(lower)) {
                    toast.error(t('i3xPage.invalid_boolean'));
                    return;
                }
                coerced = lower === 'true' || lower === '1';
            }
            await i3xApi.writePropertyValue(prop.id, coerced);
            toast.success(t('i3xPage.write_sent', { name: prop.name, value: editValue }));
            setEditingPropId(null);
            setEditValue('');
            setTimeout(() => selectedEq && loadProperties(selectedEq), 1500);
        } catch {
            toast.error(t('i3xPage.write_error', { name: prop.name }));
        } finally {
            setWriting(false);
        }
    };

    const handleKeyDown = (e: KeyboardEvent<HTMLInputElement>, prop: I3XProperty) => {
        if (e.key === 'Enter') confirmWrite(prop);
        if (e.key === 'Escape') cancelEdit();
    };

    const acknowledgeAlarm = async (alarm: I3XAlarm) => {
        setAckingId(alarm.id);
        try {
            await i3xApi.acknowledgeAlarm(alarm.id);
            toast.success(t('i3xPage.alarm_acked', { id: alarm.id }));
            await loadBase();
        } catch {
            toast.error(t('i3xPage.ack_error'));
        } finally {
            setAckingId(null);
        }
    };

    const handleRefresh = () => {
        loadBase();
        if (selectedEq) loadProperties(selectedEq);
    };

    // One row per tag+type+severity (latest event wins): the engine used to
    // stack a new open row every cycle for acknowledged alarms, inflating
    // the count. Severity is part of the key so e.g. a warning and a
    // critical on the same tag+type both stay visible.
    const openAlarms = [...alarms
        .filter(a => a.status !== 'Cleared')
        .reduce((m, a) => {
            const k = `${a.propertyId}|${a.alarmType}|${a.severity}`;
            if (!m.has(k)) m.set(k, a);
            return m;
        }, new Map<string, typeof alarms[number]>())
        .values()];
    const activeAlarmCount = openAlarms.length;
    const ackedAlarmCount = openAlarms.filter(a => a.status === 'Acknowledged').length;
    const equipmentCount   = allEquipment.filter(e => e.type === 'Equipment').length;

    return (
        <div className="space-y-6">
            {/* ── Header ── */}
            <SettingsPageHeader
                title="i3X Access API"
                description={t('settingsUx.i3x.explorer_desc')}
                actions={
                <div className="flex items-center gap-2 text-xs text-muted-foreground">
                    <Clock size={12} />
                    <span>{lastRefresh.toLocaleTimeString(i18n.language)}</span>
                    <Button variant="outline" size="sm" onClick={handleRefresh} className="ml-2">
                        <RefreshCw size={14} className="mr-1" />
                        {t('i3xPage.refresh')}
                    </Button>
                </div>
                }
            />

            {/* ── Stats bar ── */}
            <div className="grid grid-cols-2 sm:grid-cols-2 lg:grid-cols-4 gap-4">
                <Card className="clip-chamfer-sm">
                    <CardContent className="p-4 flex items-center gap-3">
                        <div className="p-2 rounded-lg bg-status-info/10">
                            <Cpu size={18} className="text-status-info" />
                        </div>
                        <div>
                            <p className="text-2xl font-bold">{equipmentCount}</p>
                            <p className="text-xs text-muted-foreground">{t('i3xPage.stat_equipment')}</p>
                        </div>
                    </CardContent>
                </Card>
                <Card className="clip-chamfer-sm">
                    <CardContent className="p-4 flex items-center gap-3">
                        <div className="p-2 rounded-lg bg-muted">
                            <Network size={18} className="text-muted-foreground" />
                        </div>
                        <div>
                            <p className="text-2xl font-bold">{allEquipment.filter(e => e.type === 'Assembly').length}</p>
                            <p className="text-xs text-muted-foreground">{t('i3xPage.stat_assembly')}</p>
                        </div>
                    </CardContent>
                </Card>
                <Card className="clip-chamfer-sm">
                    <CardContent className="p-4 flex items-center gap-3">
                        <div className="p-2 rounded-lg bg-status-info/10">
                            <Tag size={18} className="text-status-info" />
                        </div>
                        <div>
                            <p className="text-2xl font-bold">{selectedEq?.type === 'Equipment' ? properties.length : '—'}</p>
                            <p className="text-xs text-muted-foreground">
                                {selectedEq?.type === 'Equipment' ? t('i3xPage.stat_properties_of', { name: selectedEq.name }) : t('i3xPage.stat_properties_pick')}
                            </p>
                        </div>
                    </CardContent>
                </Card>
                <Card className="clip-chamfer-sm">
                    <CardContent className="p-4 flex items-center gap-3">
                        <div className={cn('p-2 rounded-lg', activeAlarmCount > 0 ? 'bg-status-critical/10' : 'bg-status-good/10')}>
                            <AlertTriangle size={18} className={activeAlarmCount > 0 ? 'text-status-critical' : 'text-status-good'} />
                        </div>
                        <div>
                            <p className="text-2xl font-bold">{activeAlarmCount}</p>
                            <p className="text-xs text-muted-foreground">{t('i3xPage.stat_active_alarms')}</p>
                            {ackedAlarmCount > 0 && (
                                <p className="text-[11px] text-muted-foreground">{t('i3xPage.stat_acked_alarms', { count: ackedAlarmCount })}</p>
                            )}
                        </div>
                    </CardContent>
                </Card>
            </div>

            {/* ── Main tabs ── */}
            <Tabs defaultValue="browser">
                <TabsList className="clip-chamfer-sm">
                    <TabsTrigger value="browser" className="clip-chamfer-sm">
                        <Cpu size={14} className="mr-2" />
                        {t('i3xPage.tab_browser')}
                    </TabsTrigger>
                    <TabsTrigger value="alarms" className="clip-chamfer-sm">
                        <AlertTriangle size={14} className="mr-2" />
                        {t('i3xPage.tab_alarms')}
                        {activeAlarmCount > 0 && (
                            <Badge className="ml-2 bg-status-critical/20 text-status-critical text-xs">{activeAlarmCount}</Badge>
                        )}
                    </TabsTrigger>
                </TabsList>

                {/* ── Equipment Browser ── */}
                <TabsContent value="browser" className="mt-4">
                    <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-5 gap-4">
                        {/* Tree navigator */}
                        <Card className="col-span-2 clip-chamfer-sm">
                            <CardHeader className="pb-2 border-b">
                                <CardTitle className="text-sm flex items-center gap-2">
                                    <Network size={14} className="text-primary" />
                                    {t('i3xPage.hierarchy')}
                                    <Badge variant="outline" className="text-xs ml-auto">{allEquipment.length}</Badge>
                                </CardTitle>
                            </CardHeader>
                            <CardContent className="p-2 max-h-[600px] overflow-y-auto">
                                {loadingEquipment ? (
                                    <div className="space-y-1 p-2">
                                        {[1, 2, 3, 4, 5].map(i => (
                                            <div key={i} className="h-10 sm:h-8 bg-muted animate-pulse rounded" />
                                        ))}
                                    </div>
                                ) : allEquipment.length === 0 ? (
                                    <div className="p-8 text-center text-sm text-muted-foreground">
                                        {t('i3xPage.no_equipment')}
                                    </div>
                                ) : (
                                    <EquipmentTree
                                        nodes={treeRoots}
                                        selected={selectedEq}
                                        onSelect={handleSelectEquipment}
                                        expanded={expanded}
                                        onToggle={handleToggle}
                                    />
                                )}
                            </CardContent>
                        </Card>

                        {/* Properties panel */}
                        <div className="col-span-3 space-y-0">
                            {!selectedEq ? (
                                <Card className="clip-chamfer-sm h-full flex items-center justify-center min-h-[400px]">
                                    <CardContent className="text-center text-muted-foreground p-8">
                                        <Network size={40} className="mx-auto mb-3 opacity-20" />
                                        <p className="text-sm">{t('i3xPage.pick_equipment')}</p>
                                    </CardContent>
                                </Card>
                            ) : selectedEq.type === 'Assembly' ? (
                                <Card className="clip-chamfer-sm h-full min-h-[400px]">
                                    <CardContent className="pt-8 text-center text-muted-foreground p-8">
                                        <Network size={40} className="mx-auto mb-3 opacity-20" />
                                        <p className="text-sm font-medium">{selectedEq.name}</p>
                                        <p className="text-xs mt-2 max-w-xs mx-auto">
                                            {t('i3xPage.assembly_node')} <Badge variant="outline" className="text-xs mx-1">Assembly</Badge> — {t('i3xPage.assembly_hint')} <Badge variant="outline" className="text-xs mx-1">Equipment</Badge>.
                                        </p>
                                        <code className="text-[10px] mt-3 block text-muted-foreground/60 font-mono">{selectedEq.id}</code>
                                        <p className="text-xs mt-4 text-muted-foreground/60 italic">{selectedEq.path}</p>
                                    </CardContent>
                                </Card>
                            ) : (
                                <Card className="clip-chamfer-sm">
                                    <CardHeader className="pb-3 border-b">
                                        <div className="flex items-center justify-between gap-2">
                                            <div className="min-w-0">
                                                <CardTitle className="text-base flex items-center gap-2">
                                                    <Tag size={16} className="text-primary shrink-0" />
                                                    <span className="truncate">{selectedEq.name}</span>
                                                    <span className="text-muted-foreground font-normal text-sm shrink-0">— {t('i3xPage.properties')}</span>
                                                </CardTitle>
                                                <p className="text-[10px] text-muted-foreground mt-0.5 font-mono">{selectedEq.path}</p>
                                            </div>
                                            <Badge variant="outline" className="text-xs shrink-0">
                                                {loadingProps ? '…' : filteredProps.length} / {properties.length}
                                            </Badge>
                                        </div>
                                        <div className="mt-2 relative">
                                            <Search size={13} className="absolute left-2 top-1/2 -translate-y-1/2 text-muted-foreground" />
                                            <Input
                                                placeholder={t('i3xPage.search_property')}
                                                value={propSearch}
                                                onChange={e => setPropSearch(e.target.value)}
                                                className="pl-7 h-10 sm:h-8 text-xs clip-chamfer-sm"
                                            />
                                        </div>
                                    </CardHeader>
                                    <CardContent className="p-0">
                                        {loadingProps ? (
                                            <div className="p-4 space-y-2">
                                                {[1, 2, 3, 4].map(i => (
                                                    <div key={i} className="h-10 bg-muted animate-pulse clip-chamfer-sm" />
                                                ))}
                                            </div>
                                        ) : properties.length === 0 ? (
                                            <div className="p-8 text-center text-sm text-muted-foreground">
                                                {t('i3xPage.no_properties')}
                                            </div>
                                        ) : (
                                            <>
                                                <div className="max-h-[480px] overflow-y-auto">
                                                    <Table>
                                                        <TableHeader>
                                                            <TableRow>
                                                                <TableHead className="text-xs">{t('i3xPage.col_id')}</TableHead>
                                                                <TableHead className="text-xs">{t('common.name')}</TableHead>
                                                                <TableHead className="text-xs">{t('i3xPage.col_type')}</TableHead>
                                                                <TableHead className="text-xs">{t('i3xPage.col_live_value')}</TableHead>
                                                                <TableHead className="text-xs">{t('i3xPage.col_quality')}</TableHead>
                                                                <TableHead className="text-xs">{t('i3xPage.col_timestamp')}</TableHead>
                                                                <TableHead className="text-xs w-16"></TableHead>
                                                            </TableRow>
                                                        </TableHeader>
                                                        <TableBody>
                                                            {filteredProps.map(prop => {
                                                                const isEditing  = editingPropId === prop.id;
                                                                const isHistory  = selectedProp?.id === prop.id;
                                                                return (
                                                                    <TableRow
                                                                        key={prop.id}
                                                                        className={cn(
                                                                            'group',
                                                                            isEditing  && 'bg-primary/5',
                                                                            isHistory  && 'bg-primary/5',
                                                                        )}
                                                                    >
                                                                        <TableCell className="font-mono text-xs text-muted-foreground py-2">
                                                                            {prop.id}
                                                                        </TableCell>
                                                                        <TableCell className="font-medium text-sm py-2">
                                                                            <div className="flex items-center gap-1.5">
                                                                                {prop.name}
                                                                                {prop.historize && (
                                                                                    <Badge variant="outline" className="text-[10px] py-0 px-1 text-status-info border-status-info/40 bg-status-info/10">
                                                                                        {t('i3xPage.hist_badge')}
                                                                                    </Badge>
                                                                                )}
                                                                            </div>
                                                                        </TableCell>
                                                                        <TableCell className="py-2">
                                                                            <DataTypeBadge type={prop.dataType} />
                                                                        </TableCell>
                                                                        <TableCell className="py-2">
                                                                            {isEditing && writeAllowed ? (
                                                                                <div className="flex items-center gap-1">
                                                                                    <Input
                                                                                        autoFocus
                                                                                        value={editValue}
                                                                                        onChange={e => setEditValue(e.target.value)}
                                                                                        onKeyDown={e => handleKeyDown(e, prop)}
                                                                                        placeholder={
                                                                                            prop.dataType === 'Boolean' ? 'true/false'
                                                                                            : prop.dataType === 'Float' ? '0.0'
                                                                                            : prop.dataType === 'Int32' ? '0'
                                                                                            : t('i3xPage.text_placeholder')
                                                                                        }
                                                                                        className="h-9 sm:h-7 text-xs font-mono w-28 clip-chamfer-sm"
                                                                                        disabled={writing}
                                                                                    />
                                                                                    <Button
                                                                                        size="icon" variant="ghost"
                                                                                        className="h-9 sm:h-7 w-9 sm:w-7 text-status-good hover:bg-status-good/10"
                                                                                        onClick={() => confirmWrite(prop)} disabled={writing}
                                                                                    >
                                                                                        {writing ? <Send size={12} className="animate-pulse" /> : <Check size={12} />}
                                                                                    </Button>
                                                                                    <Button
                                                                                        size="icon" variant="ghost"
                                                                                        className="h-9 sm:h-7 w-9 sm:w-7 text-muted-foreground hover:bg-destructive/10 hover:text-destructive"
                                                                                        onClick={cancelEdit} disabled={writing}
                                                                                    >
                                                                                        <X size={12} />
                                                                                    </Button>
                                                                                </div>
                                                                            ) : (
                                                                                <span className="font-mono text-sm font-semibold">
                                                                                    {formatValue(prop.current?.value)}
                                                                                </span>
                                                                            )}
                                                                        </TableCell>
                                                                        <TableCell className="py-2">
                                                                            <QualityBadge quality={prop.current?.quality} />
                                                                        </TableCell>
                                                                        <TableCell className="text-xs text-muted-foreground py-2">
                                                                            {formatTs(prop.current?.timestamp)}
                                                                        </TableCell>
                                                                        <TableCell className="py-2">
                                                                            <div className="flex items-center gap-0.5 opacity-0 group-hover:opacity-100 transition-opacity">
                                                                                {prop.historize && (
                                                                                    <Button
                                                                                        size="icon" variant="ghost"
                                                                                        className={cn('h-7 w-7', isHistory ? 'text-primary bg-primary/10' : 'text-muted-foreground hover:text-primary hover:bg-primary/10')}
                                                                                        onClick={() => setSelectedProp(isHistory ? null : prop)}
                                                                                        title={t('i3xPage.history')}
                                                                                    >
                                                                                        <History size={12} />
                                                                                    </Button>
                                                                                )}
                                                                                {writeAllowed && !isEditing && (
                                                                                    <Button
                                                                                        size="icon" variant="ghost"
                                                                                        className="h-9 sm:h-7 w-9 sm:w-7 text-muted-foreground hover:bg-primary/10 hover:text-primary"
                                                                                        onClick={() => startEdit(prop)}
                                                                                        title={t('i3xPage.write_to', { name: prop.name })}
                                                                                    >
                                                                                        <Pencil size={12} />
                                                                                    </Button>
                                                                                )}
                                                                            </div>
                                                                        </TableCell>
                                                                    </TableRow>
                                                                );
                                                            })}
                                                        </TableBody>
                                                    </Table>
                                                </div>
                                                {selectedProp && (
                                                    <PropertyHistoryPanel property={selectedProp} />
                                                )}
                                            </>
                                        )}
                                    </CardContent>
                                </Card>
                            )}
                        </div>
                    </div>
                </TabsContent>

                {/* ── Alarms ── */}
                <TabsContent value="alarms" className="mt-4 space-y-4">
                    <Card className="clip-chamfer-sm">
                        <CardHeader className="pb-3 border-b">
                            <CardTitle className="text-sm flex items-center gap-2">
                                <Zap size={15} className="text-status-critical" />
                                {t('i3xPage.active_alarms')}
                                <Badge className="bg-status-critical/15 text-status-critical border-status-critical/30 text-xs">{activeAlarmCount}</Badge>
                            </CardTitle>
                        </CardHeader>
                        <CardContent className="p-0">
                            {loadingAlarms ? (
                                <div className="p-4 space-y-2">
                                    {[1, 2].map(i => <div key={i} className="h-10 bg-muted animate-pulse clip-chamfer-sm" />)}
                                </div>
                            ) : openAlarms.length === 0 ? (
                                <div className="p-8 text-center flex flex-col items-center gap-2">
                                    <CheckCircle2 size={32} className="text-status-good opacity-60" />
                                    <p className="text-sm text-muted-foreground">{t('i3xPage.no_active_alarms')}</p>
                                </div>
                            ) : (
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead className="text-xs w-8"></TableHead>
                                            <TableHead className="text-xs">{t('i3xPage.col_id')}</TableHead>
                                            <TableHead className="text-xs">{t('i3xPage.col_equipment')}</TableHead>
                                            <TableHead className="text-xs">{t('i3xPage.col_property')}</TableHead>
                                            <TableHead className="text-xs">{t('i3xPage.col_type')}</TableHead>
                                            <TableHead className="text-xs">{t('i3xPage.col_message')}</TableHead>
                                            <TableHead className="text-xs">{t('i3xPage.col_status')}</TableHead>
                                            <TableHead className="text-xs">{t('i3xPage.col_trigger')}</TableHead>
                                            {writeAllowed && <TableHead className="text-xs w-24"></TableHead>}
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {openAlarms.map(alarm => (
                                            <TableRow key={alarm.id}>
                                                <TableCell><SeverityIcon severity={alarm.severity} /></TableCell>
                                                <TableCell className="font-mono text-xs text-muted-foreground">{alarm.id}</TableCell>
                                                <TableCell className="text-xs">{alarm.equipmentName || alarm.equipmentId}</TableCell>
                                                <TableCell className="text-xs">{alarm.propertyName || alarm.propertyId}</TableCell>
                                                <TableCell className="text-xs">{alarm.alarmType}</TableCell>
                                                <TableCell className="text-sm max-w-[200px] truncate">{alarm.message}</TableCell>
                                                <TableCell>
                                                    <Badge variant="outline" className={cn('text-xs', {
                                                        'text-status-critical border-status-critical/30':       alarm.status === 'Active',
                                                        'text-status-warning border-status-warning/30': alarm.status === 'Acknowledged',
                                                    })}>
                                                        {t(`i3xPage.status_${alarm.status}`, { defaultValue: alarm.status })}
                                                    </Badge>
                                                </TableCell>
                                                <TableCell className="text-xs text-muted-foreground">{formatTs(alarm.triggerTime)}</TableCell>
                                                {writeAllowed && (
                                                    <TableCell>
                                                        {alarm.status === 'Active' && (
                                                            <Button
                                                                variant="outline"
                                                                size="sm"
                                                                className="h-9 sm:h-7 text-xs clip-chamfer-sm"
                                                                onClick={() => acknowledgeAlarm(alarm)}
                                                                disabled={ackingId === alarm.id}
                                                            >
                                                                {ackingId === alarm.id ? (
                                                                    <RefreshCw size={11} className="mr-1 animate-spin" />
                                                                ) : (
                                                                    <Bell size={11} className="mr-1" />
                                                                )}
                                                                {t('i3xPage.ack')}
                                                            </Button>
                                                        )}
                                                        {alarm.status === 'Acknowledged' && (
                                                            <div className="flex items-center gap-1 text-[10px] text-muted-foreground">
                                                                <BellOff size={10} />
                                                                {alarm.ackUser && <span>{alarm.ackUser}</span>}
                                                            </div>
                                                        )}
                                                    </TableCell>
                                                )}
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            )}
                        </CardContent>
                    </Card>

                    <Card className="clip-chamfer-sm">
                        <CardHeader className="pb-3 border-b">
                            <CardTitle className="text-sm flex items-center gap-2">
                                <Clock size={15} className="text-muted-foreground" />
                                {t('i3xPage.alarm_history')}
                                <Badge variant="outline" className="text-xs">{alarmHistory.length}</Badge>
                            </CardTitle>
                        </CardHeader>
                        <CardContent className="p-0">
                            {alarmHistory.length === 0 ? (
                                <div className="p-6 text-center text-sm text-muted-foreground">{t('i3xPage.no_history_events')}</div>
                            ) : (
                                <div className="max-h-72 overflow-y-auto">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead className="text-xs w-8"></TableHead>
                                                <TableHead className="text-xs">{t('i3xPage.col_property')}</TableHead>
                                                <TableHead className="text-xs">{t('i3xPage.col_equipment')}</TableHead>
                                                <TableHead className="text-xs">{t('i3xPage.col_message')}</TableHead>
                                                <TableHead className="text-xs">{t('i3xPage.col_status')}</TableHead>
                                                <TableHead className="text-xs">{t('i3xPage.col_trigger')}</TableHead>
                                                <TableHead className="text-xs">{t('i3xPage.col_clear')}</TableHead>
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {alarmHistory.map(alarm => (
                                                <TableRow key={alarm.id} className="opacity-80">
                                                    <TableCell><SeverityIcon severity={alarm.severity} /></TableCell>
                                                    <TableCell className="text-xs">{alarm.propertyName || alarm.propertyId}</TableCell>
                                                    <TableCell className="text-xs text-muted-foreground">{alarm.equipmentName}</TableCell>
                                                    <TableCell className="text-xs max-w-[180px] truncate">{alarm.message}</TableCell>
                                                    <TableCell>
                                                        <Badge variant="outline" className="text-xs text-muted-foreground">
                                                            {t(`i3xPage.status_${alarm.status}`, { defaultValue: alarm.status })}
                                                        </Badge>
                                                    </TableCell>
                                                    <TableCell className="text-xs text-muted-foreground">{formatTsFull(alarm.triggerTime)}</TableCell>
                                                    <TableCell className="text-xs text-muted-foreground">{alarm.clearTime ? formatTsFull(alarm.clearTime) : '—'}</TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </div>
                            )}
                        </CardContent>
                    </Card>
                </TabsContent>
            </Tabs>
        </div>
    );
}

// ─── Settings › Integrazioni › i3X ──────────────────────────────────────────

/** What a client needs to use the API: endpoints, ids, quality, rights. */
function I3XReference() {
    const { t } = useTranslation();
    return (
        <div className="space-y-4">
            <Card className="clip-chamfer-sm">
                <CardHeader className="pb-3 border-b">
                    <CardTitle className="text-sm flex items-center gap-2">
                        <BookOpen size={15} className="text-primary" />
                        {t('i3xPage.endpoints_title')}
                    </CardTitle>
                    <p className="text-xs text-muted-foreground mt-1">
                        {t('i3xPage.auth')} <code className="bg-muted px-1 rounded text-xs">Authorization: Bearer &lt;token&gt;</code> — {t('i3xPage.multitenancy')} <code className="bg-muted px-1 rounded text-xs">X-Organization-ID: &lt;n&gt;</code>
                    </p>
                </CardHeader>
                <CardContent className="p-0">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead className="text-xs w-16">{t('i3xPage.col_method')}</TableHead>
                                <TableHead className="text-xs">{t('i3xPage.col_endpoint')}</TableHead>
                                <TableHead className="text-xs">{t('i3xPage.col_description')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {API_ENDPOINTS.map(ep => (
                                <TableRow key={ep.path + ep.method}>
                                    <TableCell>
                                        <Badge variant="outline" className={cn('text-xs font-mono', METHOD_COLOR[ep.method] ?? '')}>
                                            {ep.method}
                                        </Badge>
                                    </TableCell>
                                    <TableCell className="font-mono text-xs">{ep.path}</TableCell>
                                    <TableCell className="text-xs text-muted-foreground">{t(ep.desc)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                {/* ID mapping */}
                <Card className="clip-chamfer-sm">
                    <CardHeader className="pb-3 border-b">
                        <CardTitle className="text-sm flex items-center gap-2">
                            <ArrowRight size={15} className="text-primary" />
                            {t('i3xPage.id_mapping')}
                        </CardTitle>
                    </CardHeader>
                    <CardContent className="p-4 space-y-2">
                        {[
                            { from: 'Organization (id: 1)', to: 'Assembly "org-1"',  color: 'text-muted-foreground' },
                            { from: 'Site (id: 5)',         to: 'Assembly "site-5"', color: 'text-muted-foreground' },
                            { from: 'Area (id: 2)',         to: 'Assembly "area-2"', color: 'text-muted-foreground' },
                            { from: 'Gateway (id: 3)',      to: 'Equipment "gw-3"',  color: 'text-status-info'  },
                            { from: 'Tag (id: 42)',         to: 'Property "tag-42"', color: 'text-status-info'},
                            { from: 'AlarmEvent (id: 7)',   to: 'Alarm "alarm-7"',   color: 'text-status-critical'   },
                        ].map(m => (
                            <div key={m.from} className="flex items-center gap-2 text-xs p-2 bg-muted/40 clip-chamfer-sm">
                                <code className="text-muted-foreground shrink-0">{m.from}</code>
                                <ArrowRight size={10} className="text-muted-foreground shrink-0" />
                                <code className={cn('font-semibold', m.color)}>{m.to}</code>
                            </div>
                        ))}
                    </CardContent>
                </Card>

                {/* Quality codes + auth notes */}
                <div className="space-y-4">
                    <Card className="clip-chamfer-sm">
                        <CardHeader className="pb-3 border-b">
                            <CardTitle className="text-sm flex items-center gap-2">
                                <Tag size={15} className="text-primary" />
                                {t('i3xPage.quality_codes')}
                            </CardTitle>
                        </CardHeader>
                        <CardContent className="p-4 space-y-2">
                            {[
                                { q: 192, label: 'i3xPage.quality_192' },
                                { q: 64,  label: 'i3xPage.quality_64' },
                                { q: 0,   label: 'i3xPage.quality_0' },
                            ].map(({ q, label }) => (
                                <div key={q} className="flex items-center gap-3 text-xs">
                                    <QualityBadge quality={q} />
                                    <span className="text-muted-foreground">{t(label)}</span>
                                </div>
                            ))}
                        </CardContent>
                    </Card>

                    <Card className="clip-chamfer-sm">
                        <CardHeader className="pb-3 border-b">
                            <CardTitle className="text-sm flex items-center gap-2">
                                <CheckCircle2 size={15} className="text-status-good" />
                                {t('i3xPage.permissions')}
                            </CardTitle>
                        </CardHeader>
                        <CardContent className="p-4 space-y-2 text-xs text-muted-foreground">
                            <div><Badge variant="outline" className="text-xs mr-1">{t('i3xPage.perm_any_role')}</Badge> {t('i3xPage.perm_read')}</div>
                            <div><Badge variant="outline" className="text-xs mr-1 text-status-warning border-status-warning/40">i3x_write</Badge> {t('i3xPage.perm_write')}</div>
                            <div><Badge variant="outline" className="text-xs mr-1 text-status-info border-status-info/40">admin</Badge> {t('i3xPage.perm_admin')}</div>
                        </CardContent>
                    </Card>
                </div>
            </div>
        </div>
    );
}

/**
 * The i3X integration as a setting: whether it is on, how a client
 * authenticates and with which rights, where the reference is. Browsing and
 * writing by hand is a developer tool (Sistema › Strumenti sviluppatore).
 */
export function I3XSettingsPage() {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const base = `${window.location.origin}/api/i3x/v1`;
    const copy = (text: string) => {
        void navigator.clipboard?.writeText(text).then(() => toast.success(t('settingsUx.copied')), () => undefined);
    };
    return (
        <div className="space-y-6">
            <SettingsPageHeader title="i3X" description={t('settingsUx.i3x.config_desc')}
                secondaryActions={isAdmin() ? (
                    <Button variant="outline" size="sm" asChild>
                        <Link to="/settings/system/developer"><Search className="mr-1.5 size-4" aria-hidden />{t('settingsUx.i3x.open_explorer')}</Link>
                    </Button>
                ) : undefined}
            />
            <SettingsCard title={t('settingsUx.i3x.access_title')} description={t('settingsUx.i3x.access_desc')}>
                <div className="divide-y">
                    <SettingsField label={t('settingsUx.i3x.status')} help={t('settingsUx.i3x.status_help')}>
                        <StatusBadge tone="good">{t('settingsUx.i3x.enabled')}</StatusBadge>
                    </SettingsField>
                    <SettingsField id="i3x-base" label={t('settingsUx.i3x.base_url')} help={t('settingsUx.i3x.base_url_help')}>
                        <div className="flex items-center gap-2">
                            <Input id="i3x-base" readOnly value={base} className="font-mono text-xs" />
                            <Button variant="outline" size="sm" onClick={() => copy(base)}>{t('settingsUx.copy')}</Button>
                        </div>
                    </SettingsField>
                    <SettingsField label={t('settingsUx.i3x.credentials')} help={t('settingsUx.i3x.credentials_help')}>
                        <div className="flex flex-wrap gap-2 text-sm">
                            <code className="rounded bg-muted px-1.5 py-0.5 text-xs">Authorization: Bearer &lt;token&gt;</code>
                            <code className="rounded bg-muted px-1.5 py-0.5 text-xs">X-Organization-ID: &lt;n&gt;</code>
                        </div>
                        {isAdmin() && (
                            <p className="mt-2 text-sm">
                                <Link to="/settings/security/api-keys" className="underline underline-offset-4">{t('settingsUx.i3x.manage_keys')}</Link>
                            </p>
                        )}
                    </SettingsField>
                    <SettingsField label={t('settingsUx.i3x.write')} help={t('settingsUx.i3x.write_help')}>
                        {isAdmin() ? (
                            <Link to="/settings/users" className="text-sm underline underline-offset-4">{t('settingsUx.i3x.manage_users')}</Link>
                        ) : <span className="text-sm text-muted-foreground">{t('settingsUx.i3x.ask_admin')}</span>}
                    </SettingsField>
                    <SettingsField label={t('settingsUx.i3x.docs')} help={t('settingsUx.i3x.docs_help')}>
                        <div className="flex flex-col gap-1 text-sm">
                            <a href="/swagger/index.html" target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 underline underline-offset-4">
                                <BookOpen className="size-4" aria-hidden /> {t('settingsUx.i3x.docs_api')}
                            </a>
                            <a href="https://www.cesmii.org/" target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 underline underline-offset-4">
                                <ArrowRight className="size-4" aria-hidden /> {t('settingsUx.i3x.docs_cesmii')}
                            </a>
                        </div>
                    </SettingsField>
                </div>
            </SettingsCard>
            <I3XReference />
        </div>
    );
}
