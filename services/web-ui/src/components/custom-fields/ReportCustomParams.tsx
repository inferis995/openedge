import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { customFieldsApi, type CustomEntity } from '@/api/customFields';
import { Label } from '@/components/ui/label';
import { Input } from '@/components/ui/input';
import { useCustomFields } from '@/hooks/useCustomFields';
import { fieldLabel } from '@/lib/customFields';
import { NativeSelect } from '@/components/ui/native-select';

type Params = Record<string, unknown>;

/**
 * The custom-field settings of a report section: which fields show as
 * columns (only those everybody sees: a report goes to whoever receives it)
 * and the filters. custom_records also picks its entity; mes_orders keeps
 * them in custom_columns / custom_filters.
 */
export function ReportCustomParams({ type, value, onChange }: { type: 'custom_records' | 'mes_orders'; value: Params | undefined; onChange: (p: Params) => void }) {
    const { t, i18n } = useTranslation();
    const p = value ?? {};
    const records = type === 'custom_records';
    const entity = (records ? (p.entity as CustomEntity) || 'production_order' : 'production_order') as CustomEntity;
    const colKey = records ? 'columns' : 'custom_columns';
    const filterKey = records ? 'filters' : 'custom_filters';
    const { data: ents } = useQuery({ queryKey: ['custom-field-entities'], queryFn: customFieldsApi.entities, enabled: records, staleTime: 300_000 });
    const { defs, lang } = useCustomFields(entity);
    const shown = defs.filter((d) => d.visible_roles.length === 0 || d.visible_roles.includes('user'));
    const cols = (p[colKey] as string[] | undefined) ?? [];
    const filters = (p[filterKey] as Record<string, string> | undefined) ?? {};
    const set = (q: Params) => onChange({ ...p, ...q });
    const en = i18n.language.startsWith('en');
    if (!records && shown.length === 0) return null;
    return (
        <div className="space-y-2 rounded-md border p-3 text-sm" data-testid={`report-custom-${type}`}>
            {records && (
                <div className="grid gap-1 sm:w-1/2">
                    <Label className="text-xs" htmlFor={`rcp-entity-${type}`}>{t('customFields.report.entity')}</Label>
                    <NativeSelect id={`rcp-entity-${type}`} className="w-full" value={entity}
                        onChange={(e) => onChange({ ...p, entity: e.target.value, columns: [], filters: {} })}>
                        {(ents?.entities ?? []).map((e) => <option key={e.key} value={e.key}>{en ? e.name.en : e.name.it}</option>)}
                    </NativeSelect>
                </div>
            )}
            <div className="space-y-1">
                <p className="text-xs font-medium">{t('customFields.report.columns')}</p>
                {shown.length === 0 ? <p className="text-xs text-muted-foreground">{t('customFields.report.no_fields')}</p> : (
                    <div className="flex flex-wrap gap-x-4 gap-y-1">
                        {shown.map((d) => (
                            <label key={d.key} className="flex items-center gap-1.5">
                                <input type="checkbox" className="accent-primary" checked={cols.includes(d.key)}
                                    onChange={() => set({ [colKey]: cols.includes(d.key) ? cols.filter((k) => k !== d.key) : [...cols, d.key] })} />
                                {fieldLabel(d, lang)}
                            </label>
                        ))}
                    </div>
                )}
                {records && cols.length === 0 && shown.length > 0 && <p className="text-xs text-muted-foreground">{t('customFields.report.all_columns')}</p>}
            </div>
            {shown.length > 0 && (
                <div className="grid gap-1">
                    <Label className="text-xs" htmlFor={`rcp-filter-${type}`}>{t('customFields.report.filters')}</Label>
                    <Input id={`rcp-filter-${type}`} className="font-mono text-xs" placeholder={`${shown[0].key}=…`}
                        defaultValue={Object.entries(filters).map(([k, v]) => `${k}=${v}`).join('; ')}
                        onBlur={(e) => {
                            const out: Record<string, string> = {};
                            for (const part of e.target.value.split(';')) {
                                const [k, ...v] = part.split('=');
                                if (k.trim() && v.length) out[k.trim()] = v.join('=').trim();
                            }
                            set({ [filterKey]: out });
                        }} />
                    <p className="text-xs text-muted-foreground">{t('customFields.report.filters_hint')}</p>
                </div>
            )}
        </div>
    );
}
