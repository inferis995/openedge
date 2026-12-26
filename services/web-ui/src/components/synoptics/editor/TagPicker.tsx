import { useId, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Search } from '@/components/icons';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import type { TagWithHierarchy } from '@/types/trend';
import { PropertyField } from './fields';

const hit = (t: TagWithHierarchy, f: string) =>
    `${t.alias || ''} ${t.code || ''} ${t.gateway_name || ''} ${t.area_name || ''} #${t.id}`.toLowerCase().includes(f);
const nameOf = (t: TagWithHierarchy) => (t.alias || t.code) + (t.scaling_enabled && t.eu_unit ? ` [${t.eu_unit}]` : '');

/**
 * Picks a tag: a filter over the browser's own select. A popover with a list
 * swallowed taps on touch screens, so tags could not be picked from a phone.
 */
export function TagPicker({ label, tags, value, onChange, areaId, extraOptions, hint }: {
    label: string;
    tags: TagWithHierarchy[];
    /** The tag's id, or "none". */
    value: string;
    onChange: (value: string) => void;
    /** The area of this page: its tags come first. */
    areaId?: number | null;
    extraOptions?: { value: string; label: string }[];
    hint?: string;
}) {
    const { t: tr } = useTranslation();
    const id = useId();
    const [filter, setFilter] = useState('');

    const groups = useMemo(() => {
        const f = filter.trim().toLowerCase();
        const pool = f ? tags.filter((t) => hit(t, f)) : tags;
        if (f || areaId == null) return [{ label: '', items: pool }];
        const mine = pool.filter((t) => t.area_id === areaId);
        return [
            { label: mine[0]?.area_name || '', items: mine },
            { label: tr('synopticEditor.other_tags'), items: pool.filter((t) => t.area_id !== areaId) },
        ].filter((g) => g.items.length > 0);
    }, [tags, filter, areaId, tr]);
    const none = filter.trim() !== '' && groups.every((g) => g.items.length === 0);
    // The chosen tag stays in the list while the filter hides it: without its
    // option the select showed "no tag" on a widget that has one.
    const chosen = tags.find((t) => String(t.id) === value);
    const hidden = chosen && !groups.some((g) => g.items.includes(chosen)) ? chosen : undefined;

    const options = (items: TagWithHierarchy[]) => items.map((t) => <option key={t.id} value={String(t.id)}>{nameOf(t)}</option>);
    return (
        <PropertyField label={label} htmlFor={id} hint={none ? tr('synopticEditor.no_tag_found') : hint}>
            <div className="grid gap-1">
                {tags.length > 12 && (
                    <div className="relative">
                        <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
                        <Input className="h-8 pl-8" value={filter} placeholder={tr('synopticEditor.search_tag')} aria-label={tr('synopticEditor.search_tag')}
                            onChange={(e) => setFilter(e.target.value)} />
                    </div>
                )}
                <NativeSelect id={id} className="h-8 w-full" value={value} onChange={(e) => onChange(e.target.value)}>
                    <option value="none">{tr('synopticEditor.no_tag')}</option>
                    {extraOptions?.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
                    {hidden && options([hidden])}
                    {groups.map((g) => (g.label
                        ? <optgroup key={g.label} label={g.label}>{options(g.items)}</optgroup>
                        : options(g.items)))}
                </NativeSelect>
            </div>
        </PropertyField>
    );
}
