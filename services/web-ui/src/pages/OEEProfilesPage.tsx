import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Download, Gauge, Loader2, Pencil, Plus, Power, PowerOff, Trash2 } from '@/components/icons';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import {
    oeeApi, OEEProfile, OEEProfileRequest, OEETagTestResult,
} from '@/api/dashboard';
import { areasApi } from '@/api/areas';
import { tagsApi } from '@/api/tags';
import type { Tag } from '@/types';

import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { MoreActions } from '@/components/ui/more-actions';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter, DialogDescription,
} from '@/components/ui/dialog';
import {
    Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs';
import { OEEHistoryChart } from '@/components/oee/OEEHistoryChart';
import { OEEShiftMatrix } from '@/components/oee/OEEShiftMatrix';
import { OEELossPareto } from '@/components/oee/OEELossPareto';
import { OEEAlertRules } from '@/components/oee/OEEAlertRules';
import { OEEHierarchyView } from '@/components/oee/OEEHierarchyView';
import { num, Pct, ProfilePicker } from '@/components/oee/shared';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import i18n from '@/i18n';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { InfoTip } from '@/components/verticals/kit';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';

// The OEE profiles: each one is a unit of its own, a line, a machine or a
// department, with its tags, its target and its analyses.

// label = i18n key, resolved with tr() at render.
const WINDOW_PRESETS = [
    { value: 60,   label: 'oeeProfiles.window_1h' },
    { value: 240,  label: 'oeeProfiles.window_4h' },
    { value: 480,  label: 'oeeProfiles.window_8h' },
    { value: 720,  label: 'oeeProfiles.window_12h' },
    { value: 1440, label: 'oeeProfiles.window_24h' },
];

const candidatesFor = (tags: Tag[], role: 'running' | 'counter'): Tag[] => {
    if (role === 'running') return tags.filter((t) => t.data_type === 'BOOL');
    return tags.filter((t) => ['INT', 'DINT', 'REAL'].includes(t.data_type));
};

const autoDetect = (tags: Tag[], keywords: string[]): number => {
    for (const kw of keywords) {
        const found = tags.find((t) => {
            const s = `${t.alias ?? ''} ${t.code}`.toLowerCase();
            return s.includes(kw);
        });
        if (found) return found.id;
    }
    return 0;
};

// ────────────────────────────────────────────────────────────────────────
// Editor
// ────────────────────────────────────────────────────────────────────────

/** A part of the form: its title and a line above, no box. */
const Part = ({ title, children }: { title: string; children: ReactNode }) => (
    <section className="space-y-3 border-t pt-4 first:border-t-0 first:pt-0">
        <h3 className="text-sm font-semibold">{title}</h3>
        {children}
    </section>
);

const SwitchRow = ({ id, label, hint, checked, onChange }: {
    id: string; label: string; hint: string; checked: boolean; onChange: (v: boolean) => void;
}) => (
    <div className="flex items-start justify-between gap-6 py-2.5 first:pt-0 last:pb-0">
        <div className="min-w-0 space-y-0.5">
            <Label htmlFor={id} className="cursor-pointer">{label}</Label>
            <p className="text-xs text-muted-foreground">{hint}</p>
        </div>
        <Switch id={id} checked={checked} onCheckedChange={onChange} />
    </div>
);

/**
 * One tag of the machine: chosen from the area's, proposed by name when the
 * list arrives, and tried at once to say whether it behaves as it should.
 */
const TagSlot = ({
    title, hint, role, allTags, currentId, onChange, keywords, optional = false, children,
}: {
    title: string;
    hint: string;
    role: 'running' | 'counter';
    allTags: Tag[];
    currentId: number | null;
    onChange: (v: number | null) => void;
    keywords: string[];
    optional?: boolean;
    children?: ReactNode;
}) => {
    const { t: tr } = useTranslation();
    const candidates = useMemo(() => candidatesFor(allTags, role), [allTags, role]);

    useEffect(() => {
        if (currentId !== null && currentId > 0) return;
        const guess = autoDetect(candidates, keywords);
        if (guess > 0) onChange(guess);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [candidates.length]);

    const tagId = currentId ?? 0;
    const { data: testRes, isFetching } = useQuery({
        queryKey: ['oee-test', tagId, role],
        queryFn: () => oeeApi.testTag(tagId, role),
        enabled: tagId > 0,
        refetchInterval: 15_000,
    });
    const id = `oee-slot-${keywords[0]}`;

    return (
        <div className="grid gap-x-8 gap-y-2 py-3 first:pt-0 last:pb-0 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
            <div className="space-y-0.5">
                <Label htmlFor={id}>
                    {title}{optional && <span className="font-normal text-muted-foreground"> ({tr('common.optional')})</span>}
                </Label>
                <p className="text-xs text-muted-foreground">{hint}</p>
            </div>
            <div className="min-w-0 space-y-2">
                <Select
                    value={tagId > 0 ? String(tagId) : 'none'}
                    onValueChange={(v) => onChange(v === 'none' ? null : parseInt(v, 10))}
                >
                    <SelectTrigger id={id}>
                        <SelectValue placeholder={role === 'running' ? tr('oeeProfiles.pick_tag_bool') : tr('oeeProfiles.pick_tag_numeric')} />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="none">
                            <span className="text-muted-foreground">{tr('oeeProfiles.tag_not_configured')}</span>
                        </SelectItem>
                        {candidates.map((t) => (
                            <SelectItem key={t.id} value={String(t.id)}>
                                {t.alias || t.code} <span className="ml-1 text-xs text-muted-foreground">{t.data_type}</span>
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>
                {tagId > 0 && <TagVerdict role={role} result={testRes} loading={isFetching} />}
                {children}
            </div>
        </div>
    );
};

const TagVerdict = ({
    role, result, loading,
}: { role: 'running' | 'counter'; result?: OEETagTestResult; loading: boolean }) => {
    const { t: tr, i18n: { language } } = useTranslation();
    if (loading && !result) {
        return (
            <p className="flex items-center gap-2 text-xs text-muted-foreground">
                <Loader2 size={16} className="animate-spin" /> {tr('oeeProfiles.checking')}
            </p>
        );
    }
    if (!result) return null;
    const running = role === 'running';
    const verdict = result.ok
        ? tr(running ? 'oeeProfiles.verdict_bool_ok' : 'oeeProfiles.verdict_counter_ok')
        : tr(running ? 'oeeProfiles.verdict_bool_bad' : 'oeeProfiles.verdict_counter_bad');
    const facts = [
        tr('oeeProfiles.now', { value: num(result.current_value, language, Number.isInteger(result.current_value) ? 0 : 1) }),
        !running && `${result.delta >= 0 ? '+' : ''}${num(result.delta, language)}`,
        tr('oeeProfiles.samples', { count: result.samples_count }),
    ].filter(Boolean).join(', ');

    return (
        <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <StatusBadge tone={result.ok ? 'good' : result.warnings.length > 0 ? 'warning' : 'critical'}>{verdict}</StatusBadge>
                <span className="text-xs text-muted-foreground">{facts}</span>
            </div>
            {result.warnings.map((w, i) => (<p key={i} className="text-xs text-muted-foreground">{w}</p>))}
        </div>
    );
};

const ProfileEditor = ({
    open, onClose, initial, areas, onSaved,
}: {
    open: boolean;
    onClose: () => void;
    initial: OEEProfile | null;
    areas: { id: number; name: string }[];
    onSaved: () => void;
}) => {
    const { t: tr } = useTranslation();
    const [name, setName]                 = useState('');
    const [description, setDescription]   = useState('');
    const [areaId, setAreaId]             = useState<number | null>(null);
    const [runId, setRunId]               = useState<number | null>(null);
    const [prodId, setProdId]             = useState<number | null>(null);
    const [goodId, setGoodId]             = useState<number | null>(null);
    const [pph, setPph]                   = useState(0);
    const [windowMin, setWindowMin]       = useState(480);
    const [targetOEE, setTargetOEE]       = useState(85);
    const [enabled, setEnabled]           = useState(true);
    const [respectShifts, setRespectShifts]           = useState(true);
    const [respectMaintenance, setRespectMaintenance] = useState(true);
    const [availMode, setAvailMode]                   = useState('values');
    const [saving, setSaving]             = useState(false);

    const { data: filteredTags } = useQuery({
        queryKey: ['tags-area', areaId],
        queryFn: () => tagsApi.getAll(null, areaId),
        enabled: !!areaId,
    });
    const allTags = filteredTags ?? [];

    // Reset the form whenever the dialog opens or the edited profile changes,
    // adjusting state during render rather than in an effect.
    const [syncedWith, setSyncedWith] = useState<{ open: boolean; initial: OEEProfile | null }>({ open: false, initial: null });
    if (syncedWith.open !== open || syncedWith.initial !== initial) {
        setSyncedWith({ open, initial });
        if (open) {
            if (initial) {
                setName(initial.name);
                setDescription(initial.description ?? '');
                setAreaId(initial.area_id ?? null);
                setRunId(initial.run_time_tag_id ?? null);
                setProdId(initial.produced_tag_id ?? null);
                setGoodId(initial.good_tag_id ?? null);
                setPph(initial.target_pieces_per_hour);
                setWindowMin(initial.window_minutes);
                setTargetOEE(initial.target_oee);
                setEnabled(initial.enabled);
                setRespectShifts(initial.respect_shifts ?? true);
                setRespectMaintenance(initial.respect_maintenance ?? true);
                setAvailMode(initial.availability_mode ?? 'values');
            } else {
                setName(''); setDescription(''); setAreaId(null);
                setRunId(null); setProdId(null); setGoodId(null);
                setPph(0); setWindowMin(480); setTargetOEE(85); setEnabled(true);
                setRespectShifts(true); setRespectMaintenance(true); setAvailMode('values');
            }
        }
    }

    const handleSave = async () => {
        if (!name.trim()) {
            toast.error(tr('oeeProfiles.name_required'));
            return;
        }
        setSaving(true);
        try {
            const payload: OEEProfileRequest = {
                name: name.trim(),
                description: description.trim() || undefined,
                area_id: areaId,
                run_time_tag_id: runId,
                produced_tag_id: prodId,
                good_tag_id: goodId,
                target_pieces_per_hour: pph,
                window_minutes: windowMin,
                target_oee: targetOEE,
                display_order: initial?.display_order ?? 0,
                enabled,
                respect_shifts: respectShifts,
                respect_maintenance: respectMaintenance,
                availability_mode: availMode,
            };
            if (initial) {
                await oeeApi.updateProfile(initial.id, payload);
                toast.success(tr('oeeProfiles.updated'));
            } else {
                await oeeApi.createProfile(payload);
                toast.success(tr('oeeProfiles.created'));
            }
            onSaved();
            onClose();
        } catch (e: unknown) {
            toast.error(tr('oeeProfiles.save_failed', { msg: (e as Error)?.message ?? tr('oee.unknown_error') }));
        } finally {
            setSaving(false);
        }
    };

    const noTagRecognized = !runId && !prodId && !goodId && allTags.length > 0;

    return (
        <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{initial ? tr('oeeProfiles.edit_title') : tr('oeeProfiles.new_title')}</DialogTitle>
                    <DialogDescription>{tr('oeeProfiles.editor_desc')}</DialogDescription>
                </DialogHeader>

                <div className="space-y-5">
                    <Part title={tr('oeeProfiles.part_unit')}>
                        <div className="grid gap-4 md:grid-cols-2">
                            <Field label={tr('common.name')} htmlFor="oee-name">
                                <Input id="oee-name" value={name} onChange={(e) => setName(e.target.value)}
                                    placeholder={tr('oeeProfiles.name_placeholder')} />
                            </Field>
                            <Field label={tr('common.area')} htmlFor="oee-area" optional>
                                <Select value={areaId ? String(areaId) : 'none'}
                                    onValueChange={(v) => setAreaId(v === 'none' ? null : parseInt(v, 10))}>
                                    <SelectTrigger id="oee-area"><SelectValue placeholder={tr('oeeProfiles.no_area')} /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="none">{tr('oeeProfiles.no_area')}</SelectItem>
                                        {areas.map((a) => (
                                            <SelectItem key={a.id} value={String(a.id)}>{a.name}</SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </Field>
                            <Field label={tr('oeeProfiles.description')} htmlFor="oee-desc" optional className="md:col-span-2">
                                <Input id="oee-desc" value={description} onChange={(e) => setDescription(e.target.value)}
                                    placeholder={tr('oeeProfiles.description_placeholder')} />
                            </Field>
                        </div>
                        <SwitchRow id="oee-enabled" label={tr('oeeProfiles.active_profile')} hint={tr('oeeProfiles.active_hint')}
                            checked={enabled} onChange={setEnabled} />
                    </Part>

                    <Part title={tr('oeeProfiles.production_tags')}>
                        {(!areaId || noTagRecognized) && (
                            <p className="text-sm text-muted-foreground">
                                {tr(areaId ? 'oeeProfiles.autodetect_none' : 'oeeProfiles.pick_area_first')}
                            </p>
                        )}
                        <div className="divide-y">
                            <TagSlot
                                title={tr('oeeProfiles.slot_running')}
                                hint={tr('oeeProfiles.slot_running_hint')}
                                role="running"
                                allTags={allTags}
                                currentId={runId}
                                onChange={setRunId}
                                keywords={[
                                // IT — comuni in fabbriche italiane
                                'marcia', 'in_marcia', 'macchina_on', 'linea_on', 'stato_macchina', 'stato', 'attiva', 'attivo', 'avvio', 'start',
                                // EN — convenzioni internazionali
                                'running', 'run_state', 'machine_run', 'plc_run', 'is_running', 'in_run', 'run_ok', 'enable',
                                // Abbreviazioni PLC
                                's1', 's2', 'st1', 'st2', 'st_run', 'on_off',
                            ]}
                            />
                            <TagSlot
                                title={tr('oeeProfiles.slot_produced')}
                                hint={tr('oeeProfiles.slot_produced_hint')}
                                role="counter"
                                allTags={allTags}
                                currentId={prodId}
                                onChange={setProdId}
                                keywords={[
                                // IT
                                'pezzi_prodotti', 'totalizzatore', 'totale', 'produzione', 'prodotti', 'pz_tot', 'tot_pz', 'pz_prodotti',
                                // EN
                                'produced', 'production_count', 'pieces_count', 'piece_count', 'totalcount', 'total_pieces', 'pcs_produced',
                                // Abbreviazioni
                                'cont', 'counter', 'count', 'tot', 'pcs', 'pz', 'qty_tot',
                            ]}
                            >
                                <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 pt-1">
                                    <Label htmlFor="oee-pph" className="font-normal">{tr('oeeProfiles.target_pph')}</Label>
                                    <Input id="oee-pph" type="number" min={0} step={1} className="w-28 text-right"
                                        value={pph} onChange={(e) => setPph(parseFloat(e.target.value) || 0)}
                                        placeholder={tr('oeeProfiles.target_pph_placeholder')} />
                                    <span className="text-sm text-muted-foreground">{tr('oeeProfiles.pph_unit')}</span>
                                </div>
                            </TagSlot>
                            <TagSlot
                                title={tr('oeeProfiles.slot_good')}
                                hint={tr('oeeProfiles.slot_good_hint')}
                                role="counter"
                                allTags={allTags}
                                currentId={goodId}
                                onChange={setGoodId}
                                keywords={[
                                // IT
                                'pezzi_buoni', 'buoni', 'conformi', 'pz_ok', 'ok_pz', 'pz_buoni', 'buoni_ok', 'qualita_ok',
                                // EN
                                'good', 'good_pieces', 'good_count', 'goodpiecescount', 'good_pcs', 'pcs_good', 'ok_count', 'pass_count',
                                // Abbreviazioni
                                'ok', 'pass',
                            ]}
                                optional
                            />
                        </div>
                    </Part>

                    <Part title={tr('oeeProfiles.part_calc')}>
                        <div className="grid gap-4 md:grid-cols-[1fr_9rem_2fr]">
                            <Field label={tr('oeeProfiles.window')} htmlFor="oee-window">
                                <Select value={String(windowMin)} onValueChange={(v) => setWindowMin(parseInt(v, 10))}>
                                    <SelectTrigger id="oee-window"><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        {WINDOW_PRESETS.map((p) => (
                                            <SelectItem key={p.value} value={String(p.value)}>{tr(p.label)}</SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </Field>
                            <Field label={tr('oeeProfiles.target_oee')} htmlFor="oee-target">
                                <Input id="oee-target" type="number" min={0} max={100} step={1} className="text-right"
                                    value={targetOEE} onChange={(e) => setTargetOEE(parseFloat(e.target.value) || 0)} />
                            </Field>
                            <Field label={tr('oeeProfiles.availability_mode')} htmlFor="oee-avail"
                                hint={tr(availMode === 'alarms' ? 'oeeProfiles.availability_alarms_hint' : 'oeeProfiles.availability_values_hint')}>
                                <Select value={availMode} onValueChange={setAvailMode}>
                                    <SelectTrigger id="oee-avail"><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="values">{tr('oeeProfiles.availability_values')}</SelectItem>
                                        <SelectItem value="alarms">{tr('oeeProfiles.availability_alarms')}</SelectItem>
                                    </SelectContent>
                                </Select>
                            </Field>
                        </div>
                        <div className="divide-y">
                            <SwitchRow id="respect-shifts" label={tr('oeeProfiles.respect_shifts')} hint={tr('oeeProfiles.respect_shifts_hint')}
                                checked={respectShifts} onChange={setRespectShifts} />
                            <SwitchRow id="respect-maint" label={tr('oeeProfiles.respect_maintenance')} hint={tr('oeeProfiles.respect_maintenance_hint')}
                                checked={respectMaintenance} onChange={setRespectMaintenance} />
                        </div>
                    </Part>
                </div>

                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={saving}>{tr('common.cancel')}</Button>
                    <Button onClick={handleSave} disabled={saving}>
                        {saving && <Loader2 size={16} className="animate-spin" />}
                        {initial ? tr('oeeProfiles.save_changes') : tr('oeeProfiles.create_profile')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};

// ────────────────────────────────────────────────────────────────────────
// Page
// ────────────────────────────────────────────────────────────────────────
const OEEProfilesPage = () => {
    const { t: tr } = useTranslation();
    const [editorOpen, setEditorOpen]   = useState(false);
    const [editing, setEditing]         = useState<OEEProfile | null>(null);
    const queryClient = useQueryClient();

    const { data: profiles, isLoading, error: profilesError, refetch: refetchProfiles } = useQuery({
        queryKey: ['oee-profiles'],
        queryFn: oeeApi.listProfiles,
    });

    const { data: areas } = useQuery({
        queryKey: ['areas-all'],
        queryFn: () => areasApi.getAll(),
    });

    const handleDelete = async (p: OEEProfile) => {
        if (!(await confirmAction({ title: i18n.t('ask.delete_named', { name: p.name }), description: i18n.t('ask.irreversible'), destructive: true }))) return;
        try {
            await oeeApi.deleteProfile(p.id);
            toast.success(tr('oeeProfiles.deleted'));
            queryClient.invalidateQueries({ queryKey: ['oee-profiles'] });
            queryClient.invalidateQueries({ queryKey: ['oee-snapshot'] });
        } catch (e: unknown) {
            toast.error(tr('oee.error_with_msg', { msg: (e as Error)?.message ?? tr('oee.unknown_error') }));
        }
    };

    const handleToggle = async (p: OEEProfile) => {
        try {
            await oeeApi.updateProfile(p.id, {
                name: p.name,
                description: p.description,
                area_id: p.area_id ?? null,
                gateway_id: p.gateway_id ?? null,
                run_time_tag_id: p.run_time_tag_id ?? null,
                produced_tag_id: p.produced_tag_id ?? null,
                good_tag_id: p.good_tag_id ?? null,
                target_pieces_per_hour: p.target_pieces_per_hour,
                window_minutes: p.window_minutes,
                target_oee: p.target_oee,
                display_order: p.display_order,
                // Sent back as they are: the server gives an absent field its
                // default, so switching a profile on or off turned "respect
                // shifts/maintenance" back on and the downtime source back to
                // the sensor values.
                respect_shifts: p.respect_shifts,
                respect_maintenance: p.respect_maintenance,
                availability_mode: p.availability_mode,
                enabled: !p.enabled,
            });
            queryClient.invalidateQueries({ queryKey: ['oee-profiles'] });
            queryClient.invalidateQueries({ queryKey: ['dashboard-overview'] });
        } catch (e: unknown) {
            toast.error(tr('oee.error_with_msg', { msg: (e as Error)?.message ?? tr('oee.unknown_error') }));
        }
    };

    const onSaved = () => {
        queryClient.invalidateQueries({ queryKey: ['oee-profiles'] });
        queryClient.invalidateQueries({ queryKey: ['dashboard-overview'] });
    };

    const list = profiles ?? [];
    const exportFile = (kind: Parameters<typeof oeeApi.exportCSV>[0], params: Record<string, string>) =>
        void oeeApi.exportCSV(kind, params).catch(() => toast.error(tr('oeeProfiles.export_failed')));
    const openNew = () => { setEditing(null); setEditorOpen(true); };
    const subtitle = tr('oeeProfiles.subtitle');
    const lastWord = subtitle.lastIndexOf(' ') + 1; // the info button never goes to a new line alone
    const newButton = <Button onClick={openNew}><Plus size={16} /> {tr('oeeProfiles.new_profile')}</Button>;

    return (
        <div className="space-y-5">
            <SettingsPageHeader
                title={tr('oeeProfiles.title')}
                description={<>
                    {subtitle.slice(0, lastWord)}
                    <span className="whitespace-nowrap">
                        {subtitle.slice(lastWord)}
                        <InfoTip label={tr('vx.oee.how')} className="ml-1 align-middle">{tr('vx.oee_formula')}</InfoTip>
                    </span>
                </>}
                secondaryActions={<>
                    <Button asChild variant="outline">
                        <Link to="/tv/oee" target="_blank" title={tr('oeeProfiles.tv_mode_hint')}>{tr('oeeProfiles.tv_mode')}</Link>
                    </Button>
                    <MoreActions actions={[
                        list.length > 0 && { id: 'export', label: tr('oeeProfiles.export_profiles'), icon: Download, onSelect: () => exportFile('profiles', {}) },
                    ]} />
                </>}
                actions={newButton}
            />

            <Tabs defaultValue="profiles">
                <TabsList>
                    <TabsTrigger value="profiles">{tr('oeeProfiles.tab_profiles')}</TabsTrigger>
                    <TabsTrigger value="history">{tr('oeeProfiles.tab_history')}</TabsTrigger>
                    <TabsTrigger value="by-shift">{tr('oeeProfiles.tab_by_shift')}</TabsTrigger>
                    <TabsTrigger value="losses">{tr('oeeProfiles.tab_losses')}</TabsTrigger>
                    <TabsTrigger value="alerts">{tr('oeeProfiles.tab_alerts')}</TabsTrigger>
                    <TabsTrigger value="hierarchy">{tr('oeeProfiles.tab_hierarchy')}</TabsTrigger>
                </TabsList>

                <TabsContent value="profiles">
                    {isLoading ? <PageSkeleton variant="table" rows={3} />
                        : profilesError ? <ErrorState error={profilesError} onRetry={() => void refetchProfiles()} />
                            : list.length === 0 ? (
                                <Card>
                                    <EmptyState icon={Gauge} title={tr('oeeProfiles.empty')} description={tr('oeeProfiles.empty_hint')}
                                        action={<Button variant="outline" onClick={openNew}><Plus size={16} /> {tr('oeeProfiles.new_profile')}</Button>} />
                                </Card>
                            ) : (
                                <Card className="overflow-hidden">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead>{tr('oee.profile')}</TableHead>
                                                <TableHead>{tr('common.area')}</TableHead>
                                                <TableHead>{tr('oeeProfiles.col_measured')}</TableHead>
                                                <TableHead>{tr('oeeProfiles.col_window')}</TableHead>
                                                <TableHead className="text-right">{tr('oeeProfiles.col_rate')}</TableHead>
                                                <TableHead className="text-right">{tr('oeeProfiles.col_target')}</TableHead>
                                                <TableHead>{tr('oee.state')}</TableHead>
                                                <TableHead><span className="sr-only">{tr('common.actions')}</span></TableHead>
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {list.map((p) => (
                                                <ProfileRow
                                                    key={p.id}
                                                    p={p}
                                                    onEdit={() => { setEditing(p); setEditorOpen(true); }}
                                                    onDelete={() => handleDelete(p)}
                                                    onToggle={() => handleToggle(p)}
                                                />
                                            ))}
                                        </TableBody>
                                    </Table>
                                </Card>
                            )}
                </TabsContent>

                <TabsContent value="history"><HistoryTab profiles={list} exportFile={exportFile} /></TabsContent>
                <TabsContent value="by-shift"><ByShiftTab profiles={list} exportFile={exportFile} /></TabsContent>
                <TabsContent value="losses">
                    {list.length === 0
                        ? <Card><EmptyState icon={Gauge} title={tr('oeeProfiles.empty')} description={tr('oeeProfiles.losses_need_profile')} /></Card>
                        : <LossesTab profiles={list} exportFile={exportFile} />}
                </TabsContent>
                <TabsContent value="alerts"><OEEAlertRules profiles={list} /></TabsContent>
                <TabsContent value="hierarchy"><OEEHierarchyView /></TabsContent>
            </Tabs>

            <ProfileEditor
                open={editorOpen}
                onClose={() => setEditorOpen(false)}
                initial={editing}
                areas={areas ?? []}
                onSaved={onSaved}
            />
        </div>
    );
};

interface AnalysisProps {
    profiles: OEEProfile[];
    exportFile: (kind: Parameters<typeof oeeApi.exportCSV>[0], params: Record<string, string>) => void;
}

/** The last thirty days, as the export wants them. */
const last30Days = () => {
    const now = new Date();
    const from = new Date(now); from.setDate(from.getDate() - 30);
    return { from: from.toISOString().split('T')[0], to: now.toISOString().split('T')[0] };
};

// Without a profile the history and the shifts are the whole plant's (the
// line the server saves for it).
const HistoryTab = ({ profiles, exportFile }: AnalysisProps) => {
    const [selected, setSelected] = useState<number | null>(null);
    return (
        <OEEHistoryChart profileId={selected} target={profiles.find((p) => p.id === selected)?.target_oee}
            picker={<ProfilePicker profiles={profiles} value={selected} onChange={setSelected} overall />}
            onExport={() => exportFile('history', { ...(selected ? { profile_id: String(selected) } : {}), ...last30Days() })} />
    );
};

const ByShiftTab = ({ profiles, exportFile }: AnalysisProps) => {
    const [selected, setSelected] = useState<number | null>(null);
    return (
        <OEEShiftMatrix profileId={selected} target={profiles.find((p) => p.id === selected)?.target_oee}
            picker={<ProfilePicker profiles={profiles} value={selected} onChange={setSelected} overall />}
            onExport={() => exportFile('by-shift', { ...(selected ? { profile_id: String(selected) } : {}), ...last30Days() })} />
    );
};

// The losses are one profile's: until one is picked, the first of the list.
const LossesTab = ({ profiles, exportFile }: AnalysisProps) => {
    const [picked, setPicked] = useState<number | null>(null);
    const selected = picked ?? profiles[0].id;
    return (
        <OEELossPareto profileId={selected}
            picker={<ProfilePicker profiles={profiles} value={selected} onChange={setPicked} />}
            onExport={() => exportFile('losses', { profile_id: String(selected), ...last30Days() })} />
    );
};

const ProfileRow = ({
    p, onEdit, onDelete, onToggle,
}: { p: OEEProfile; onEdit: () => void; onDelete: () => void; onToggle: () => void }) => {
    const { t: tr, i18n: { language } } = useTranslation();
    const none = <span className="text-muted-foreground">–</span>;
    // What the profile's tags really measure; the rest counts as 100%.
    const measured = [
        p.run_time_tag_id && tr('oee.availability'),
        p.produced_tag_id && tr('oee.performance'),
        p.good_tag_id && tr('oee.quality'),
    ].filter(Boolean).map((x, i) => (i ? String(x).toLowerCase() : x)).join(', ');
    const preset = WINDOW_PRESETS.find((w) => w.value === p.window_minutes);

    return (
        <TableRow className={cn(!p.enabled && 'text-muted-foreground')}>
            <TableCell>
                <div className="min-w-0">
                    <div className="font-medium">{p.name}</div>
                    {p.description && <div className="text-xs text-muted-foreground">{p.description}</div>}
                </div>
            </TableCell>
            <TableCell>{p.area_name || none}</TableCell>
            <TableCell>{measured || <StatusBadge tone="warning">{tr('oeeProfiles.fallback')}</StatusBadge>}</TableCell>
            <TableCell className="whitespace-nowrap">
                {preset ? tr(preset.label) : tr('oeeProfiles.window_hours', { n: num(p.window_minutes / 60, language, p.window_minutes % 60 ? 1 : 0) })}
            </TableCell>
            <TableCell className="whitespace-nowrap text-right">
                {p.target_pieces_per_hour > 0
                    ? <span>{num(p.target_pieces_per_hour, language)} <span className="text-muted-foreground">{tr('oeeProfiles.pph_unit')}</span></span>
                    : none}
            </TableCell>
            <TableCell className="whitespace-nowrap text-right"><Pct value={p.target_oee} /></TableCell>
            <TableCell>
                <StatusBadge tone={p.enabled ? 'good' : 'neutral'}>{tr(p.enabled ? 'oeeProfiles.active' : 'oeeProfiles.disabled')}</StatusBadge>
            </TableCell>
            <TableCell>
                <RowActions label={p.name} actions={[
                    { id: 'edit', label: tr('common.edit'), icon: Pencil, onSelect: onEdit },
                    { id: 'toggle', label: tr(p.enabled ? 'oee.disable' : 'oee.enable'), icon: p.enabled ? PowerOff : Power, onSelect: onToggle },
                    { id: 'delete', label: tr('common.delete'), icon: Trash2, onSelect: onDelete, destructive: true, separatorBefore: true },
                ]} />
            </TableCell>
        </TableRow>
    );
};

export default OEEProfilesPage;
