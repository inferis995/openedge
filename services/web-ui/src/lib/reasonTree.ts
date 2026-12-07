// Moving a stop reason in its tree (drag and drop, or the arrow buttons):
// which reasons change parent or order. The server keeps the tree as
// parent_id and sort_order (internal/mes/store_downtime.go).
import type { Reason } from '@/api/mes';

export type DropPosition = 'before' | 'after' | 'inside';

const parentOf = (r: Reason) => (r.parent_id && r.parent_id > 0 ? r.parent_id : undefined);

/** Siblings in the order the tree shows them (sort order, then code). */
export function siblings(reasons: Reason[], parent: number | undefined): Reason[] {
    return reasons
        .filter((r) => parentOf(r) === parent)
        .sort((a, b) => a.sort_order - b.sort_order || a.code.localeCompare(b.code));
}

/** Whether `id` is `ancestor` or below it. */
export function isWithin(reasons: Reason[], id: number, ancestor: number): boolean {
    const byId = new Map(reasons.map((r) => [r.id, r]));
    let cur: number | undefined = id;
    for (let i = 0; cur !== undefined && i < 50; i++) {
        if (cur === ancestor) return true;
        cur = parentOf(byId.get(cur) ?? ({} as Reason));
    }
    return false;
}

/** How deep a reason is (a root is 0). */
export function depthOf(reasons: Reason[], id: number): number {
    const byId = new Map(reasons.map((r) => [r.id, r]));
    let d = 0;
    let cur = parentOf(byId.get(id) ?? ({} as Reason));
    while (cur !== undefined && d < 50) {
        d++;
        cur = parentOf(byId.get(cur) ?? ({} as Reason));
    }
    return d;
}

/**
 * The reasons that change when `dragId` is dropped before, after or inside
 * `targetId`: the moved one with its new parent, and its new siblings
 * renumbered 10, 20, 30… Nothing when the move would put a reason inside
 * itself or one of its children.
 */
export function moveReason(reasons: Reason[], dragId: number, targetId: number, position: DropPosition): Reason[] {
    if (dragId === targetId) return [];
    const dragged = reasons.find((r) => r.id === dragId);
    const target = reasons.find((r) => r.id === targetId);
    if (!dragged || !target) return [];
    const parent = position === 'inside' ? target.id : parentOf(target);
    if (parent !== undefined && isWithin(reasons, parent, dragId)) return [];
    const list = siblings(reasons, parent).filter((r) => r.id !== dragId);
    let at = list.length;
    if (position !== 'inside') {
        const i = list.findIndex((r) => r.id === targetId);
        at = position === 'before' ? i : i + 1;
    }
    list.splice(at, 0, dragged);
    const changed: Reason[] = [];
    list.forEach((r, i) => {
        const sort = (i + 1) * 10;
        const newParent = r.id === dragId ? parent : parentOf(r);
        if (r.sort_order !== sort || parentOf(r) !== newParent) {
            changed.push({ ...r, parent_id: newParent, sort_order: sort });
        }
    });
    return changed;
}

/** One step with the keyboard or the arrow buttons: up, down, out of the parent, into the sibling above. */
export function nudgeReason(reasons: Reason[], id: number, dir: 'up' | 'down' | 'outdent' | 'indent'): Reason[] {
    const r = reasons.find((x) => x.id === id);
    if (!r) return [];
    const sibs = siblings(reasons, parentOf(r));
    const i = sibs.findIndex((x) => x.id === id);
    switch (dir) {
        case 'up': return i > 0 ? moveReason(reasons, id, sibs[i - 1].id, 'before') : [];
        case 'down': return i < sibs.length - 1 ? moveReason(reasons, id, sibs[i + 1].id, 'after') : [];
        case 'indent': return i > 0 ? moveReason(reasons, id, sibs[i - 1].id, 'inside') : [];
        case 'outdent': {
            const p = parentOf(r);
            return p !== undefined ? moveReason(reasons, id, p, 'after') : [];
        }
    }
}

/** The reasons with the changes applied (what the tree shows while saving). */
export function applyChanges(reasons: Reason[], changes: Reason[]): Reason[] {
    const byId = new Map(changes.map((c) => [c.id, c]));
    return reasons.map((r) => byId.get(r.id) ?? r);
}
