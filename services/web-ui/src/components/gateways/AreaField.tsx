import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { areasApi } from '@/api/areas';
import { Field } from '@/components/ui/field';
import { Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useSites } from '@/hooks/useSites';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** Where a gateway stands: any area of the organization, by site where there is more than one. */
export function AreaField({ id, value, onChange, hint, error, className }: {
    id: string;
    value: string;
    onChange: (area: string) => void;
    hint?: ReactNode;
    error?: string;
    className?: string;
}) {
    const { t } = useTranslation();
    const org = useNavigationStore((s) => s.selectedOrgId);
    const { data: areas = [] } = useQuery({ queryKey: ['areas', 'all', org], queryFn: () => areasApi.getAll() });
    const { sites } = useSites(org);
    const groups = sites.map((s) => ({ ...s, areas: areas.filter((a) => a.site_id === s.id) })).filter((s) => s.areas.length > 0);
    const items = (list: typeof areas) => list.map((a) => <SelectItem key={a.id} value={String(a.id)}>{a.name}</SelectItem>);
    return (
        <Field label={t('common.area')} htmlFor={id} error={error} hint={hint} className={className}>
            {/* The select shows its value only once the area is among its items. */}
            <Select key={areas.length} value={value} onValueChange={onChange}>
                <SelectTrigger id={id} aria-invalid={!!error} className="aria-invalid:border-status-critical">
                    <SelectValue placeholder={t('common.select_area')} />
                </SelectTrigger>
                <SelectContent>
                    {groups.length > 1
                        ? groups.map((s) => <SelectGroup key={s.id}><SelectLabel>{s.name}</SelectLabel>{items(s.areas)}</SelectGroup>)
                        : items(areas)}
                </SelectContent>
            </Select>
        </Field>
    );
}
