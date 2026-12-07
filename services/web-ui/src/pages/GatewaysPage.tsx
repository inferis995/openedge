import MqttDecoderSection from '@/components/gateways/MqttDecoderSection';
import { OpcUaSecuritySection } from '@/components/gateways/OpcUaSecuritySection';
import { useDeferredValue, useEffect, useMemo, useState } from 'react';
import { useGateways } from '@/hooks/useGateways';
import { useAreas } from '@/hooks/useAreas';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useAuthStore } from '@/stores/useAuthStore';
import { edgeAgentsApi, EdgeAgent } from '@/api/edgeAgents';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { parseCoords, formatCoord } from '@/lib/coords';
import {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} from '@/components/ui/table';
import {
    Dialog,
    DialogContent,
    DialogHeader,
    DialogTitle,
    DialogFooter,
    DialogTrigger,
} from '@/components/ui/dialog';
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select';
import { Plus, Trash2, Wifi, ChevronRight, RefreshCw, Search, Radio, Settings2 } from 'lucide-react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { Badge } from '@/components/ui/badge';
import { CreateGatewayDto, Gateway } from '@/types';
import { LoRaWANDevicesPanel } from '@/components/lorawan/LoRaWANDevicesPanel';
import { BacnetDiscoveryPanel } from '@/components/bacnet/BacnetDiscoveryPanel';
import { KnxPanel } from '@/components/knx/KnxPanel';
import { MbusPanel } from '@/components/mbus/MbusPanel';
import { SnmpPanel } from '@/components/snmp/SnmpPanel';
import { EnipPanel } from '@/components/enip/EnipPanel';
import { TelecontrolPanel } from '@/components/telecontrol/TelecontrolPanel';
import { SunSpecPanel } from '@/components/sunspec/SunSpecPanel';
import { TelecontrolConfigSection } from '@/components/gateways/TelecontrolConfigSection';
import { useOrgModules } from '@/hooks/useOrgModules';
import { WmbusPanel } from '@/components/wmbus/WmbusPanel';
import { SnmpConfigSection } from '@/components/gateways/SnmpConfigSection';
import { EnipConfigSection } from '@/components/gateways/EnipConfigSection';
import { WmbusConfigSection } from '@/components/gateways/WmbusConfigSection';
import { cleanSnmpConfig, defaultSnmpConfig, snmpConfigForForm, SnmpConfig } from '@/lib/snmpConfig';
import { cleanEnipConfig, defaultEnipConfig, enipConfigForForm, EnipConfig } from '@/lib/enipConfig';
import { cleanTelecontrolConfig, defaultTelecontrolConfig, telecontrolConfigForForm, telecontrolSummary, TelecontrolConfig } from '@/lib/telecontrolConfig';
import { cleanWmbusConfig, defaultWmbusConfig, wmbusConfigForForm, WmbusConfig } from '@/lib/wmbusConfig';
import { MbusConfigSection } from '@/components/gateways/MbusConfigSection';
import { cleanMbusConfig, defaultMbusConfig, mbusConfigForForm, MbusConfig } from '@/lib/mbusConfig';
import { KnxConfigSection } from '@/components/gateways/KnxConfigSection';
import { cleanKnxConfig, defaultKnxConfig, knxConfigForForm, KnxConfig } from '@/lib/knxConfig';
import { BacnetConfigSection } from '@/components/gateways/BacnetConfigSection';
import { BacnetConfig, bacnetConfigForForm, cleanBacnetConfig, defaultBacnetConfig } from '@/lib/bacnetConfig';
import { confirmAction } from '@/lib/confirm';
import i18n from '@/i18n';
import { EmptyState } from '@/components/ui/empty-state';
import { Cpu as CpuIcon } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';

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

const GatewaysPage = () => {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { selectedAreaId, selectedSiteId, selectedOrgId } = useNavigationStore();
    const { gateways, isLoading, isError, error, refetch, create, remove, testConnection, update, isUpdating } = useGateways(selectedAreaId);
    const { areas } = useAreas(selectedSiteId); // Get areas for current site
    const { isAdmin, user } = useAuthStore();

    // Le scatole installate per questa organizzazione, per il selettore "Chi lo
    // interroga". Senza scatole ogni gateway è del server e il selettore non
    // compare.
    const [edgeAgents, setEdgeAgents] = useState<EdgeAgent[]>([]);
    // La scatola che prende tutti i gateway non assegnati, se ce n'è una: in
    // quel caso "nessuna scatola" non vuol dire "il server".
    const allBox = edgeAgents.find((a) => a.scope === 'all');
    useEffect(() => {
        const orgId = user?.org_id;
        if (!orgId) return;
        edgeAgentsApi.list(orgId)
            .then((r) => setEdgeAgents(r.agents ?? []))
            .catch(() => setEdgeAgents([]));
    }, [user?.org_id]);

    const [isOpen, setIsOpen] = useState(false);
    const [testResult, setTestResult] = useState<{ id: number, success: boolean, message: string } | null>(null);
    const [updatingGatewayId, setUpdatingGatewayId] = useState<number | null>(null);
    const [searchParams] = useSearchParams();
    // ?q= comes from the command palette (Ctrl+K): the gateway it found, already filtered.
    const [searchInput, setSearchInput] = useState(() => searchParams.get('q') ?? '');
    const searchQuery = useDeferredValue(searchInput);
    const [lorawanPanel, setLorawanPanel] = useState<{ id: number; name: string } | null>(null);
    const [bacnetPanel, setBacnetPanel] = useState<{ id: number; name: string } | null>(null);
    const [knxPanel, setKnxPanel] = useState<{ id: number; name: string } | null>(null);
    const [mbusPanel, setMbusPanel] = useState<{ id: number; name: string } | null>(null);
    const [snmpPanel, setSnmpPanel] = useState<{ id: number; name: string } | null>(null);
    const [enipPanel, setEnipPanel] = useState<{ id: number; name: string } | null>(null);
    const [telecontrolPanel, setTelecontrolPanel] = useState<{ id: number; name: string } | null>(null);
    const [sunspecPanel, setSunspecPanel] = useState<{ id: number; name: string } | null>(null);
    const renewablesOn = useOrgModules(selectedOrgId)?.has('renewables') ?? true;
    const [wmbusPanel, setWmbusPanel] = useState<{ id: number; name: string } | null>(null);

    const filteredGateways = useMemo(() => {
        if (!searchQuery.trim()) return gateways;
        const q = searchQuery.toLowerCase();
        return gateways.filter(gw =>
            gw.name.toLowerCase().includes(q) ||
            gw.driver_type.toLowerCase().includes(q) ||
            (String(gw.connection_config?.ip_address ?? '')).toLowerCase().includes(q) ||
            (String(gw.connection_config?.endpoint ?? '')).toLowerCase().includes(q),
        );
    }, [gateways, searchQuery]);

    const onlineCount  = useMemo(() => gateways.filter(g => g.connection_status === 'online').length, [gateways]);
    const offlineCount = useMemo(() => gateways.filter(g => g.connection_status !== 'online' && g.enabled).length, [gateways]);

    // Form State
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
        selectedAreaId ? selectedAreaId.toString() : ''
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

            setIsOpen(false);
            resetForm();
        } catch (error) {
            console.error('Failed to save gateway', error);
        }
    };

    const resetForm = () => {
        setUpdatingGatewayId(null);
        setPositionText('');
        setFormData({
            name: '',
            driver_type: 'S7',
            ip_address: '',
            endpoint: '',
            rack: 0,
            slot: 2,
            port: 502,
            slave_id: 1,
            modbus_transport: 'tcp',
            modbus_device: '',
            modbus_baud_rate: 9600,
            modbus_parity: 'N',
            modbus_data_bits: 8,
            modbus_stop_bits: 1,
            scan_rate_ms: 1000,
            enabled: true,
            zero_based: false, // Default to false (Standard Modbus)
            auth_mode: 'Anonymous',
            security_mode: 'None',
            security_policy: 'Auto',
            username: '',
            password: '',
            cert_file: '',
            // MQTT external broker (reset on Add)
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
            key_file: '',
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
    };

    const handleEditOpen = (gateway: Gateway) => {
        setUpdatingGatewayId(gateway.id);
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
        setIsOpen(true);
    };

    const handleDelete = async (e: React.MouseEvent, id: number) => {
        e.stopPropagation();
        if (await confirmAction({ title: i18n.t('ask.delete_gateway'), description: i18n.t('ask.delete_gateway_desc'), destructive: true })) {
            await remove(id);
        }
    };

    const handleTest = async (e: React.MouseEvent, id: number) => {
        e.stopPropagation();
        try {
            const result = await testConnection(id);
            setTestResult({ id, ...result });
            setTimeout(() => setTestResult(null), 3000);
        } catch (error) {
            setTestResult({ id, success: false, message: t('gatewaysPage.test_failed') });
        }
    };

    const handleToggleEnabled = async (id: number, currentEnabled: boolean) => {
        setUpdatingGatewayId(id);
        try {
            await update({ id, data: { enabled: !currentEnabled } });
        } catch (error) {
            console.error('Failed to toggle gateway enabled state', error);
        } finally {
            setUpdatingGatewayId(null);
        }
    };

    const handleSelect = (id: number) => {
        navigate(`/tags?gateway_id=${id}`);
    };

    if (isLoading) {
        return <PageSkeleton />;
    }
    if (isError) {
        return <ErrorState title={t('shell.state.error_title')} error={error} onRetry={() => void refetch()} />;
    }

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('nav.gateways')}
                description={t('gatewaysPage.subtitle')}
                actions={<>
                {isAdmin() && (
                    <Dialog open={isOpen} onOpenChange={(open) => {
                        setIsOpen(open);
                        if (!open) resetForm();
                    }}>
                        <DialogTrigger asChild>
                            <Button className="gap-2">
                                <Plus size={16} /> {t('gatewaysPage.add')}
                            </Button>
                        </DialogTrigger>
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
                )}
                </>}
            />

            {/* Stats bar */}
            <div className="flex flex-wrap items-center gap-6 text-sm text-muted-foreground px-1">
                <span>
                    <strong className="text-foreground">{gateways.length}</strong> {t('gatewaysPage.stat_gateways', { count: gateways.length })}
                    {filteredGateways.length !== gateways.length && ` ${t('gatewaysPage.stat_filtered', { count: filteredGateways.length })}`}
                </span>
                <span className="flex items-center gap-1.5">
                    <span className="w-2 h-2 rounded-full bg-emerald-500" />
                    <strong className="text-emerald-600">{onlineCount}</strong> {t('gatewaysPage.stat_online')}
                </span>
                {offlineCount > 0 && (
                    <span className="flex items-center gap-1.5">
                        <span className="w-2 h-2 rounded-full bg-red-500 animate-pulse" />
                        <strong className="text-red-500">{offlineCount}</strong> {t('gatewaysPage.stat_offline')}
                    </span>
                )}
                <div className="relative w-full sm:ml-auto sm:w-64">
                    <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-muted-foreground pointer-events-none" />
                    <Input
                        className="pl-8 h-10 sm:h-8 text-sm"
                        placeholder={t('gatewaysPage.search_placeholder')}
                        value={searchInput}
                        onChange={e => setSearchInput(e.target.value)}
                    />
                </div>
            </div>

            <div className="clip-chamfer border bg-card">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead className="w-[60px]">ID</TableHead>
                            <TableHead>{t('common.name')}</TableHead>
                            <TableHead>{t('gatewaysPage.col_type')}</TableHead>
                            <TableHead>{t('gatewaysPage.col_config')}</TableHead>
                            <TableHead>{t('gatewaysPage.col_status')}</TableHead>
                            <TableHead>{t('gatewaysPage.enabled')}</TableHead>
                            {/* Always there: every row has the cell, and a header
                                that disappeared for non-admins shifted the columns. */}
                            <TableHead className="text-right">{isAdmin() ? t('common.actions') : ''}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {filteredGateways.length === 0 ? (
                            <TableRow>
                                <TableCell colSpan={7}>
                                    {gateways.length === 0 ? (
                                        <EmptyState
                                            icon={CpuIcon}
                                            title={t('empty.gateways_title')}
                                            description={selectedAreaId ? t('empty.gateways_desc') : t('empty.gateways_pick_area')}
                                            action={!selectedAreaId
                                                ? <Button variant="outline" onClick={() => navigate('/areas')}>{t('empty.go_areas')}</Button>
                                                : undefined}
                                        />
                                    ) : (
                                        <p className="h-16 flex items-center justify-center text-muted-foreground">{t('empty.no_match')}</p>
                                    )}
                                </TableCell>
                            </TableRow>
                        ) : (
                            filteredGateways.map((gw) => (
                                <TableRow
                                    key={gw.id}
                                    className={`cursor-pointer hover:bg-muted/50 ${!gw.enabled ? 'opacity-50' : ''}`}
                                    onClick={() => handleSelect(gw.id)}
                                >
                                    <TableCell>{gw.id}</TableCell>
                                    <TableCell className="font-medium">
                                        <div className="flex flex-col">
                                            <span>{gw.name}</span>
                                            <span className="text-xs text-muted-foreground">{String(gw.connection_config?.ip_address ?? '')}</span>
                                        </div>
                                    </TableCell>
                                    <TableCell>
                                        <Badge variant="muted">{gw.driver_type}</Badge>
                                    </TableCell>
                                    <TableCell className="text-xs text-muted-foreground">
                                        {gw.driver_type === 'S7'
                                            ? `Rack: ${Number(gw.connection_config?.rack ?? 0)}, Slot: ${Number(gw.connection_config?.slot ?? 0)}`
                                            : gw.driver_type === 'MODBUS_TCP'
                                                ? t('gatewaysPage.cfg_modbus', { port: Number(gw.connection_config?.port ?? 502), slave: Number(gw.connection_config?.slave_id ?? 1) })
                                                : gw.driver_type === 'OPC_UA'
                                                    ? (typeof gw.connection_config?.endpoint === 'string' && gw.connection_config.endpoint ? gw.connection_config.endpoint : t('gatewaysPage.cfg_no_endpoint'))
                                                    : gw.driver_type === 'MQTT'
                                                        ? (typeof gw.connection_config?.broker_host === 'string' && gw.connection_config.broker_host ? `${gw.connection_config.broker_host}:${Number(gw.connection_config.broker_port ?? 1883)}` : t('gatewaysPage.cfg_internal_broker'))
                                                        : gw.driver_type === 'LORAWAN'
                                                            ? `${String(gw.connection_config?.server_type ?? 'ttn_v3')} · ${String(gw.connection_config?.server_host ?? '—')}`
                                                            : gw.driver_type === 'BACNET_IP'
                                                                ? `UDP ${Number(gw.connection_config?.local_port ?? 47808)}${gw.connection_config?.bbmd_address ? ` · BBMD ${String(gw.connection_config.bbmd_address)}` : ''}${gw.connection_config?.cov_enabled ? ' · COV' : ''}`
                                                                : gw.driver_type === 'KNX_IP'
                                                                    ? (gw.connection_config?.mode === 'routing' ? 'routing 224.0.23.12' : `tunnel ${String(gw.connection_config?.gateway_ip ?? '—')}:${Number(gw.connection_config?.gateway_port ?? 3671)}`)
                                                                    : gw.driver_type === 'MBUS'
                                                                        ? (gw.connection_config?.transport === 'serial' ? `${String(gw.connection_config?.device ?? '—')} · ${Number(gw.connection_config?.baud ?? 2400)} baud` : `${String(gw.connection_config?.host ?? '—')}:${Number(gw.connection_config?.port ?? 10001)} · ${Number(gw.connection_config?.baud ?? 2400)} baud`)
                                                                        : gw.driver_type === 'SNMP'
                                                                            ? `${String(gw.connection_config?.host ?? '—')}:${Number(gw.connection_config?.port ?? 161)} · v${String(gw.connection_config?.version ?? '2c')}${gw.connection_config?.trap_port ? ` · traps ${Number(gw.connection_config.trap_port)}` : ''}`
                                                                            : gw.driver_type === 'ETHERNET_IP'
                                                                                ? `${String(gw.connection_config?.host ?? '—')}:${Number(gw.connection_config?.port ?? 44818)} · path ${String(gw.connection_config?.path ?? '1,0') || '—'}`
                                                                                : gw.driver_type === 'WMBUS'
                                                                                    ? `${gw.connection_config?.transport === 'tcp' ? `${String(gw.connection_config?.host ?? '—')}:${Number(gw.connection_config?.port ?? 0)}` : String(gw.connection_config?.device ?? '—')} · ${String(gw.connection_config?.mode ?? 'T1')}`
                                                                                    : gw.driver_type === 'IEC_104' || gw.driver_type === 'DNP3'
                                                                                        ? telecontrolSummary(gw.driver_type, gw.connection_config)
                                                                                        : '—'
                                        }
                                        {gw.driver_type !== 'MQTT' && gw.driver_type !== 'LORAWAN' && gw.driver_type !== 'KNX_IP' && gw.driver_type !== 'WMBUS' && (
                                            <><br />{t('gatewaysPage.cfg_scan')} {gw.scan_rate_ms >= 1000 ? `${gw.scan_rate_ms / 1000}s` : `${gw.scan_rate_ms}ms`}</>
                                        )}
                                    </TableCell>
                                    <TableCell>
                                        <div className="flex items-center gap-2">
                                            <div className={`size-2 rounded-full ${gw.connection_status === 'online' ? 'bg-emerald-500' : gw.connection_status === 'offline' ? 'bg-red-500' : 'bg-muted-foreground/40'}`} />
                                            <span className={`text-sm capitalize ${gw.connection_status === 'offline' ? 'text-red-600 dark:text-red-400 font-medium' : 'text-muted-foreground'}`}>{gw.connection_status ? t(`gatewaysPage.status.${gw.connection_status}`, { defaultValue: gw.connection_status }) : t('gatewaysPage.status.unknown')}</span>
                                        </div>
                                    </TableCell>
                                    <TableCell>
                                        <div className="flex items-center gap-2" onClick={(e) => e.stopPropagation()}>
                                            <Switch
                                                checked={gw.enabled}
                                                onCheckedChange={() => handleToggleEnabled(gw.id, gw.enabled)}
                                                disabled={updatingGatewayId === gw.id || isUpdating}
                                            />
                                            {updatingGatewayId === gw.id && (
                                                <RefreshCw size={14} className="animate-spin text-muted-foreground" />
                                            )}
                                        </div>
                                    </TableCell>
                                    <TableCell className="text-right">
                                        {isAdmin() && (
                                            <div className="flex items-center justify-end gap-0.5 text-muted-foreground">
                                                <Button
                                                    variant="ghost"
                                                    size="icon"
                                                    className="size-8"
                                                    title={t('gatewaysPage.test')}
                                                    aria-label={t('gatewaysPage.test')}
                                                    onClick={(e) => handleTest(e, gw.id)}
                                                >
                                                    <Wifi size={16} />
                                                </Button>
                                                <Button
                                                    variant="ghost"
                                                    size="icon"
                                                    className="size-8"
                                                    title={t('common.edit')}
                                                    aria-label={t('common.edit')}
                                                    onClick={(e) => {
                                                        e.stopPropagation();
                                                        handleEditOpen(gw);
                                                    }}
                                                >
                                                    <Settings2 size={16} />
                                                </Button>
                                                {gw.driver_type === 'BACNET_IP' && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setBacnetPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Search size={12} />
                                                        {t('gatewaysPage.devices')}
                                                    </Button>
                                                )}
                                                {gw.driver_type === 'SNMP' && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setSnmpPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Search size={12} />
                                                        {t('snmp.panel.button')}
                                                    </Button>
                                                )}
                                                {gw.driver_type === 'ETHERNET_IP' && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setEnipPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Search size={12} />
                                                        {t('enip.panel.button')}
                                                    </Button>
                                                )}
                                                {gw.driver_type === 'WMBUS' && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setWmbusPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Search size={12} />
                                                        {t('wmbus.panel.button')}
                                                    </Button>
                                                )}
                                                {(gw.driver_type === 'IEC_104' || gw.driver_type === 'DNP3') && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setTelecontrolPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Search size={12} />
                                                        {t('telecontrol.panel.button')}
                                                    </Button>
                                                )}
                                                {gw.driver_type === 'MODBUS_TCP' && renewablesOn && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setSunspecPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Search size={12} />
                                                        {t('sunspec.button')}
                                                    </Button>
                                                )}
                                                {gw.driver_type === 'MBUS' && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setMbusPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Search size={12} />
                                                        {t('mbus.panel.button')}
                                                    </Button>
                                                )}
                                                {gw.driver_type === 'KNX_IP' && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setKnxPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Search size={12} />
                                                        {t('knx.panel.button')}
                                                    </Button>
                                                )}
                                                {gw.driver_type === 'LORAWAN' && (
                                                    <Button
                                                        variant="outline"
                                                        size="sm"
                                                        className="h-8 text-xs"
                                                        onClick={(e) => {
                                                            e.stopPropagation();
                                                            setLorawanPanel({ id: gw.id, name: gw.name });
                                                        }}
                                                    >
                                                        <Radio size={12} />
                                                        {t('gatewaysPage.devices')}
                                                    </Button>
                                                )}
                                                <Button
                                                    variant="ghost"
                                                    size="icon"
                                                    className="size-8 hover:text-red-600 hover:bg-red-500/10"
                                                    title={t('common.delete')}
                                                    aria-label={t('common.delete')}
                                                    onClick={(e) => handleDelete(e, gw.id)}
                                                >
                                                    <Trash2 size={16} />
                                                </Button>
                                                <ChevronRight size={16} className="text-muted-foreground" />
                                            </div>
                                        )}
                                        {testResult?.id === gw.id && (
                                            <div className={`text-xs font-medium mt-1 ${testResult.success ? 'text-emerald-600 dark:text-emerald-400' : 'text-destructive'}`}>
                                                {testResult.message}
                                            </div>
                                        )}
                                    </TableCell>
                                </TableRow>
                            ))
                        )}
                    </TableBody>
                </Table>
            </div>

            {snmpPanel && (
                <SnmpPanel gatewayId={snmpPanel.id} gatewayName={snmpPanel.name} open onClose={() => setSnmpPanel(null)} />
            )}
            {enipPanel && (
                <EnipPanel gatewayId={enipPanel.id} gatewayName={enipPanel.name} open onClose={() => setEnipPanel(null)} />
            )}
            {telecontrolPanel && (
                <TelecontrolPanel gatewayId={telecontrolPanel.id} gatewayName={telecontrolPanel.name} open onClose={() => setTelecontrolPanel(null)} />
            )}
            {sunspecPanel && (
                <SunSpecPanel gatewayId={sunspecPanel.id} gatewayName={sunspecPanel.name} open onClose={() => setSunspecPanel(null)} />
            )}
            {wmbusPanel && (
                <WmbusPanel gatewayId={wmbusPanel.id} gatewayName={wmbusPanel.name} open onClose={() => setWmbusPanel(null)} />
            )}
            {mbusPanel && (
                <MbusPanel gatewayId={mbusPanel.id} gatewayName={mbusPanel.name} open onClose={() => setMbusPanel(null)} />
            )}
            {knxPanel && (
                <KnxPanel gatewayId={knxPanel.id} gatewayName={knxPanel.name} open onClose={() => setKnxPanel(null)} />
            )}
            {bacnetPanel && (
                <BacnetDiscoveryPanel
                    gatewayId={bacnetPanel.id}
                    gatewayName={bacnetPanel.name}
                    open={true}
                    onClose={() => setBacnetPanel(null)}
                />
            )}
            {lorawanPanel && (
                <LoRaWANDevicesPanel
                    gatewayId={lorawanPanel.id}
                    gatewayName={lorawanPanel.name}
                    open={true}
                    onClose={() => setLorawanPanel(null)}
                />
            )}
        </div>
    );
};

export default GatewaysPage;
