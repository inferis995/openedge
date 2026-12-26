import { useTranslation } from 'react-i18next';
import { InfoTip } from '@/components/verticals/kit';
import { driverLabel } from '@/lib/gatewayDrivers';
import { cn } from '@/lib/utils';

/** What to know of a protocol beyond its fields: how it is read, and how the code of its tags is written. */
const NOTES: Partial<Record<string, { keys: string[]; codes: string[] }>> = {
    S7: { keys: ['gatewaysPage.note_s7'], codes: ['DB1.DBD0', 'DB1.DBX4.0', 'M10.0'] },
    MODBUS_TCP: { keys: ['gatewaysPage.note_modbus'], codes: ['40001', '30001'] },
    OPC_UA: { keys: ['gatewaysPage.note_opcua'], codes: ['ns=2;s=Temperature'] },
    ETHERNET_IP: { keys: ['enip.config.hint_path', 'enip.config.hint_upload'], codes: ['Motor_Speed', 'Program:Main.Recipe.Steps[3].Temp', 'Status.5', '@1/1/7'] },
    BACNET_IP: { keys: ['bacnet.config.hint_network', 'bacnet.config.hint_commands', 'bacnet.config.hint_code'], codes: ['1001/AI:3', '1001/BV:7'] },
    KNX_IP: { keys: ['knx.config.hint_bus', 'knx.config.hint_ets', 'knx.config.hint_code'], codes: ['1/1/1:9.001', '1/2/1:1.001>1/2/0'] },
    MBUS: { keys: ['mbus.config.hint_bus', 'mbus.config.hint_scan', 'mbus.config.hint_code'], codes: ['5/0C13', '12345678/0C13'] },
    WMBUS: { keys: ['wmbus.config.hint_stick', 'wmbus.config.hint_keys', 'wmbus.config.mode_hint', 'wmbus.config.hint_code'], codes: ['12345678/0C13'] },
    SNMP: { keys: ['snmp.config.hint_agent', 'snmp.config.hint_walk', 'snmp.config.hint_code'], codes: ['1.3.6.1.2.1.33.1.2.4.0', '1.3.6.1.2.1.33.1.2.5.0*0.1'] },
    IEC_104: { keys: ['telecontrol.config.hint_interrogate', 'telecontrol.config.hint_code_iec'], codes: ['1/1001:sp'] },
    DNP3: { keys: ['telecontrol.config.hint_interrogate', 'telecontrol.config.hint_code_dnp3'], codes: ['30/5'] },
    MQTT: { keys: ['gatewaysPage.note_mqtt_json', 'gatewaysPage.note_mqtt'], codes: ['plant/oven/T1'] },
    REDIS: { keys: ['gatewaysPage.note_redis'], codes: ['line1:oven:temp', 'line1:oven#temp'] },
    LORAWAN: { keys: ['gatewaysPage.note_lora_fields', 'gatewaysPage.note_lora'], codes: ['sensor-01/temperature', '*/@rssi'] },
};

/** The protocol chosen, in one line, with the rest behind the "i". */
export function DriverIntro({ driver, picked = false }: {
    driver: string;
    /** Under the picker: on a phone its field already says the name. */
    picked?: boolean;
}) {
    const { t, i18n } = useTranslation();
    const notes = NOTES[driver];
    const name = driverLabel(driver);
    return (
        <div>
            <h3 className={cn('text-base font-semibold', picked && 'max-md:sr-only')}>{name}</h3>
            <p className="text-sm text-muted-foreground">
                {i18n.exists(`driverCatalog.desc.${driver}`) && t(`driverCatalog.desc.${driver}`)}
                {notes && (
                    <InfoTip label={t('gatewaysPage.driver_notes', { driver: name })} className="-my-1 ml-1 align-middle">
                        <span className="block space-y-2">
                            {notes.keys.map((k) => <span key={k} className="block">{t(k)}</span>)}
                            {notes.codes.map((c) => <code key={c} className="mt-0.5! block break-all font-mono text-xs">{c}</code>)}
                        </span>
                    </InfoTip>
                )}
            </p>
        </div>
    );
}
