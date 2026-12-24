import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Pencil, SlidersHorizontal } from '@/components/icons';
import { customFieldsApi, type CustomEntity } from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { bySection, canEdit, fieldLabel, lockedIn } from '@/lib/customFields';
import { cn } from '@/lib/utils';
import { CustomFieldsForm } from './CustomFieldsForm';
import { CustomFieldValue } from './CustomFieldValue';
import { useCustomForm } from './useCustomForm';
import { customValuesKey } from '@/hooks/useCustomFields';

/**
 * The custom fields of one record on its page: the values, grouped in their
 * sections, and — for whoever may change one of them — an edit that saves
 * them on their own (PUT /api/custom-fields/values). Nothing is drawn when
 * the organization has no fields for the entity, except to an
 * administrator, who is told where to add them.
 */
export function CustomFieldsCard({ entity, id, title, className, onSaved, compact }: {
    entity: CustomEntity;
    id: number;
    title?: string;
    className?: string;
    /** Told after a save (the page refreshes what shows the values). */
    onSaved?: () => void;
    /** The operator panel and the phone: one column, larger controls. */
    compact?: boolean;
}) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data, isLoading } = useQuery({
        queryKey: customValuesKey(entity, id),
        queryFn: () => customFieldsApi.values(entity, id),
        refetchOnWindowFocus: false,
    });
    const cf = useCustomForm(entity, { state: data?.state });
    const [editing, setEditing] = useState(false);
    const save = useMutation({
        mutationFn: (custom: Record<string, unknown>) => customFieldsApi.setValues(entity, id, custom),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: customValuesKey(entity, id) });
            setEditing(false);
            showApiSuccess(t('customFields.saved'));
            onSaved?.();
        },
        onError: (e) => {
            if (!cf.serverErrors(e)) showApiError(e, t('customFields.save_failed'));
        },
    });
    if (cf.isLoading || isLoading) return null;
    if (!cf.has) {
        if (cf.role !== 'admin' || compact) return null;
        return (
            <section className={cn('rounded-lg border border-dashed p-4 text-sm text-muted-foreground', className)}>
                <span className="inline-flex items-center gap-2">
                    <SlidersHorizontal className="size-4" aria-hidden />
                    {t('customFields.card_none')}{' '}
                    <Link to={`/settings/modules/custom-fields?entity=${entity}`} className="font-medium text-foreground underline underline-offset-4">
                        {t('customFields.card_add')}
                    </Link>
                </span>
            </section>
        );
    }
    const values = data?.custom ?? {};
    const editable = cf.defs.some((d) => canEdit(d, cf.role) && !lockedIn(d, data?.state));
    const startEdit = () => {
        cf.reset(values);
        setEditing(true);
    };
    const submit = () => {
        if (!cf.validate()) return;
        const p = cf.payload();
        if (!p) {
            setEditing(false);
            return;
        }
        save.mutate(p);
    };
    return (
        <section className={cn('rounded-lg border bg-card', className)} aria-labelledby={`cf-card-${entity}-${id}`} data-testid="custom-fields-card">
            <header className="flex items-center justify-between gap-2 border-b px-4 py-3">
                <h2 id={`cf-card-${entity}-${id}`} className="font-semibold">{title ?? t('customFields.card_title')}</h2>
                {editable && !editing && (
                    <Button variant="outline" size="sm" className="gap-1" onClick={startEdit}><Pencil className="size-4" aria-hidden /> {t('common.edit')}</Button>
                )}
            </header>
            <div className="p-4">
                {editing ? (
                    <div className="space-y-4">
                        <CustomFieldsForm {...cf.formProps} idPrefix={`cf-${entity}-${id}`} columns={compact ? 1 : 2} disabled={save.isPending} />
                        <div className="flex justify-end gap-2">
                            <Button variant="outline" onClick={() => setEditing(false)} disabled={save.isPending}>{t('common.cancel')}</Button>
                            <Button onClick={submit} disabled={save.isPending}>{save.isPending ? t('customFields.saving') : t('common.save')}</Button>
                        </div>
                    </div>
                ) : (
                    <div className="space-y-4">
                        {bySection(cf.defs).map(([section, list]) => (
                            <div key={section || '_'} className="space-y-2">
                                {section && <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">{section}</h3>}
                                <dl className={cn('grid gap-x-6 gap-y-3', !compact && 'sm:grid-cols-2 lg:grid-cols-3')}>
                                    {list.map((d) => (
                                        <div key={d.key} className="min-w-0">
                                            <dt className="text-xs text-muted-foreground">{fieldLabel(d, cf.lang)}</dt>
                                            <dd className={cn('mt-0.5 min-w-0 break-words', compact ? 'text-base' : 'text-sm')}>
                                                <CustomFieldValue def={d} value={values[d.key]} lang={cf.lang} />
                                            </dd>
                                        </div>
                                    ))}
                                </dl>
                            </div>
                        ))}
                    </div>
                )}
            </div>
        </section>
    );
}
