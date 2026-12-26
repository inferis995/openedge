import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { organizationsApi } from '@/api/organizations';
import { Checkbox } from '@/components/ui/checkbox';

/** Which organizations are allowed something. None is the safe answer. */
export function OrgChecks({ value, onChange }: { value: number[]; onChange: (ids: number[]) => void }) {
    const { t } = useTranslation();
    const { data: orgs = [] } = useQuery({ queryKey: ['organizations'], queryFn: organizationsApi.getAll });
    if (orgs.length === 0) return <p className="text-sm text-muted-foreground">{t('systemPage.cloud_write_no_orgs')}</p>;
    return (
        <div className="grid gap-2">
            {orgs.map((o) => (
                <label key={o.id} className="flex cursor-pointer items-center gap-2 text-sm">
                    <Checkbox checked={value.includes(o.id)}
                        onCheckedChange={(on) => onChange(on ? [...value, o.id] : value.filter((id) => id !== o.id))} />
                    <span className="min-w-0 truncate">{o.name}</span>
                    <span className="text-muted-foreground">{t('systemPage.org_number', { id: o.id })}</span>
                </label>
            ))}
        </div>
    );
}
