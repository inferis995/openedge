import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { edgeAgentsApi } from '@/api/edgeAgents';
import { gatewaysApi } from '@/api/gateways';
import { Loader2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { parseCoords, formatCoord } from '@/lib/coords';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import type { CreateGatewayDto, Gateway } from '@/types';
import { AreaField } from '@/components/gateways/AreaField';
import { ConnectionFields } from '@/components/gateways/ConnectionFields';
import { DriverIntro } from '@/components/gateways/DriverIntro';
import { DriverPicker } from '@/components/gateways/DriverPicker';
import { FieldGrid, Fold, NumberInput, ToggleRow } from '@/components/gateways/formParts';
import { useConnection } from '@/components/gateways/useConnection';
import { cleanConnection } from '@/lib/gatewayConfig';
import { formatApiError } from '@/lib/api-error-handler';
import { isPolled } from '@/lib/gatewayDrivers';
import { cn } from '@/lib/utils';

/** The shortest scan the server takes, ms. */
const MIN_SCAN = 100;

interface Props {
    /** The gateway being edited; null for a new one. */
    editing: Gateway | null;
    defaultAreaId?: number | null;
    onClose: () => void;
}

/**
 * The form of a gateway, new or edited: the protocol, the name and area, the
 * connection it asks for. Its caller mounts it to open it.
 */
export function GatewayFormDialog({ editing, defaultAreaId, onClose }: Props) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    // The boxes of this organization, for "who polls it". Without any, every
    // gateway is the server's.
    const org = useAuthStore((s) => s.user?.org_id);
    const { data: boxes } = useQuery({ queryKey: ['edge-agents', org], queryFn: () => edgeAgentsApi.list(org as number), enabled: !!org });
    const edgeAgents = boxes?.agents ?? [];
    // La scatola che prende tutti i gateway non assegnati, se ce n'è una: in
    // quel caso "nessuna scatola" non vuol dire "il server".
    const allBox = edgeAgents.find((a) => a.scope === 'all');

    const connection = useConnection(editing);
    const { driver } = connection;
    const [name, setName] = useState(editing?.name ?? '');
    const [area, setArea] = useState(String(editing?.area_id ?? defaultAreaId ?? ''));
    const [box, setBox] = useState(editing?.edge_agent_id ?? 0);
    const [scan, setScan] = useState<number | ''>(editing?.scan_rate_ms ?? 1000);
    const [zeroBased, setZeroBased] = useState(!!editing?.zero_based);
    const [enabled, setEnabled] = useState(editing?.enabled ?? true);
    // The position as people copy it, read when it is saved.
    const [position, setPosition] = useState(typeof editing?.latitude === 'number' && typeof editing.longitude === 'number'
        ? `${formatCoord(editing.latitude)}, ${formatCoord(editing.longitude)}` : '');
    const place = position.trim() ? parseCoords(position) : null;
    const badPosition = !!position.trim() && !place;

    // What is wrong is said on its field once a save was tried.
    const [tried, setTried] = useState(false);
    const [saving, setSaving] = useState(false);
    const polled = isPolled(driver);
    const missing = { name: !name.trim(), area: !area };
    const badScan = polled && !(Number(scan) >= MIN_SCAN);
    const ready = !missing.name && !missing.area && !badScan && !badPosition && connection.ready;
    const required = (k: keyof typeof missing) => (tried && missing[k] ? t('gatewaysPage.required') : undefined);

    // The first field to put right is where the cursor goes.
    const body = useRef<HTMLDivElement>(null);
    const [refusals, setRefusals] = useState(0);
    useEffect(() => {
        if (refusals > 0) body.current?.querySelector<HTMLElement>('[aria-invalid=true]')?.focus();
    }, [refusals]);

    const save = async () => {
        setTried(true);
        connection.check();
        if (saving) return;
        if (!ready) return setRefusals((n) => n + 1);
        setSaving(true);
        const data: CreateGatewayDto = {
            area_id: Number(area), name: name.trim(), driver_type: driver, connection_config: cleanConnection(driver, connection.value),
            scan_rate_ms: Number(scan) || 1000, enabled, zero_based: zeroBased, edge_agent_id: box,
            latitude: place?.latitude ?? null, longitude: place?.longitude ?? null, // null takes it off the map
            org_id: useNavigationStore.getState().selectedOrgId || undefined,
        };
        try {
            if (editing) await gatewaysApi.update(editing.id, data);
            else await gatewaysApi.create(data);
            void qc.invalidateQueries({ queryKey: ['gateways'] });
            void qc.invalidateQueries({ queryKey: ['gateway'] });
            onClose();
        } catch (e) {
            connection.refuse(formatApiError(e).message);
            setRefusals((n) => n + 1);
        } finally {
            setSaving(false);
        }
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
        <DialogContent onOpenAutoFocus={(e) => { if (editing) { e.preventDefault(); document.getElementById('name')?.focus(); } }} className={editing ? 'max-w-3xl' : 'max-w-4xl'}>
            <DialogHeader>
                <DialogTitle>{editing ? t('gatewaysPage.edit_title') : t('gatewaysPage.create_title')}</DialogTitle>
                <DialogDescription>{editing ? editing.name : t('gatewaysPage.create_desc')}</DialogDescription>
            </DialogHeader>
            {/* A gateway keeps its driver: the picker is only for a new one. */}
            <div ref={body} className={cn('grid gap-5', !editing && 'md:min-h-[35rem] md:grid-cols-[12.5rem_minmax(0,1fr)] md:gap-0')}>
                {!editing && <DriverPicker value={driver} onChange={connection.setDriver} className="md:border-r md:pr-4" />}
                <div className={cn('min-w-0 space-y-5', !editing && 'md:pl-6')}>
                    <DriverIntro driver={driver} picked={!editing} />

                    <FieldGrid>
                        <Field label={t('gatewaysPage.name')} htmlFor="name" error={required('name')} className="col-span-2">
                            <Input id="name" value={name} onChange={(e) => setName(e.target.value)}
                                placeholder={t('gatewaysPage.name_placeholder')} aria-invalid={!!required('name')} />
                        </Field>
                        <AreaField id="area" value={area} onChange={setArea} error={required('area')} className="col-span-2"
                            hint={editing && t('gatewaysPage.area_move')} />

                        {/* Who polls it: the server, or an edge box. Only where there
                            is a box: a field that changes nothing confuses. */}
                        {edgeAgents.length > 0 && (
                            <Field label={t('gatewaysPage.who_polls')} htmlFor="edge_agent" hint={t('gatewaysPage.who_polls_hint')} className="col-span-2 sm:col-span-4">
                                <Select value={String(box)} onValueChange={(v) => setBox(Number(v))}>
                                    <SelectTrigger id="edge_agent"><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="0">
                                            {allBox ? t('gatewaysPage.poller_all_box', { name: allBox.name }) : t('gatewaysPage.poller_server')}
                                        </SelectItem>
                                        {edgeAgents.map((a) => (
                                            <SelectItem key={a.id} value={String(a.id)}>{t('gatewaysPage.poller_box', { name: a.name, count: a.gateways })}</SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </Field>
                        )}
                    </FieldGrid>

                    <ConnectionFields driver={driver} value={connection.value} onChange={connection.setValue} errors={connection.errors} gatewayId={editing?.id}
                        scan={polled && (
                            <Field label={t('gatewaysPage.scan_rate')} htmlFor="scan" className={driver === 'MBUS' ? 'col-span-2' : undefined}
                                hint={driver === 'MBUS' && t('mbus.config.scan_rate_hint')} error={tried && badScan ? t('gatewaysPage.scan_min', { min: MIN_SCAN }) : undefined}>
                                <NumberInput id="scan" unit="ms" value={scan} aria-invalid={tried && badScan}
                                    onChange={(e) => setScan(e.target.value === '' ? '' : Number(e.target.value))} />
                            </Field>
                        )}
                        switches={driver === 'MODBUS_TCP' && (
                            <ToggleRow label={t('gatewaysPage.zero_based')} checked={zeroBased} onChange={setZeroBased}
                                hint={t(zeroBased ? 'gatewaysPage.zero_based_on' : 'gatewaysPage.zero_based_off')} />
                        )}>
                        {/* One field, as people copy it (39.35, 16.51, or degrees and
                            minutes). Empty: the map shows it in its area. */}
                        <Fold title={t('gatewaysPage.position')} summary={position || t('gatewaysPage.position_none')} defaultOpen={!!position} keepOpen={badPosition}>
                            <Field label={t('gatewaysPage.position_label')} htmlFor="position" className="max-w-sm"
                                hint={t('gatewaysPage.position_hint')} error={badPosition ? t('gatewaysPage.position_invalid') : undefined}>
                                <Input id="position" value={position} onChange={(e) => setPosition(e.target.value)} placeholder="39.3592, 16.5142" aria-invalid={badPosition} />
                            </Field>
                        </Fold>
                        <div className="border-t">
                            <ToggleRow label={t('gatewaysPage.enabled')} hint={t('gatewaysPage.enabled_hint')} checked={enabled} onChange={setEnabled} />
                        </div>
                    </ConnectionFields>
                    {connection.refusal
                        ? <FormError>{connection.refusal}</FormError>
                        : tried && !ready && <FormError>{t('gatewaysPage.form_incomplete')}</FormError>}
                </div>
            </div>
            <DialogFooter>
                <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button onClick={() => void save()} disabled={saving}>
                    {saving && <Loader2 size={16} className="animate-spin" aria-hidden />}
                    {editing ? t('gatewaysPage.save_update') : t('gatewaysPage.save_create')}
                </Button>
            </DialogFooter>
        </DialogContent>
        </Dialog>
    );
}
