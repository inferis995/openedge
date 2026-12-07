import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import MqttDecoderSection from '@/components/gateways/MqttDecoderSection';
import { OpcUaSecuritySection } from '@/components/gateways/OpcUaSecuritySection';
import { useNavigationStore } from '@/stores/useNavigationStore';
import type { EdgeAgent } from '@/api/edgeAgents';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { parseCoords, formatCoord } from '@/lib/coords';
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import type { Area, CreateGatewayDto, Gateway } from '@/types';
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
 * The form of a gateway, new or edited: the area, the driver and its
 * connection parameters. Moved out of the gateways page unchanged; the page
 * mounts it afresh for each gateway it opens.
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

    const handleCreate = async () => {
        if (!formData.name || !selectedAreaForCreate) return;
        // IP is required for S7 and MODBUS_TCP only
        const noIPDrivers = ['MQTT', 'OPC_UA', 'LORAWAN', 'BACNET_IP', 'KNX_IP', 'MBUS', 'SNMP', 'ETHERNET_IP', 'WMBUS', 'IEC_104', 'DNP3'];
        // A serial gateway has no address. Demanding one here is how the form
        // refuses to save a configuration that is perfectly valid.
        const isSerialModbus = formData.driver_type === 'MODBUS_TCP' && formData.modbus_transport === 'rtu';
        if (isSerialModbus && !formData.modbus_device) return;
        if (!isSerialModbus && !noIPDrivers.includes(formData.driver_type ?? '') && !formData.ip_address) return;
        if (formData.driver_type === 'OPC_UA' && !formData.endpoint) return;
        if (formData.driver_type === 'LORAWAN' && (!formData.lora_server_host || !formData.lora_application_id)) return;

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

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="max-w-xl">
            <DialogHeader>
                <DialogTitle>{updatingGatewayId ? t('gatewaysPage.edit_title') : t('gatewaysPage.create_title')}</DialogTitle>
            </DialogHeader>
            <div className="grid gap-4 py-4">
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                    <div className="grid gap-2">
                        <Label htmlFor="area">{t('common.area')}</Label>
                        <Select
                            value={selectedAreaForCreate}
                            onValueChange={setSelectedAreaForCreate}
                        >
                            <SelectTrigger>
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
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="driver">{t('gatewaysPage.driver_type')}</Label>
                        <Select
                            value={formData.driver_type}
                            onValueChange={(val) => handleInputChange('driver_type', val)}
                            disabled={!!updatingGatewayId} // Prevent changing driver type on edit
                        >
                            <SelectTrigger>
                                <SelectValue placeholder={t('gatewaysPage.select_driver')} />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="S7">Siemens S7</SelectItem>
                                <SelectItem value="MODBUS_TCP">Modbus TCP</SelectItem>
                                <SelectItem value="MQTT">{t('gatewaysPage.driver_mqtt')}</SelectItem>
                                <SelectItem value="OPC_UA">OPC UA</SelectItem>
                                <SelectItem value="LORAWAN">LoRaWAN (TTN / ChirpStack)</SelectItem>
                                <SelectItem value="BACNET_IP">BACnet/IP</SelectItem>
                                <SelectItem value="KNX_IP">KNX/IP</SelectItem>
                                <SelectItem value="MBUS">M-Bus</SelectItem>
                                <SelectItem value="SNMP">SNMP</SelectItem>
                                <SelectItem value="ETHERNET_IP">EtherNet/IP (CIP, Logix)</SelectItem>
                                <SelectItem value="IEC_104">IEC 60870-5-104</SelectItem>
                                <SelectItem value="DNP3">DNP3 (TCP)</SelectItem>
                                <SelectItem value="WMBUS">Wireless M-Bus</SelectItem>
                            </SelectContent>
                        </Select>
                        <p className="text-xs text-muted-foreground">{t(`driverCatalog.desc.${formData.driver_type}`)}</p>
                    </div>
                </div>

                <div className="grid gap-2">
                    <Label htmlFor="name">{t('gatewaysPage.name')}</Label>
                    <Input
                        id="name"
                        value={formData.name}
                        onChange={(e) => handleInputChange('name', e.target.value)}
                        placeholder={t('gatewaysPage.name_placeholder')}
                    />
                </div>

                {/* Posizione sulla mappa: una casella, come la si copia (Google
                    Maps «39.35, 16.51», virgola italiana, gradi-minuti-secondi).
                    Vuota: la mappa lo mostra nella sua area, da confermare. */}
                <div className="grid gap-2">
                    <Label htmlFor="position">{t('gatewaysPage.position')}</Label>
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
                        aria-invalid={!!positionText.trim() && !parseCoords(positionText)}
                    />
                    <p className={`text-xs ${positionText.trim() && !parseCoords(positionText) ? 'text-destructive' : 'text-muted-foreground'}`}>
                        {positionText.trim() && !parseCoords(positionText)
                            ? t('gatewaysPage.position_invalid')
                            : t('gatewaysPage.position_hint')}
                    </p>
                </div>

                {/* Chi interroga questo gateway: il server, oppure una scatola.
                    Compare appena esiste una scatola; senza scatole è sempre il
                    server e un campo che non cambia niente confonde. */}
                {edgeAgents.length > 0 && (
                    <div className="grid gap-2">
                        <Label htmlFor="edge_agent">{t('gatewaysPage.who_polls')}</Label>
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
                        <p className="text-[11px] text-muted-foreground">
                            {t('gatewaysPage.who_polls_hint')}
                        </p>
                    </div>
                )}

                {/* A serial Modbus gateway has no address, so the field goes
                    away rather than sitting there empty and required. */}
                {formData.driver_type !== 'MQTT' && formData.driver_type !== 'OPC_UA' && formData.driver_type !== 'LORAWAN'
                    && formData.driver_type !== 'BACNET_IP' && formData.driver_type !== 'KNX_IP' && formData.driver_type !== 'MBUS'
                    && formData.driver_type !== 'SNMP' && formData.driver_type !== 'ETHERNET_IP' && formData.driver_type !== 'WMBUS'
                    && formData.driver_type !== 'IEC_104' && formData.driver_type !== 'DNP3'
                    && !(formData.driver_type === 'MODBUS_TCP' && formData.modbus_transport === 'rtu') && (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                        <div className="grid gap-2">
                            <Label htmlFor="ip">{t('gatewaysPage.ip')}</Label>
                            <Input
                                id="ip"
                                value={formData.ip_address}
                                onChange={(e) => handleInputChange('ip_address', e.target.value)}
                                placeholder="192.168.1.10"
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="scan">{t('gatewaysPage.scan_rate')}</Label>
                            <Input
                                id="scan"
                                type="number"
                                value={formData.scan_rate_ms}
                                onChange={(e) => handleInputChange('scan_rate_ms', parseInt(e.target.value))}
                            />
                        </div>
                    </div>
                )}

                {formData.driver_type === 'S7' && (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 p-4 bg-muted/50 rounded-md border">
                        <div className="grid gap-2">
                            <Label htmlFor="rack">Rack</Label>
                            <Input
                                id="rack"
                                type="number"
                                value={formData.rack}
                                onChange={(e) => handleInputChange('rack', parseInt(e.target.value))}
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="slot">Slot</Label>
                            <Input
                                id="slot"
                                type="number"
                                value={formData.slot}
                                onChange={(e) => handleInputChange('slot', parseInt(e.target.value))}
                            />
                        </div>
                    </div>
                )}

                {formData.driver_type === 'MODBUS_TCP' && (
                    <>
                        <div className="grid gap-2">
                            <Label htmlFor="modbus_transport">{t('gatewaysPage.transport')}</Label>
                            <Select
                                value={formData.modbus_transport || 'tcp'}
                                onValueChange={(v) => handleInputChange('modbus_transport', v)}
                            >
                                <SelectTrigger id="modbus_transport">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="tcp">{t('gatewaysPage.transport_tcp')}</SelectItem>
                                    <SelectItem value="rtu">{t('gatewaysPage.transport_rtu')}</SelectItem>
                                    <SelectItem value="rtuovertcp">{t('gatewaysPage.transport_rtuovertcp')}</SelectItem>
                                </SelectContent>
                            </Select>
                            <p className="text-xs text-muted-foreground">
                                {t('gatewaysPage.transport_hint')}
                            </p>
                        </div>

                        {formData.modbus_transport === 'rtu' && (
                            <>
                                <div className="grid gap-2">
                                    <Label htmlFor="modbus_device">{t('gatewaysPage.serial_device')}</Label>
                                    <Input
                                        id="modbus_device"
                                        value={formData.modbus_device}
                                        onChange={(e) => handleInputChange('modbus_device', e.target.value)}
                                        placeholder="/dev/ttyUSB0"
                                    />
                                    <p className="text-xs text-muted-foreground">
                                        {t('gatewaysPage.serial_device_hint')}
                                    </p>
                                </div>
                                <div className="grid grid-cols-2 sm:grid-cols-4 gap-4">
                                    <div className="grid gap-2">
                                        <Label htmlFor="modbus_baud">Baud rate</Label>
                                        <Input
                                            id="modbus_baud"
                                            type="number"
                                            value={formData.modbus_baud_rate}
                                            onChange={(e) => handleInputChange('modbus_baud_rate', parseInt(e.target.value))}
                                        />
                                    </div>
                                    <div className="grid gap-2">
                                        <Label htmlFor="modbus_parity">{t('gatewaysPage.parity')}</Label>
                                        <Select
                                            value={formData.modbus_parity || 'N'}
                                            onValueChange={(v) => handleInputChange('modbus_parity', v)}
                                        >
                                            <SelectTrigger id="modbus_parity">
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="N">{t('gatewaysPage.parity_none')}</SelectItem>
                                                <SelectItem value="E">{t('gatewaysPage.parity_even')}</SelectItem>
                                                <SelectItem value="O">{t('gatewaysPage.parity_odd')}</SelectItem>
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="grid gap-2">
                                        <Label htmlFor="modbus_databits">Data bits</Label>
                                        <Input
                                            id="modbus_databits"
                                            type="number"
                                            value={formData.modbus_data_bits}
                                            onChange={(e) => handleInputChange('modbus_data_bits', parseInt(e.target.value))}
                                        />
                                    </div>
                                    <div className="grid gap-2">
                                        <Label htmlFor="modbus_stopbits">Stop bits</Label>
                                        <Input
                                            id="modbus_stopbits"
                                            type="number"
                                            value={formData.modbus_stop_bits}
                                            onChange={(e) => handleInputChange('modbus_stop_bits', parseInt(e.target.value))}
                                        />
                                    </div>
                                </div>
                            </>
                        )}

                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                            {formData.modbus_transport !== 'rtu' && (
                                <div className="grid gap-2">
                                    <Label htmlFor="port">{t('gatewaysPage.port')}</Label>
                                    <Input
                                        id="port"
                                        type="number"
                                        value={formData.port}
                                        onChange={(e) => handleInputChange('port', parseInt(e.target.value))}
                                    />
                                </div>
                            )}
                            <div className="grid gap-2">
                                <Label htmlFor="slave">Slave ID</Label>
                                <Input
                                    id="slave"
                                    type="number"
                                    value={formData.slave_id}
                                    onChange={(e) => handleInputChange('slave_id', parseInt(e.target.value))}
                                />
                            </div>
                        </div>

                        {/* Zero-Based Addressing Toggle */}
                        <div className="flex items-center justify-between p-3 bg-muted/50 rounded-md border">
                            <div>
                                <Label htmlFor="zero_based" className="text-sm font-semibold">{t('gatewaysPage.zero_based')}</Label>
                                <p className="text-xs text-muted-foreground mt-0.5">
                                    {t('gatewaysPage.zero_based_hint')}
                                </p>
                            </div>
                            <Switch
                                id="zero_based"
                                checked={formData.zero_based}
                                onCheckedChange={(checked) => handleInputChange('zero_based', checked)}
                            />
                        </div>

                        {/* Dynamic Addressing Note */}
                        <div className={`p-3 text-xs rounded-md border ${formData.zero_based ? 'bg-amber-50 text-amber-800 border-amber-200 dark:bg-amber-950/30 dark:text-amber-300 dark:border-amber-800' : 'bg-primary/5 text-primary border-primary/20'}`}>
                            <p className="font-semibold mb-1">{t('gatewaysPage.addr_title')}</p>
                            {formData.zero_based ? (
                                <>
                                    <p>{t('gatewaysPage.addr_zero_before')}<strong>{t('gatewaysPage.addr_zero_strong')}</strong>{t('gatewaysPage.addr_zero_after')}</p>
                                    <ul className="list-disc list-inside mt-1 space-y-0.5 opacity-90">
                                        <li>{t('gatewaysPage.addr_address')} <strong>40000</strong> → {t('gatewaysPage.addr_register')} <strong>0</strong> (Holding)</li>
                                        <li>{t('gatewaysPage.addr_address')} <strong>40001</strong> → {t('gatewaysPage.addr_register')} <strong>1</strong> (Holding)</li>
                                        <li>{t('gatewaysPage.addr_address')} <strong>30000</strong> → {t('gatewaysPage.addr_register')} <strong>0</strong> (Input)</li>
                                    </ul>
                                </>
                            ) : (
                                <>
                                    <p>{t('gatewaysPage.addr_one')}</p>
                                    <ul className="list-disc list-inside mt-1 space-y-0.5 opacity-90">
                                        <li>{t('gatewaysPage.addr_address')} <strong>40001</strong> → {t('gatewaysPage.addr_register')} <strong>0</strong> (Holding)</li>
                                        <li>{t('gatewaysPage.addr_address')} <strong>40002</strong> → {t('gatewaysPage.addr_register')} <strong>1</strong> (Holding)</li>
                                        <li>{t('gatewaysPage.addr_address')} <strong>30001</strong> → {t('gatewaysPage.addr_register')} <strong>0</strong> (Input)</li>
                                    </ul>
                                </>
                            )}
                        </div>
                    </>
                )}

                {formData.driver_type === 'MQTT' && (
                    <div className="space-y-4">
                        <div className="p-3 bg-emerald-50 dark:bg-emerald-950/30 rounded-md border border-emerald-200 dark:border-emerald-800 text-xs text-emerald-800 dark:text-emerald-300">
                            <p className="font-semibold mb-1">{t('gatewaysPage.mqtt_title')}</p>
                            <ul className="list-disc list-inside space-y-0.5 text-emerald-700 dark:text-emerald-400">
                                <li>{t('gatewaysPage.tag_code_before')}<strong>{t('gatewaysPage.tag_code')}</strong>{t('gatewaysPage.mqtt_code_after')}<code>wago/sensori/T1</code>)</li>
                                <li>{t('gatewaysPage.mqtt_external')}</li>
                                <li>{t('gatewaysPage.mqtt_json_before')}<code>json_path</code>{t('gatewaysPage.mqtt_json_after')}</li>
                            </ul>
                        </div>

                        {/* External broker (optional) */}
                        <div className="space-y-3 border rounded-md p-3 bg-muted/30">
                            <div>
                                <p className="text-sm font-semibold">{t('gatewaysPage.broker_title')}</p>
                                <p className="text-[11px] text-muted-foreground">
                                    {t('gatewaysPage.broker_hint_before')}<strong>{t('gatewaysPage.broker_hint_strong')}</strong>{t('gatewaysPage.broker_hint_after')}
                                </p>
                            </div>
                            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
                                <div className="col-span-2 grid gap-1">
                                    <Label htmlFor="broker_host" className="text-xs">{t('gatewaysPage.broker_host')}</Label>
                                    <Input id="broker_host" value={formData.broker_host || ''}
                                        onChange={(e) => handleInputChange('broker_host', e.target.value)}
                                        placeholder={t('gatewaysPage.broker_host_placeholder')} />
                                </div>
                                <div className="grid gap-1">
                                    <Label htmlFor="broker_port" className="text-xs">{t('gatewaysPage.port')}</Label>
                                    <Input id="broker_port" type="number" value={formData.broker_port ?? 1883}
                                        onChange={(e) => handleInputChange('broker_port', parseInt(e.target.value) || 1883)} />
                                </div>
                            </div>
                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                                <div className="grid gap-1">
                                    <Label htmlFor="broker_username" className="text-xs">{t('gatewaysPage.username_optional')}</Label>
                                    <Input id="broker_username" value={formData.broker_username || ''}
                                        onChange={(e) => handleInputChange('broker_username', e.target.value)} autoComplete="off" />
                                </div>
                                <div className="grid gap-1">
                                    <Label htmlFor="broker_password" className="text-xs">{t('gatewaysPage.password_optional')}</Label>
                                    <Input id="broker_password" type="password" value={formData.broker_password || ''}
                                        onChange={(e) => handleInputChange('broker_password', e.target.value)} autoComplete="new-password" />
                                </div>
                            </div>
                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 items-end">
                                <div className="grid gap-1">
                                    <Label htmlFor="broker_client_id" className="text-xs">{t('gatewaysPage.client_id_optional')}</Label>
                                    <Input id="broker_client_id" value={formData.broker_client_id || ''}
                                        onChange={(e) => handleInputChange('broker_client_id', e.target.value)}
                                        placeholder={t('gatewaysPage.client_id_placeholder')} />
                                </div>
                                <label className="flex items-center gap-2 pb-2 cursor-pointer">
                                    <Switch checked={!!formData.broker_tls}
                                        onCheckedChange={(v) => handleInputChange('broker_tls', v)} />
                                    <span className="text-xs">{t('gatewaysPage.broker_tls')}</span>
                                </label>
                            </div>
                        </div>

                        <MqttDecoderSection
                            value={{
                                decoder_preset: formData.decoder_preset || '',
                                decoder_script: formData.decoder_script || '',
                                stale_after_minutes: formData.stale_after_minutes || 0,
                                alarms_on_history: !!formData.alarms_on_history,
                            }}
                            onChange={(d) => setFormData(prev => ({ ...prev, ...d }))} />
                    </div>
                )}

                {formData.driver_type === 'BACNET_IP' && (
                    <BacnetConfigSection
                        value={formData.bacnet_config ?? defaultBacnetConfig()}
                        onChange={(c) => setFormData(prev => ({ ...prev, bacnet_config: c }))} />
                )}

                {formData.driver_type === 'SNMP' && (
                    <SnmpConfigSection
                        value={formData.snmp_config ?? defaultSnmpConfig()}
                        onChange={(c) => setFormData(prev => ({ ...prev, snmp_config: c }))} />
                )}

                {(formData.driver_type === 'IEC_104' || formData.driver_type === 'DNP3') && (
                    <TelecontrolConfigSection
                        driver={formData.driver_type}
                        value={formData.telecontrol_config ?? defaultTelecontrolConfig(formData.driver_type)}
                        onChange={(c) => setFormData(prev => ({ ...prev, telecontrol_config: c }))} />
                )}
                {formData.driver_type === 'ETHERNET_IP' && (
                    <EnipConfigSection
                        value={formData.enip_config ?? defaultEnipConfig()}
                        onChange={(c) => setFormData(prev => ({ ...prev, enip_config: c }))} />
                )}

                {formData.driver_type === 'WMBUS' && (
                    <WmbusConfigSection
                        value={formData.wmbus_config ?? defaultWmbusConfig()}
                        onChange={(c) => setFormData(prev => ({ ...prev, wmbus_config: c }))} />
                )}

                {formData.driver_type === 'MBUS' && (
                    <MbusConfigSection
                        value={formData.mbus_config ?? defaultMbusConfig()}
                        onChange={(c) => setFormData(prev => ({ ...prev, mbus_config: c }))} />
                )}

                {formData.driver_type === 'KNX_IP' && (
                    <KnxConfigSection
                        value={formData.knx_config ?? defaultKnxConfig()}
                        onChange={(c) => setFormData(prev => ({ ...prev, knx_config: c }))} />
                )}

                {formData.driver_type === 'LORAWAN' && (
                    <div className="space-y-4">
                        {/* Info box */}
                        <div className="p-3 bg-violet-50 dark:bg-violet-950/30 rounded-md border border-violet-200 dark:border-violet-800 text-xs text-violet-800 dark:text-violet-300">
                            <p className="font-semibold mb-1">{t('gatewaysPage.lora_title')}</p>
                            <ul className="list-disc list-inside space-y-0.5 text-violet-700 dark:text-violet-400">
                                <li>{t('gatewaysPage.lora_supports')} <strong>The Things Network v3</strong> {t('gatewaysPage.lora_and')} <strong>ChirpStack v4</strong></li>
                                <li>{t('gatewaysPage.tag_code_before')}<strong>{t('gatewaysPage.tag_code')}</strong> = <code>{t('gatewaysPage.lora_code_pattern')}</code> ({t('gatewaysPage.eg')} <code>sensor-01/temperature</code>)</li>
                                <li>{t('gatewaysPage.lora_special')} <code>rssi</code>, <code>snr</code>, <code>f_port</code></li>
                                <li>{t('gatewaysPage.lora_wildcard_before')}<code>{t('gatewaysPage.lora_wildcard_pattern')}</code>{t('gatewaysPage.lora_wildcard_after')}</li>
                            </ul>
                        </div>

                        {/* Server type */}
                        <div className="grid gap-2">
                            <Label className="text-xs">Network Server</Label>
                            <Select value={formData.lora_server_type || 'ttn_v3'}
                                onValueChange={v => handleInputChange('lora_server_type', v)}>
                                <SelectTrigger><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="ttn_v3">The Things Network v3</SelectItem>
                                    <SelectItem value="chirpstack">ChirpStack v4</SelectItem>
                                </SelectContent>
                            </Select>
                        </div>

                        {/* Application ID */}
                        <div className="grid gap-2">
                            <Label htmlFor="lora_app" className="text-xs">Application ID</Label>
                            <Input id="lora_app" value={formData.lora_application_id || ''}
                                onChange={e => handleInputChange('lora_application_id', e.target.value)}
                                placeholder={formData.lora_server_type === 'chirpstack' ? 'my-application' : 'my-app (TTN Application ID)'}
                            />
                        </div>

                        {/* Server host + port */}
                        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
                            <div className="col-span-2 grid gap-1">
                                <Label htmlFor="lora_host" className="text-xs">Server Host (MQTT)</Label>
                                <Input id="lora_host" value={formData.lora_server_host || ''}
                                    onChange={e => handleInputChange('lora_server_host', e.target.value)}
                                    placeholder={formData.lora_server_type === 'chirpstack'
                                        ? 'localhost'
                                        : 'eu1.cloud.thethings.network'}
                                />
                            </div>
                            <div className="grid gap-1">
                                <Label htmlFor="lora_port" className="text-xs">{t('gatewaysPage.port')}</Label>
                                <Input id="lora_port" type="number" value={formData.lora_server_port ?? 1883}
                                    onChange={e => handleInputChange('lora_server_port', parseInt(e.target.value) || 1883)} />
                            </div>
                        </div>

                        {/* Credentials */}
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                            <div className="grid gap-1">
                                <Label htmlFor="lora_user" className="text-xs">
                                    {formData.lora_server_type === 'chirpstack' ? t('gatewaysPage.lora_mqtt_username') : t('gatewaysPage.lora_ttn_username')}
                                </Label>
                                <Input id="lora_user" value={formData.lora_username || ''}
                                    onChange={e => handleInputChange('lora_username', e.target.value)}
                                    placeholder={formData.lora_server_type === 'chirpstack' ? 'chirpstack' : 'my-app@ttn'}
                                    autoComplete="off" />
                            </div>
                            <div className="grid gap-1">
                                <Label htmlFor="lora_pass" className="text-xs">
                                    {formData.lora_server_type === 'chirpstack' ? t('gatewaysPage.lora_mqtt_password') : t('gatewaysPage.lora_api_key')}
                                </Label>
                                <Input id="lora_pass" type="password" value={formData.lora_password || ''}
                                    onChange={e => handleInputChange('lora_password', e.target.value)}
                                    placeholder={formData.lora_server_type === 'chirpstack' ? '••••••••' : 'NNSXS.XXXXXX'}
                                    autoComplete="new-password" />
                            </div>
                        </div>

                        <label className="flex items-center gap-2 cursor-pointer">
                            <Switch checked={!!formData.lora_tls_enabled}
                                onCheckedChange={v => handleInputChange('lora_tls_enabled', v)} />
                            <span className="text-xs">{t('gatewaysPage.lora_tls')}</span>
                        </label>
                    </div>
                )}

                {formData.driver_type === 'OPC_UA' && (
                    <div className="space-y-4">
                        <div className="grid gap-2">
                            <Label htmlFor="endpoint">Endpoint URL</Label>
                            <Input
                                id="endpoint"
                                value={formData.endpoint}
                                onChange={(e) => handleInputChange('endpoint', e.target.value)}
                                placeholder="opc.tcp://192.168.1.10:4840"
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="scan">{t('gatewaysPage.scan_rate')}</Label>
                            <Input
                                id="scan"
                                type="number"
                                value={formData.scan_rate_ms}
                                onChange={(e) => handleInputChange('scan_rate_ms', parseInt(e.target.value))}
                            />
                        </div>

                        <OpcUaSecuritySection
                            gatewayId={updatingGatewayId}
                            mode={formData.security_mode || 'None'}
                            policy={formData.security_policy || 'Auto'}
                            authMode={formData.auth_mode || 'Anonymous'}
                            serverThumbprint={formData.server_thumbprint || ''}
                            onChange={(field, val) => handleInputChange(field, val)}
                        />

                        <div className="grid gap-2 border-t pt-4">
                            <Label htmlFor="auth_mode">{t('gatewaysPage.auth_mode')}</Label>
                            <Select
                                value={formData.auth_mode || 'Anonymous'}
                                onValueChange={(val) => handleInputChange('auth_mode', val)}
                            >
                                <SelectTrigger>
                                    <SelectValue placeholder={t('gatewaysPage.select_auth_mode')} />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="Anonymous">{t('gatewaysPage.auth_anonymous')}</SelectItem>
                                    <SelectItem value="Username">{t('gatewaysPage.auth_username')}</SelectItem>
                                    <SelectItem value="Certificate">{t('gatewaysPage.auth_certificate')}</SelectItem>
                                </SelectContent>
                            </Select>
                        </div>

                        {formData.auth_mode === 'Username' && (
                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                                <div className="grid gap-2">
                                    <Label htmlFor="username">{t('gatewaysPage.username')}</Label>
                                    <Input
                                        id="username"
                                        value={formData.username}
                                        onChange={(e) => handleInputChange('username', e.target.value)}
                                        placeholder="admin"
                                    />
                                </div>
                                <div className="grid gap-2">
                                    <Label htmlFor="password">{t('gatewaysPage.password')}</Label>
                                    <Input
                                        id="password"
                                        type="password"
                                        value={formData.password}
                                        onChange={(e) => handleInputChange('password', e.target.value)}
                                        placeholder="••••••••"
                                    />
                                </div>
                            </div>
                        )}

                        {formData.auth_mode === 'Certificate' && (
                            <div className="grid gap-4 bg-muted/50 p-3 rounded-md border">
                                <div className="grid gap-2">
                                    <Label htmlFor="cert_file">{t('gatewaysPage.cert_file')}</Label>
                                    <Input
                                        id="cert_file"
                                        value={formData.cert_file}
                                        onChange={(e) => handleInputChange('cert_file', e.target.value)}
                                        placeholder="/app/certs/client.pem"
                                    />
                                </div>
                                <div className="grid gap-2">
                                    <Label htmlFor="key_file">{t('gatewaysPage.key_file')}</Label>
                                    <Input
                                        id="key_file"
                                        value={formData.key_file}
                                        onChange={(e) => handleInputChange('key_file', e.target.value)}
                                        placeholder="/app/certs/client.key"
                                    />
                                </div>
                                <div className="text-xs text-muted-foreground mt-1">
                                    {t('gatewaysPage.cert_hint_before')}<span className="font-semibold">driver-opcua</span>{t('gatewaysPage.cert_hint_after')}
                                </div>
                            </div>
                        )}

                        <div className="p-4 bg-indigo-50 dark:bg-indigo-950/30 rounded-md border border-indigo-200 dark:border-indigo-800 mt-2">
                            <p className="font-semibold text-indigo-800 dark:text-indigo-300 mb-2">{t('gatewaysPage.opcua_title')}</p>
                            <p className="text-sm text-indigo-700 dark:text-indigo-400 mb-2">
                                {t('gatewaysPage.opcua_desc')}
                            </p>
                            <ul className="list-disc list-inside text-xs text-indigo-600 dark:text-indigo-400 space-y-1">
                                <li>{t('gatewaysPage.opcua_step1')}</li>
                                <li>{t('gatewaysPage.opcua_step2_before')}<strong>{t('gatewaysPage.opcua_browse')}</strong>{t('gatewaysPage.opcua_step2_after')}</li>
                                <li>{t('gatewaysPage.tag_code_before')}<strong>{t('gatewaysPage.tag_code')}</strong> = OPC UA Node ID ({t('gatewaysPage.eg')} <code>ns=2;s=Temperature</code>)</li>
                            </ul>
                        </div>
                    </div>
                )}

                <div className="flex items-center space-x-2">
                    <Switch
                        id="enabled"
                        checked={formData.enabled}
                        onCheckedChange={(checked) => handleInputChange('enabled', checked)}
                    />
                    <Label htmlFor="enabled">{t('gatewaysPage.enabled')}</Label>
                </div>
            </div>
            <DialogFooter>
                <Button onClick={handleCreate}>{updatingGatewayId ? t('gatewaysPage.save_update') : t('gatewaysPage.save_create')}</Button>
            </DialogFooter>
        </DialogContent>
        </Dialog>
    );
}
