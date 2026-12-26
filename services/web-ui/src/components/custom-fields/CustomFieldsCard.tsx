import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { customFieldsApi, type CustomEntity } from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { bySection, canEdit, fieldLabel, lockedIn } from '@/lib/customFields';
import { cn } from '@/lib/utils';
import { CustomFieldsForm } from './CustomFieldsForm';
import { CustomFieldValue } from './CustomFieldValue';
import { useCustomForm } from './useCustomForm';
import { customValuesKey } from '@/hooks/useCustomFields';

/**
 * The custom fields of one record on its page: the values, grouped in their
 * sections, and, for whoever may change one of them, an edit that saves
 * them on their own (PUT /api/custom-fields/values). Nothing is drawn when
 * the organization has no fields for the entity, except to an
 * administrator, who is told where to add them.
 */
export function CustomFieldsCard({ entity, id, title, className, onSaved, compact, plain }: {
    entity: CustomEntity;
    id: number;
    title?: string;
    className?: string;
    /** Told after a save (the page refreshes what shows the values). */
    onSaved?: () => void;
    /** The operator panel and the phone: one column, larger controls. */
    compact?: boolean;
    /** Inside a sheet that already has its frame: a part of it, with no border of its own. */
    plain?: boolean;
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
            <p className={cn('text-sm text-muted-foreground', plain ? 'border-t pt-4' : 'rounded-lg border bg-card p-4', className)}>
                {t('customFields.card_none')}{' '}
                <Link to={`/settings/modules/custom-fields?entity=${entity}`} className="text-primary underline-offset-2 hover:underline">
                    {t('customFields.card_add')}
                </Link>
            </p>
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
    const Heading = plain ? 'h3' : 'h2';
    return (
        <section className={cn(plain ? 'border-t pt-4' : 'rounded-lg border bg-card', className)} aria-labelledby={`cf-card-${entity}-${id}`} data-testid="custom-fields-card">
            <header className={cn('flex min-h-8 flex-wrap items-center justify-between gap-2', plain ? 'mb-2' : 'border-b px-4 py-3')}>
                <Heading id={`cf-card-${entity}-${id}`} className={plain ? 'text-sm font-semibold' : 'text-base font-semibold leading-snug'}>{title ?? t('customFields.card_title')}</Heading>
                {editable && !editing && (
                    <Button variant="outline" size={compact ? 'default' : 'sm'} onClick={startEdit}>{t('common.edit')}</Button>
                )}
            </header>
            <div className={plain ? undefined : 'p-4'}>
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
                            <div key={section || '_'}>
                                {section && <p className="border-b pb-1.5 text-sm font-medium">{section}</p>}
                                <DetailList columns={compact ? 1 : 2}>
                                    {list.map((d) => (
                                        <DetailItem key={d.key} label={fieldLabel(d, cf.lang)}>
                                            <CustomFieldValue def={d} value={values[d.key]} lang={cf.lang} />
                                        </DetailItem>
                                    ))}
                                </DetailList>
                            </div>
                        ))}
                    </div>
                )}
            </div>
        </section>
    );
}
