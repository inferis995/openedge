import { describe, expect, it } from 'vitest';
import { duplicates, pointProblem, type ExposedPoint } from './protocolServers';

const point = (over: Partial<ExposedPoint>): ExposedPoint => ({
    tag_id: 1, bacnet_enabled: true, bacnet_type: 'AI', bacnet_instance: 1, bacnet_name: 'a',
    opcua_enabled: true, opcua_path: 'site/a', writable: false, units: '', cov_increment: 0, description: '',
    ...over,
});

describe('protocol server points', () => {
    it('refuses a writable input and an empty path segment', () => {
        expect(pointProblem(point({}))).toBeNull();
        expect(pointProblem(point({ writable: true }))).toBe('input_writable');
        expect(pointProblem(point({ writable: true, bacnet_type: 'AV' }))).toBeNull();
        expect(pointProblem(point({ opcua_path: 'site//a' }))).toBe('path');
        expect(pointProblem(point({ bacnet_name: ' ' }))).toBe('name');
    });

    it('finds the points that share an object, a name or a path', () => {
        const dup = duplicates([
            point({ tag_id: 1 }),
            point({ tag_id: 2, bacnet_instance: 2, bacnet_name: 'b', opcua_path: 'site/b' }),
            point({ tag_id: 3, bacnet_instance: 3, bacnet_name: 'b', opcua_path: 'site/c' }),
        ]);
        expect([...dup].sort()).toEqual([2, 3]);
    });
});
