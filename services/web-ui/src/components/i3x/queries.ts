import { i3xApi, type I3XAlarm } from '@/api/i3x';

export const equipmentQuery = { queryKey: ['i3x', 'equipment'], queryFn: i3xApi.listEquipment, refetchInterval: 30_000 };
export const alarmsQuery = { queryKey: ['i3x', 'alarms'], queryFn: i3xApi.listAlarms, refetchInterval: 30_000 };
export const historyQuery = { queryKey: ['i3x', 'alarm-history'], queryFn: () => i3xApi.listAlarmHistory(100), refetchInterval: 30_000 };

/** One row per property, type and severity, the latest event: the same condition can be open more than once. */
export function openAlarms(alarms: I3XAlarm[]): I3XAlarm[] {
    const rows = new Map<string, I3XAlarm>();
    for (const a of alarms) {
        const k = `${a.propertyId}|${a.alarmType}|${a.severity}`;
        if (a.status !== 'Cleared' && !rows.has(k)) rows.set(k, a);
    }
    return [...rows.values()];
}
