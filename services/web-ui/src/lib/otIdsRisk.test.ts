import { describe, expect, it } from 'vitest';
import { bandOf, detectionParams, hoursText, level4, preview, protocolLabel, sameImpacts } from './otIdsRisk';
import type { Detection } from '@/api/otIdsRisk';

describe('otIdsRisk', () => {
    it('writes hour ranges', () => {
        expect(hoursText([22, 3, 4, 5, 9])).toBe('3–5, 9, 22');
        expect(hoursText([])).toBe('');
    });

    it('maps custom bands to the four levels by position', () => {
        const three = { bands: [{ key: 'verde', max: 6, name: { it: '', en: '' } }, { key: 'giallo', max: 14, name: { it: '', en: '' } }, { key: 'rosso', max: 25, name: { it: '', en: '' } }] };
        expect(level4(three, 3)).toBe('low');
        expect(level4(three, 10)).toBe('high');
        expect(level4(three, 25)).toBe('critical');
        expect(level4({ bands: [{ key: 'medium', max: 25, name: { it: '', en: '' } }] }, 9)).toBe('medium');
    });

    it('finds the band of a score, the last one above the scale', () => {
        const two = { bands: [{ key: 'low', max: 6, name: { it: '', en: '' } }, { key: 'high', max: 20, name: { it: '', en: '' } }] };
        expect(bandOf(two, 6)?.key).toBe('low');
        expect(bandOf(two, 7)?.key).toBe('high');
        expect(bandOf(two, 25)?.key).toBe('high');
        expect(bandOf({ bands: [] }, 3)).toBeUndefined();
    });

    it('writes a protocol by its usual name', () => {
        expect(protocolLabel('s7comm')).toBe('S7');
        expect(protocolLabel('modbus')).toBe('Modbus/TCP');
        expect(protocolLabel('smb')).toBe('SMB');
        expect(protocolLabel('unknown')).toBe('');
        expect(protocolLabel('')).toBe('');
    });

    it('previews the residual like the server', () => {
        const p = preview(4, { production: 5, safety: 2 }, [
            { kind: 'manual', label: 'MFA', reduces: 'likelihood', levels: 1 },
            { kind: 'manual', label: 'Backup', reduces: 'impact', levels: 2 },
            { kind: 'ids', label: 'IDS', reduces: 'likelihood', levels: 1, effective: false, credit: 0 },
        ], 6);
        expect(p).toEqual({ impact: 5, inherent: 20, residualLikelihood: 3, residualImpact: 3, residual: 9, tolerable: false });
        expect(preview(1, { safety: 1 }, [{ kind: 'manual', label: 'x', reduces: 'likelihood', levels: 2 }], 6).residual).toBe(1);
    });

    it('compares impacts whatever the order of the keys', () => {
        expect(sameImpacts({ safety: 2, production: 4 }, { production: 4, safety: 2 })).toBe(true);
        expect(sameImpacts({ safety: 2 }, { safety: 3 })).toBe(false);
        expect(sameImpacts({ safety: 2 }, { safety: 2, production: 4 })).toBe(false);
        expect(sameImpacts({ safety: 2 }, { production: 2 })).toBe(false);
    });

    it('names a detection with its assets', () => {
        const d = { src_ip: '10.0.0.40', src_asset_name: 'EWS', dst_ip: '10.0.0.10', dst_asset_name: '', protocol: 's7comm', port: 102, transport: 'tcp',
            code: 'job:0x29', sensor_name: 'S1', evidence: { function: 'PLC Stop' } } as unknown as Detection;
        const p = detectionParams(d);
        expect(p.src).toBe('EWS (10.0.0.40)');
        expect(p.dst).toBe('10.0.0.10');
        expect(p.fn).toBe('PLC Stop');
    });
});
