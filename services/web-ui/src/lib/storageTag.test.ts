import { describe, expect, it } from 'vitest';
import { NEW_TAG_STORAGE, storageOfTag, storageReady, tagFields } from './storageSettings';

describe('the storage settings in the fields of a tag', () => {
    it('come back as they went', () => {
        const v = { historize: true, mode: 'interval', deadband: 0.5, min_interval_ms: 5000, max_interval_s: 0, trend_line: 'step' } as const;
        expect(storageOfTag(tagFields(v))).toEqual(v);
        // null is a setting (as the installation), not a missing one.
        expect(tagFields(NEW_TAG_STORAGE).historize_max_interval_s).toBeNull();
    });
    it('of a tag that has none are those of the server', () => {
        expect(storageOfTag({})).toEqual({ ...NEW_TAG_STORAGE, historize: false });
    });
    it('can be saved when they are right, or when nothing is stored', () => {
        expect(storageReady({ historize: true, historize_mode: 'interval', historize_min_interval_ms: 0 })).toBe(false);
        expect(storageReady({ historize: false, historize_mode: 'interval', historize_min_interval_ms: 0 })).toBe(true);
        expect(storageReady({ historize: true, historize_deadband: NaN })).toBe(false);
    });
});
