import i18n from '@/i18n';
import type { I3XEquipment } from '@/api/i3x';
import { fmtWhen } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';
import { typedNumber } from '@/lib/typedNumber';

export const BASE = '/api/i3x/v1';

/** OPC UA quality: 192 and above good, 64 to 191 uncertain, below bad. */
export const quality = (q: number): { tone: StatusTone; key: string } =>
    q >= 192 ? { tone: 'good', key: 'i3xPage.quality_good' }
        : q >= 64 ? { tone: 'warning', key: 'i3xPage.quality_uncertain' }
            : { tone: 'critical', key: 'i3xPage.quality_bad' };

export function formatValue(v: unknown): string {
    if (v === null || v === undefined) return '–';
    if (typeof v === 'number') return v.toLocaleString(i18n.language, { maximumFractionDigits: 4 });
    return String(v);
}

/**
 * What is written for what was typed; undefined when it does not fit the type.
 * Nothing typed is no number: it must not reach the plant as a zero.
 */
export function valueToWrite(text: string, dataType: string, lang: string): string | number | boolean | undefined {
    if (dataType === 'Float' || dataType === 'Int32') return typedNumber(text, lang) ?? undefined;
    if (dataType === 'Boolean') {
        const word = text.trim().toLowerCase();
        return ['true', '1'].includes(word) ? true : ['false', '0'].includes(word) ? false : undefined;
    }
    return text;
}

/** Today's readings to the second, older ones with their day. */
export function formatAt(iso?: string): string {
    if (!iso) return '–';
    const d = new Date(iso);
    return d.toDateString() === new Date().toDateString() ? d.toLocaleTimeString(i18n.language) : fmtWhen(iso);
}

export type TreeNode = I3XEquipment & { children: TreeNode[] };

export function buildTree(items: I3XEquipment[]): TreeNode[] {
    const map = new Map<string, TreeNode>();
    for (const item of items) map.set(item.id, { ...item, children: [] });
    const roots: TreeNode[] = [];
    for (const node of map.values()) {
        const parent = node.parentId ? map.get(node.parentId) : undefined;
        if (parent) parent.children.push(node); else roots.push(node);
    }
    return roots;
}
