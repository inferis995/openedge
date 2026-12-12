// Helpers of the shift logbook page (docs/modules/SHIFT_LOG.md).
import { LINK_TYPES, type EntryLink, type LinkType, type LogEntry } from '@/api/shiftlog';

/** Reads links written as "tag:12 alarm:345" (commas or spaces); null when one is not valid. */
export function parseLinks(text: string): EntryLink[] | null {
    const out: EntryLink[] = [];
    for (const part of text.split(/[\s,;]+/).filter(Boolean)) {
        const [type, id] = part.split(':');
        const n = Number(id);
        if (!LINK_TYPES.includes(type as LinkType) || !Number.isInteger(n) || n <= 0) return null;
        out.push({ type: type as LinkType, id: n });
    }
    return out;
}

/** The open items of a handover written one per line. */
export function parseItems(text: string): string[] {
    return text.split('\n').map((s) => s.trim()).filter(Boolean);
}

export interface ShiftGroup {
    key: string;
    shift: string;
    start?: string;
    entries: LogEntry[];
}

/** Groups entries (in the order given) by the shift they were written in. */
export function groupByShift(entries: LogEntry[]): ShiftGroup[] {
    const groups: ShiftGroup[] = [];
    for (const e of entries) {
        const key = e.shift_start ? `${e.shift_id ?? ''}@${e.shift_start}` : `day@${e.occurred_at.slice(0, 10)}`;
        const last = groups[groups.length - 1];
        if (last && last.key === key) last.entries.push(e);
        else groups.push({ key, shift: e.shift_name, start: e.shift_start ?? e.occurred_at.slice(0, 10), entries: [e] });
    }
    return groups;
}
