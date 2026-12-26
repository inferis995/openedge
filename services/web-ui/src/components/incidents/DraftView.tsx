import { useTranslation } from 'react-i18next';
import type { Draft } from '@/api/incidents';

/** A report field by field, as the authority reads it: who reports, then what. */
export function DraftView({ d }: { d: Draft }) {
    const { t } = useTranslation();
    const row = (f: Draft['fields'][number]) => (
        <div key={f.key} className="grid gap-x-6 gap-y-0.5 py-2 sm:grid-cols-[15rem_minmax(0,1fr)]">
            <dt className="text-muted-foreground">{f.label}</dt>
            <dd className="min-w-0 whitespace-pre-wrap break-words">
                {f.value || (f.missing ? <span className="font-medium text-status-critical">{t('nis2.missing_field')}</span> : <span className="text-muted-foreground">–</span>)}
            </dd>
        </div>
    );
    const part = (title: string, fields: Draft['fields']) => (
        <div>
            <h3 className="border-b pb-1.5 text-sm font-semibold">{title}</h3>
            <dl aria-label={title} className="divide-y text-sm">{fields.map(row)}</dl>
        </div>
    );
    return (
        <div className="space-y-5">
            {part(t('nis2.entity'), d.entity)}
            {part(t('nis2.content'), d.fields)}
            <p className="text-xs text-muted-foreground">{d.reference}</p>
        </div>
    );
}
