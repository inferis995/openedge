import api from './client';

/** A label in the two languages the product ships. */
export interface ModuleName {
    it: string;
    en: string;
}

export interface ModulePack {
    key: string;
    name: ModuleName;
    description: ModuleName;
    /** The core pack: always on, never switched. */
    core: boolean;
}

/** One entry of the server's module catalog (internal/modules). */
export interface CatalogModule {
    key: string;
    name: ModuleName;
    description: ModuleName;
    pack: string;
    core: boolean;
    /** Modules this one cannot work without. */
    requires: string[];
    /** Web UI pages the module owns, with their detail pages. */
    nav_paths: string[];
    api_prefixes: string[];
}

export interface ModuleCatalog {
    packs: ModulePack[];
    modules: CatalogModule[];
}

/** An organization's module, with its effective state. */
export interface OrgModuleState {
    key: string;
    pack: string;
    core: boolean;
    enabled: boolean;
}

/** A change: module keys to switch on (with what they require) or off (with what requires them). */
export interface ModuleChange {
    enable?: string[];
    disable?: string[];
}

export const modulesApi = {
    catalog: () => api.get<ModuleCatalog>('/modules/catalog').then((r) => r.data),
    forOrg: (orgId: number) =>
        api.get<{ modules: OrgModuleState[] }>(`/organizations/${orgId}/modules`).then((r) => r.data.modules ?? []),
    change: (orgId: number, change: ModuleChange) =>
        api.put<{ modules: OrgModuleState[] }>(`/organizations/${orgId}/modules`, change).then((r) => r.data.modules ?? []),
};
