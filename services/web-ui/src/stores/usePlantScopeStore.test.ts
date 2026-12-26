import { describe, expect, it } from 'vitest';
import { isPlantScopeRefusal, usePlantScopeStore } from './usePlantScopeStore';

describe('the limits of an account', () => {
    it('tells a refusal of the limits from any other', () => {
        expect(isPlantScopeRefusal({ code: 'plant_scope', error: 'x' })).toBe(true);
        expect(isPlantScopeRefusal({ code: 'password_change_required' })).toBe(false);
        expect(isPlantScopeRefusal({ error: 'Forbidden' })).toBe(false);
        expect(isPlantScopeRefusal(undefined)).toBe(false);
        expect(isPlantScopeRefusal('plant_scope')).toBe(false);
    });

    it('remembers the page something was left out of, one at a time', () => {
        usePlantScopeStore.getState().leftOut('/energy');
        expect(usePlantScopeStore.getState().page).toBe('/energy');
        usePlantScopeStore.getState().leftOut('/rules');
        expect(usePlantScopeStore.getState().page).toBe('/rules');
    });
});
