// Pieces of the IDS and risk pages that are plain logic (docs/modules/OT_IDS.md,
// docs/modules/OT_RISK.md): tones, the detection's sentence, hour ranges, the risk
// matrix's colours, the computation shown while a person edits a risk.
import type { StatusTone } from '@/lib/status';
import type { Band, Countermeasure, Detection, Scales } from '@/api/otIdsRisk';

export const DETECTION_KINDS = ['new_device', 'new_pair', 'new_protocol', 'dangerous_op', 'off_hours', 'cross_zone', 'scan', 'ip_conflict', 'sensor_offline'] as const;
export const BASELINE_KINDS = ['pair', 'protocol', 'op', 'device', 'scanner', 'ip_conflict', 'cross_zone'] as const;

export function healthTone(h: string): StatusTone {
    switch (h) {
        case 'online': return 'good';
        case 'stale': return 'warning';
        case 'offline': return 'critical';
    }
    return 'neutral';
}

/** The four shipped levels a band maps to, by its position among the organization's bands. */
export function level4(scales: Pick<Scales, 'bands'>, score: number): 'low' | 'medium' | 'high' | 'critical' {
    const bands = scales.bands;
    const n = bands.length;
    for (let i = 0; i < n; i++) {
        if (score <= bands[i].max) {
            const k = bands[i].key;
            if (k === 'low' || k === 'medium' || k === 'high' || k === 'critical') return k;
            const idx = n > 1 ? Math.floor((i * 3 + Math.floor((n - 1) / 2)) / (n - 1)) : 0;
            return (['low', 'medium', 'high', 'critical'] as const)[idx];
        }
    }
    return 'critical';
}

/** The organization's own band a score falls in: its name is what people read. */
export function bandOf(scales: Pick<Scales, 'bands'>, score: number): Band | undefined {
    return scales.bands.find((b) => score <= b.max) ?? scales.bands[scales.bands.length - 1];
}

/** The matrix: one hue, darker as the risk grows. Red and amber stay for what needs a person. */
export const HEAT_CLASS: Record<'low' | 'medium' | 'high' | 'critical', string> = {
    low: 'bg-chart-1/10 text-foreground',
    medium: 'bg-chart-1/25 text-foreground',
    high: 'bg-chart-1/50 text-foreground',
    critical: 'bg-chart-1 text-background',
};

/** "3–5, 22" for the hours 3, 4, 5 and 22. */
export function hoursText(hours: number[]): string {
    const hs = [...new Set(hours)].sort((a, b) => a - b);
    const out: string[] = [];
    for (let i = 0; i < hs.length; i++) {
        let j = i;
        while (j + 1 < hs.length && hs[j + 1] === hs[j] + 1) j++;
        out.push(j > i ? `${hs[i]}–${hs[j]}` : `${hs[i]}`);
        i = j;
    }
    return out.join(', ');
}

/** "PLC cella 1 (10.0.0.10)" or the address alone. */
export function hostLabel(ip: string, name: string): string {
    if (!ip) return name || '–';
    return name && name !== ip ? `${name} (${ip})` : ip;
}

const PROTOCOLS: Record<string, string> = {
    s7comm: 'S7', 's7comm-plus': 'S7comm-plus', modbus: 'Modbus/TCP', enip: 'EtherNet/IP', bacnet: 'BACnet/IP', dnp3: 'DNP3', iec104: 'IEC 104', opcua: 'OPC UA',
};

/** A protocol as people write it: "S7", "Modbus/TCP", "HTTPS". */
export function protocolLabel(p: string): string {
    if (!p || p === 'unknown') return '';
    return PROTOCOLS[p.toLowerCase()] ?? (p.length <= 5 ? p.toUpperCase() : p);
}

/** The parameters of a detection's sentence (i18n otids.det.<kind>). */
export function detectionParams(d: Detection): Record<string, string | number> {
    const ev = d.evidence ?? {};
    return {
        src: hostLabel(d.src_ip, d.src_asset_name), dst: hostLabel(d.dst_ip, d.dst_asset_name), protocol: protocolLabel(d.protocol) || '–',
        port: d.port, transport: d.transport, fn: String(ev.function ?? d.code ?? ''), code: d.code,
        hour: Number(ev.hour ?? 0), macs: Array.isArray(ev.macs) ? (ev.macs as string[]).join(', ') : '',
        targets: Number(ev.unanswered ?? 0), hosts: Number(ev.new_hosts_on_port ?? 0), sensor: d.sensor_name,
        hostname: String(ev.hostname ?? ''), mac: String(ev.mac ?? ''),
    };
}

/** The same impacts, whatever the order they were chosen in. */
export function sameImpacts(a: Record<string, number>, b: Record<string, number>): boolean {
    const keys = Object.keys(a);
    return keys.length === Object.keys(b).length && keys.every((k) => a[k] === b[k]);
}

/** What the residual would be with these countermeasures, as the server computes it (for the editor's preview). */
export function preview(likelihood: number, impacts: Record<string, number>, cms: Countermeasure[], tolerable: number) {
    const impact = Math.max(1, ...Object.values(impacts).filter((v) => v > 0));
    let dl = 0;
    let di = 0;
    for (const c of cms) {
        const credit = c.credit ?? (c.kind === 'manual' ? c.levels : 0);
        if (!(c.effective ?? c.kind === 'manual') || credit <= 0) continue;
        if (c.reduces === 'impact') di += credit; else dl += credit;
    }
    const clamp = (v: number) => Math.min(5, Math.max(1, v));
    const l = clamp(likelihood);
    const rl = clamp(l - dl);
    const ri = clamp(impact - di);
    return { impact, inherent: l * impact, residualLikelihood: rl, residualImpact: ri, residual: rl * ri, tolerable: rl * ri <= tolerable };
}
