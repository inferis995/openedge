import { LoRaWANDevicesPanel } from '@/components/lorawan/LoRaWANDevicesPanel';
import { BacnetDiscoveryPanel } from '@/components/bacnet/BacnetDiscoveryPanel';
import { KnxPanel } from '@/components/knx/KnxPanel';
import { MbusPanel } from '@/components/mbus/MbusPanel';
import { SnmpPanel } from '@/components/snmp/SnmpPanel';
import { EnipPanel } from '@/components/enip/EnipPanel';
import { TelecontrolPanel } from '@/components/telecontrol/TelecontrolPanel';
import { SunSpecPanel } from '@/components/sunspec/SunSpecPanel';
import { WmbusPanel } from '@/components/wmbus/WmbusPanel';
import type { DiscoveryKind } from '@/lib/gatewayDrivers';

export interface DiscoveryTarget {
    kind: Exclude<DiscoveryKind, 'opcua'>;
    id: number;
    name: string;
}

/**
 * The scan panel of a gateway — BACnet devices, KNX group addresses, M-Bus
 * meters, SNMP agents… — one component for the gateways page and the
 * new-plant wizard, which open the same panels.
 */
export function GatewayDiscoveryDialog({ target, onClose }: { target: DiscoveryTarget | null; onClose: () => void }) {
    if (!target) return null;
    const p = { gatewayId: target.id, gatewayName: target.name, open: true, onClose };
    switch (target.kind) {
        case 'bacnet': return <BacnetDiscoveryPanel {...p} />;
        case 'knx': return <KnxPanel {...p} />;
        case 'mbus': return <MbusPanel {...p} />;
        case 'snmp': return <SnmpPanel {...p} />;
        case 'enip': return <EnipPanel {...p} />;
        case 'wmbus': return <WmbusPanel {...p} />;
        case 'telecontrol': return <TelecontrolPanel {...p} />;
        case 'sunspec': return <SunSpecPanel {...p} />;
        case 'lorawan': return <LoRaWANDevicesPanel {...p} />;
        default: return null;
    }
}
