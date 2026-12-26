import { useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { TagAlarmsTab } from '@/components/tags/TagAlarmsTab';
import { TagForecastTab } from '@/components/tags/TagForecastTab';
import { confirmAction } from '@/lib/confirm';
import { driverLabel } from '@/lib/gatewayDrivers';
import { formatLiveValue } from '@/lib/format';
import i18n from '@/i18n';
import { cn } from '@/lib/utils';
import type { CreateTagDto, Tag } from '@/types';
import { WithUnit } from './WithUnit';

const EMPTY_TAG_FORM: Partial<CreateTagDto> = {
    code: '',
    alias: '',
    data_type: 'REAL',
    historize: false,
    deadband_value: 0.1,
    json_path: '',
    scaling_enabled: false,
    scaling_raw_min: 4,
    scaling_raw_max: 20,
    scaling_eu_min: 0,
    scaling_eu_max: 100,
    scaling_clamp: true,
    eu_unit: '',
    eu_decimals: 2,
    invert: false,
};

/** What an address looks like, by driver: the protocols' own notations, not translated. */
const CODE_EXAMPLES: Record<string, string> = {
    BACNET_IP: '1001/AI:3',
    KNX_IP: '1/1/1:9.001',
    MBUS: '5/0',
    SNMP: '1.3.6.1.2.1.33.1.2.4.0',
    ETHERNET_IP: 'Program:Main.Motor.Speed',
    WMBUS: '12345678/0',
    IEC_104: '1/1001:sp',
    DNP3: '30/0',
};
const CODE_HELP: Record<string, string> = {
    MODBUS_TCP: 'tagsPage.code_modbus_help',
    MQTT: 'tagsPage.code_mqtt_help',
    LORAWAN: 'tagsPage.code_lorawan_help',
    BACNET_IP: 'tagsPage.code_bacnet_help',
    KNX_IP: 'knx.code_help',
    MBUS: 'mbus.code_help',
    SNMP: 'snmp.code_help',
    ETHERNET_IP: 'enip.code_help',
    WMBUS: 'wmbus.code_help',
    IEC_104: 'telecontrol.code_help_iec',
    DNP3: 'telecontrol.code_help_dnp3',
};

const MODBUS_OFFSETS: Record<string, number> = { coil: 0, discrete: 10000, input: 30000, holding: 40000 };

/** Register type, number and bit of a saved Modbus address (40005, 40010.3); null when written in another way. */
function parseModbusCode(code: string): { type: string; address: number; bit: number } | null {
    const m = /^(\d{5})(?:\.(\d{1,2}))?$/.exec(code.trim());
    if (!m) return null;
    const n = Number(m[1]);
    const type = n < 10000 ? 'coil' : n < 20000 ? 'discrete' : n >= 30000 && n < 40000 ? 'input' : n >= 40000 && n < 50000 ? 'holding' : null;
    return type && { type, address: n - MODBUS_OFFSETS[type], bit: m[2] ? Number(m[2]) : 0 };
}

interface Props {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    /** The tag being edited; null for a new one. Its caller mounts the dialog afresh each time. */
    editing: Tag | null;
    /** A new tag's fields filled in advance (a node picked in the OPC UA browser). */
    prefill?: Partial<CreateTagDto>;
    /** The gateway of the tag, or the one a new tag goes to. */
    selectedGatewayId: string;
    selectedGatewayDriverType: string | null | undefined;
    gatewayName?: string;
    /** That gateway's tags, for the next free Modbus address and the overlap check. */
    tags: Tag[];
    forecastAvailable: boolean;
    create: (data: CreateTagDto) => Promise<unknown>;
    update: (args: { id: number; data: Partial<CreateTagDto> }) => Promise<unknown>;
    onAlarmsSaved: () => void;
}

/**
 * The form of a tag, new or edited: address (with the Modbus builder),
 * name, type, history, scaling, and for a saved tag its alarms and forecast.
 */
export function TagFormDialog({
    open, onOpenChange, editing, prefill, selectedGatewayId, selectedGatewayDriverType, gatewayName, tags,
    forecastAvailable, create, update, onAlarmsSaved,
}: Props) {
    const { t: tr } = useTranslation();
    const updatingTagId = editing?.id ?? null;
    const [formData, setFormData] = useState<Partial<CreateTagDto>>(() => editing ? {
        code: editing.code,
        alias: editing.alias,
        data_type: editing.data_type,
        historize: editing.historize,
        deadband_value: editing.historize_deadband ?? 0.1,
        json_path: editing.json_path || '',
        scaling_enabled: editing.scaling_enabled ?? false,
        scaling_raw_min: editing.scaling_raw_min ?? 4,
        scaling_raw_max: editing.scaling_raw_max ?? 20,
        scaling_eu_min: editing.scaling_eu_min ?? 0,
        scaling_eu_max: editing.scaling_eu_max ?? 100,
        scaling_clamp: editing.scaling_clamp ?? true,
        eu_unit: editing.eu_unit ?? '',
        eu_decimals: editing.eu_decimals ?? 2,
        invert: editing.invert ?? false,
    } : (prefill ?? { ...EMPTY_TAG_FORM }));

    // Modbus builder state: a saved tag's address taken apart, so that changing
    // its type or bit starts from there and not from register 40001.
    const [savedAddress] = useState(() => (editing ? parseModbusCode(editing.code) : null));
    const [modbusType, setModbusType] = useState<string>(savedAddress?.type ?? 'holding');
    const [modbusAddress, setModbusAddress] = useState<number>(savedAddress?.address ?? 1);
    const [modbusBit, setModbusBit] = useState<number>(savedAddress?.bit ?? 0);
    const [showMissing, setShowMissing] = useState(false);
    const [tab, setTab] = useState('general');
    const nameRef = useRef<HTMLInputElement>(null);

    const handleInputChange = (field: keyof CreateTagDto, value: CreateTagDto[keyof CreateTagDto]) => {
        setFormData(prev => ({ ...prev, [field]: value }));
    };

    // Auto-generate the Modbus code from register type, address and bit.
    // Recomputed during render when one of them changes (null at first, so the
    // first render applies it, as the effect it replaces did on mount).
    const codeInputs = [modbusType, modbusAddress, modbusBit, formData.data_type, selectedGatewayDriverType] as const;
    // Editing a tag keeps its address: the builder only writes the code of a new one.
    const [prevCodeInputs, setPrevCodeInputs] = useState<typeof codeInputs | null>(() => (editing ? codeInputs : null));
    if (prevCodeInputs === null || codeInputs.some((v, i) => v !== prevCodeInputs[i])) {
        const builderMoved = prevCodeInputs !== null && [0, 1, 2].some((i) => codeInputs[i] !== prevCodeInputs[i]);
        setPrevCodeInputs(codeInputs);
        // An address the builder could not read is rewritten only from the builder itself.
        if (selectedGatewayDriverType === 'MODBUS_TCP' && (!editing || savedAddress || builderMoved)) {
            const offset = MODBUS_OFFSETS[modbusType] ?? 0;
            // Standard 5-digit format (e.g. 40001); address '1' is offset+1.
            let code = (offset + modbusAddress).toString().padStart(5, '0');
            // Bit offset for BOOL in registers
            if (formData.data_type === 'BOOL' && (modbusType === 'holding' || modbusType === 'input')) {
                code += `.${modbusBit}`;
            }
            if (formData.code !== code) handleInputChange('code', code);
        }
    }

    const handleSave = async () => {
        try {
            // The server knows the deadband by this name.
            const data = { ...formData, historize_deadband: formData.historize ? formData.deadband_value : undefined };
            if (updatingTagId) {
                // The gateway of a saved tag does not change: it is not sent.
                await update({ id: updatingTagId, data: data as Partial<CreateTagDto> });
            } else {
                if (!selectedGatewayId || selectedGatewayId === 'all') {
                    toast.warning(i18n.t('tags.pick_gateway'));
                    return;
                }
                await create({ ...data, gateway_id: parseInt(selectedGatewayId) } as CreateTagDto);
            }
            onOpenChange(false);
        } catch (error) {
            console.error('Failed to save tag', error);
        }
    };

    // Smart Address Calculation Helper
    const calculateNextAddress = (type: string): number => {
        if (!tags || tags.length === 0) return 1;

        let maxAddr = 0;
        let rangeStart = 0;
        let rangeEnd = 0;

        switch (type) {
            case 'coil': rangeStart = 1; rangeEnd = 9999; break;
            case 'discrete': rangeStart = 10001; rangeEnd = 19999; break;
            case 'input': rangeStart = 30001; rangeEnd = 39999; break;
            case 'holding': rangeStart = 40001; rangeEnd = 49999; break;
        }

        tags.forEach(tag => {
            const codeVal = parseFloat(tag.code);
            const addr = Math.floor(codeVal);

            if (addr >= rangeStart && addr <= rangeEnd) {
                let size = 1;
                if (['REAL', 'DINT', 'UDINT', 'DWORD'].includes(tag.data_type)) {
                    size = 2;
                }
                const tagEnd = addr + size - 1;
                if (tagEnd > maxAddr) {
                    maxAddr = tagEnd;
                }
            }
        });

        if (maxAddr > 0) {
            return (maxAddr + 1) - (rangeStart - 1);
        }
        return 1;
    };

    // Suggest the next free address when the register type (or the tag
    // list) changes, and when a new tag's dialog opens. Adjusted during
    // render rather than in an effect.
    const addrInputs = [modbusType, updatingTagId, selectedGatewayDriverType, tags] as const;
    const [prevAddrInputs, setPrevAddrInputs] = useState<typeof addrInputs | null>(null);
    if (prevAddrInputs === null || addrInputs.some((v, i) => v !== prevAddrInputs[i])) {
        setPrevAddrInputs(addrInputs);
        if (!updatingTagId && selectedGatewayDriverType === 'MODBUS_TCP') {
            setModbusAddress(calculateNextAddress(modbusType));
        }
    }

    const checkAddressOverlap = (newCode: string, newType: string): string | null => {
        // Only valid for Modbus
        if (selectedGatewayDriverType !== 'MODBUS_TCP') return null;

        const newAddr = Math.floor(parseFloat(newCode));

        let newSize = 1;
        if (['REAL', 'DINT', 'UDINT', 'DWORD'].includes(newType)) {
            newSize = 2;
        }
        // If BOOL logic: 
        // - In registers (40001.0): Occupies 1 register (40001), but shares with others?
        //   Technically 1 register is 16 bits.
        //   We should warn if a NON-BOOL tag tries to use 40001 while a BOOL uses 40001.0.
        //   Or if another BOOL uses 40001.0 (exact match).

        // Simpler logic: Check strictly register range usage.
        // Range: [newAddr, newAddr + newSize - 1]

        for (const tag of tags) {
            if (tag.id === updatingTagId) continue; // Skip self update

            const existingAddr = Math.floor(parseFloat(tag.code));
            let existingSize = 1;
            if (['REAL', 'DINT', 'UDINT', 'DWORD'].includes(tag.data_type)) {
                existingSize = 2;
            }

            // Check overlap
            const start1 = newAddr;
            const end1 = newAddr + newSize - 1;
            const start2 = existingAddr;
            const end2 = existingAddr + existingSize - 1;

            if (Math.max(start1, start2) <= Math.min(end1, end2)) {
                // Overlap detected!

                // Exception: Bit-level packing in same register
                // If BOTH are BOOLs in the SAME register, it's allowed (if bits differ)


                if (newType === 'BOOL' && tag.data_type === 'BOOL' && start1 === start2) {
                    // Check exact bit conflict
                    // If both are bit addresses, check bit index
                    // This is complex string parsing, simplified:
                    if (newCode === tag.code) {
                        return tr('tagsPage.overlap_full', { alias: tag.alias, code: tag.code });
                    }
                    // Else, same register different bits is OK
                    continue;
                }

                return tr('tagsPage.overlap_partial', { alias: tag.alias, code: tag.code });
            }
        }
        return null;
    };

    // Modified save handler with validation
    const handleSaveWithValidation = async () => {
        // A new tag without an address or a name is refused by the server: say which.
        if (!updatingTagId && (!formData.code || !formData.alias?.trim())) {
            setShowMissing(true);
            setTab('general');
            return;
        }
        // Overlap Check
        if (formData.code && formData.data_type) {
            const overlapError = checkAddressOverlap(formData.code, formData.data_type);
            if (overlapError) {
                if (!(await confirmAction({ title: i18n.t('tags.overlap_title'), description: overlapError, confirmLabel: i18n.t('tags.overlap_proceed') }))) {
                    return;
                }
            }
        }
        await handleSave();
    };

    const driver = selectedGatewayDriverType ?? '';
    const isModbus = driver === 'MODBUS_TCP';
    const hasBit = isModbus && (modbusType === 'holding' || modbusType === 'input') && formData.data_type === 'BOOL';
    const isNumber = formData.data_type !== 'BOOL' && formData.data_type !== 'STRING';
    const unit = formData.eu_unit || undefined;
    const numberInput = (field: 'scaling_raw_min' | 'scaling_raw_max' | 'scaling_eu_min' | 'scaling_eu_max', id: string, fallback: number, label: string) => (
        <Input id={id} type="number" step="any" aria-label={label} className="text-right [appearance:textfield] [&::-webkit-inner-spin-button]:appearance-none" value={formData[field] ?? fallback}
            onChange={(e) => handleInputChange(field, parseFloat(e.target.value) || 0)} />
    );
    const footer = (
        <DialogFooter>
            <Button variant="outline" onClick={() => onOpenChange(false)}>{tr('common.cancel')}</Button>
            <Button onClick={() => void handleSaveWithValidation()}>{updatingTagId ? tr('tagsPage.update_submit') : tr('tagsPage.create_submit')}</Button>
        </DialogFooter>
    );

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-2xl content-start outline-none" onOpenAutoFocus={(e) => {
                // A new tag starts from its name; a saved one opens to be read, not on the ring of the first tab.
                e.preventDefault();
                if (editing) (e.currentTarget as HTMLElement).focus();
                else nameRef.current?.focus();
            }}>
                <DialogHeader>
                    <DialogTitle>{updatingTagId ? (editing?.alias || editing?.code) : tr('tagsPage.create_title')}</DialogTitle>
                    <DialogDescription>
                        {tr('tagsPage.create_desc', { gateway: gatewayName ?? '', driver: driver === 'CALCULATED' ? tr('tagsPage.calculated') : driverLabel(driver) })}
                    </DialogDescription>
                </DialogHeader>
                <Tabs value={tab} onValueChange={setTab} className="w-full min-w-0">
                    <TabsList>
                        <TabsTrigger value="general">{tr('tagsPage.tab_general')}</TabsTrigger>
                        <TabsTrigger value="scaling">{tr('tagsPage.tab_scaling')}</TabsTrigger>
                        {updatingTagId && <TabsTrigger value="alarms">{tr('tagsPage.tab_alarms')}</TabsTrigger>}
                        {updatingTagId && forecastAvailable && formData.data_type !== 'STRING' && <TabsTrigger value="forecast">{tr('forecast.tab')}</TabsTrigger>}
                    </TabsList>

                    <TabsContent value="general" className="space-y-5">
                        <div className="grid grid-cols-2 gap-4 sm:grid-cols-6">
                            <Field label={tr('tagsPage.name_label')} htmlFor="alias" className="col-span-2 sm:col-span-6"
                                error={showMissing && !formData.alias?.trim() ? tr('tagsPage.alias_required') : undefined}>
                                <Input ref={nameRef} id="alias" aria-invalid={showMissing && !formData.alias?.trim()} value={formData.alias} placeholder={tr('tagsPage.alias_placeholder')}
                                    onChange={(e) => handleInputChange('alias', e.target.value)} />
                            </Field>
                            <Field label={tr('tagsPage.data_type')} htmlFor="type" className="col-span-2">
                                <Select value={formData.data_type}
                                    onValueChange={(val) => {
                                        handleInputChange('data_type', val);
                                        if (val !== 'BOOL') setModbusBit(0);
                                    }}>
                                    <SelectTrigger id="type"><SelectValue placeholder={tr('tagsPage.data_type_placeholder')} /></SelectTrigger>
                                    <SelectContent>
                                        {['BOOL', 'INT', 'REAL', 'DINT', 'STRING'].map((type) => <SelectItem key={type} value={type}>{type}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </Field>
                            {isNumber && (
                                <>
                                    <Field label={tr('tagsPage.eu_unit')} htmlFor="sc-unit" className="sm:col-span-2">
                                        <Input id="sc-unit" value={formData.eu_unit ?? ''} placeholder={tr('tagsPage.eu_unit_placeholder')}
                                            onChange={(e) => handleInputChange('eu_unit', e.target.value)} />
                                    </Field>
                                    <Field label={tr('tagsPage.decimals')} htmlFor="sc-dec" className="sm:col-span-2">
                                        <Input id="sc-dec" type="number" min={0} max={6} value={formData.eu_decimals ?? 2}
                                            onChange={(e) => handleInputChange('eu_decimals', parseInt(e.target.value) || 0)} />
                                    </Field>
                                </>
                            )}
                        </div>

                        <section className="space-y-4 border-t pt-4">
                            {isModbus && (
                                <div className="space-y-3">
                                    <h3 className="text-sm font-semibold">{tr('tagsPage.mb_builder')}</h3>
                                    <div className="grid grid-cols-2 gap-4 sm:grid-cols-6">
                                        <Field label={tr('tagsPage.mb_register_type')} htmlFor="mb-type" className="col-span-2 sm:col-span-3">
                                            <Select value={modbusType} onValueChange={setModbusType}>
                                                <SelectTrigger id="mb-type"><SelectValue /></SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="coil">Coil Status (0xxxxx)</SelectItem>
                                                    <SelectItem value="discrete">Discrete Input (1xxxxx)</SelectItem>
                                                    <SelectItem value="input">Input Register (3xxxxx)</SelectItem>
                                                    <SelectItem value="holding">Holding Register (4xxxxx)</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </Field>
                                        <Field label={tr('tagsPage.mb_address')} htmlFor="mb-addr" className={hasBit ? 'sm:col-span-2' : 'max-sm:col-span-2 sm:col-span-3'}>
                                            <Input id="mb-addr" type="number" min="0" value={modbusAddress} placeholder="0"
                                                onChange={(e) => setModbusAddress(parseInt(e.target.value) || 0)} />
                                        </Field>
                                        {hasBit && (
                                            <Field label={tr('tagsPage.mb_bit')} htmlFor="mb-bit">
                                                <Input id="mb-bit" type="number" min="0" max="15" value={modbusBit}
                                                    onChange={(e) => setModbusBit(parseInt(e.target.value) || 0)} />
                                            </Field>
                                        )}
                                    </div>
                                </div>
                            )}
                            <Field htmlFor="code"
                                label={driver === 'MQTT' ? tr('tagsPage.code_mqtt') : driver === 'LORAWAN' ? tr('tagsPage.code_lorawan') : tr('tagsPage.address_label')}
                                hint={CODE_HELP[driver] ? tr(CODE_HELP[driver]) : undefined}
                                error={showMissing && !formData.code ? tr('tagsPage.code_required') : undefined}>
                                <Input id="code" aria-invalid={showMissing && !formData.code} value={formData.code} className="font-mono" onChange={(e) => handleInputChange('code', e.target.value)}
                                    placeholder={driver === 'MQTT' ? tr('tagsPage.code_mqtt_placeholder')
                                        : driver === 'LORAWAN' ? tr('tagsPage.code_lorawan_placeholder')
                                            : CODE_EXAMPLES[driver] ?? tr('tagsPage.code_placeholder')} />
                            </Field>
                            {driver === 'MQTT' && (
                                <Field label={tr('tagsPage.json_path_label')} htmlFor="json_path" optional hint={tr('tagsPage.json_path_help')}>
                                    <Input id="json_path" value={formData.json_path || ''} className="font-mono" placeholder={tr('tagsPage.json_path_placeholder')}
                                        onChange={(e) => handleInputChange('json_path', e.target.value)} />
                                </Field>
                            )}
                        </section>

                        <section className="grid gap-4 border-t pt-4 sm:grid-cols-2">
                            <SwitchRow id="historize" label={tr('tagsPage.historize')} hint={tr('tagsPage.historize_help')}
                                checked={!!formData.historize} onChange={(v) => handleInputChange('historize', v)} />
                            {formData.historize && (
                                <Field label={tr('tagsPage.deadband')} htmlFor="deadband" hint={tr('tagsPage.deadband_help')}>
                                    <WithUnit unit={isNumber ? unit : undefined}>
                                        <Input id="deadband" type="number" step="0.01" value={Number.isNaN(formData.deadband_value) ? '' : formData.deadband_value}
                                            onChange={(e) => handleInputChange('deadband_value', parseFloat(e.target.value))} />
                                    </WithUnit>
                                </Field>
                            )}
                        </section>
                        {footer}
                    </TabsContent>

                    <TabsContent value="scaling" className="space-y-5">
                        <SwitchRow id="scaling" label={tr('tagsPage.scaling_enabled')} hint={tr('tagsPage.scaling_enabled_help')}
                            checked={formData.scaling_enabled ?? false} onChange={(v) => handleInputChange('scaling_enabled', v)} />

                        {formData.scaling_enabled && (formData.data_type === 'BOOL' ? (
                            <SwitchRow id="invert" className="border-t pt-4" label={tr('tagsPage.invert')} hint={tr('tagsPage.invert_help')}
                                checked={formData.invert ?? false} onChange={(v) => handleInputChange('invert', v)} />
                        ) : (
                            <>
                                <ScalingTable
                                    form={formData}
                                    inputs={{
                                        rawMin: numberInput('scaling_raw_min', 'sc-raw-min', 4, `${tr('tagsPage.raw_range')}, ${tr('tagsPage.range_min')}`),
                                        rawMax: numberInput('scaling_raw_max', 'sc-raw-max', 20, `${tr('tagsPage.raw_range')}, ${tr('tagsPage.range_max')}`),
                                        euMin: numberInput('scaling_eu_min', 'sc-eu-min', 0, `${tr('tagsPage.eu_range')}, ${tr('tagsPage.range_min')}`),
                                        euMax: numberInput('scaling_eu_max', 'sc-eu-max', 100, `${tr('tagsPage.eu_range')}, ${tr('tagsPage.range_max')}`),
                                    }}
                                />
                                <SwitchRow id="clamp" className="border-t pt-4" label={tr('tagsPage.clamp')} hint={tr('tagsPage.clamp_help')}
                                    checked={formData.scaling_clamp ?? true} onChange={(v) => handleInputChange('scaling_clamp', v)} />
                            </>
                        ))}
                        {/* The conversion is part of the tag: it is saved here too,
                            not only from the first tab. */}
                        {footer}
                    </TabsContent>

                    {updatingTagId && (
                        <TabsContent value="alarms">
                            <TagAlarmsTab tagId={updatingTagId} dataType={formData.data_type || 'REAL'} unit={unit} decimals={formData.eu_decimals} onSave={onAlarmsSaved} />
                        </TabsContent>
                    )}
                    {updatingTagId && forecastAvailable && formData.data_type !== 'STRING' && (
                        <TabsContent value="forecast">
                            <TagForecastTab tagId={updatingTagId} unit={unit} />
                        </TabsContent>
                    )}
                </Tabs>
            </DialogContent>
        </Dialog>
    );
}

function SwitchRow({ id, label, hint, checked, onChange, className }: {
    id: string; label: string; hint: string; checked: boolean; onChange: (v: boolean) => void; className?: string;
}) {
    return (
        <div className={cn('flex items-start gap-3', className)}>
            <Switch id={id} checked={checked} onCheckedChange={onChange} aria-describedby={`${id}-hint`} />
            <div className="min-w-0 space-y-1">
                <Label htmlFor={id}>{label}</Label>
                <p id={`${id}-hint`} className="max-w-prose text-xs text-muted-foreground">{hint}</p>
            </div>
        </div>
    );
}

/** The two ends of the signal and what they are worth, with the middle worked out as a check. */
function ScalingTable({ form, inputs }: { form: Partial<CreateTagDto>; inputs: { rawMin: ReactNode; rawMax: ReactNode; euMin: ReactNode; euMax: ReactNode } }) {
    const { t } = useTranslation();
    const rawMin = form.scaling_raw_min ?? 4;
    const rawMax = form.scaling_raw_max ?? 20;
    const euMin = form.scaling_eu_min ?? 0;
    const euMax = form.scaling_eu_max ?? 100;
    const span = rawMax - rawMin;
    const mid = rawMin + span / 2;
    const midValue = span === 0 ? euMin : ((mid - rawMin) / span) * (euMax - euMin) + euMin;
    const row = 'grid grid-cols-[minmax(4.5rem,0.7fr)_1fr_1fr] items-center gap-3 px-3 py-2';
    return (
        <div className="divide-y rounded-md border text-sm">
            <div className={cn(row, 'rounded-t-md bg-muted/70 text-right text-xs font-semibold text-muted-foreground')}>
                <span />
                <span>{t('tagsPage.raw_range')}</span>
                <span>{t('tagsPage.eu_range')}{form.eu_unit ? ` (${form.eu_unit})` : ''}</span>
            </div>
            <div className={row}><span>{t('tagsPage.range_min')}</span>{inputs.rawMin}{inputs.euMin}</div>
            <div className={cn(row, 'text-muted-foreground')}>
                <span>{t('tagsPage.range_mid')}</span>
                <span className="px-3 text-right">{formatLiveValue(mid)}</span>
                <span className="px-3 text-right">{formatLiveValue(midValue, form.eu_decimals ?? 2)}</span>
            </div>
            <div className={row}><span>{t('tagsPage.range_max')}</span>{inputs.rawMax}{inputs.euMax}</div>
        </div>
    );
}
