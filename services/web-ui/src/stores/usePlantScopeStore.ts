import { create } from 'zustand';

/** What the server answers when an account limited to some sites or areas
 *  asks for something beyond them (internal/plantscope). */
export interface PlantScopeRefusal {
    code: 'plant_scope';
    error: string;
    whole_organization?: boolean;
}

export const isPlantScopeRefusal = (data: unknown): data is PlantScopeRefusal =>
    !!data && typeof data === 'object' && (data as { code?: unknown }).code === 'plant_scope';

interface PlantScopeState {
    /** The page (its path) something was left out of. */
    page: string | null;
    leftOut: (page: string) => void;
}

/** Pages show what an account may see and stay silent about the rest: this
 *  is how the page's frame knows that there is a rest (PlantScopeNotice). */
export const usePlantScopeStore = create<PlantScopeState>((set, get) => ({
    page: null,
    leftOut: (page) => { if (get().page !== page) set({ page }); },
}));
