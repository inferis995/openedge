import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { BacnetConfigSection } from '@/components/gateways/BacnetConfigSection';
import { KnxConfigSection } from '@/components/gateways/KnxConfigSection';
import { MbusConfigSection } from '@/components/gateways/MbusConfigSection';
import { SnmpConfigSection } from '@/components/gateways/SnmpConfigSection';
import { EnipConfigSection } from '@/components/gateways/EnipConfigSection';
import { WmbusConfigSection } from '@/components/gateways/WmbusConfigSection';
import { TelecontrolConfigSection } from '@/components/gateways/TelecontrolConfigSection';
import type { DriverType } from '@/lib/gatewayDrivers';

import type { ConnectionConfig } from '@/lib/wizardConnection';

/**
 * The connection fields of a driver, the few a first connection needs: the
 * simple drivers get their address here, the others reuse the gateway form's
 * own sections. Everything else is on the gateways page.
 */
export function GatewayConnectionFields({ driver, value, onChange }: {
    driver: DriverType;
    value: ConnectionConfig;
    onChange: (c: ConnectionConfig) => void;
}) {
    const { t } = useTranslation();
    const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
    const text = (id: string, k: string, label: string, placeholder: string, hint?: string, mono = true) => (
        <div className="grid gap-2">
            <Label htmlFor={id}>{label}</Label>
            <Input id={id} value={String(value[k] ?? '')} onChange={(e) => set(k, e.target.value)} placeholder={placeholder} className={mono ? 'font-mono' : ''} />
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
    const number = (id: string, k: string, label: string, fallback: number, hint?: string) => (
        <div className="grid gap-2">
            <Label htmlFor={id}>{label}</Label>
            <Input id={id} type="number" value={Number(value[k] ?? fallback)} onChange={(e) => set(k, Number(e.target.value) || 0)} />
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );

    switch (driver) {
        case 'S7':
            return (
                <div className="grid gap-4 sm:grid-cols-4">
                    <div className="sm:col-span-2">{text('wiz-ip', 'ip_address', t('setup.ip'), '192.168.0.10')}</div>
                    {number('wiz-rack', 'rack', 'Rack', 0)}
                    {number('wiz-slot', 'slot', 'Slot', 1)}
                    <p className="text-xs text-muted-foreground sm:col-span-4">{t('setup.s7_hint')}</p>
                </div>
            );
        case 'MODBUS_TCP':
            return (
                <div className="grid gap-4 sm:grid-cols-4">
                    <div className="sm:col-span-2">{text('wiz-ip', 'ip_address', t('setup.ip'), '192.168.0.10')}</div>
                    {number('wiz-port', 'port', t('setup.port'), 502)}
                    {number('wiz-slave', 'slave_id', 'Slave ID', 1, t('plantWizard.slave_hint'))}
                    <p className="text-xs text-muted-foreground sm:col-span-4">{t('plantWizard.modbus_more')}</p>
                </div>
            );
        case 'OPC_UA':
            return text('wiz-endpoint', 'endpoint', t('setup.endpoint'), 'opc.tcp://192.168.1.10:4840', t('plantWizard.opcua_hint'));
        case 'MQTT':
            return (
                <div className="grid gap-4 sm:grid-cols-3">
                    <div className="sm:col-span-2">{text('wiz-broker', 'broker_host', t('plantWizard.broker_host'), t('plantWizard.broker_internal'), t('plantWizard.broker_hint'))}</div>
                    {number('wiz-broker-port', 'broker_port', t('setup.port'), 1883)}
                </div>
            );
        case 'LORAWAN':
            return (
                <div className="grid gap-4 sm:grid-cols-2">
                    <div className="grid gap-2">
                        <Label>Network Server</Label>
                        <Select value={String(value.server_type ?? 'ttn_v3')} onValueChange={(v) => set('server_type', v)}>
                            <SelectTrigger aria-label="Network Server"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="ttn_v3">The Things Network v3</SelectItem>
                                <SelectItem value="chirpstack">ChirpStack v4</SelectItem>
                            </SelectContent>
                        </Select>
                    </div>
                    {text('wiz-lora-app', 'application_id', 'Application ID', 'my-app')}
                    {text('wiz-lora-host', 'server_host', 'Server host (MQTT)', 'eu1.cloud.thethings.network')}
                    {number('wiz-lora-port', 'server_port', t('setup.port'), 1883)}
                    <p className="text-xs text-muted-foreground sm:col-span-2">{t('plantWizard.lora_more')}</p>
                </div>
            );
        case 'BACNET_IP': return <BacnetConfigSection value={value} onChange={onChange} />;
        case 'KNX_IP': return <KnxConfigSection value={value} onChange={onChange} />;
        case 'MBUS': return <MbusConfigSection value={value} onChange={onChange} />;
        case 'SNMP': return <SnmpConfigSection value={value} onChange={onChange} />;
        case 'ETHERNET_IP': return <EnipConfigSection value={value} onChange={onChange} />;
        case 'WMBUS': return <WmbusConfigSection value={value} onChange={onChange} />;
        case 'IEC_104': case 'DNP3': return <TelecontrolConfigSection driver={driver} value={value} onChange={onChange} />;
        default: return null;
    }
}
