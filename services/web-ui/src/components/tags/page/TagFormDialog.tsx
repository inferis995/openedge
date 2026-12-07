import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Database } from 'lucide-react';
import { Button } from '@/components/ui/button';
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
import i18n from '@/i18n';
import type { CreateTagDto, Tag } from '@/types';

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

interface Props {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    /** The tag being edited; null for a new one. Its caller mounts the dialog afresh each time. */
    editing: Tag | null;
    /** A new tag's fields filled in advance (a node picked in the OPC UA browser). */
    prefill?: Partial<CreateTagDto>;
    /** The gateway filter of the page: 'all' or an id. A new tag goes to that gateway. */
    selectedGatewayId: string;
    selectedGatewayDriverType: string | null | undefined;
    /** The listed tags, for the next free Modbus address and the overlap check. */
    tags: Tag[];
    forecastAvailable: boolean;
    create: (data: CreateTagDto) => Promise<unknown>;
    update: (args: { id: number; data: Partial<CreateTagDto> }) => Promise<unknown>;
    onAlarmsSaved: () => void;
}

/**
 * The form of a tag, new or edited: address (with the Modbus builder),
 * name, type, history, scaling, and for a saved tag its alarms and forecast.
 * Moved out of the tags page unchanged.
 */
export function TagFormDialog({
    open, onOpenChange, editing, prefill, selectedGatewayId, selectedGatewayDriverType, tags,
    forecastAvailable, create, update, onAlarmsSaved,
}: Props) {
    const { t: tr } = useTranslation();
    const updatingTagId = editing?.id ?? null;
    const [formData, setFormData] = useState<Partial<CreateTagDto>>(() => editing ? {
        code: editing.code,
        alias: editing.alias,
        data_type: editing.data_type,
        historize: editing.historize,
        deadband_value: editing.historize_deadband || 0.1,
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

    // Modbus builder state
    const [modbusType, setModbusType] = useState<string>('holding');
    const [modbusAddress, setModbusAddress] = useState<number>(1);
    const [modbusBit, setModbusBit] = useState<number>(0);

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
        setPrevCodeInputs(codeInputs);
        if (selectedGatewayDriverType === 'MODBUS_TCP') {
            const offset = { coil: 0, discrete: 10000, input: 30000, holding: 40000 }[modbusType] ?? 0;
            // Standard 5-digit format (e.g. 40001); address '1' is offset+1.
            let code = (offset + modbusAddress).toString().padStart(5, '0');
            // Bit offset for BOOL in registers
            if (formData.data_type === 'BOOL' && (modbusType === 'holding' || modbusType === 'input')) {
                code += `.${modbusBit}`;
            }
            if (formData.code !== code) handleInputChange('code', code);
        }
    }

    const handleModbusTypeChange = (val: string) => setModbusType(val);
    const handleModbusAddressChange = (val: number) => setModbusAddress(val);
    const handleModbusBitChange = (val: number) => setModbusBit(val);

    const handleSave = async () => {
        try {
            if (updatingTagId) {
                // Update mode
                await update({
                    id: updatingTagId,
                    data: {
                        ...formData,
                        // If selectedGatewayId is valid (not 'all'), use it. 
                        // Otherwise, we rely on the backend not requiring gateway_id for updates unless we want to move it.
                        // Actually, for updates, we might only want to update specific fields.
                        // However, let's keep it simple: if we are filtering by specific gateway, use that.
                        // If 'all', we should probably NOT change the gateway_id unless the user explicitly selected one in a dropdown in the modal (which doesn't exist yet).
                        // Inspecting the UpdateTagRequest, gateway_id is NOT in the struct! It's immutable in the handler anyway for now (or at least not in the struct).
                        // So we don't need to pass gateway_id for update.
                    } as Partial<CreateTagDto>
                });
            } else {
                // Create mode
                if (!selectedGatewayId || selectedGatewayId === 'all') {
                    toast.warning(i18n.t('tags.pick_gateway'));
                    return;
                }
                if (!formData.code) return;
                await create({
                    ...formData,
                    gateway_id: parseInt(selectedGatewayId),
                } as CreateTagDto);
            }

            onOpenChange(false);
            // Reset form
            setFormData({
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
            });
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

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="max-w-2xl">
            <DialogHeader>
                <DialogTitle>{updatingTagId ? tr('tagsPage.edit_title') : tr('tagsPage.create_title')}</DialogTitle>
                <DialogDescription>
                    {updatingTagId ? tr('tagsPage.edit_desc') : tr('tagsPage.create_desc')}
                </DialogDescription>
            </DialogHeader>
            <Tabs defaultValue="general" className="w-full min-w-0 mt-4">
                {/* Four tabs do not fit a phone: the row scrolls instead of
                    widening the dialog past the screen. */}
                <TabsList className="mb-4 max-w-full justify-start overflow-x-auto [scrollbar-width:none]">
                    <TabsTrigger value="general">{tr('tagsPage.tab_general')}</TabsTrigger>
                    <TabsTrigger value="scaling">{tr('tagsPage.tab_scaling')}</TabsTrigger>
                    {updatingTagId && <TabsTrigger value="alarms">{tr('tagsPage.tab_alarms')}</TabsTrigger>}
                    {updatingTagId && forecastAvailable && formData.data_type !== 'STRING' && <TabsTrigger value="forecast">{tr('forecast.tab')}</TabsTrigger>}
                </TabsList>
                <TabsContent value="general">
                    <div className="grid gap-6 py-4">
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                            {/* Modbus Address Builder */}
                            {selectedGatewayDriverType === 'MODBUS_TCP' && (
                                <div className="col-span-2 space-y-4 p-4 bg-muted/50 rounded-md border">
                                    <h3 className="text-sm font-medium">{tr('tagsPage.mb_builder')}</h3>
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                                        <div className="grid gap-2">
                                            <Label htmlFor="mb-type">{tr('tagsPage.mb_register_type')}</Label>
                                            <Select
                                                value={modbusType}
                                                onValueChange={handleModbusTypeChange}
                                            >
                                                <SelectTrigger>
                                                    <SelectValue />
                                                </SelectTrigger>
                                                <SelectContent>
                                                    <SelectItem value="coil">Coil Status (0xxxxx)</SelectItem>
                                                    <SelectItem value="discrete">Discrete Input (1xxxxx)</SelectItem>
                                                    <SelectItem value="input">Input Register (3xxxxx)</SelectItem>
                                                    <SelectItem value="holding">Holding Register (4xxxxx)</SelectItem>
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="grid gap-2">
                                            <Label htmlFor="mb-addr">{tr('tagsPage.mb_address')}</Label>
                                            <Input
                                                id="mb-addr"
                                                type="number"
                                                min="0"
                                                value={modbusAddress}
                                                onChange={(e) => handleModbusAddressChange(parseInt(e.target.value) || 0)}
                                                placeholder="0"
                                            />
                                        </div>
                                        {/* Bit offset for registers to BOOL */}
                                        {(modbusType === 'holding' || modbusType === 'input') && formData.data_type === 'BOOL' && (
                                            <div className="grid gap-2">
                                                <Label htmlFor="mb-bit">{tr('tagsPage.mb_bit')}</Label>
                                                <Input
                                                    id="mb-bit"
                                                    type="number"
                                                    min="0"
                                                    max="15"
                                                    value={modbusBit}
                                                    onChange={(e) => handleModbusBitChange(parseInt(e.target.value) || 0)}
                                                />
                                            </div>
                                        )}
                                    </div>
                                </div>
                            )}

                            <div className="grid gap-2">
                                <Label htmlFor="code">
                                    {selectedGatewayDriverType === 'MQTT' ? tr('tagsPage.code_mqtt') : selectedGatewayDriverType === 'LORAWAN' ? tr('tagsPage.code_lorawan') : tr('tagsPage.code')}
                                </Label>
                                <Input
                                    id="code"
                                    value={formData.code}
                                    onChange={(e) => handleInputChange('code', e.target.value)}
                                    placeholder={
                                        selectedGatewayDriverType === 'MQTT' ? tr('tagsPage.code_mqtt_placeholder') :
                                        selectedGatewayDriverType === 'LORAWAN' ? tr('tagsPage.code_lorawan_placeholder') :
                                        selectedGatewayDriverType === 'BACNET_IP' ? '1001/AI:3' :
                                        selectedGatewayDriverType === 'KNX_IP' ? '1/1/1:9.001' :
                                        selectedGatewayDriverType === 'MBUS' ? '5/0' :
                                        selectedGatewayDriverType === 'SNMP' ? '1.3.6.1.2.1.33.1.2.4.0' :
                                        selectedGatewayDriverType === 'ETHERNET_IP' ? 'Program:Main.Motor.Speed' :
                                        selectedGatewayDriverType === 'WMBUS' ? '12345678/0' :
                                        selectedGatewayDriverType === 'IEC_104' ? '1/1001:sp' :
                                        selectedGatewayDriverType === 'DNP3' ? '30/0' :
                                        tr('tagsPage.code_placeholder')
                                    }
                                />
                                {selectedGatewayDriverType === 'MODBUS_TCP' && (
                                    <p className="text-[10px] text-muted-foreground">{tr('tagsPage.code_modbus_help')}</p>
                                )}
                                {selectedGatewayDriverType === 'MQTT' && (
                                    <p className="text-[10px] text-emerald-600">{tr('tagsPage.code_mqtt_help')}</p>
                                )}
                                {selectedGatewayDriverType === 'BACNET_IP' && (
                                    <p className="text-[10px] text-sky-600">{tr('tagsPage.code_bacnet_help')}</p>
                                )}
                                {selectedGatewayDriverType === 'KNX_IP' && (
                                    <p className="text-[10px] text-emerald-600">{tr('knx.code_help')}</p>
                                )}
                                {selectedGatewayDriverType === 'SNMP' && (
                                    <p className="text-[10px] text-sky-600">{tr('snmp.code_help')}</p>
                                )}
                                {selectedGatewayDriverType === 'ETHERNET_IP' && (
                                    <p className="text-[10px] text-orange-600">{tr('enip.code_help')}</p>
                                )}
                                {selectedGatewayDriverType === 'WMBUS' && (
                                    <p className="text-[10px] text-teal-600">{tr('wmbus.code_help')}</p>
                                )}
                                {(selectedGatewayDriverType === 'IEC_104' || selectedGatewayDriverType === 'DNP3') && (
                                    <p className="text-[10px] text-sky-600">{tr(selectedGatewayDriverType === 'DNP3' ? 'telecontrol.code_help_dnp3' : 'telecontrol.code_help_iec')}</p>
                                )}
                                {selectedGatewayDriverType === 'MBUS' && (
                                    <p className="text-[10px] text-amber-600">{tr('mbus.code_help')}</p>
                                )}
                                {selectedGatewayDriverType === 'LORAWAN' && (
                                    <p className="text-[10px] text-violet-600">{tr('tagsPage.lorawan_help_format')} <code>device_id/field</code> — {tr('tagsPage.eg')} <code>sensor-01/temperature</code>. {tr('tagsPage.lorawan_help_special')} rssi, snr, f_port. {tr('tagsPage.lorawan_help_wildcard')} <code>*/temperature</code></p>
                                )}
                            </div>
                            <div className="grid gap-2">
                                <Label htmlFor="alias">{tr('tagsPage.alias_label')}</Label>
                                <Input
                                    id="alias"
                                    value={formData.alias}
                                    onChange={(e) => handleInputChange('alias', e.target.value)}
                                    placeholder={tr('tagsPage.alias_placeholder')}
                                />
                            </div>
                        </div>

                        <div className="grid gap-2">
                            <Label htmlFor="type">{tr('tagsPage.data_type')}</Label>
                            <Select
                                value={formData.data_type}
                                onValueChange={(val) => {
                                    handleInputChange('data_type', val);
                                    if (val !== 'BOOL') setModbusBit(0);
                                }}
                            >
                                <SelectTrigger>
                                    <SelectValue placeholder={tr('tagsPage.data_type_placeholder')} />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="BOOL">BOOL</SelectItem>
                                    <SelectItem value="INT">INT</SelectItem>
                                    <SelectItem value="REAL">REAL</SelectItem>
                                    <SelectItem value="DINT">DINT</SelectItem>
                                    <SelectItem value="STRING">STRING</SelectItem>
                                </SelectContent>
                            </Select>
                        </div>

                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-6 border-t pt-4">
                            <div className="space-y-4">
                                <div className="flex items-center space-x-2">
                                    <Switch
                                        id="historize"
                                        checked={formData.historize}
                                        onCheckedChange={(checked) => handleInputChange('historize', checked)}
                                    />
                                    <Label htmlFor="historize" className="flex items-center gap-2">
                                        <Database size={14} /> {tr('tagsPage.historize')}
                                    </Label>
                                </div>

                                {formData.historize && (
                                    <div className="grid gap-2 pl-6 border-l-2">
                                        <Label htmlFor="deadband">{tr('tagsPage.deadband')}</Label>
                                        <Input
                                            id="deadband"
                                            type="number"
                                            step="0.01"
                                            value={formData.deadband_value}
                                            onChange={(e) => handleInputChange('deadband_value', parseFloat(e.target.value))}
                                        />
                                    </div>
                                )}
                            </div>

                            {/* JSON path — MQTT only */}
                            {selectedGatewayDriverType === 'MQTT' && (
                            <div className="grid gap-2 border-t pt-3 mt-2">
                                <Label htmlFor="json_path" className="text-sm flex items-center gap-2">
                                    JSON path <span className="text-[10px] font-normal text-muted-foreground">{tr('tagsPage.optional')}</span>
                                </Label>
                                <Input
                                    id="json_path"
                                    value={formData.json_path || ''}
                                    onChange={(e) => handleInputChange('json_path', e.target.value)}
                                    placeholder={tr('tagsPage.json_path_placeholder')}
                                    className="font-mono text-sm"
                                />
                                <p className="text-[10px] text-muted-foreground">
                                    {tr('tagsPage.json_path_help')}
                                </p>
                            </div>
                            )}
                        </div>
                    </div>
                    <DialogFooter>
                        <Button onClick={handleSaveWithValidation}>{updatingTagId ? tr('tagsPage.update_submit') : tr('tagsPage.create_title')}</Button>
                    </DialogFooter>
                </TabsContent>

                <TabsContent value="scaling">
                    <div className="space-y-6 py-2">
                        {/* Enable toggle */}
                        <div className="flex items-center justify-between p-4 rounded-lg border bg-muted/30">
                            <div>
                                <p className="font-medium text-sm">{tr('tagsPage.scaling_enabled')}</p>
                                <p className="text-xs text-muted-foreground mt-0.5">
                                    {tr('tagsPage.scaling_enabled_help')}
                                </p>
                            </div>
                            <Switch
                                checked={formData.scaling_enabled ?? false}
                                onCheckedChange={v => handleInputChange('scaling_enabled', v)}
                            />
                        </div>

                        {formData.scaling_enabled && (
                            <>
                                {/* Bool tag: only show invert */}
                                {formData.data_type === 'BOOL' ? (
                                    <div className="space-y-4">
                                        <div className="flex items-center justify-between p-4 rounded-lg border">
                                            <div>
                                                <p className="font-medium text-sm">{tr('tagsPage.invert')}</p>
                                                <p className="text-xs text-muted-foreground mt-0.5">
                                                    true → false, false → true
                                                </p>
                                            </div>
                                            <Switch
                                                checked={formData.invert ?? false}
                                                onCheckedChange={v => handleInputChange('invert', v)}
                                            />
                                        </div>
                                    </div>
                                ) : (
                                    <div className="space-y-5">
                                        {/* Raw range */}
                                        <div className="space-y-3">
                                            <h4 className="text-sm font-semibold text-muted-foreground">{tr('tagsPage.raw_range')}</h4>
                                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                                                <div className="grid gap-2">
                                                    <Label htmlFor="sc-raw-min">{tr('tagsPage.raw_min')}</Label>
                                                    <Input
                                                        id="sc-raw-min"
                                                        type="number"
                                                        step="any"
                                                        value={formData.scaling_raw_min ?? 4}
                                                        onChange={e => handleInputChange('scaling_raw_min', parseFloat(e.target.value) || 0)}
                                                        placeholder={tr('tagsPage.eg_value', { value: 4 })}
                                                    />
                                                    <p className="text-xs text-muted-foreground">{tr('tagsPage.raw_min_help')}</p>
                                                </div>
                                                <div className="grid gap-2">
                                                    <Label htmlFor="sc-raw-max">{tr('tagsPage.raw_max')}</Label>
                                                    <Input
                                                        id="sc-raw-max"
                                                        type="number"
                                                        step="any"
                                                        value={formData.scaling_raw_max ?? 20}
                                                        onChange={e => handleInputChange('scaling_raw_max', parseFloat(e.target.value) || 0)}
                                                        placeholder={tr('tagsPage.eg_value', { value: 20 })}
                                                    />
                                                    <p className="text-xs text-muted-foreground">{tr('tagsPage.raw_max_help')}</p>
                                                </div>
                                            </div>
                                        </div>

                                        {/* EU range */}
                                        <div className="space-y-3">
                                            <h4 className="text-sm font-semibold text-muted-foreground">{tr('tagsPage.eu_range')}</h4>
                                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                                                <div className="grid gap-2">
                                                    <Label htmlFor="sc-eu-min">EU Min</Label>
                                                    <Input
                                                        id="sc-eu-min"
                                                        type="number"
                                                        step="any"
                                                        value={formData.scaling_eu_min ?? 0}
                                                        onChange={e => handleInputChange('scaling_eu_min', parseFloat(e.target.value) || 0)}
                                                        placeholder={tr('tagsPage.eg_value', { value: 0 })}
                                                    />
                                                </div>
                                                <div className="grid gap-2">
                                                    <Label htmlFor="sc-eu-max">EU Max</Label>
                                                    <Input
                                                        id="sc-eu-max"
                                                        type="number"
                                                        step="any"
                                                        value={formData.scaling_eu_max ?? 100}
                                                        onChange={e => handleInputChange('scaling_eu_max', parseFloat(e.target.value) || 0)}
                                                        placeholder={tr('tagsPage.eg_value', { value: 100 })}
                                                    />
                                                </div>
                                            </div>
                                        </div>

                                        {/* Unit + decimals */}
                                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                                            <div className="grid gap-2">
                                                <Label htmlFor="sc-unit">{tr('tagsPage.eu_unit')}</Label>
                                                <Input
                                                    id="sc-unit"
                                                    value={formData.eu_unit ?? ''}
                                                    onChange={e => handleInputChange('eu_unit', e.target.value)}
                                                    placeholder={tr('tagsPage.eu_unit_placeholder')}
                                                />
                                            </div>
                                            <div className="grid gap-2">
                                                <Label htmlFor="sc-dec">{tr('tagsPage.decimals')}</Label>
                                                <Input
                                                    id="sc-dec"
                                                    type="number"
                                                    min={0}
                                                    max={6}
                                                    value={formData.eu_decimals ?? 2}
                                                    onChange={e => handleInputChange('eu_decimals', parseInt(e.target.value) || 0)}
                                                />
                                            </div>
                                        </div>

                                        {/* Clamp toggle */}
                                        <div className="flex items-center justify-between p-3 rounded-lg border">
                                            <div>
                                                <p className="font-medium text-sm">{tr('tagsPage.clamp')}</p>
                                                <p className="text-xs text-muted-foreground mt-0.5">
                                                    {tr('tagsPage.clamp_help')}
                                                </p>
                                            </div>
                                            <Switch
                                                checked={formData.scaling_clamp ?? true}
                                                onCheckedChange={v => handleInputChange('scaling_clamp', v)}
                                            />
                                        </div>

                                        {/* Live formula preview */}
                                        <div className="p-4 rounded-lg bg-muted/50 border font-mono text-sm space-y-1">
                                            <p className="text-muted-foreground text-xs font-sans font-semibold mb-2">{tr('tagsPage.formula_preview')}</p>
                                            {(() => {
                                                const rawMin = formData.scaling_raw_min ?? 4;
                                                const rawMax = formData.scaling_raw_max ?? 20;
                                                const euMin = formData.scaling_eu_min ?? 0;
                                                const euMax = formData.scaling_eu_max ?? 100;
                                                const unit = formData.eu_unit || 'EU';
                                                const dec = formData.eu_decimals ?? 2;
                                                const span = rawMax - rawMin;
                                                const convert = (r: number) =>
                                                    span === 0 ? euMin : ((r - rawMin) / span) * (euMax - euMin) + euMin;
                                                const mid = rawMin + (rawMax - rawMin) / 2;
                                                return (
                                                    <div className="space-y-1 text-xs">
                                                        <div className="flex justify-between"><span className="text-muted-foreground">Raw {rawMin}</span><span className="text-emerald-400">→ {convert(rawMin).toFixed(dec)} {unit}</span></div>
                                                        <div className="flex justify-between"><span className="text-muted-foreground">Raw {mid.toFixed(1)}</span><span className="text-emerald-400">→ {convert(mid).toFixed(dec)} {unit}</span></div>
                                                        <div className="flex justify-between"><span className="text-muted-foreground">Raw {rawMax}</span><span className="text-emerald-400">→ {convert(rawMax).toFixed(dec)} {unit}</span></div>
                                                    </div>
                                                );
                                            })()}
                                        </div>
                                    </div>
                                )}
                            </>
                        )}

                        {!formData.scaling_enabled && (
                            <div className="text-center py-8 text-muted-foreground text-sm">
                                <p>{tr('tagsPage.scaling_off')}</p>
                                <p className="mt-1 text-xs">{tr('tagsPage.scaling_off_example')}</p>
                            </div>
                        )}
                    </div>
                    {/* The conversion is part of the tag: it is saved here too,
                        not only from the first tab. */}
                    <DialogFooter>
                        <Button onClick={handleSaveWithValidation}>{updatingTagId ? tr('tagsPage.update_submit') : tr('tagsPage.create_title')}</Button>
                    </DialogFooter>
                </TabsContent>

                {updatingTagId && (
                    <TabsContent value="alarms">
                        <TagAlarmsTab tagId={updatingTagId} dataType={formData.data_type || 'REAL'} onSave={onAlarmsSaved} />
                    </TabsContent>
                )}
                {updatingTagId && forecastAvailable && formData.data_type !== 'STRING' && (
                    <TabsContent value="forecast">
                        <TagForecastTab tagId={updatingTagId} unit={formData.eu_unit || undefined} />
                    </TabsContent>
                )}
            </Tabs>
        </DialogContent>
        </Dialog>
    );
}
