import api from './client';

export interface TagAlarmRule {
    id?: number;
    tag_id: number;
    alarm_type: string;
    threshold: number | null;
    deadband: number;
    delay_seconds: number;
    severity: string;
    message: string;
    enabled: boolean;
    // Rationalization (ISA-18.2's master alarm database, docs/modules/ALARMS.md).
    priority?: number | null;
    cause?: string;
    consequence?: string;
    corrective_action?: string;
    response_time_s?: number | null;
    ack_comment_required?: boolean;
    escalation_policy_id?: number | null;
    suppress_when_not_running?: boolean;
    suppress_rule_id?: number | null;
}

export interface AlarmEvent {
    id: number;
    tag_id: number;
    definition_id: number | null;
    status: string;
    alarm_type: string;
    severity: string;
    message: string;
    value_at_trigger: number | null;
    trigger_time: string;
    clear_time: string | null;
    bg_ack_user: string | null;
    ack_time: string | null;
    /** The tag's alias, else its address: the active-alarm list always carries it. */
    tag_name?: string;
}

/** One event with where it comes from (GET /alarms/:id). */
export interface AlarmDetail extends AlarmEvent {
    ack_comment: string;
    tag_name: string;
    tag_code: string;
    unit: string;
    gateway_id: number;
    gateway_name: string;
    area_name: string;
    site_name: string;
    org_id: number;
    // The alarm workflow (docs/modules/ALARMS.md), when the server has it.
    state?: string;
    priority?: number;
    comment_required?: boolean;
}

export const alarmsApi = {
    getActiveAlarms: async (): Promise<AlarmEvent[]> => {
        const response = await api.get('/alarms/active');
        return response.data ?? [];
    },

    // Fetch alarm counts for all tags in a gateway
    getGatewayAlarmCounts: async (gatewayId: number): Promise<Record<number, number>> => {
        const response = await api.get(`/gateways/${gatewayId}/alarms/count`);
        return response.data;
    },

    // Fetch alarm counts for all gateways in the organization
    getAllAlarmCounts: async (): Promise<Record<number, number>> => {
        const response = await api.get(`/alarms/count/all`);
        return response.data;
    },

    getAlarmHistory: async (limit: number = 100): Promise<AlarmEvent[]> => {
        const response = await api.get(`/alarms/history?limit=${limit}`);
        return response.data ?? [];
    },

    /** Events of these tags that overlap [start, end] (raised before its end, cleared after its start or not at all). */
    getAlarmWindow: async (tagIds: number[], start: Date, end: Date): Promise<AlarmEvent[]> => {
        const response = await api.get('/alarms/history', {
            params: { tag_ids: tagIds.join(','), start: start.toISOString(), end: end.toISOString(), limit: 500 },
        });
        return response.data;
    },

    getTagAlarms: async (tagId: number): Promise<TagAlarmRule[]> => {
        const response = await api.get(`/tags/${tagId}/alarms`);
        return (response.data || []) as TagAlarmRule[];
    },

    getAlarm: async (id: number): Promise<AlarmDetail> => {
        const response = await api.get<AlarmDetail>(`/alarms/${id}`);
        return response.data;
    },

    /** Acknowledges; the comment (what was found or done) is optional. */
    acknowledgeAlarm: async (id: number, comment?: string): Promise<void> => {
        const response = await api.post(`/alarms/${id}/ack`, comment ? { comment } : undefined);
        return response.data;
    },

    deleteAlarmHistory: async (id: number): Promise<void> => {
        await api.delete(`/alarms/history/${id}`);
    },

    deleteAllAlarmHistory: async (): Promise<void> => {
        await api.delete(`/alarms/history/all`);
    }
};
