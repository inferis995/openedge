import { useTranslation } from 'react-i18next';
import { Lock } from '@/components/icons';
import type { CustomFieldDef, CustomRole, CustomValues, FieldError } from '@/api/customFields';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';
import { bySection, canEdit, fieldHelp, fieldLabel, lockedIn, type ClientError } from '@/lib/customFields';
import { CustomFieldInput } from './CustomFieldInput';
import { CustomFieldValue } from './CustomFieldValue';
import { errorText } from './formUtils';

/**
 * The custom fields of a record in a form, grouped in their sections: each
 * with its label (and * when required), its control, its help, the lock of
 * the record's state, the error the form or the server found. A field the
 * user may not change shows its value, read-only.
 */
export function CustomFieldsForm({ defs, values, onChange, errors, state, role, lang, idPrefix = 'cf', disabled, columns = 2, showSections = true }: {
    defs: CustomFieldDef[];
    values: CustomValues;
    onChange: (key: string, v: unknown) => void;
    errors?: Record<string, FieldError | ClientError>;
    /** The record's state (a locked field shows the lock). */
    state?: string;
    role: CustomRole;
    lang: string;
    idPrefix?: string;
    disabled?: boolean;
    columns?: 1 | 2;
    showSections?: boolean;
}) {
    const { t } = useTranslation();
    if (defs.length === 0) return null;
    const groups = showSections ? bySection(defs) : [['', defs] as [string, CustomFieldDef[]]];
    return (
        <div className="space-y-5" data-testid="custom-fields-form">
            {groups.map(([section, list]) => (
                <fieldset key={section || '_'} className="space-y-3">
                    {section && <legend className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{section}</legend>}
                    <div className={cn('grid gap-4', columns === 2 && 'sm:grid-cols-2')}>
                        {list.map((d) => {
                            const id = `${idPrefix}-${d.key}`;
                            const editable = canEdit(d, role);
                            const locked = lockedIn(d, state);
                            const err = errors?.[d.key];
                            const help = fieldHelp(d, lang);
                            const wide = d.type === 'long_text' || d.type === 'multi_choice';
                            return (
                                <div key={d.key} className={cn('grid content-start gap-1.5', wide && columns === 2 && 'sm:col-span-2')}>
                                    <Label htmlFor={id} className="flex items-center gap-1.5">
                                        {fieldLabel(d, lang)}
                                        {d.required && <span className="text-status-critical" aria-label={t('customFields.required')}>*</span>}
                                        {(locked || !editable) && <Lock className="size-3 text-muted-foreground" aria-hidden />}
                                    </Label>
                                    {editable && !locked ? (
                                        <CustomFieldInput def={d} value={values[d.key]} onChange={(v) => onChange(d.key, v)} id={id} lang={lang}
                                            invalid={!!err} disabled={disabled} describedBy={help || err ? `${id}-desc` : undefined} />
                                    ) : (
                                        <div className="flex min-h-10 items-center rounded-md border border-dashed bg-muted/30 px-3 py-2 text-sm">
                                            <CustomFieldValue def={d} value={values[d.key]} lang={lang} />
                                        </div>
                                    )}
                                    {(help || err || locked || !editable) && (
                                        <p id={`${id}-desc`} className={cn('text-xs', err ? 'text-status-critical' : 'text-muted-foreground')}>
                                            {err ? errorText(t, d, err)
                                                : locked ? t('customFields.locked_in', { state: t(`customFields.state.${state}`, { defaultValue: state }) })
                                                    : !editable ? t('customFields.admins_only') : help}
                                        </p>
                                    )}
                                </div>
                            );
                        })}
                    </div>
                </fieldset>
            ))}
        </div>
    );
}
