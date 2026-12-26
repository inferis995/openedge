import { act, render, renderHook } from '@testing-library/react';
import { MemoryRouter, useLocation, useNavigate } from 'react-router-dom';
import { useState, type ReactNode } from 'react';
import { beforeEach, describe, expect, it } from 'vitest';
import { trendUrl, viewKey } from '@/lib/trendView';
import { useTrendView } from './useTrendView';

const open = (url: string, org = 2, user = 1) => renderHook(() => ({ page: useTrendView(org, user), where: useLocation(), go: useNavigate() }), {
    wrapper: ({ children }: { children: ReactNode }) => <MemoryRouter initialEntries={[url]}>{children}</MemoryRouter>,
});
const pens = (r: ReturnType<typeof open>) => r.result.current.page.state.view.pens.map(p => p.id);

describe('the view of the trend page', () => {
    beforeEach(() => { localStorage.clear(); sessionStorage.clear(); });

    it('is in the address, and found again without it', () => {
        const a = open('/trend');
        act(() => a.result.current.page.dispatch({ type: 'add', ids: [1, 2] }));
        expect(a.result.current.where.search).toBe('?pens=1~c1,2~c2&range=24h&live=1'.replace(/~/g, '%7E').replace(/,/g, '%2C'));
        a.unmount();
        expect(pens(open('/trend'))).toEqual([1, 2]);
    });
    it('of a link does not take the place of the user\'s own', () => {
        const a = open('/trend');
        act(() => a.result.current.page.dispatch({ type: 'add', ids: [1, 2] }));
        a.unmount();
        const b = open(trendUrl({ pens: [9] }));
        expect(pens(b)).toEqual([9]);
        expect(b.result.current.page.state.own).toBe(false);
        act(() => b.result.current.page.dispatch({ type: 'add', ids: [10] }));
        b.unmount();
        const c = open('/trend');
        expect(pens(c)).toEqual([1, 2]);
        c.unmount();
        const d = open(trendUrl({ pens: [9] }));
        act(() => d.result.current.page.mine?.());
        expect(pens(d)).toEqual([1, 2]);
    });
    it('of a link becomes the user\'s when it is kept', () => {
        const b = open(trendUrl({ pens: [9] }));
        act(() => b.result.current.page.dispatch({ type: 'keep' }));
        b.unmount();
        expect(pens(open('/trend'))).toEqual([9]);
    });
    it('of a link followed while the page is open is shown, and the menu goes back to one\'s own', () => {
        const a = open('/trend');
        act(() => a.result.current.page.dispatch({ type: 'add', ids: [1] }));
        act(() => { void a.result.current.go(trendUrl({ pens: [7], period: { preset: '1h' } })); });
        expect(pens(a)).toEqual([7]);
        expect(a.result.current.page.state.own).toBe(false);
        act(() => { void a.result.current.go('/trend'); });
        expect(pens(a)).toEqual([1]);
        expect(a.result.current.page.state.own).toBe(true);
    });
    it('of one organization is never shown in another, not even from the address left there', () => {
        const a = open('/trend', 2);
        act(() => a.result.current.page.dispatch({ type: 'add', ids: [1] }));
        const left = `/trend${a.result.current.where.search}`;
        a.unmount();
        expect(pens(open(left, 3))).toEqual([]);
        expect(localStorage.getItem(viewKey(2, 1))).toContain('pens=1');
    });
    it('of one organization is gone at once when another one is chosen on the page', () => {
        const seen: string[] = [];
        let choose: (org: number) => void = () => {};
        const View = ({ org }: { org: number }) => {
            const { state } = useTrendView(org, 1);
            seen.push(`${org}: ${state.view.pens.map(p => p.id).join()} ${state.own}`);
            return null;
        };
        const Page = () => {
            const [org, setOrg] = useState(2);
            choose = setOrg;
            return <View key={org} org={org} />;
        };
        render(<MemoryRouter initialEntries={['/trend?pens=1,2&range=8h']}><Page /></MemoryRouter>);
        expect(seen[seen.length - 1]).toBe('2: 1,2 false');
        act(() => choose(3));
        expect(seen.filter(s => s.startsWith('3'))).not.toContainEqual(expect.stringContaining('1,2'));
        expect(seen[seen.length - 1]).toBe('3:  true');
    });
    it('starts afresh when what is remembered makes no sense', () => {
        localStorage.setItem(viewKey(2, 1), '{oops');
        expect(pens(open('/trend'))).toEqual([]);
    });
});
