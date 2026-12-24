import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import MqttDecoderSection from '@/components/gateways/MqttDecoderSection';
import { OpcUaSecuritySection } from '@/components/gateways/OpcUaSecuritySection';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { EdgeAgent } from '@/api/edgeAgents';
import { Loader2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Field, FormError, PasswordInput } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { parseCoords, formatCoord } from '@/lib/coords';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import type { Area, CreateGatewayDto, Gateway } from '@/types';
import { DriverIntro } from '@/components/gateways/DriverIntro';
import { DriverPicker } from '@/components/gateways/DriverPicker';
import { FieldGrid, Fold, FormSection, NumberInput, ToggleList, ToggleRow } from '@/components/gateways/formParts';
import { TelecontrolConfigSection } from '@/components/gateways/TelecontrolConfigSection';
import { SnmpConfigSection } from '@/components/gateways/SnmpConfigSection';
import { EnipConfigSection } from '@/components/gateways/EnipConfigSection';
import { WmbusConfigSection } from '@/components/gateways/WmbusConfigSection';
import { cleanSnmpConfig, defaultSnmpConfig, snmpConfigForForm, SnmpConfig } from '@/lib/snmpConfig';
import { cleanEnipConfig, defaultEnipConfig, enipConfigForForm, EnipConfig } from '@/lib/enipConfig';
import { cleanTelecontrolConfig, defaultTelecontrolConfig, telecontrolConfigForForm, TelecontrolConfig } from '@/lib/telecontrolConfig';
import { cleanWmbusConfig, defaultWmbusConfig, wmbusConfigForForm, WmbusConfig } from '@/lib/wmbusConfig';
import { MbusConfigSection } from '@/components/gateways/MbusConfigSection';
import { cleanMbusConfig, defaultMbusConfig, mbusConfigForForm, MbusConfig } from '@/lib/mbusConfig';
import { KnxConfigSection } from '@/components/gateways/KnxConfigSection';
import { cleanKnxConfig, defaultKnxConfig, knxConfigForForm, KnxConfig } from '@/lib/knxConfig';
import { BacnetConfigSection } from '@/components/gateways/BacnetConfigSection';
import { BacnetConfig, bacnetConfigForForm, cleanBacnetConfig, defaultBacnetConfig } from '@/lib/bacnetConfig';
import { isPolled } from '@/lib/gatewayDrivers';
import { cn } from '@/lib/utils';

// Extended DTO to include UI-specific fields or fields not yet in shared types
interface ExtendedCreateGatewayDto extends Omit<CreateGatewayDto, 'connection_config'> {
    zero_based: boolean;
    // Quale scatola interroga questo gateway. Zero significa nessuna.
    edge_agent_id?: number;
    connection_config: Record<string, unknown>;
    auth_mode?: string;
    security_mode?: string;
    security_policy?: string;
    server_thumbprint?: string;
    username?: string;
    password?: string;
    cert_file?: string;
    key_file?: string;
    // Modbus transport. Absent or 'tcp' is Modbus TCP, which is what every
    // gateway configured before these fields existed means.
    modbus_transport?: string;   // 'tcp' | 'rtu' | 'rtuovertcp'
    modbus_device?: string;      // serial port, RTU only: /dev/ttyUSB0, COM3
    modbus_baud_rate?: number;
    modbus_parity?: string;      // 'N' | 'E' | 'O'
    modbus_data_bits?: number;
    modbus_stop_bits?: number;
    // MQTT external-broker fields (all optional; empty broker_host = use
    // OpenEdge's internal broker, the legacy behaviour).
    broker_host?: string;
    broker_port?: number;
    broker_tls?: boolean;
    broker_username?: string;
    broker_password?: string;
    broker_client_id?: string;
    // Payload decoder (MQTT): a shipped preset, or a script; see MqttDecoderSection.
    decoder_preset?: string;
    decoder_script?: string;
    stale_after_minutes?: number;
    alarms_on_history?: boolean;
    // Posizione sulla mappa, gradi decimali (entrambi o nessuno).
    latitude?: number;
    longitude?: number;
    // LoRaWAN fields
    lora_server_type?: string;
    lora_server_host?: string;
    lora_server_port?: number;
    lora_tls_enabled?: boolean;
    lora_username?: string;
    lora_password?: string;
    lora_application_id?: string;
    // BACnet/IP: the connection_config itself (BacnetConfigSection).
    bacnet_config?: BacnetConfig;
    knx_config?: KnxConfig;
    mbus_config?: MbusConfig;
    snmp_config?: SnmpConfig;
    enip_config?: EnipConfig;
    telecontrol_config?: TelecontrolConfig;
    wmbus_config?: WmbusConfig;
}

interface Props {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    /** The gateway being edited; null for a new one. The dialog is keyed per gateway by its caller. */
    editing: Gateway | null;
    areas: Area[];
    defaultAreaId: number | null;
    edgeAgents: EdgeAgent[];
    create: (data: CreateGatewayDto) => Promise<unknown>;
    update: (args: { id: number; data: Partial<CreateGatewayDto> }) => Promise<unknown>;
}

/**
 * The form of a gateway, new or edited: the protocol, the name and area, the
 * connection it asks for. The page mounts it afresh for each gateway it opens.
 */
export function GatewayFormDialog({ open, onOpenChange, editing, areas, defaultAreaId, edgeAgents, create, update }: Props) {
    const { t } = useTranslation();
    const updatingGatewayId = editing?.id ?? null;
    // La scatola che prende tutti i gateway non assegnati, se ce n'è una: in
    // quel caso "nessuna scatola" non vuol dire "il server".
    const allBox = edgeAgents.find((a) => a.scope === 'all');

    // The position as typed, parsed into latitude/longitude as it changes.
    const [positionText, setPositionText] = useState('');
    const [formData, setFormData] = useState<Partial<ExtendedCreateGatewayDto>>({
        name: '',
        driver_type: 'S7',
        ip_address: '',
        endpoint: '',
        rack: 0,
        slot: 2,
        port: 502,
        slave_id: 1,
        // Modbus transport. 'tcp' keeps every gateway configured before this
        // existed meaning exactly what it meant.
        modbus_transport: 'tcp',
        modbus_device: '',
        modbus_baud_rate: 9600,
        modbus_parity: 'N',
        modbus_data_bits: 8,
        modbus_stop_bits: 1,
        scan_rate_ms: 1000,
        enabled: true,
        zero_based: false, // Default to false (Standard Modbus)
        auth_mode: 'Anonymous', // Default OPC UA auth
        security_mode: 'None',
        security_policy: 'Auto',
        username: '',
        password: '',
        cert_file: '',
        key_file: '',
        // MQTT external broker (empty host → use internal OpenEdge broker)
        broker_host: '',
        broker_port: 1883,
        broker_tls: false,
        broker_username: '',
        broker_password: '',
        broker_client_id: '',
        decoder_preset: '',
        decoder_script: '',
        stale_after_minutes: 0,
        alarms_on_history: false,
        latitude: undefined,
        longitude: undefined,
        // LoRaWAN
        lora_server_type: 'ttn_v3',
        lora_server_host: '',
        lora_server_port: 1883,
        lora_tls_enabled: false,
        lora_username: '',
        lora_password: '',
        lora_application_id: '',
    });
    const [selectedAreaForCreate, setSelectedAreaForCreate] = useState<string>(
        defaultAreaId ? defaultAreaId.toString() : ''
    );

    const handleInputChange = (field: keyof ExtendedCreateGatewayDto, value: ExtendedCreateGatewayDto[keyof ExtendedCreateGatewayDto]) => {
        setFormData(prev => ({ ...prev, [field]: value }));
    };

    const buildConnectionConfig = () => {
        let connection_config: Record<string, unknown> = {};
        if (formData.driver_type === 'S7') {
            connection_config = { ip_address: formData.ip_address, rack: formData.rack, slot: formData.slot };
        } else if (formData.driver_type === 'MODBUS_TCP') {
            if (formData.modbus_transport === 'rtu') {
                connection_config = {
                    transport: 'rtu',
                    device: formData.modbus_device,
                    baud_rate: formData.modbus_baud_rate,
                    parity: formData.modbus_parity,
                    data_bits: formData.modbus_data_bits,
                    stop_bits: formData.modbus_stop_bits,
                    slave_id: formData.slave_id,
                };
            } else {
                // 'tcp' and 'rtuovertcp' both dial an address; only the framing
                // inside differs, and that is the server's business.
                connection_config = {
                    transport: formData.modbus_transport || 'tcp',
                    ip_address: formData.ip_address,
                    port: formData.port,
                    slave_id: formData.slave_id,
                };
            }
        } else if (formData.driver_type === 'OPC_UA') {
            connection_config = {
                endpoint: formData.endpoint,
                security_mode: formData.security_mode || 'None',
                security_policy: formData.security_policy || 'Auto',
                server_thumbprint: formData.server_thumbprint || '',
                auth_mode: formData.auth_mode,
                username: formData.username,
                password: formData.password,
                cert_file: formData.cert_file,
                key_file: formData.key_file,
            };
        } else if (formData.driver_type === 'MQTT') {
            connection_config = {
                broker_host: formData.broker_host || '',
                broker_port: formData.broker_port || 1883,
                broker_tls: !!formData.broker_tls,
                broker_username: formData.broker_username || '',
                broker_password: formData.broker_password || '',
                broker_client_id: formData.broker_client_id || '',
            };
            // Only what is set: an empty key would still read as "has a decoder".
            if (formData.decoder_script?.trim()) connection_config.decoder_script = formData.decoder_script;
            else if (formData.decoder_preset) connection_config.decoder_preset = formData.decoder_preset;
            if (formData.stale_after_minutes && formData.stale_after_minutes > 0) {
                connection_config.stale_after_minutes = formData.stale_after_minutes;
            }
            if (formData.alarms_on_history && (connection_config.decoder_script || connection_config.decoder_preset)) {
                connection_config.alarms_on_history = true;
            }
        } else if (formData.driver_type === 'BACNET_IP') {
            connection_config = cleanBacnetConfig(formData.bacnet_config ?? defaultBacnetConfig());
        } else if (formData.driver_type === 'KNX_IP') {
            connection_config = cleanKnxConfig(formData.knx_config ?? defaultKnxConfig());
        } else if (formData.driver_type === 'MBUS') {
            connection_config = cleanMbusConfig(formData.mbus_config ?? defaultMbusConfig());
        } else if (formData.driver_type === 'SNMP') {
            connection_config = cleanSnmpConfig(formData.snmp_config ?? defaultSnmpConfig());
        } else if (formData.driver_type === 'ETHERNET_IP') {
            connection_config = cleanEnipConfig(formData.enip_config ?? defaultEnipConfig());
        } else if (formData.driver_type === 'WMBUS') {
            connection_config = cleanWmbusConfig(formData.wmbus_config ?? defaultWmbusConfig());
        } else if (formData.driver_type === 'IEC_104' || formData.driver_type === 'DNP3') {
            connection_config = cleanTelecontrolConfig(formData.telecontrol_config ?? defaultTelecontrolConfig(formData.driver_type));
        } else if (formData.driver_type === 'LORAWAN') {
            connection_config = {
                server_type: formData.lora_server_type || 'ttn_v3',
                server_host: formData.lora_server_host || '',
                server_port: formData.lora_server_port || 1883,
                tls_enabled: !!formData.lora_tls_enabled,
                username: formData.lora_username || '',
                password: formData.lora_password || '',
                application_id: formData.lora_application_id || '',
            };
        }
        return connection_config;
    };

    // What is missing is said on its field once a save was tried.
    const [tried, setTried] = useState(false);
    const [saving, setSaving] = useState(false);
    const driver = formData.driver_type ?? 'S7';
    // A serial gateway has no address: demanding one refused a configuration
    // that is perfectly valid.
    const serial = driver === 'MODBUS_TCP' && formData.modbus_transport === 'rtu';
    const missing = {
        name: !formData.name,
        area: !selectedAreaForCreate,
        ip: (driver === 'S7' || driver === 'MODBUS_TCP') && !serial && !formData.ip_address,
        device: serial && !formData.modbus_device,
        endpoint: driver === 'OPC_UA' && !formData.endpoint,
        lora_host: driver === 'LORAWAN' && !formData.lora_server_host,
        lora_app: driver === 'LORAWAN' && !formData.lora_application_id,
    };
    const incomplete = Object.values(missing).some(Boolean);
    const req = (k: keyof typeof missing) => (tried && missing[k] ? t('gatewaysPage.required') : undefined);

    const handleCreate = async () => {
        setTried(true);
        if (incomplete || saving) return;
        setSaving(true);

        try {
            const connection_config = buildConnectionConfig();

            const payload: ExtendedCreateGatewayDto = {
                ...formData,
                connection_config,
                area_id: parseInt(selectedAreaForCreate),
                org_id: useNavigationStore.getState().selectedOrgId || undefined
            } as ExtendedCreateGatewayDto; // Cast to ExtendedCreateGatewayDto

            if (updatingGatewayId) {
                await update({ id: updatingGatewayId, data: payload });
            } else {
                await create(payload);
            }

            onOpenChange(false);
        } catch (error) {
            console.error('Failed to save gateway', error);
        } finally {
            setSaving(false);
        }
    };

    const loadGateway = (gateway: Gateway) => {
        setSelectedAreaForCreate(gateway.area_id.toString());

        // Parse connection config based on driver type
        let rack = 0, slot = 2, port = 502, slave_id = 1, ip_address = '';
        let modbus_transport = 'tcp', modbus_device = '', modbus_baud_rate = 9600;
        let modbus_parity = 'N', modbus_data_bits = 8, modbus_stop_bits = 1;
        let auth_mode = 'Anonymous', username = '', password = '', cert_file = '', key_file = '';
        let security_mode = 'None', security_policy = 'Auto', server_thumbprint = '';
        let endpoint = '';
        let broker_host = '', broker_port = 1883, broker_tls = false;
        let broker_username = '', broker_password = '', broker_client_id = '';
        let decoder_preset = '', decoder_script = '', stale_after_minutes = 0, alarms_on_history = false;
        let lora_server_type = 'ttn_v3', lora_server_host = '', lora_server_port = 1883;
        let lora_tls_enabled = false, lora_username = '', lora_password = '', lora_application_id = '';

        if (gateway.connection_config) {
            const config: Record<string, unknown> = gateway.connection_config;
            const str = (v: unknown, fb = ''): string => (typeof v === 'string' ? v : fb);
            const num = (v: unknown, fb: number): number => (typeof v === 'number' ? v : fb);
            ip_address = str(config.ip_address);
            if (gateway.driver_type === 'S7') {
                rack = num(config.rack, 0);
                slot = num(config.slot, 2);
            } else if (gateway.driver_type === 'MODBUS_TCP') {
                port = num(config.port, 502);
                slave_id = num(config.slave_id, 1);
                modbus_transport = str(config.transport || config.mode, 'tcp');
                modbus_device = str(config.device || config.serial_port);
                modbus_baud_rate = num(config.baud_rate, 9600);
                modbus_parity = str(config.parity, 'N');
                modbus_data_bits = num(config.data_bits, 8);
                modbus_stop_bits = num(config.stop_bits, 1);
            } else if (gateway.driver_type === 'OPC_UA') {
                endpoint = str(config.endpoint);
                auth_mode = str(config.auth_mode, 'Anonymous');
                security_mode = str(config.security_mode, 'None');
                security_policy = str(config.security_policy, 'Auto');
                server_thumbprint = str(config.server_thumbprint);
                username = str(config.username);
                password = str(config.password);
                cert_file = str(config.cert_file);
                key_file = str(config.key_file);
            } else if (gateway.driver_type === 'MQTT') {
                broker_host = str(config.broker_host);
                broker_port = num(config.broker_port, 1883);
                broker_tls = !!config.broker_tls;
                broker_username = str(config.broker_username);
                broker_password = str(config.broker_password);
                broker_client_id = str(config.broker_client_id);
                decoder_preset = str(config.decoder_preset);
                decoder_script = str(config.decoder_script);
                stale_after_minutes = Number(config.stale_after_minutes) || 0;
                alarms_on_history = config.alarms_on_history === true;
            } else if (gateway.driver_type === 'LORAWAN') {
                lora_server_type = str(config.server_type, 'ttn_v3');
                lora_server_host = str(config.server_host);
                lora_server_port = num(config.server_port, 1883);
                lora_tls_enabled = !!config.tls_enabled;
                lora_username = str(config.username);
                lora_password = str(config.password);
                lora_application_id = str(config.application_id);
            }
        }
        const bacnet_config = gateway.driver_type === 'BACNET_IP' ? bacnetConfigForForm(gateway.connection_config) : defaultBacnetConfig();
        const knx_config = gateway.driver_type === 'KNX_IP' ? knxConfigForForm(gateway.connection_config) : defaultKnxConfig();
        const mbus_config = gateway.driver_type === 'MBUS' ? mbusConfigForForm(gateway.connection_config) : defaultMbusConfig();
        const snmp_config = gateway.driver_type === 'SNMP' ? snmpConfigForForm(gateway.connection_config) : defaultSnmpConfig();
        const enip_config = gateway.driver_type === 'ETHERNET_IP' ? enipConfigForForm(gateway.connection_config) : defaultEnipConfig();
        const wmbus_config = gateway.driver_type === 'WMBUS' ? wmbusConfigForForm(gateway.connection_config) : defaultWmbusConfig();
        const telecontrol_config = gateway.driver_type === 'IEC_104' || gateway.driver_type === 'DNP3'
            ? telecontrolConfigForForm(gateway.driver_type, gateway.connection_config) : undefined;

        setFormData({
            name: gateway.name,
            driver_type: gateway.driver_type,
            // Chi lo interroga oggi. Senza, il selettore mostrava "server" anche
            // per un gateway assegnato a una scatola, e salvare lo spostava.
            edge_agent_id: gateway.edge_agent_id ?? 0,
            bacnet_config,
            knx_config,
            mbus_config,
            snmp_config,
            enip_config,
            wmbus_config,
            telecontrol_config,
            ip_address: ip_address,
            endpoint,
            rack,
            slot,
            port,
            slave_id,
            modbus_transport,
            modbus_device,
            modbus_baud_rate,
            modbus_parity,
            modbus_data_bits,
            modbus_stop_bits,
            scan_rate_ms: gateway.scan_rate_ms,
            enabled: gateway.enabled,
            zero_based: gateway.zero_based !== undefined ? gateway.zero_based : false,
            auth_mode,
            security_mode,
            security_policy,
            server_thumbprint,
            username,
            password,
            cert_file,
            key_file,
            broker_host,
            broker_port,
            broker_tls,
            broker_username,
            broker_password,
            broker_client_id,
            decoder_preset,
            decoder_script,
            stale_after_minutes,
            alarms_on_history,
            lora_server_type,
            lora_server_host,
            lora_server_port,
            lora_tls_enabled,
            lora_username,
            lora_password,
            lora_application_id,
            // Posizione sulla mappa: assente = non piazzato
            latitude: gateway.latitude ?? undefined,
            longitude: gateway.longitude ?? undefined,
        });
        setPositionText(typeof gateway.latitude === 'number' && typeof gateway.longitude === 'number'
            ? `${formatCoord(gateway.latitude)}, ${formatCoord(gateway.longitude)}` : '');
    };

    // Filled once from the gateway being edited.
    const [loadedFor, setLoadedFor] = useState<number | null>(null);
    if (editing && loadedFor !== editing.id) {
        setLoadedFor(editing.id);
        loadGateway(editing);
    }

    const text = (id: string, field: keyof ExtendedCreateGatewayDto, label: string, placeholder?: string,
        opts: { error?: string; hint?: string; optional?: boolean; wide?: boolean } = {}) => (
        <Field label={label} htmlFor={id} error={opts.error} hint={opts.hint} optional={opts.optional} className={cn('col-span-2', opts.wide && 'sm:col-span-4')}>
            <Input id={id} value={String(formData[field] ?? '')} onChange={(e) => handleInputChange(field, e.target.value)}
                placeholder={placeholder} aria-invalid={!!opts.error} autoComplete="off" spellCheck={false} />
        </Field>
    );
    const number = (id: string, field: keyof ExtendedCreateGatewayDto, label: string, opts: { unit?: string; half?: boolean; fallback?: number } = {}) => (
        <Field label={label} htmlFor={id} className={opts.half ? 'col-span-2' : undefined}>
            <NumberInput id={id} unit={opts.unit} value={formData[field] as number | undefined}
                onChange={(e) => handleInputChange(field, opts.fallback ? parseInt(e.target.value) || opts.fallback : parseInt(e.target.value))} />
        </Field>
    );
    const secret = (id: string, field: keyof ExtendedCreateGatewayDto, label: string, placeholder?: string, optional = false) => (
        <Field label={label} htmlFor={id} optional={optional} className="col-span-2">
            <PasswordInput id={id} value={String(formData[field] ?? '')} onChange={(e) => handleInputChange(field, e.target.value)}
                placeholder={placeholder} autoComplete="new-password" />
        </Field>
    );
    const scan = isPolled(driver) && number('scan', 'scan_rate_ms', t('gatewaysPage.scan_rate'), { unit: 'ms' });
    const chirpstack = formData.lora_server_type === 'chirpstack';
    const positionBad = !!positionText.trim() && !parseCoords(positionText);

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent onOpenAutoFocus={(e) => { if (editing) { e.preventDefault(); document.getElementById('name')?.focus(); } }} className={updatingGatewayId ? 'max-w-3xl' : 'max-w-4xl'}>
            <DialogHeader>
                <DialogTitle>{updatingGatewayId ? t('gatewaysPage.edit_title') : t('gatewaysPage.create_title')}</DialogTitle>
                <DialogDescription>{updatingGatewayId ? editing?.name : t('gatewaysPage.create_desc')}</DialogDescription>
            </DialogHeader>
            {/* A gateway keeps its driver: the picker is only for a new one. */}
            <div className={cn('grid gap-5', !updatingGatewayId && 'md:min-h-[35rem] md:grid-cols-[12.5rem_minmax(0,1fr)] md:gap-0')}>
                {!updatingGatewayId && (
                    <DriverPicker value={driver} onChange={(d) => handleInputChange('driver_type', d)}
                        className="md:border-r md:pr-4" />
                )}
                <div className={cn('min-w-0 space-y-5', !updatingGatewayId && 'md:pl-6')}>
                    <DriverIntro driver={driver} picked={!updatingGatewayId} />

                    <FieldGrid>
                        <Field label={t('gatewaysPage.name')} htmlFor="name" error={req('name')} className="col-span-2">
                            <Input id="name" value={formData.name} onChange={(e) => handleInputChange('name', e.target.value)}
                                placeholder={t('gatewaysPage.name_placeholder')} aria-invalid={!!req('name')} />
                        </Field>
                        <Field label={t('common.area')} htmlFor="area" error={req('area')} className="col-span-2">
                            <Select value={selectedAreaForCreate} onValueChange={setSelectedAreaForCreate}>
                                <SelectTrigger id="area" aria-invalid={!!req('area')} className="aria-invalid:border-status-critical">
                                    <SelectValue placeholder={t('common.select_area')} />
                                </SelectTrigger>
                                <SelectContent>
                                    {areas.map((area) => (
                                        <SelectItem key={area.id} value={area.id.toString()}>
                                            {area.name}
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </Field>

                        {/* Who polls it: the server, or an edge box. Only where there
                            is a box: a field that changes nothing confuses. */}
                        {edgeAgents.length > 0 && (
                            <Field label={t('gatewaysPage.who_polls')} htmlFor="edge_agent" hint={t('gatewaysPage.who_polls_hint')} className="col-span-2 sm:col-span-4">
                                <Select
                                    value={String(formData.edge_agent_id ?? 0)}
                                    onValueChange={(val) => handleInputChange('edge_agent_id', parseInt(val))}
                                >
                                    <SelectTrigger id="edge_agent">
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value="0">
                                            {allBox
                                                ? t('gatewaysPage.poller_all_box', { name: allBox.name })
                                                : t('gatewaysPage.poller_server')}
                                        </SelectItem>
                                        {edgeAgents.map((a) => (
                                            <SelectItem key={a.id} value={String(a.id)}>
                                                {t('gatewaysPage.poller_box', { name: a.name, count: a.gateways })}
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                            </Field>
                        )}
                    </FieldGrid>

                    <FormSection title={t('gatewaysPage.section_connection')}>
                        {driver === 'S7' && (
                            <FieldGrid>
                                {text('ip', 'ip_address', t('gatewaysPage.ip'), '192.168.1.10', { error: req('ip') })}
                                {number('rack', 'rack', 'Rack')}
                                {number('slot', 'slot', 'Slot')}
                                {scan}
                                <p className="col-span-2 self-end text-xs text-muted-foreground sm:col-span-3">{t('setup.s7_hint')}</p>
                            </FieldGrid>
                        )}

                        {driver === 'MODBUS_TCP' && (
                            <>
                                <Field label={t('gatewaysPage.transport')} hint={t(`gatewaysPage.transport_hint_${formData.modbus_transport || 'tcp'}`)}>
                                    <Segmented value={formData.modbus_transport || 'tcp'} onValueChange={(v) => handleInputChange('modbus_transport', v)}
                                        label={t('gatewaysPage.transport')} className="w-full sm:w-fit [&>button]:flex-auto" options={[
                                            { value: 'tcp', label: t('gatewaysPage.transport_tcp') },
                                            { value: 'rtu', label: t('gatewaysPage.transport_rtu') },
                                            { value: 'rtuovertcp', label: t('gatewaysPage.transport_rtuovertcp') },
                                        ]} />
                                </Field>
                                <FieldGrid>
                                    {serial
                                        ? text('modbus_device', 'modbus_device', t('gatewaysPage.serial_device'), '/dev/ttyUSB0', { error: req('device'), hint: t('gatewaysPage.serial_device_hint') })
                                        : <>
                                            {text('ip', 'ip_address', t('gatewaysPage.ip'), '192.168.1.10', { error: req('ip') })}
                                            {number('port', 'port', t('gatewaysPage.port'))}
                                        </>}
                                    {number('slave', 'slave_id', 'Slave ID')}
                                    {serial && scan}
                                    {serial && (
                                        <>
                                            {number('modbus_baud', 'modbus_baud_rate', 'Baud rate')}
                                            <Field label={t('gatewaysPage.parity')} htmlFor="modbus_parity">
                                                <Select value={formData.modbus_parity || 'N'} onValueChange={(v) => handleInputChange('modbus_parity', v)}>
                                                    <SelectTrigger id="modbus_parity"><SelectValue /></SelectTrigger>
                                                    <SelectContent>
                                                        <SelectItem value="N">{t('gatewaysPage.parity_none')}</SelectItem>
                                                        <SelectItem value="E">{t('gatewaysPage.parity_even')}</SelectItem>
                                                        <SelectItem value="O">{t('gatewaysPage.parity_odd')}</SelectItem>
                                                    </SelectContent>
                                                </Select>
                                            </Field>
                                            {number('modbus_databits', 'modbus_data_bits', 'Data bits')}
                                            {number('modbus_stopbits', 'modbus_stop_bits', 'Stop bits')}
                                        </>
                                    )}
                                    {!serial && scan}
                                </FieldGrid>
                                <ToggleList>
                                    <ToggleRow label={t('gatewaysPage.zero_based')} checked={!!formData.zero_based} onChange={(v) => handleInputChange('zero_based', v)}
                                        hint={t(formData.zero_based ? 'gatewaysPage.zero_based_on' : 'gatewaysPage.zero_based_off')} />
                                </ToggleList>
                            </>
                        )}

                        {driver === 'OPC_UA' && (
                            <FieldGrid>
                                <Field label={t('gatewaysPage.endpoint')} htmlFor="endpoint" error={req('endpoint')} className="col-span-2 sm:col-span-3">
                                    <Input id="endpoint" value={formData.endpoint} onChange={(e) => handleInputChange('endpoint', e.target.value)}
                                        placeholder="opc.tcp://192.168.1.10:4840" aria-invalid={!!req('endpoint')} autoComplete="off" spellCheck={false} />
                                </Field>
                                {scan}
                            </FieldGrid>
                        )}

                        {driver === 'MQTT' && (
                            <>
                                <p className="text-sm text-muted-foreground">{t('gatewaysPage.broker_hint')}</p>
                                <FieldGrid>
                                    {text('broker_host', 'broker_host', t('gatewaysPage.broker_host'), 'mqtt.example.com', { optional: true })}
                                    {number('broker_port', 'broker_port', t('gatewaysPage.port'), { fallback: 1883 })}
                                    <div className="hidden sm:block" />
                                    {text('broker_username', 'broker_username', t('gatewaysPage.username'), undefined, { optional: true })}
                                    {secret('broker_password', 'broker_password', t('gatewaysPage.password'), undefined, true)}
                                    {text('broker_client_id', 'broker_client_id', 'Client ID', t('gatewaysPage.client_id_placeholder'), { optional: true })}
                                </FieldGrid>
                                <ToggleList>
                                    <ToggleRow label="TLS" hint={t('gatewaysPage.tls_hint')} checked={!!formData.broker_tls} onChange={(v) => handleInputChange('broker_tls', v)} />
                                </ToggleList>
                            </>
                        )}

                        {driver === 'LORAWAN' && (
                            <>
                                <Field label={t('gatewaysPage.lora_server')}>
                                    <Segmented value={formData.lora_server_type || 'ttn_v3'} onValueChange={(v) => handleInputChange('lora_server_type', v)}
                                        label={t('gatewaysPage.lora_server')} className="w-full sm:w-fit [&>button]:flex-auto" options={[
                                            { value: 'ttn_v3', label: 'The Things Network v3' }, { value: 'chirpstack', label: 'ChirpStack v4' },
                                        ]} />
                                </Field>
                                <FieldGrid>
                                    {text('lora_host', 'lora_server_host', t('gatewaysPage.lora_host'), chirpstack ? 'localhost' : 'eu1.cloud.thethings.network', { error: req('lora_host') })}
                                    {number('lora_port', 'lora_server_port', t('gatewaysPage.port'), { fallback: 1883 })}
                                    <div className="hidden sm:block" />
                                    {text('lora_app', 'lora_application_id', 'Application ID', chirpstack ? 'my-application' : 'my-app', { error: req('lora_app'), wide: true })}
                                    {text('lora_user', 'lora_username', chirpstack ? t('gatewaysPage.lora_mqtt_username') : t('gatewaysPage.username'), chirpstack ? 'chirpstack' : 'my-app@ttn')}
                                    {secret('lora_pass', 'lora_password', chirpstack ? t('gatewaysPage.lora_mqtt_password') : t('gatewaysPage.lora_api_key'), chirpstack ? undefined : 'NNSXS.XXXXXX')}
                                </FieldGrid>
                                <ToggleList>
                                    <ToggleRow label="TLS" hint={t('gatewaysPage.tls_hint')} checked={!!formData.lora_tls_enabled} onChange={(v) => handleInputChange('lora_tls_enabled', v)} />
                                </ToggleList>
                            </>
                        )}

                        {driver === 'BACNET_IP' && (
                            <BacnetConfigSection scan={scan}
                                value={formData.bacnet_config ?? defaultBacnetConfig()}
                                onChange={(c) => setFormData(prev => ({ ...prev, bacnet_config: c }))} />
                        )}
                        {driver === 'SNMP' && (
                            <SnmpConfigSection scan={scan}
                                value={formData.snmp_config ?? defaultSnmpConfig()}
                                onChange={(c) => setFormData(prev => ({ ...prev, snmp_config: c }))} />
                        )}
                        {(driver === 'IEC_104' || driver === 'DNP3') && (
                            <TelecontrolConfigSection key={driver} driver={driver}
                                value={formData.telecontrol_config ?? defaultTelecontrolConfig(driver)}
                                onChange={(c) => setFormData(prev => ({ ...prev, telecontrol_config: c }))} />
                        )}
                        {driver === 'ETHERNET_IP' && (
                            <EnipConfigSection scan={scan}
                                value={formData.enip_config ?? defaultEnipConfig()}
                                onChange={(c) => setFormData(prev => ({ ...prev, enip_config: c }))} />
                        )}
                        {driver === 'WMBUS' && (
                            <WmbusConfigSection
                                value={formData.wmbus_config ?? defaultWmbusConfig()}
                                onChange={(c) => setFormData(prev => ({ ...prev, wmbus_config: c }))} />
                        )}
                        {driver === 'MBUS' && (
                            <MbusConfigSection scan={scan}
                                value={formData.mbus_config ?? defaultMbusConfig()}
                                onChange={(c) => setFormData(prev => ({ ...prev, mbus_config: c }))} />
                        )}
                        {driver === 'KNX_IP' && (
                            <KnxConfigSection
                                value={formData.knx_config ?? defaultKnxConfig()}
                                onChange={(c) => setFormData(prev => ({ ...prev, knx_config: c }))} />
                        )}
                    </FormSection>

                    {driver === 'MQTT' && (
                        <MqttDecoderSection
                            value={{
                                decoder_preset: formData.decoder_preset || '',
                                decoder_script: formData.decoder_script || '',
                                stale_after_minutes: formData.stale_after_minutes || 0,
                                alarms_on_history: !!formData.alarms_on_history,
                            }}
                            onChange={(d) => setFormData(prev => ({ ...prev, ...d }))} />
                    )}
                    {driver === 'OPC_UA' && (
                        <OpcUaSecuritySection
                            gatewayId={updatingGatewayId}
                            value={{
                                security_mode: formData.security_mode || 'None',
                                security_policy: formData.security_policy || 'Auto',
                                server_thumbprint: formData.server_thumbprint || '',
                                auth_mode: formData.auth_mode || 'Anonymous',
                                username: formData.username || '',
                                password: formData.password || '',
                                cert_file: formData.cert_file || '',
                                key_file: formData.key_file || '',
                            }}
                            onChange={(field, val) => handleInputChange(field, val)}
                        />
                    )}

                    <div>
                        {/* One field, as people copy it (39.35, 16.51, or degrees and
                            minutes). Empty: the map shows it in its area. */}
                        <Fold title={t('gatewaysPage.position')} summary={positionText || t('gatewaysPage.position_none')} defaultOpen={!!positionText}>
                            <Field label={t('gatewaysPage.position_label')} htmlFor="position" className="max-w-sm"
                                hint={t('gatewaysPage.position_hint')} error={positionBad ? t('gatewaysPage.position_invalid') : undefined}>
                                <Input
                                    id="position"
                                    value={positionText}
                                    onChange={(e) => {
                                        const v = e.target.value;
                                        setPositionText(v);
                                        const parsed = v.trim() ? parseCoords(v) : null;
                                        setFormData((prev) => ({
                                            ...prev,
                                            latitude: parsed ? parsed.latitude : undefined,
                                            longitude: parsed ? parsed.longitude : undefined,
                                        }));
                                    }}
                                    placeholder="39.3592, 16.5142"
                                    aria-invalid={positionBad}
                                />
                            </Field>
                        </Fold>
                        <div className="border-t">
                            <ToggleRow label={t('gatewaysPage.enabled')} hint={t('gatewaysPage.enabled_hint')}
                                checked={!!formData.enabled} onChange={(v) => handleInputChange('enabled', v)} />
                        </div>
                    </div>
                    {tried && incomplete && <FormError>{t('gatewaysPage.form_incomplete')}</FormError>}
                </div>
            </div>
            <DialogFooter>
                <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                <Button onClick={handleCreate} disabled={saving}>
                    {saving && <Loader2 size={16} className="animate-spin" aria-hidden />}
                    {updatingGatewayId ? t('gatewaysPage.save_update') : t('gatewaysPage.save_create')}
                </Button>
            </DialogFooter>
        </DialogContent>
        </Dialog>
    );
}
