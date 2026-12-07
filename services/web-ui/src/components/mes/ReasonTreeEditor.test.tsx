import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render } from '@testing-library/react';
import '@/i18n';
import i18n from '@/i18n';
import type { Reason } from '@/api/mes';
import ReasonTreeEditor from './ReasonTreeEditor';
import { applyChanges, moveReason, nudgeReason, siblings } from '@/lib/reasonTree';
import { flattenTree, reasonTree } from '@/lib/mes';

const r = (id: number, code: string, parent?: number, sort = 0): Reason => ({
    id, code, name: code, parent_id: parent, category: 'unplanned', oee_loss: 'breakdown', color: '', sort_order: sort, active: true,
});
// BRK (Guasti) > MEC, ELE; MAT; SET
const tree = [r(1, 'BRK', undefined, 10), r(2, 'BRK.MEC', 1, 10), r(3, 'BRK.ELE', 1, 20), r(4, 'MAT', undefined, 20), r(5, 'SET', undefined, 30)];
const shape = (list: Reason[]) => flattenTree(reasonTree(list)).map((n) => `${n.depth}:${n.code}`);

describe('reason tree moves', () => {
    it('moves a reason inside another, at the end of its children', () => {
        const ch = moveReason(tree, 4, 1, 'inside');
        expect(ch).toEqual([{ ...tree[3], parent_id: 1, sort_order: 30 }]);
        expect(shape(applyChanges(tree, ch))).toEqual(['0:BRK', '1:BRK.MEC', '1:BRK.ELE', '1:MAT', '0:SET']);
    });

    it('moves before and after, renumbering the siblings', () => {
        const ch = moveReason(tree, 5, 1, 'before');
        expect(shape(applyChanges(tree, ch))).toEqual(['0:SET', '0:BRK', '1:BRK.MEC', '1:BRK.ELE', '0:MAT']);
        expect(siblings(applyChanges(tree, ch), undefined).map((x) => x.sort_order)).toEqual([10, 20, 30]);
        const out = moveReason(tree, 3, 4, 'after');
        expect(shape(applyChanges(tree, out))).toEqual(['0:BRK', '1:BRK.MEC', '0:MAT', '0:BRK.ELE', '0:SET']);
        expect(out.find((x) => x.id === 3)?.parent_id).toBeUndefined();
    });

    it('refuses to put a reason inside itself or its children', () => {
        expect(moveReason(tree, 1, 2, 'inside')).toEqual([]);
        expect(moveReason(tree, 1, 3, 'after')).toEqual([]);
        expect(moveReason(tree, 1, 1, 'inside')).toEqual([]);
    });

    it('nudges with the menu: up, indent, outdent', () => {
        expect(shape(applyChanges(tree, nudgeReason(tree, 4, 'up')))).toEqual(['0:MAT', '0:BRK', '1:BRK.MEC', '1:BRK.ELE', '0:SET']);
        expect(shape(applyChanges(tree, nudgeReason(tree, 5, 'indent')))).toEqual(['0:BRK', '1:BRK.MEC', '1:BRK.ELE', '0:MAT', '1:SET']);
        expect(shape(applyChanges(tree, nudgeReason(tree, 2, 'outdent')))).toEqual(['0:BRK', '1:BRK.ELE', '0:BRK.MEC', '0:MAT', '0:SET']);
        expect(nudgeReason(tree, 1, 'up')).toEqual([]);
        expect(nudgeReason(tree, 1, 'outdent')).toEqual([]);
    });
});

describe('ReasonTreeEditor', () => {
    it('drops a reason onto another and reports the move', async () => {
        await i18n.changeLanguage('it');
        const onMove = vi.fn();
        const { container } = render(<ReasonTreeEditor reasons={tree} canEdit onMove={onMove} onEdit={() => {}} onDelete={() => {}} onAddChild={() => {}} />);
        const items = container.querySelectorAll('[role="treeitem"]');
        expect(items).toHaveLength(5);
        expect(items[1].getAttribute('aria-level')).toBe('2');
        const mat = container.querySelector('[data-reason="4"]') as HTMLElement;
        const brk = container.querySelector('[data-reason="1"]') as HTMLElement;
        // jsdom has no layout: a zero-height row takes the drop inside.
        const dataTransfer = { setData: vi.fn(), getData: () => '4', effectAllowed: '' };
        fireEvent.dragStart(mat, { dataTransfer });
        fireEvent.dragOver(brk, { dataTransfer });
        fireEvent.drop(brk, { dataTransfer });
        expect(onMove).toHaveBeenCalledWith([{ ...tree[3], parent_id: 1, sort_order: 30 }]);
    });

    it('is read-only for who may not edit', () => {
        const { container } = render(<ReasonTreeEditor reasons={tree} canEdit={false} onMove={() => {}} onEdit={() => {}} onDelete={() => {}} onAddChild={() => {}} />);
        expect(container.querySelector('[draggable="true"]')).toBeNull();
        expect(container.querySelectorAll('button')).toHaveLength(0);
    });
});
