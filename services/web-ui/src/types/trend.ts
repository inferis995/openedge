import type { TagDataType } from './index';

/** Tags with where they are, as GET /tags/with-hierarchy and /tags/hierarchy give them. */
export interface TagWithHierarchy {
    id: number;
    gateway_id: number;
    code: string;
    alias?: string;
    data_type: TagDataType;
    historize: boolean;
    // Hierarchy info
    gateway_name?: string;
    driver_type?: string;
    area_id?: number;
    area_name?: string;
    site_id?: number;
    site_name?: string;
    org_id?: number;
    org_name?: string;
    // Scaling info
    scaling_enabled?: boolean;
    scaling_raw_min?: number;
    scaling_raw_max?: number;
    scaling_eu_min?: number;
    scaling_eu_max?: number;
    scaling_clamp?: boolean;
    eu_unit?: string;
    eu_decimals?: number;
    invert?: boolean;
    // Names of the tag's values (state texts), e.g. {"1": "Off", "2": "Comfort"}.
    value_labels?: Record<string, string>;
}

export interface TagHierarchyResponse {
    organizations: OrganizationHierarchy[];
}

export interface OrganizationHierarchy {
    id: number;
    name: string;
    sites: SiteHierarchy[];
}

export interface SiteHierarchy {
    id: number;
    name: string;
    areas: AreaHierarchy[];
}

export interface AreaHierarchy {
    id: number;
    name: string;
    gateways: GatewayHierarchy[];
}

export interface GatewayHierarchy {
    id: number;
    name: string;
    driver_type: string;
    tags: TagWithHierarchy[];
}
