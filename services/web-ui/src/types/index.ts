export interface Organization {
    id: number;
    name: string;
    created_at: string;
    theme_color?: string;
    /** Every user must use two-step verification. */
    mfa_required?: boolean;
    /** IANA time zone of the organization's days and shifts; empty: the server's. */
    timezone?: string;
}

export interface Site {
    id: number;
    org_id: number;
    name: string;
    created_at: string;
    /** IANA time zone of the site; empty: the organization's. */
    timezone?: string;
}

export interface Area {
    id: number;
    site_id: number;
    name: string;
    // Perimetro GeoJSON (geometry o Feature) disegnato sulla mappa. Assente =
    // area senza poligono.
    boundary?: Record<string, unknown> | null;
    created_at: string;
}

/** How many tags of a gateway are in each condition; `waiting` have not been read yet. */
export interface TagCounts {
    total: number;
    good: number;
    uncertain: number;
    bad: number;
    waiting: number;
    disabled: number;
    forced: number;
}

export interface Gateway {
    id: number;
    area_id: number;
    name: string;
    driver_type: 'S7' | 'MODBUS_TCP' | 'MQTT' | 'OPC_UA' | 'LORAWAN' | 'BACNET_IP' | 'KNX_IP' | 'MBUS' | 'SNMP' | 'ETHERNET_IP' | 'WMBUS' | 'IEC_104' | 'DNP3' | 'REDIS';
    connection_config: Record<string, unknown>; // the driver's own settings: lib/gatewayFields.ts
    scan_rate_ms: number;
    enabled: boolean;
    status?: string; // deprecated, use connection_status
    /** 'online' | 'error' (it runs and the device does not answer) | 'offline' | 'unknown' */
    connection_status?: string;
    /** When the driver last spoke, ms. */
    last_seen?: number;
    /** What the driver says of itself: 'starting', 'online', 'error', 'simulated', 'disabled'. Absent when it does not run. */
    state?: string;
    state_error?: string;
    state_since?: string;
    /** Which of a redundant pair is read: 'primary' or 'backup'. */
    device?: string;
    tag_counts?: TagCounts;
    created_at?: string;
    zero_based?: boolean;
    // Quale scatola interroga questo gateway, quando ce n'è più d'una.
    edge_agent_id?: number | null;
    // Posizione sulla mappa, gradi decimali. Assenti = gateway non piazzato.
    latitude?: number | null;
    longitude?: number | null;
}

/** The types a tag may have, by the names the server knows (models.DataTypeNames). */
export const TAG_DATA_TYPES = ['BOOL', 'INT', 'UINT', 'DINT', 'UDINT', 'LINT', 'ULINT', 'REAL', 'LREAL', 'STRING'] as const;
export type TagDataType = (typeof TAG_DATA_TYPES)[number];

export interface Tag {
    id: number;
    gateway_id: number;
    /** The address on the device. */
    code: string;
    alias: string;
    description: string;
    data_type: TagDataType;
    /** Modbus: '' takes the gateway's. */
    byte_order: '' | 'ABCD' | 'CDAB' | 'BADC' | 'DCBA';
    /** MQTT: the field of a JSON payload; null takes the whole payload. */
    json_path?: string | null;
    sort_order: number;

    enabled: boolean;
    /** null takes the gateway's. */
    scan_rate_ms: number | null;
    stale_after_s: number | null;
    publish_deadband: number;

    historize: boolean;
    historize_mode: 'change' | 'all' | 'interval';
    historize_deadband: number;
    historize_min_interval_ms: number;
    /** null takes the installation's, 0 never. */
    historize_max_interval_s: number | null;
    trend_line: 'auto' | 'linear' | 'step';

    scaling_enabled: boolean;
    scaling_mode: 'linear' | 'sqrt' | 'table';
    scaling_raw_min: number;
    scaling_raw_max: number;
    scaling_eu_min: number;
    scaling_eu_max: number;
    scaling_clamp: boolean;
    /** Percent of the range under which the value is the range's start. */
    scaling_cutoff: number;
    scaling_table?: [raw: number, eu: number][];
    raw_fault_low: number | null;
    raw_fault_high: number | null;
    filter_s: number;
    invert: boolean;

    eu_unit: string;
    eu_decimals: number;
    /** Names of the tag's values (state texts), e.g. {"1": "Off", "2": "Comfort"}. */
    value_labels?: Record<string, string>;

    write_access: 'none' | 'operate' | 'admin';
    write_min: number | null;
    write_max: number | null;

    /** A value put by hand in place of the device's; null when there is none. */
    forced_value: string | null;
    forced_until: string | null;
    forced_by: string;
    forced_reason: string;
    forced_at: string | null;

    rev: number;
    created_at: string;
}

// DTOs
export interface CreateOrganizationDto {
    name: string;
    theme_color?: string;
    /** IANA name; "" clears it. */
    timezone?: string;
}

export interface CreateSiteDto {
    org_id: number;
    name: string;
}

export interface CreateAreaDto {
    site_id: number;
    name: string;
    boundary?: Record<string, unknown> | null;
    org_id?: number; // Helper for passing context to API layer
}

export interface CreateGatewayDto extends Pick<Gateway, 'area_id' | 'name' | 'driver_type' | 'connection_config' | 'scan_rate_ms' | 'enabled'> {
    zero_based?: boolean; // For MODBUS_TCP: true = addresses start from 0, false = standard 1-based addressing
    /** The edge box that reads it; 0 is none. */
    edge_agent_id?: number;
    // Posizione sulla mappa, gradi decimali (opzionali, sempre in coppia); null la toglie
    latitude?: number | null;
    longitude?: number | null;
    org_id?: number; // Helper for passing context to API layer
}

/** What can be said of a tag when it is created or changed; the server refuses any other field. */
export type TagFields = Omit<Tag, 'id' | 'gateway_id' | 'forced_value' | 'forced_until' | 'forced_by' | 'forced_reason' | 'forced_at' | 'rev' | 'created_at'>;

export type CreateTagDto = Pick<Tag, 'gateway_id' | 'code' | 'alias' | 'data_type'> & Partial<TagFields>;

export interface OpcUaNode {
    node_id: string;
    name: string;
    display_name: string;
    node_class: string; // "Object" | "Variable" | "Method"
    data_type: string;  // "Int32", "Float", "Boolean", "Double", "String"
    children_count: number;
}

export interface HistoryDataPoint {
    timestamp: number;
    value: number;
    quality: number;
}

export interface HistoryQueryParams {
    tag_id: number;
    start: string;
    end: string;
    agg?: 'mean' | 'max' | 'min' | 'sum' | 'first' | 'last' | 'count' | 'median' | 'stddev';
    interval?: string;
}

export type WriteValue = number | string | boolean | null;

/** What became of a write: confirmed is a value the device gave back, or the protocol's own yes. */
export interface WriteTagResult {
    confirmed: boolean;
    /** not_confirmed when the device was not heard in time. */
    code?: string;
    message?: string;
    /** What the device holds now, in the tag's unit. */
    read_back?: WriteValue;
    took_ms?: number;
}
