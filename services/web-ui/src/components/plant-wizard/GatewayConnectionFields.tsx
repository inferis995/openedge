import { useTranslation } from 'react-i18next';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { BacnetConfigSection } from '@/components/gateways/BacnetConfigSection';
import { KnxConfigSection } from '@/components/gateways/KnxConfigSection';
import { MbusConfigSection } from '@/components/gateways/MbusConfigSection';
import { SnmpConfigSection } from '@/components/gateways/SnmpConfigSection';
import { EnipConfigSection } from '@/components/gateways/EnipConfigSection';
import { WmbusConfigSection } from '@/components/gateways/WmbusConfigSection';
import { TelecontrolConfigSection } from '@/components/gateways/TelecontrolConfigSection';
import { FieldGrid, NumberInput } from '@/components/gateways/formParts';
import { configFields } from '@/components/gateways/configFields';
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
    const f = configFields('wiz', value, onChange);
    const number = (k: string, label: string, fallback: number) => (
        <Field label={label} htmlFor={`wiz-${k}`}>
            <NumberInput id={`wiz-${k}`} value={Number(value[k] ?? fallback)} onChange={(e) => f.set(k, Number(e.target.value) || 0)} />
        </Field>
    );
    const note = (text: string) => <p className="col-span-2 text-xs text-muted-foreground sm:col-span-4">{text}</p>;

    switch (driver) {
        case 'S7':
            return (
                <FieldGrid>
                    {f.text('ip_address', t('setup.ip'), { placeholder: '192.168.0.10' })}
                    {number('rack', 'Rack', 0)}
                    {number('slot', 'Slot', 1)}
                    {note(t('setup.s7_hint'))}
                </FieldGrid>
            );
        case 'MODBUS_TCP':
            return (
                <FieldGrid>
                    {f.text('ip_address', t('setup.ip'), { placeholder: '192.168.0.10' })}
                    {number('port', t('setup.port'), 502)}
                    {number('slave_id', 'Slave ID', 1)}
                    {note(t('plantWizard.modbus_more'))}
                </FieldGrid>
            );
        case 'OPC_UA':
            return <FieldGrid>{f.text('endpoint', t('setup.endpoint'), { placeholder: 'opc.tcp://192.168.1.10:4840', hint: t('plantWizard.opcua_hint'), size: 'wide' })}</FieldGrid>;
        case 'MQTT':
            return (
                <FieldGrid>
                    {f.text('broker_host', t('plantWizard.broker_host'), { placeholder: 'mqtt.example.com', optional: true })}
                    {number('broker_port', t('setup.port'), 1883)}
                    {note(t('plantWizard.broker_hint'))}
                </FieldGrid>
            );
        case 'LORAWAN':
            return (
                <>
                    <Field label={t('gatewaysPage.lora_server')}>
                        <Segmented value={String(value.server_type ?? 'ttn_v3')} onValueChange={(v) => f.set('server_type', v)} label={t('gatewaysPage.lora_server')}
                            className="w-full sm:w-fit [&>button]:flex-auto" options={[
                                { value: 'ttn_v3', label: 'The Things Network v3' }, { value: 'chirpstack', label: 'ChirpStack v4' },
                            ]} />
                    </Field>
                    <FieldGrid>
                        {f.text('server_host', t('gatewaysPage.lora_host'), { placeholder: 'eu1.cloud.thethings.network' })}
                        {number('server_port', t('setup.port'), 1883)}
                        <div className="hidden sm:block" />
                        {f.text('application_id', 'Application ID', { placeholder: 'my-app', size: 'wide' })}
                        {note(t('plantWizard.lora_more'))}
                    </FieldGrid>
                </>
            );
        case 'BACNET_IP': return <BacnetConfigSection value={value} onChange={onChange} />;
        case 'KNX_IP': return <KnxConfigSection value={value} onChange={onChange} />;
        case 'MBUS': return <MbusConfigSection value={value} onChange={onChange} />;
        case 'SNMP': return <SnmpConfigSection value={value} onChange={onChange} />;
        case 'ETHERNET_IP': return <EnipConfigSection value={value} onChange={onChange} />;
        case 'WMBUS': return <WmbusConfigSection value={value} onChange={onChange} />;
        case 'IEC_104': case 'DNP3': return <TelecontrolConfigSection key={driver} driver={driver} value={value} onChange={onChange} />;
        default: return null;
    }
}
