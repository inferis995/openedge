import api from './client';

export interface FavoriteTag {
    id: number;
    name: string;
    code: string;
    unit: string;
    data_type: string;
    decimals: number;
    gateway_id: number;
    gateway_name: string;
    /** The measure under uns/{org}/ (site/area/line/machine/measure). */
    path?: string;
}

export interface FavoriteMachine {
    /** site/area/line/machine under uns/{org}/. */
    path: string;
    name: string;
    type: string;
    asset_id?: number;
    measures: number;
}

export interface Favorite {
    id: number;
    kind: 'tag' | 'machine';
    position: number;
    tag?: FavoriteTag;
    machine?: FavoriteMachine;
    /** The machine is no longer in the namespace. */
    missing?: boolean;
}

export const favoritesApi = {
    list: async (): Promise<Favorite[]> => (await api.get<Favorite[]>('/favorites')).data ?? [],
    addTag: async (tagId: number): Promise<{ id: number }> =>
        (await api.post('/favorites', { kind: 'tag', tag_id: tagId })).data,
    addMachine: async (path: string): Promise<{ id: number }> =>
        (await api.post('/favorites', { kind: 'machine', path })).data,
    remove: async (id: number): Promise<void> => {
        await api.delete(`/favorites/${id}`);
    },
    reorder: async (ids: number[]): Promise<void> => {
        await api.put('/favorites/order', { ids });
    },
};
